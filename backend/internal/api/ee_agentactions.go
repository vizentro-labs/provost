// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// ticketNumberSQL is ticket.FormatNumber for a tickets row aliased t.
const ticketNumberSQL = `(CASE t.kind WHEN 'incident' THEN 'INC' WHEN 'request' THEN 'REQ' WHEN 'problem' THEN 'PRB' ELSE 'CHG' END || '-' || lpad(t.number::text, greatest(6, length(t.number::text)), '0'))`

const (
	holdFor       = 24 * time.Hour
	maxHeldBody   = 256 << 10
	maxHeldResult = 32 << 10
	maxPending    = 200 // per agent, so a runaway one cannot bury its approvers
)

// versioned actions act on what the approver saw, so they do not run if the target changed since.
// A comment or a link is still right on a ticket that moved on.
var versioned = map[string]bool{"ticket.update": true, "ticket.transition": true, "ticket.merge": true,
	"asset.update": true, "asset.delete": true, "article.write": true, "article.publish": true}

type heldTarget struct {
	Type, Ref, Label string
	Version          int
	Snapshot         []byte // its fields as JSON, for saying later what changed
}

// findTarget resolves what a request acts on, with the agent's own access, so that an approver
// reads a name rather than an id and an agent cannot probe for what it may not see.
func (s *Server) findTarget(r *http.Request, p *auth.Principal, typ, ref string) (heldTarget, error) {
	t := heldTarget{Type: typ, Ref: ref}
	named := func(sql string, args ...any) error {
		err := s.pool.QueryRow(r.Context(), sql, args...).Scan(&t.Label)
		if err == pgx.ErrNoRows {
			return httpx.NotFound(typ)
		}
		return err
	}
	if typ != "ticket" && typ != "article" && typ != "" && typ != "team" {
		if _, err := uuid.Parse(ref); err != nil {
			return t, httpx.NotFound(typ)
		}
	}
	switch typ {
	case "ticket":
		tk, err := s.tickets.Get(r.Context(), p, ref)
		if err != nil {
			return t, err
		}
		t.Ref, t.Label, t.Version, t.Snapshot = tk.ID.String(), tk.Number+" "+tk.Title, tk.Version, snapshotOf(tk)
	case "asset":
		ci, err := s.cmdb.Get(r.Context(), p, uuid.MustParse(ref))
		if err != nil {
			return t, err
		}
		t.Label, t.Version, t.Snapshot = ci.Name, ci.Version, snapshotOf(ci)
	case "article":
		a, err := s.findArticle(r, s.pool, p, ref, false)
		if err != nil {
			return t, err
		}
		t.Ref, t.Label, t.Version, t.Snapshot = a.ID.String(), a.Title, a.Version, snapshotOf(a)
	case "relationship":
		return t, named(`SELECT a.name || ' ' || replace(r.type, '_', ' ') || ' ' || b.name FROM ci_relationships r JOIN cis a ON a.id = r.from_ci JOIN cis b ON b.id = r.to_ci
			WHERE r.workspace_id=$1 AND r.id=$2`, p.WorkspaceID, ref)
	case "approval":
		return t, named(`SELECT `+ticketNumberSQL+` || ' approval by ' || u.name FROM ticket_approvals a JOIN tickets t ON t.id = a.ticket_id JOIN users u ON u.id = a.approver_id
			WHERE a.workspace_id=$1 AND a.id=$2`, p.WorkspaceID, ref)
	case "team":
		team, user, _ := strings.Cut(ref, "/")
		return t, named(`SELECT u.name || ' in ' || t.name FROM teams t, users u WHERE t.workspace_id=$1 AND u.workspace_id=$1 AND t.id::text=$2 AND u.id::text=$3`, p.WorkspaceID, team, user)
	case "reply":
		return t, named(`SELECT name FROM canned_replies WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, ref)
	case "view":
		return t, named(`SELECT name FROM saved_views WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, ref)
	case "dashboard":
		return t, named(`SELECT name FROM dashboards WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, ref)
	}
	return t, nil
}

func targetOf(r *http.Request) (typ, ref string) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	for _, t := range [][2]string{{"/tickets/", "ticket"}, {"/cis/", "asset"}, {"/kb/articles/", "article"}, {"/relationships/", "relationship"},
		{"/approvals/", "approval"}, {"/teams/", "team"}, {"/replies/", "reply"}, {"/views/", "view"}, {"/dashboards/", "dashboard"}} {
		if !strings.HasPrefix(path, t[0]) {
			continue
		}
		if ref = r.PathValue("ref"); ref == "" {
			ref = r.PathValue("id")
		}
		if t[1] == "team" {
			ref += "/" + r.PathValue("user_id")
		}
		return t[1], ref
	}
	return "", ""
}

// approversFor returns who decides: the policy's people, else the agent's owner, else any admin
// (an empty list). Someone who cannot act any more is passed over. The person an app acts for
// never counts: they would be approving their own request.
func (s *Server) approversFor(ctx context.Context, tx pgx.Tx, p *auth.Principal, pol *agentPolicy) ([]uuid.UUID, error) {
	const staff = ` AND active AND kind='human' AND role <> 'requester' AND id <> `
	pick := func(sql string, arg any) ([]uuid.UUID, error) {
		rows, err := tx.Query(ctx, sql, p.WorkspaceID, arg, p.UserID)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	ids, err := pick(`SELECT id FROM users WHERE workspace_id=$1 AND id = ANY($2)`+staff+`$3`, pol.ApproverIDs)
	if err != nil || len(ids) > 0 {
		return ids, err
	}
	if !p.ViaApp() {
		if ids, err = pick(`SELECT id FROM users WHERE workspace_id=$1 AND id = (SELECT owner_id FROM users WHERE id=$2)`+staff+`$3`, p.UserID); err != nil || len(ids) > 0 {
			return ids, err
		}
	}
	return []uuid.UUID{}, nil
}

func (s *Server) adminIDs(ctx context.Context, q db.Querier, ws, except uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT u.id FROM users u LEFT JOIN custom_roles c ON c.id = u.custom_role_id
		WHERE u.workspace_id=$1 AND u.active AND u.kind='human' AND u.id <> $2 AND (u.role='admin' OR 'admin' = ANY(c.scopes))`, ws, except)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// holdAction stores the request for a person to decide and answers 202. Nothing has changed yet.
func (s *Server) holdAction(w http.ResponseWriter, r *http.Request, p *auth.Principal, act action, pol *agentPolicy) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHeldBody+1))
	if err != nil || len(body) > maxHeldBody {
		return httpx.NewError(http.StatusRequestEntityTooLarge, "body_too_large", "a request that waits for approval can be at most 256 KB")
	}
	if len(bytes.TrimSpace(body)) > 0 && !json.Valid(body) {
		return httpx.BadRequest("invalid JSON")
	}
	typ, ref := targetOf(r)
	target, err := s.findTarget(r, p, typ, ref)
	if err != nil {
		return err
	}
	want, err := ifMatch(r)
	if err != nil {
		return err
	}
	if want > 0 && target.Version > 0 && want != target.Version {
		return httpx.NewError(http.StatusPreconditionFailed, "version_mismatch", "it was modified since you read it; refetch and retry")
	}
	uri := r.URL.RequestURI()
	h := sha256.New()
	h.Write([]byte(r.Method + " " + uri + "\n"))
	h.Write(body)
	hash := h.Sum(nil)

	id, expires := uuid.Must(uuid.NewV7()), time.Now().Add(holdFor)
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		// One at a time per agent, so repeats and the cap are counted correctly.
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "held:"+p.UserID.String()+p.OAuthClient); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE agent_action_requests SET status='expired' WHERE workspace_id=$1 AND user_id=$2 AND oauth_client=$3 AND status='pending' AND expires_at <= now()`,
			p.WorkspaceID, p.UserID, p.OAuthClient); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(), `SELECT id, expires_at FROM agent_action_requests WHERE workspace_id=$1 AND user_id=$2 AND oauth_client=$3 AND request_hash=$4 AND status='pending'`,
			p.WorkspaceID, p.UserID, p.OAuthClient, hash).Scan(&id, &expires)
		if err != pgx.ErrNoRows {
			return err // the same request is already waiting (nil), or the query failed
		}
		var waiting int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM agent_action_requests WHERE workspace_id=$1 AND user_id=$2 AND oauth_client=$3 AND status='pending'`,
			p.WorkspaceID, p.UserID, p.OAuthClient).Scan(&waiting); err != nil {
			return err
		}
		if waiting >= maxPending {
			return limitReached(w, 3600, "too many actions of this agent are already waiting for approval")
		}
		approvers, err := s.approversFor(r.Context(), tx, p, pol)
		if err != nil {
			return err
		}
		tell := approvers
		if len(approvers) == 0 {
			if tell, err = s.adminIDs(r.Context(), tx, p.WorkspaceID, p.UserID); err != nil {
				return err
			}
			if len(tell) == 0 {
				return httpx.NewError(http.StatusForbidden, "no_approver", "this action needs approval, but nobody can approve it: name an approver in the policy")
			}
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO agent_action_requests
			(id, workspace_id, user_id, token_id, oauth_client, action, method, path, body, request_hash, target_type, target_ref, target_label, target_version, approver_ids, expires_at, target_snapshot)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, id, p.WorkspaceID, p.UserID, p.TokenID, p.OAuthClient, act.Key, r.Method, uri, body, hash,
			target.Type, target.Ref, target.Label, target.Version, approvers, expires, target.Snapshot); err != nil {
			return err
		}
		if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agent_action.requested", EntityType: "agent_action", EntityID: &id,
			Data: map[string]any{"agent_action": act.Key, "target": target.Label, "app": p.OAuthClient}}); err != nil {
			return err
		}
		who, err := s.agentName(r.Context(), tx, p)
		if err != nil {
			return err
		}
		lines := []string{who + " wants to: " + requestLabel(act.Key, r.Method, uri)}
		if target.Label != "" {
			lines = append(lines, "On: "+target.Label)
		}
		lines = append(lines, "Nothing happens until someone approves it. It expires in 24 hours.")
		link := ""
		if s.cfg.PublicURL != "" {
			link = s.cfg.PublicURL + "/approvals"
		}
		return s.notify.Notice(r.Context(), tx, p.WorkspaceID, tell, "agent-action:"+id.String(), who+" needs your approval", lines, link)
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "pending_approval", "action_request_id": id, "expires_at": expires,
		"detail": "A person must approve this before it happens. Nothing has changed yet. Check GET /api/v1/action-requests/" + id.String() + "; do not send it again."})
	return nil
}

func (s *Server) agentName(ctx context.Context, q db.Querier, p *auth.Principal) (name string, err error) {
	err = q.QueryRow(ctx, `SELECT coalesce((SELECT c.client_name || ' (for ' || u.name || ')' FROM oauth_clients c WHERE c.client_id = $2), u.name) FROM users u WHERE u.id=$1`,
		p.UserID, p.OAuthClient).Scan(&name)
	return name, err
}

func labelOf(key string) string {
	for _, l := range agentLabels {
		if l.Key == key {
			return l.Label
		}
	}
	return key
}

// requestLabels says what a request does where its action covers several routes, so that an approver
// can tell linking from unlinking. TestRequestsOfOneActionReadDifferently fails when one is missing.
var requestLabels = map[string]string{
	"POST /tickets/{ref}/links":             "Link tickets",
	"DELETE /tickets/{ref}/links":           "Remove a link between tickets",
	"POST /tickets/{ref}/approvals":         "Ask for approval",
	"DELETE /approvals/{id}":                "Cancel an approval request",
	"POST /cis/{id}/relationships":          "Relate assets",
	"DELETE /relationships/{id}":            "Remove a relationship between assets",
	"POST /kb/articles":                     "Create a help article",
	"PATCH /kb/articles/{ref}":              "Edit a help article",
	"POST /kb/articles/{ref}/publish":       "Publish a help article",
	"POST /kb/articles/{ref}/unpublish":     "Unpublish a help article",
	"POST /kb/articles/{ref}/archive":       "Archive a help article",
	"POST /tickets/{ref}/kb":                "Link a help article to a ticket",
	"DELETE /tickets/{ref}/kb/{article_id}": "Unlink a help article from a ticket",
	"POST /views":                           "Create a view",
	"PATCH /views/{id}":                     "Edit a view",
	"DELETE /views/{id}":                    "Delete a view",
	"POST /dashboards":                      "Create a dashboard",
	"PATCH /dashboards/{id}":                "Edit a dashboard",
	"DELETE /dashboards/{id}":               "Delete a dashboard",
	"POST /replies":                         "Create a saved reply",
	"PATCH /replies/{id}":                   "Edit a saved reply",
	"DELETE /replies/{id}":                  "Delete a saved reply",
	"PUT /teams/{id}/members/{user_id}":     "Add or change a team member",
	"DELETE /teams/{id}/members/{user_id}":  "Remove a team member",
}

// requestLabel names one request, else its action.
func requestLabel(key, method, uri string) string {
	path, _, _ := strings.Cut(strings.TrimPrefix(uri, "/api/v1"), "?")
	have := strings.Split(path, "/")
	for pattern, label := range requestLabels {
		m, route, _ := strings.Cut(pattern, " ")
		if m == method && slices.EqualFunc(strings.Split(route, "/"), have, func(want, got string) bool {
			return want == got || strings.HasPrefix(want, "{")
		}) {
			return label
		}
	}
	return labelOf(key)
}

// ------------------------------------------------------------- reading them

type actionRequestDTO struct {
	ID           uuid.UUID         `json:"id"`
	AgentID      uuid.UUID         `json:"agent_id"`
	AgentName    string            `json:"agent_name"`
	App          string            `json:"app"` // name of the connected app, which chose it itself
	Action       string            `json:"action"`
	ActionLabel  string            `json:"action_label"`
	Method       string            `json:"method"`
	Path         string            `json:"path"`
	Body         json.RawMessage   `json:"body"`
	RawBody      string            `json:"raw_body"`        // body exactly as the agent sent it: parsing it can drop repeated keys and digits
	Names        map[string]string `json:"names,omitempty"` // what the ids in path and body stand for; only for those who decide
	TargetType   string            `json:"target_type"`
	TargetRef    string            `json:"target_ref"`
	TargetLabel  string            `json:"target_label"`
	Status       string            `json:"status"`
	Approvers    []string          `json:"approvers"` // empty: any admin
	DecidedBy    *string           `json:"decided_by"`
	DecidedAt    *time.Time        `json:"decided_at"`
	Comment      string            `json:"comment"`
	ResultStatus *int              `json:"result_status"`
	Result       string            `json:"result"` // the response, for the agent; only an error's text for others
	CanDecide    bool              `json:"can_decide"`
	CreatedAt    time.Time         `json:"created_at"`
	ExpiresAt    time.Time         `json:"expires_at"`
}

// canDecideSQL: $2 is the reader, $3 whether they are an admin. When none of the named approvers
// can act any more, admins can, so a request is never stuck.
const canDecideSQL = `(a.user_id <> $2 AND ($2 = ANY(a.approver_ids) OR ($3 AND NOT EXISTS (SELECT 1 FROM users v
	WHERE v.workspace_id = a.workspace_id AND v.id = ANY(a.approver_ids) AND v.active AND v.role <> 'requester'))))`

const actionRequestCols = `a.id, a.user_id, u.name, coalesce(c.client_name, ''), a.action, a.method, a.path, a.body, a.target_type, a.target_ref, a.target_label,
	CASE WHEN a.status='pending' AND a.expires_at <= now() THEN 'expired' ELSE a.status END,
	ARRAY(SELECT v.name FROM users v WHERE v.workspace_id = a.workspace_id AND v.id = ANY(a.approver_ids) ORDER BY v.name),
	(SELECT v.name FROM users v WHERE v.workspace_id = a.workspace_id AND v.id = a.decided_by), a.decided_at, a.comment, a.result_status, a.result, a.created_at, a.expires_at,
	` + canDecideSQL + `
	FROM agent_action_requests a JOIN users u ON u.id = a.user_id LEFT JOIN oauth_clients c ON c.client_id = a.oauth_client WHERE a.workspace_id=$1`

func scanActionRequest(p *auth.Principal) pgx.RowToFunc[*actionRequestDTO] {
	return func(r pgx.CollectableRow) (*actionRequestDTO, error) {
		var d actionRequestDTO
		var body []byte
		err := r.Scan(&d.ID, &d.AgentID, &d.AgentName, &d.App, &d.Action, &d.Method, &d.Path, &body, &d.TargetType, &d.TargetRef, &d.TargetLabel, &d.Status,
			&d.Approvers, &d.DecidedBy, &d.DecidedAt, &d.Comment, &d.ResultStatus, &d.Result, &d.CreatedAt, &d.ExpiresAt, &d.CanDecide)
		if len(bytes.TrimSpace(body)) > 0 {
			d.Body, d.RawBody = body, string(body)
		}
		d.ActionLabel = requestLabel(d.Action, d.Method, d.Path)
		// The response was written for the agent and may hold what this reader cannot see.
		if d.AgentID != p.UserID && (d.ResultStatus == nil || *d.ResultStatus < 400) && d.Status == "done" {
			d.Result = ""
		}
		d.CanDecide = d.CanDecide && d.Status == "pending" && !p.Governed() && !p.IsRequester()
		return &d, err
	}
}

var uuidRE = regexp.MustCompile(`[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}`)

// nameIDs says what the ids in the requests stand for, so that an approver decides on names.
func (s *Server) nameIDs(ctx context.Context, p *auth.Principal, list []*actionRequestDTO) error {
	var ids []uuid.UUID
	for _, d := range list {
		if d.CanDecide {
			for _, m := range uuidRE.FindAllString(d.Path+" "+string(d.Body), 200) {
				ids = append(ids, uuid.MustParse(m))
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, name FROM users WHERE workspace_id=$1 AND id = ANY($2)
		UNION ALL SELECT id::text, name FROM teams WHERE workspace_id=$1 AND id = ANY($2)
		UNION ALL SELECT id::text, name FROM cis WHERE workspace_id=$1 AND id = ANY($2)
		UNION ALL SELECT t.id::text, `+ticketNumberSQL+` FROM tickets t WHERE t.workspace_id=$1 AND t.id = ANY($2)
		UNION ALL SELECT id::text, title FROM kb_articles WHERE workspace_id=$1 AND id = ANY($2)`, p.WorkspaceID, ids)
	if err != nil {
		return err
	}
	names := map[string]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
		return err
	}
	for _, d := range list {
		if !d.CanDecide {
			continue
		}
		d.Names = map[string]string{}
		for _, m := range uuidRE.FindAllString(d.Path+" "+string(d.Body), 200) {
			if n := names[strings.ToLower(m)]; n != "" {
				d.Names[m] = n
			}
		}
	}
	return nil
}

// listActionRequests lists what the caller can decide, and what they asked for. An admin can ask
// for the whole workspace with ?all=true.
func (s *Server) listActionRequests(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	all := r.URL.Query().Get("all") == "true"
	if all && !p.IsAdmin() {
		return httpx.Forbidden("only an admin can list every request")
	}
	sql := `SELECT ` + actionRequestCols + ` AND ($4 OR a.user_id = $2 AND ($5 = '' OR a.oauth_client = $5) OR a.decided_by = $2 OR ` + canDecideSQL + `)
		AND ($6::uuid IS NULL OR a.id < $6)`
	switch r.URL.Query().Get("status") {
	case "":
	case "pending":
		sql += ` AND a.status='pending' AND a.expires_at > now()`
	case "closed":
		sql += ` AND NOT (a.status='pending' AND a.expires_at > now())`
	default:
		return httpx.BadRequest("status must be pending or closed")
	}
	rows, err := s.pool.Query(r.Context(), sql+` ORDER BY a.id DESC LIMIT $7`, p.WorkspaceID, p.UserID, p.IsAdmin() && !p.Governed(), all, p.OAuthClient, cursor, limit+1)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanActionRequest(p))
	if err != nil {
		return err
	}
	page := httpx.Page[*actionRequestDTO]{Data: list}
	if len(list) > limit {
		page.Data, page.NextCursor = list[:limit], list[limit-1].ID.String()
	}
	if err := s.nameIDs(r.Context(), p, page.Data); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) loadActionRequest(ctx context.Context, p *auth.Principal, id uuid.UUID) (*actionRequestDTO, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+actionRequestCols+` AND a.id=$4 AND ($3 OR a.user_id = $2 AND ($5 = '' OR a.oauth_client = $5) OR a.decided_by = $2 OR `+canDecideSQL+`)`,
		p.WorkspaceID, p.UserID, p.IsAdmin() && !p.Governed(), id, p.OAuthClient)
	if err != nil {
		return nil, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scanActionRequest(p))
	if err == pgx.ErrNoRows {
		return nil, httpx.NotFound("action request")
	}
	if err != nil {
		return nil, err
	}
	return d, s.nameIDs(ctx, p, []*actionRequestDTO{d})
}

func (s *Server) getActionRequest(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	d, err := s.loadActionRequest(r.Context(), p, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

// ---------------------------------------------------------------- deciding

// decideActionRequest approves or rejects. Only a person signed in to the console can: an API
// token may be in the hands of the very agent that is asking.
func (s *Server) decideActionRequest(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.TokenKind != "session" || p.Kind != "human" || p.IsRequester() {
		return httpx.Forbidden("sign in to Provost to decide this; a token or a connected app cannot")
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Decision string `json:"decision"`
		Comment  string `json:"comment"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if !slices.Contains([]string{"approved", "rejected"}, in.Decision) {
		return httpx.Invalid(map[string]string{"decision": "must be approved or rejected"})
	}
	if len(in.Comment) > 5000 {
		return httpx.Invalid(map[string]string{"comment": "at most 5000 characters"})
	}
	var h heldAction
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var status, client string
		var may, paused bool
		var agent uuid.UUID
		err := tx.QueryRow(r.Context(), `SELECT CASE WHEN a.status='pending' AND a.expires_at <= now() THEN 'expired' ELSE a.status END, `+canDecideSQL+`,
			(SELECT w.agents_paused_at IS NOT NULL FROM workspaces w WHERE w.id = a.workspace_id), a.user_id, a.oauth_client,
			a.id, a.token_id, a.action, a.method, a.path, a.body, a.target_type, a.target_ref, a.target_version, a.target_snapshot
			FROM agent_action_requests a WHERE a.workspace_id=$1 AND a.id=$4 FOR UPDATE`, p.WorkspaceID, p.UserID, p.IsAdmin(), id).
			Scan(&status, &may, &paused, &agent, &client, &h.ID, &h.TokenID, &h.Action, &h.Method, &h.Path, &h.Body, &h.Target.Type, &h.Target.Ref, &h.Target.Version, &h.Target.Snapshot)
		if err == pgx.ErrNoRows || (err == nil && !may) {
			return httpx.NotFound("action request")
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return httpx.Conflict("already_decided", "this request is already "+status)
		}
		next := "rejected"
		if in.Decision == "approved" {
			if next = "running"; paused {
				return httpx.Conflict("agents_paused", "agents are paused; resume them before approving this")
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE agent_action_requests SET status=$3, decided_by=$4, decided_at=now(), comment=$5 WHERE workspace_id=$1 AND id=$2`,
			p.WorkspaceID, id, next, p.UserID, in.Comment); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agent_action." + in.Decision, EntityType: "agent_action", EntityID: &id,
			Data: map[string]any{"agent_action": h.Action, "agent_id": agent, "app": client, "comment": in.Comment}})
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel() // a closed browser tab must not stop it half-way
	if in.Decision == "approved" {
		s.runApproved(ctx, p.WorkspaceID, h)
	}
	d, err := s.loadActionRequest(ctx, p, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

type heldAction struct {
	ID, TokenID          uuid.UUID
	Action, Method, Path string
	Body                 []byte
	Target               heldTarget
}

// runApproved runs a claimed request once, as the agent, and records how it ended. It is never
// retried: if the server stops here, the request ends as "unknown" for a person to check.
func (s *Server) runApproved(ctx context.Context, ws uuid.UUID, h heldAction) {
	status, code, result := s.execApproved(ctx, h)
	if len(result) > maxHeldResult {
		result = "" // too long to keep; the change itself went through
	}
	result = strings.ReplaceAll(strings.ToValidUTF8(result, ""), "\x00", "")
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agent_action_requests SET status=$3, result_status=$4, result=$5 WHERE workspace_id=$1 AND id=$2 AND status='running'`,
			ws, h.ID, status, code, result); err != nil {
			return err
		}
		return audit.Record(ctx, tx, ws, nil, audit.Entry{Action: "agent_action.finished", EntityType: "agent_action", EntityID: &h.ID,
			Data: map[string]any{"agent_action": h.Action, "outcome": status, "status": code}})
	})
	if err != nil {
		s.log.Error("recording an approved agent action", "id", h.ID, "err", err)
	}
}

func (s *Server) execApproved(ctx context.Context, h heldAction) (status string, code *int, result string) {
	defer func() {
		if rec := recover(); rec != nil {
			s.log.Error("panic in an approved agent action", "id", h.ID, "panic", rec)
			status, code, result = "unknown", nil, "it stopped part-way; check whether the change was made"
		}
	}()
	failed := func(err error) (string, *int, string) {
		e := httpx.Translate(ctx, err)
		return "failed", &e.Status, e.Detail
	}
	p, err := s.auth.ForApprovedAction(ctx, h.TokenID)
	if err != nil {
		return failed(err)
	}
	if p.AgentsPaused {
		return failed(errAgentsPaused)
	}
	pol, err := s.agentPolicy(ctx, p)
	if err != nil {
		return failed(err)
	}
	if pol != nil {
		var facts *ticketFacts
		if h.Target.Type == "ticket" && conditionable[h.Action] && pol.hasConditions(h.Action) {
			if facts, err = s.ticketFacts(ctx, p, h.Target.Ref, h.Action, h.Body); err != nil {
				return failed(err)
			}
		}
		if pol.effect(action{Key: h.Action, Write: true, Holdable: true}, facts) == effectDeny {
			return failed(httpx.Forbidden("the agent's policy no longer allows this"))
		}
	}
	p.RequestID = h.ID.String()
	u, err := url.ParseRequestURI(h.Path)
	if err != nil {
		return failed(err)
	}
	ctx = context.WithValue(ctx, approvedKey{}, p)
	ctx = context.WithValue(ctx, routeKey{}, &routeInfo{}) // keep the decision's own route in the metrics
	ctx = httpx.WithRequestID(ctx, p.RequestID)
	r, err := http.NewRequestWithContext(ctx, h.Method, u.String(), bytes.NewReader(h.Body))
	if err != nil {
		return failed(err)
	}
	r.Header.Set("Content-Type", "application/json")
	if versioned[h.Action] && h.Target.Version > 0 {
		now, err := s.findTarget(r, p, h.Target.Type, h.Target.Ref)
		if err != nil {
			return failed(err)
		}
		if now.Version != h.Target.Version {
			return "stale", nil, staleResult(h.Target.Snapshot, now.Snapshot)
		}
		r.Header.Set("If-Match", `"`+strconv.Itoa(h.Target.Version)+`"`) // and the route checks it again, under its lock
	}
	rec := &capture{header: http.Header{}}
	s.mux.ServeHTTP(rec, r)
	if rec.code == 0 {
		rec.code = 200
	}
	result = rec.body.String()
	switch {
	case rec.code == http.StatusPreconditionFailed:
		now, err := s.findTarget(r, p, h.Target.Type, h.Target.Ref)
		if err != nil {
			return "stale", &rec.code, staleResult(nil, nil)
		}
		return "stale", &rec.code, staleResult(h.Target.Snapshot, now.Snapshot)
	case rec.code >= 500:
		return "unknown", &rec.code, "the server failed while doing this; check whether the change was made"
	case rec.code >= 400:
		var e struct {
			Detail string            `json:"detail"`
			Errors map[string]string `json:"errors"`
		}
		if json.Unmarshal(rec.body.Bytes(), &e) == nil && e.Detail != "" {
			result = e.Detail
			for k, v := range e.Errors {
				result += "; " + k + ": " + v
			}
		}
		return "failed", &rec.code, result
	}
	return "done", &rec.code, result
}

// capture is a response kept in memory.
type capture struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) WriteHeader(code int) {
	if c.code == 0 {
		c.code = code
	}
}
func (c *capture) Write(b []byte) (int, error) {
	c.WriteHeader(200)
	return c.body.Write(b)
}

// cleanAgentData closes what was left open and deletes what is past its keeping time.
func cleanAgentData(ctx context.Context, pool *pgxpool.Pool) error {
	for _, q := range []string{
		`UPDATE agent_action_requests SET status='expired' WHERE status='pending' AND expires_at <= now()`,
		`UPDATE agent_action_requests SET status='unknown', result='the server stopped while doing this; check whether the change was made' WHERE status='running' AND decided_at < now() - interval '5 minutes'`,
		`UPDATE agent_action_requests SET body=NULL, target_snapshot=NULL, result='' WHERE status NOT IN ('pending','running') AND (body IS NOT NULL OR target_snapshot IS NOT NULL OR result <> '') AND coalesce(decided_at, expires_at) < now() - interval '30 days'`,
		`DELETE FROM agent_activity WHERE ctid = ANY(ARRAY(SELECT ctid FROM agent_activity WHERE created_at < now() - interval '90 days' LIMIT 50000))`,
		`DELETE FROM agent_usage_daily WHERE day < current_date - 90`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			return err
		}
	}
	return nil
}
