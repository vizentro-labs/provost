// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

const (
	effectAllow   = "allow"
	effectApprove = "approve"
	effectDeny    = "deny"

	policyTTL = 15 * time.Second // how stale another replica's policies may be, like the token cache
)

type actionLabel struct{ Key, Label string }

// agentLabels is the catalogue shown to admins, in order.
var agentLabels = []actionLabel{
	{"read.tickets", "Read tickets"}, {"read.assets", "Read assets"}, {"read.knowledge", "Read help articles"},
	{"read.people", "Read people and teams"}, {"read.reports", "Read reports"}, {"read.settings", "Read admin settings"},
	{"ticket.create", "Create tickets"}, {"ticket.update", "Edit tickets"}, {"ticket.transition", "Change ticket status"},
	{"ticket.comment", "Comment on tickets"}, {"ticket.link", "Link tickets"}, {"ticket.merge", "Merge tickets"},
	{"ticket.request_approval", "Ask for or cancel approvals"}, {"ticket.attach", "Add or remove files"},
	{"ticket.bulk", "Change many tickets at once"}, {"ticket.import", "Import tickets"},
	{"asset.create", "Create assets"}, {"asset.update", "Edit assets"}, {"asset.relate", "Relate assets"}, {"asset.delete", "Delete assets"}, {"asset.import", "Import assets"},
	{"article.write", "Write help articles"}, {"article.publish", "Publish or archive articles"}, {"article.link", "Link articles to tickets"},
	{"reply.write", "Edit saved replies"}, {"report.write", "Edit views and dashboards"}, {"team.members", "Change team members"},
	{"assistant.use", "Use the AI assistant"}, {"account.change", "Change its own tokens and drafts"}, {"settings.change", "Change admin settings"},
}

type agentPolicy struct {
	ID            uuid.UUID         `json:"id"`
	Name          string            `json:"name"`
	DefaultEffect string            `json:"default_effect"`
	Rules         map[string]string `json:"rules"`
	Conditions    []policyCondition `json:"conditions"` // checked first, in order, for actions on one ticket
	ApproverIDs   []uuid.UUID       `json:"approver_ids"`
	PerMinute     *int              `json:"per_minute"`
	WritesPerDay  *int              `json:"writes_per_day"`
	IsDefault     bool              `json:"is_default"`
	ApproverNames []string          `json:"approver_names,omitempty"` // in the order of approver_ids; only when listed
}

const agentPolicyCols = `id, name, default_effect, rules, conditions, approver_ids, per_minute, writes_per_day, is_default,
	ARRAY(SELECT coalesce(u.name, '') FROM unnest(approver_ids) WITH ORDINALITY x (uid, n) LEFT JOIN users u ON u.id = x.uid ORDER BY x.n)`

func scanAgentPolicy(r pgx.CollectableRow) (*agentPolicy, error) {
	var p agentPolicy
	err := r.Scan(&p.ID, &p.Name, &p.DefaultEffect, &p.Rules, &p.Conditions, &p.ApproverIDs, &p.PerMinute, &p.WritesPerDay, &p.IsDefault, &p.ApproverNames)
	return &p, err
}

// wants is the effect the policy names for a write, before asking whether it can be held: the
// first condition that matches the ticket, else the action's rule, else the default.
func (a *agentPolicy) wants(act action, f *ticketFacts) string {
	for _, c := range a.Conditions {
		if c.Action == act.Key && c.matches(f) {
			return c.Effect
		}
	}
	if e, ok := a.Rules[act.Key]; ok {
		return e
	}
	return a.DefaultEffect
}

// effect is the policy's answer for an action. Reads are allowed unless a rule refuses them: the
// default covers writes only. What cannot be held for approval is refused instead. f is the
// ticket the action is on, for the conditions; nil leaves them out.
func (a *agentPolicy) effect(act action, f *ticketFacts) string {
	switch {
	case act.Key == "unknown" || act.Key == "agent.decide" || act.Key == "ticket.decide_approval":
		return effectDeny
	case !act.Write:
		if a.Rules[act.Key] == effectDeny {
			return effectDeny
		}
		return effectAllow
	}
	if e := a.wants(act, f); e != effectApprove || act.Holdable {
		return e
	}
	return effectDeny
}

type policySet struct {
	at    time.Time
	bound map[string]*agentPolicy // "kind:subject"
	deflt *agentPolicy
}

type minuteCount struct {
	minute int64
	n      int
}

// agentState is the server's in-memory side of agent governance.
type agentState struct {
	known map[string]string // route pattern -> scope, filled while routes register

	mu       sync.Mutex
	policies map[uuid.UUID]*policySet
	minute   map[string]minuteCount

	log, traces chan agentEvent
	stop        chan struct{}
	stopOnce    sync.Once
	stopped     sync.WaitGroup
}

func newAgentState() *agentState {
	return &agentState{known: map[string]string{}, policies: map[uuid.UUID]*policySet{}, minute: map[string]minuteCount{},
		log: make(chan agentEvent, 4096), traces: make(chan agentEvent, 4096), stop: make(chan struct{})}
}

func (s *Server) forgetPolicies(ws uuid.UUID) {
	s.agents.mu.Lock()
	delete(s.agents.policies, ws)
	s.agents.mu.Unlock()
}

func (s *Server) loadPolicies(ctx context.Context, ws uuid.UUID) (*policySet, error) {
	set := &policySet{at: time.Now(), bound: map[string]*agentPolicy{}}
	rows, err := s.pool.Query(ctx, `SELECT `+agentPolicyCols+` FROM agent_policies WHERE workspace_id=$1`, ws)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanAgentPolicy)
	if err != nil || len(list) == 0 {
		return set, err
	}
	byID := map[uuid.UUID]*agentPolicy{}
	for _, a := range list {
		byID[a.ID] = a
		if a.IsDefault {
			set.deflt = a
		}
	}
	if rows, err = s.pool.Query(ctx, `SELECT subject_kind, subject, policy_id FROM agent_policy_bindings WHERE workspace_id=$1`, ws); err != nil {
		return nil, err
	}
	var kind, subject string
	var id uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&kind, &subject, &id}, func() error {
		if byID[id] == nil { // created between the two reads: load again rather than guess
			return httpx.NewError(http.StatusServiceUnavailable, "try_again", "agent policies are being changed; try again")
		}
		set.bound[kind+":"+subject] = byID[id]
		return nil
	})
	return set, err
}

// agentPolicy returns the policy for an agent or app: its own, else the workspace default, else
// nil (no policy). It does not look at the licence: a lapsed licence stops edits, never
// enforcement, because dropping enforcement would silently widen what agents can do.
func (s *Server) agentPolicy(ctx context.Context, p *auth.Principal) (*agentPolicy, error) {
	s.agents.mu.Lock()
	set := s.agents.policies[p.WorkspaceID]
	s.agents.mu.Unlock()
	if set == nil || time.Since(set.at) > policyTTL {
		var err error
		if set, err = s.loadPolicies(ctx, p.WorkspaceID); err != nil {
			return nil, err
		}
		s.agents.mu.Lock()
		s.agents.policies[p.WorkspaceID] = set
		s.agents.mu.Unlock()
	}
	kind, key := agentSubject(p)
	if a := set.bound[kind+":"+key]; a != nil {
		return a, nil
	}
	return set.deflt, nil
}

func limitReached(w http.ResponseWriter, seconds int64, msg string) error {
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	return httpx.NewError(http.StatusTooManyRequests, "agent_limit_reached", msg)
}

// applyAgentPolicy decides one request: allowed, held (already answered), or an error.
func (s *Server) applyAgentPolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal, act action) (string, error) {
	pol, err := s.agentPolicy(r.Context(), p)
	if err != nil {
		return "denied", err // fail closed
	}
	if pol == nil {
		return "allowed", nil
	}
	kind, key := agentSubject(p)
	if pol.PerMinute != nil {
		now := time.Now().Unix()
		if s.countMinute(p.WorkspaceID.String()+kind+key, now/60) > *pol.PerMinute {
			return "limited", limitReached(w, 60-now%60, "this agent has reached its limit of "+strconv.Itoa(*pol.PerMinute)+" requests a minute")
		}
	}
	facts, err := s.ticketFactsFor(r, p, pol, act)
	if err != nil {
		return "denied", err // fail closed
	}
	e := pol.effect(act, facts)
	if e == effectDeny {
		msg := "the policy “" + pol.Name + "” does not let this agent do that (" + act.Key + ")"
		if act.Write {
			if pol.wants(act, facts) == effectApprove {
				msg += "; it cannot wait for approval, so it needs a rule that allows it"
			}
			if err := audit.Record(r.Context(), s.pool, p.WorkspaceID, p, audit.Entry{Action: "agent.denied", EntityType: "agent_policy", EntityID: &pol.ID,
				Data: map[string]any{"agent_action": act.Key, "app": p.OAuthClient}}); err != nil {
				s.log.Error("audit of a refused agent action", "err", err)
			}
		}
		return "denied", httpx.NewError(http.StatusForbidden, "agent_policy_denied", msg)
	}
	if act.Write && pol.WritesPerDay != nil {
		var n int
		err := s.pool.QueryRow(r.Context(), `INSERT INTO agent_usage_daily (workspace_id, subject_kind, subject, day, writes) VALUES ($1,$2,$3,(now() AT TIME ZONE 'UTC')::date,1)
			ON CONFLICT (workspace_id, subject_kind, subject, day) DO UPDATE SET writes = agent_usage_daily.writes + 1 WHERE agent_usage_daily.writes < $4 RETURNING writes`,
			p.WorkspaceID, kind, key, *pol.WritesPerDay).Scan(&n)
		if err == pgx.ErrNoRows {
			now := time.Now().UTC()
			left := now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)
			return "limited", limitReached(w, int64(left.Seconds())+1, "this agent has reached its limit of "+strconv.Itoa(*pol.WritesPerDay)+" changes a day; it resets at 00:00 UTC")
		}
		if err != nil {
			return "denied", err
		}
	}
	if e == effectApprove {
		if err := s.holdAction(w, r, p, act, pol); err != nil {
			return "denied", err
		}
		return "held", nil
	}
	return "allowed", nil
}

func (s *Server) countMinute(key string, minute int64) int {
	a := s.agents
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.minute) > 10000 { // drop the subjects of earlier minutes
		for k, c := range a.minute {
			if c.minute != minute {
				delete(a.minute, k)
			}
		}
	}
	c := a.minute[key]
	if c.minute != minute {
		c = minuteCount{minute: minute}
	}
	c.n++
	a.minute[key] = c
	return c.n
}

// ------------------------------------------------------------ administration

func (s *Server) listAgentActions(w http.ResponseWriter, _ *http.Request, _ *auth.Principal) error {
	out := []map[string]any{}
	for _, l := range agentLabels {
		out = append(out, map[string]any{"key": l.Key, "label": l.Label, "write": !strings.HasPrefix(l.Key, "read."), "can_hold": holdable[l.Key]})
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

func (s *Server) listAgentPolicies(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+agentPolicyCols+` FROM agent_policies WHERE workspace_id=$1 ORDER BY lower(name)`, p.WorkspaceID)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanAgentPolicy)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": list})
	return nil
}

func checkPolicy(ctx context.Context, tx pgx.Tx, ws uuid.UUID, a *agentPolicy) error {
	f := map[string]string{}
	if a.Name = strings.TrimSpace(a.Name); a.Name == "" || len(a.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	effects := []string{effectAllow, effectApprove, effectDeny}
	if !slices.Contains(effects, a.DefaultEffect) {
		f["default_effect"] = "must be allow, approve or deny"
	}
	if a.Rules == nil {
		a.Rules = map[string]string{}
	}
	for k, e := range a.Rules {
		switch {
		case !slices.ContainsFunc(agentLabels, func(l actionLabel) bool { return l.Key == k }):
			f["rules"] = "unknown action: " + k
		case !slices.Contains(effects, e):
			f["rules"] = k + " must be allow, approve or deny"
		case e == effectApprove && !holdable[k]:
			f["rules"] = k + " cannot wait for approval; allow or deny it"
		}
	}
	if a.Conditions == nil {
		a.Conditions = []policyCondition{}
	}
	if msg := checkConditions(a.Conditions); msg != "" {
		f["conditions"] = msg
	}
	if a.PerMinute != nil && (*a.PerMinute < 1 || *a.PerMinute > 100000) {
		f["per_minute"] = "between 1 and 100000"
	}
	if a.WritesPerDay != nil && (*a.WritesPerDay < 1 || *a.WritesPerDay > 10000000) {
		f["writes_per_day"] = "between 1 and 10000000"
	}
	if a.ApproverIDs == nil {
		a.ApproverIDs = []uuid.UUID{}
	}
	if len(a.ApproverIDs) > 20 {
		f["approver_ids"] = "at most 20 people"
	} else if len(a.ApproverIDs) > 0 {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE workspace_id=$1 AND id = ANY($2) AND active AND kind='human' AND role <> 'requester'`, ws, a.ApproverIDs).Scan(&n); err != nil {
			return err
		}
		if n != len(a.ApproverIDs) {
			f["approver_ids"] = "must each be a different active staff member"
		}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	return nil
}

// saveAgentPolicy creates a policy, or replaces one whole.
func (s *Server) saveAgentPolicy(create bool) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if err := personOnly(p); err != nil {
			return err
		}
		var in struct {
			Name          string            `json:"name"`
			DefaultEffect string            `json:"default_effect"`
			Rules         map[string]string `json:"rules"`
			Conditions    []policyCondition `json:"conditions"`
			ApproverIDs   []uuid.UUID       `json:"approver_ids"`
			PerMinute     *int              `json:"per_minute"`
			WritesPerDay  *int              `json:"writes_per_day"`
			IsDefault     bool              `json:"is_default"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		a := &agentPolicy{ID: uuid.Must(uuid.NewV7()), Name: in.Name, DefaultEffect: in.DefaultEffect, Rules: in.Rules, Conditions: in.Conditions, ApproverIDs: in.ApproverIDs,
			PerMinute: in.PerMinute, WritesPerDay: in.WritesPerDay, IsDefault: in.IsDefault}
		status, verb := 201, "agent_policy.created"
		if !create {
			id, err := pathUUID(r, "id")
			if err != nil {
				return err
			}
			a.ID, status, verb = id, 200, "agent_policy.updated"
		}
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			if err := checkPolicy(r.Context(), tx, p.WorkspaceID, a); err != nil {
				return err
			}
			if a.IsDefault {
				if _, err := tx.Exec(r.Context(), `UPDATE agent_policies SET is_default=false WHERE workspace_id=$1 AND is_default AND id <> $2`, p.WorkspaceID, a.ID); err != nil {
					return err
				}
			}
			rules, _ := json.Marshal(a.Rules)
			conds, _ := json.Marshal(a.Conditions)
			sql := `INSERT INTO agent_policies (id, workspace_id, name, default_effect, rules, approver_ids, per_minute, writes_per_day, is_default, conditions) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
			if !create {
				sql = `UPDATE agent_policies SET name=$3, default_effect=$4, rules=$5, approver_ids=$6, per_minute=$7, writes_per_day=$8, is_default=$9, conditions=$10, updated_at=now() WHERE id=$1 AND workspace_id=$2`
			}
			tag, err := tx.Exec(r.Context(), sql, a.ID, p.WorkspaceID, a.Name, a.DefaultEffect, rules, a.ApproverIDs, a.PerMinute, a.WritesPerDay, a.IsDefault, conds)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpx.NotFound("policy")
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: verb, EntityType: "agent_policy", EntityID: &a.ID, Data: a})
		})
		if err != nil {
			return err
		}
		s.forgetPolicies(p.WorkspaceID)
		httpx.WriteJSON(w, status, a)
		return nil
	}
}

func (s *Server) deleteAgentPolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := personOnly(p); err != nil {
		return err
	}
	defer s.forgetPolicies(p.WorkspaceID)
	return s.deleteByID(w, r, p, "agent_policies", "agent_policy.deleted", "agent_policy")
}

type agentSubjectDTO struct {
	Kind     string     `json:"kind"` // agent | app
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Owner    string     `json:"owner"` // an agent's owner, or how many people connected an app
	Active   bool       `json:"active"`
	PolicyID *uuid.UUID `json:"policy_id"`
}

// listAgentSubjects lists what policies can apply to: agent accounts, and apps with live access.
func (s *Server) listAgentSubjects(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `
		WITH subj AS (
			SELECT 'agent' AS kind, u.id::text AS id, u.name, coalesce(o.name, '') AS owner, u.active
			FROM users u LEFT JOIN users o ON o.workspace_id = u.workspace_id AND o.id = u.owner_id
			WHERE u.workspace_id=$1 AND u.kind='agent'
			UNION ALL
			SELECT 'app', c.client_id, c.client_name, count(DISTINCT g.user_id)::text || CASE WHEN count(DISTINCT g.user_id) = 1 THEN ' person' ELSE ' people' END, true
			FROM oauth_clients c JOIN oauth_refresh_tokens g ON g.client_id = c.client_id AND g.workspace_id=$1 AND g.used_at IS NULL AND g.expires_at > now()
			GROUP BY c.client_id, c.client_name)
		SELECT subj.kind, subj.id, subj.name, subj.owner, subj.active, b.policy_id FROM subj
		LEFT JOIN agent_policy_bindings b ON b.workspace_id=$1 AND b.subject_kind = subj.kind AND b.subject = subj.id
		ORDER BY subj.kind, lower(subj.name) LIMIT 500`, p.WorkspaceID)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentSubjectDTO])
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

// bindAgentPolicy gives an agent or app its own policy; null returns it to the default. Removing
// one needs no licence, so a lapsed customer is never stuck with it.
func (s *Server) bindAgentPolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := personOnly(p); err != nil {
		return err
	}
	var in struct {
		PolicyID *uuid.UUID `json:"policy_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.PolicyID != nil && !s.lic.Allows(licence.AgentGovernance) {
		return licenceRequired(licence.AgentGovernance)
	}
	kind, subject := r.PathValue("kind"), r.PathValue("id")
	q := `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id::text=$2 AND kind='agent')`
	switch kind {
	case "agent":
	case "app":
		q = `SELECT EXISTS (SELECT 1 FROM oauth_refresh_tokens WHERE workspace_id=$1 AND client_id=$2) OR EXISTS (SELECT 1 FROM agent_policy_bindings WHERE workspace_id=$1 AND subject_kind='app' AND subject=$2)`
	default:
		return httpx.NotFound("agent")
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(r.Context(), q, p.WorkspaceID, subject).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.NotFound("agent")
		}
		if in.PolicyID == nil {
			if _, err := tx.Exec(r.Context(), `DELETE FROM agent_policy_bindings WHERE workspace_id=$1 AND subject_kind=$2 AND subject=$3`, p.WorkspaceID, kind, subject); err != nil {
				return err
			}
		} else if _, err := tx.Exec(r.Context(), `INSERT INTO agent_policy_bindings (workspace_id, subject_kind, subject, policy_id) VALUES ($1,$2,$3,$4)
			ON CONFLICT (workspace_id, subject_kind, subject) DO UPDATE SET policy_id=$4`, p.WorkspaceID, kind, subject, *in.PolicyID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agent_policy.assigned", EntityType: "agent_policy", EntityID: in.PolicyID,
			Data: map[string]any{"subject_kind": kind, "subject": subject}})
	})
	if err != nil {
		return err
	}
	s.forgetPolicies(p.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
