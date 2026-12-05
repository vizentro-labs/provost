// Package automation runs admin-defined rules against ticket events:
// "when this happens, if the ticket looks like this, do that".
//
// The relay hook only queues a job; rules run in the job, so a broken rule can
// never hold up ticket creation. Everything a rule changes is attributed to the
// workspace's "Automation" account, and events caused by that account never
// start rules again, so rules cannot loop.
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/jobs"
	"github.com/vizentro-labs/provost/internal/ticket"
)

const (
	KindRun = "automation.run"
	// ActorEmail identifies the account rule changes are attributed to. It is
	// inactive, so nobody can sign in as it.
	ActorEmail = "automation@provost.invalid"
)

// Triggers are the events a rule can start from.
var Triggers = []string{"ticket.created", "ticket.updated", "ticket.transitioned", "ticket.commented", "ticket.sla_warning", "ticket.sla_breached"}

type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

type Action struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

var fieldsAllowed = []string{"kind", "status", "priority", "impact", "urgency", "team_id", "assignee_id", "requester_id", "category", "title", "description", "labels", "sla_metric"}
var opsAllowed = []string{"is", "is_not", "contains", "is_empty", "is_not_empty"}

// Validate reports what is wrong with a rule definition, keyed by input field.
func Validate(trigger string, conds []Condition, acts []Action) map[string]string {
	errs := map[string]string{}
	if !slices.Contains(Triggers, trigger) {
		errs["trigger"] = "must be one of " + strings.Join(Triggers, ", ")
	}
	if len(conds) > 20 {
		errs["conditions"] = "at most 20"
	}
	for i, c := range conds {
		k := fmt.Sprintf("conditions.%d", i)
		switch {
		case !slices.Contains(fieldsAllowed, c.Field) && !strings.HasPrefix(c.Field, "custom."):
			errs[k] = "unknown field " + c.Field
		case !slices.Contains(opsAllowed, c.Op):
			errs[k] = "unknown comparison " + c.Op
		case c.Op != "is_empty" && c.Op != "is_not_empty" && strings.TrimSpace(c.Value) == "":
			errs[k] = "needs a value"
		}
	}
	if len(acts) == 0 || len(acts) > 10 {
		errs["actions"] = "between 1 and 10"
	}
	for i, a := range acts {
		k := fmt.Sprintf("actions.%d", i)
		switch a.Type {
		case "set_team", "set_assignee", "notify":
			if _, err := uuid.Parse(a.Value); err != nil {
				errs[k] = "choose who"
			}
		case "assign_least_busy":
			if _, err := uuid.Parse(a.Value); a.Value != "" && err != nil {
				errs[k] = "choose a team, or leave empty for the ticket's team"
			}
		case "set_impact", "set_urgency":
			if n, err := strconv.Atoi(a.Value); err != nil || n < 1 || n > 3 {
				errs[k] = "must be 1, 2 or 3"
			}
		case "add_label":
			if n := len([]rune(strings.TrimSpace(a.Value))); n == 0 || n > 60 {
				errs[k] = "a label of at most 60 characters"
			}
		case "add_note":
			if n := len(strings.TrimSpace(a.Value)); n == 0 || n > 5000 {
				errs[k] = "a note of at most 5000 characters"
			}
		default:
			errs[k] = "unknown action " + a.Type
		}
	}
	return errs
}

// Matches reports whether every condition holds for the ticket.
func Matches(conds []Condition, t *ticket.Ticket, slaMetric string) bool {
	var custom map[string]any
	_ = json.Unmarshal(t.Custom, &custom)
	str := func(s *string) []string {
		if s == nil || *s == "" {
			return nil
		}
		return []string{*s}
	}
	id := func(u *uuid.UUID) []string {
		if u == nil {
			return nil
		}
		return []string{u.String()}
	}
	for _, c := range conds {
		var have []string
		switch c.Field {
		case "kind":
			have = []string{string(t.Kind)}
		case "status":
			have = []string{t.Status}
		case "priority":
			have = []string{strconv.Itoa(t.Priority)}
		case "impact":
			have = []string{strconv.Itoa(t.Impact)}
		case "urgency":
			have = []string{strconv.Itoa(t.Urgency)}
		case "team_id":
			have = id(t.TeamID)
		case "assignee_id":
			have = id(t.AssigneeID)
		case "requester_id":
			have = []string{t.RequesterID.String()}
		case "category":
			have = str(t.Category)
		case "title":
			have = str(&t.Title)
		case "description":
			have = str(&t.Description)
		case "labels":
			have = t.Labels
		case "sla_metric":
			have = str(&slaMetric)
		default:
			if v, ok := custom[strings.TrimPrefix(c.Field, "custom.")]; ok && v != nil {
				if list, ok := v.([]any); ok {
					for _, x := range list {
						have = append(have, fmt.Sprint(x))
					}
				} else if s := fmt.Sprint(v); s != "" {
					have = []string{s}
				}
			}
		}
		equal := slices.ContainsFunc(have, func(h string) bool { return strings.EqualFold(h, c.Value) })
		var ok bool
		switch c.Op {
		case "is":
			ok = equal
		case "is_not":
			ok = !equal
		case "contains":
			ok = slices.ContainsFunc(have, func(h string) bool { return strings.Contains(strings.ToLower(h), strings.ToLower(c.Value)) })
		case "is_empty":
			ok = len(have) == 0
		case "is_not_empty":
			ok = len(have) > 0
		}
		if !ok {
			return false
		}
	}
	return true
}

type Engine struct {
	pool    *pgxpool.Pool
	tickets *ticket.Service
}

func New(pool *pgxpool.Pool) *Engine { return &Engine{pool: pool, tickets: ticket.NewService(pool)} }

type job struct {
	EventID     int64     `json:"event_id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Trigger     string    `json:"trigger"`
	TicketID    uuid.UUID `json:"ticket_id"`
	SLAMetric   string    `json:"sla_metric,omitempty"`
}

// Hook is the events.Hook that queues a run for events some active rule cares about.
func (e *Engine) Hook(ctx context.Context, tx pgx.Tx, evs []events.Envelope) error {
	for _, ev := range evs {
		if !slices.Contains(Triggers, ev.Type) {
			continue
		}
		var wanted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_rules WHERE workspace_id=$1 AND trigger=$2 AND active)
			AND NOT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$3 AND email=$4)`,
			ev.WorkspaceID, ev.Type, ev.ActorID, ActorEmail).Scan(&wanted); err != nil {
			return err
		}
		if !wanted {
			continue
		}
		var d struct {
			ID       uuid.UUID `json:"id"` // a ticket (the envelope's own id is a number elsewhere)
			TicketID uuid.UUID `json:"ticket_id"`
			Metric   string    `json:"metric"`
		}
		if json.Unmarshal(ev.Data, &d) != nil {
			continue
		}
		if d.TicketID == uuid.Nil {
			d.TicketID = d.ID
		}
		if d.TicketID == uuid.Nil {
			continue
		}
		j := job{EventID: ev.ID, WorkspaceID: ev.WorkspaceID, Trigger: ev.Type, TicketID: d.TicketID, SLAMetric: d.Metric}
		if err := jobs.Enqueue(ctx, tx, KindRun, j, jobs.UniqueKey(fmt.Sprintf("ar:%d", ev.ID)), jobs.MaxAttempts(5)); err != nil {
			return err
		}
	}
	return nil
}

type rule struct {
	id    uuid.UUID
	name  string
	conds []Condition
	acts  []Action
	stop  bool
}

// actor returns the workspace's Automation account, creating it on first use.
func actor(ctx context.Context, tx pgx.Tx, ws uuid.UUID) (*auth.Principal, error) {
	p := &auth.Principal{WorkspaceID: ws, Role: "admin", Kind: "service", Scopes: []string{"admin"}}
	err := tx.QueryRow(ctx, `
		INSERT INTO users (id, workspace_id, email, name, kind, role, active) VALUES ($1,$2,$3,'Automation','service','agent',false)
		ON CONFLICT (workspace_id, email) DO UPDATE SET name = users.name RETURNING id`,
		uuid.Must(uuid.NewV7()), ws, ActorEmail).Scan(&p.UserID)
	return p, err
}

// Handle is the job handler: run every matching rule, in order, on one ticket.
func (e *Engine) Handle(ctx context.Context, j jobs.Job) error {
	var in job
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	return db.WithTx(ctx, e.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, name, conditions, actions, stop FROM automation_rules
			WHERE workspace_id=$1 AND trigger=$2 AND active ORDER BY position, id`, in.WorkspaceID, in.Trigger)
		if err != nil {
			return err
		}
		var rules []rule
		for rows.Next() {
			var r rule
			if err := rows.Scan(&r.id, &r.name, &r.conds, &r.acts, &r.stop); err != nil {
				rows.Close()
				return err
			}
			rules = append(rules, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil || len(rules) == 0 {
			return err
		}
		p, err := actor(ctx, tx, in.WorkspaceID)
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tickets WHERE workspace_id=$1 AND id=$2)`, in.WorkspaceID, in.TicketID).Scan(&exists); err != nil || !exists {
			return err
		}
		t, err := e.tickets.Locked(ctx, tx, p, in.TicketID)
		if err != nil {
			return err
		}
		for _, r := range rules {
			if ticket.IsTerminal(t.Status) {
				return nil
			}
			if !Matches(r.conds, t, in.SLAMetric) {
				continue
			}
			var done bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE rule_id=$1 AND event_id=$2)`, r.id, in.EventID).Scan(&done); err != nil {
				return err
			}
			if done {
				continue
			}
			// Each rule is all-or-nothing: one that cannot apply is recorded and
			// undone without losing the work of the others.
			detail := ""
			sp, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			next, applyErr := e.run(ctx, sp, p, t, r)
			if applyErr != nil {
				if err := sp.Rollback(ctx); err != nil {
					return err
				}
				detail = applyErr.Error()
			} else {
				if err := sp.Commit(ctx); err != nil {
					return err
				}
				t = next
			}
			if _, err := tx.Exec(ctx, `INSERT INTO automation_runs (rule_id, event_id, workspace_id, ticket_id, ok, detail)
				VALUES ($1,$2,$3,$4,$5,$6)`, r.id, in.EventID, in.WorkspaceID, in.TicketID, applyErr == nil, detail); err != nil {
				return err
			}
			if r.stop {
				break
			}
		}
		return nil
	})
}

func (e *Engine) run(ctx context.Context, tx pgx.Tx, p *auth.Principal, t *ticket.Ticket, r rule) (*ticket.Ticket, error) {
	for _, a := range r.acts {
		var c ticket.Edit
		id, _ := uuid.Parse(a.Value)
		n, _ := strconv.Atoi(a.Value)
		switch a.Type {
		case "set_team":
			c.TeamID = &id
		case "set_assignee":
			if err := staff(ctx, tx, p.WorkspaceID, id); err != nil {
				return nil, err
			}
			c.AssigneeID = &id
		case "assign_least_busy":
			if t.AssigneeID != nil {
				continue // never take work away from someone
			}
			team := t.TeamID
			if a.Value != "" {
				team = &id
				c.TeamID = &id
			}
			if team == nil {
				return nil, errors.New("the ticket has no team to assign within")
			}
			who, err := leastBusy(ctx, tx, p.WorkspaceID, *team)
			if err != nil {
				return nil, err
			}
			c.AssigneeID = &who
		case "set_impact":
			c.Impact = &n
		case "set_urgency":
			c.Urgency = &n
		case "add_label":
			c.AddLabel = strings.TrimSpace(a.Value)
		case "add_note":
			c.Note = strings.TrimSpace(a.Value)
		case "notify":
			c.Notify = &id
		}
		next, err := e.tickets.Apply(ctx, tx, p, t, c, r.name)
		if err != nil {
			return nil, err
		}
		t = next
	}
	return t, nil
}

func staff(ctx context.Context, tx pgx.Tx, ws, id uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$2 AND active AND role <> 'requester')`, ws, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("the chosen person is no longer an active member of staff")
	}
	return nil
}

// leastBusy picks the team member with the fewest unfinished tickets. The lock
// stops two tickets arriving together from both landing on the same person.
func leastBusy(ctx context.Context, tx pgx.Tx, ws, team uuid.UUID) (uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "assign:"+team.String()); err != nil {
		return uuid.Nil, err
	}
	var who uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT u.id FROM team_members m
		JOIN users u ON u.id = m.user_id AND u.workspace_id = $1
		WHERE m.team_id = $2 AND u.active AND u.kind = 'human' AND u.role <> 'requester'
		ORDER BY (SELECT count(*) FROM tickets t WHERE t.workspace_id = $1 AND t.assignee_id = u.id
		          AND t.status NOT IN ('resolved', 'closed', 'cancelled')), u.id
		LIMIT 1`, ws, team).Scan(&who)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errors.New("the team has nobody who can be assigned")
	}
	return who, err
}
