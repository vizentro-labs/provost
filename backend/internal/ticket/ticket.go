package ticket

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/fields"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/sla"
)

type Ticket struct {
	ID          uuid.UUID       `json:"id"`
	Kind        Kind            `json:"kind"`
	Number      string          `json:"number"`
	Status      string          `json:"status"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Impact      int             `json:"impact"`
	Urgency     int             `json:"urgency"`
	Priority    int             `json:"priority"`
	RequesterID uuid.UUID       `json:"requester_id"`
	AssigneeID  *uuid.UUID      `json:"assignee_id"`
	TeamID      *uuid.UUID      `json:"team_id"`
	CIID        *uuid.UUID      `json:"ci_id"`
	ParentID    *uuid.UUID      `json:"parent_id"`
	Category    *string         `json:"category"`
	Labels      []string        `json:"labels"`
	Custom      json.RawMessage `json:"custom"`
	Resolution  *string         `json:"resolution"`
	Version     int             `json:"version"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ResolvedAt  *time.Time      `json:"resolved_at"`
	ClosedAt    *time.Time      `json:"closed_at"`
	SubmittedBy *uuid.UUID      `json:"submitted_by"` // who filed it, when that is not the requester

	// Transitions lists the statuses this ticket may move to next.
	Transitions []string `json:"transitions,omitempty"`
	workspaceID uuid.UUID
}

const cols = `t.id, t.kind, t.number, t.status, t.title, t.description, t.impact, t.urgency, t.priority,
	t.requester_id, t.assignee_id, t.team_id, t.ci_id, t.parent_id, t.category, t.labels, t.custom,
	t.resolution, t.version, t.created_at, t.updated_at, t.resolved_at, t.closed_at, t.submitted_by, t.workspace_id`

func scan(row pgx.Row) (*Ticket, error) {
	var t Ticket
	var num int64
	err := row.Scan(&t.ID, &t.Kind, &num, &t.Status, &t.Title, &t.Description, &t.Impact, &t.Urgency, &t.Priority,
		&t.RequesterID, &t.AssigneeID, &t.TeamID, &t.CIID, &t.ParentID, &t.Category, &t.Labels, &t.Custom,
		&t.Resolution, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.ResolvedAt, &t.ClosedAt, &t.SubmittedBy, &t.workspaceID)
	if err != nil {
		return nil, err
	}
	t.Number = FormatNumber(t.Kind, num)
	if t.Labels == nil {
		t.Labels = []string{}
	}
	t.Transitions = Next(t.Kind, t.Status)
	return &t, nil
}

func (t *Ticket) slaRef() sla.Ticket {
	return sla.Ticket{ID: t.ID, WorkspaceID: t.workspaceID, Kind: string(t.Kind), Number: t.Number,
		Priority: t.Priority, Status: t.Status, CreatedAt: t.CreatedAt}
}

type Service struct{ pool *pgxpool.Pool }

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// ------------------------------------------------------------------ create

type CreateInput struct {
	Kind        string          `json:"kind"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Impact      int             `json:"impact"`
	Urgency     int             `json:"urgency"`
	RequesterID *uuid.UUID      `json:"requester_id"`
	AssigneeID  *uuid.UUID      `json:"assignee_id"`
	TeamID      *uuid.UUID      `json:"team_id"`
	CIID        *uuid.UUID      `json:"ci_id"`
	ParentID    *uuid.UUID      `json:"parent_id"`
	Category    *string         `json:"category"`
	Labels      []string        `json:"labels"`
	Custom      json.RawMessage `json:"custom"`
	TemplateID  *uuid.UUID      `json:"template_id"`
	FileIDs     []uuid.UUID     `json:"file_ids"` // uploads from POST /uploads to attach
	DryRun      bool            `json:"-"`        // validate and route, but write nothing
}

func (in *CreateInput) normalize() *httpx.Error {
	f := map[string]string{}
	if in.Kind == "" {
		in.Kind = string(Incident)
	}
	if !ValidKind(in.Kind) {
		f["kind"] = "must be one of incident, request, problem, change"
	}
	in.Title = strings.TrimSpace(in.Title)
	if n := len([]rune(in.Title)); n == 0 || n > 300 {
		f["title"] = "required, at most 300 characters"
	}
	if len(in.Description) > 100000 {
		f["description"] = "at most 100000 characters"
	}
	if in.Impact == 0 {
		in.Impact = 2
	}
	if in.Urgency == 0 {
		in.Urgency = 2
	}
	if in.Impact < 1 || in.Impact > 3 {
		f["impact"] = "must be 1 (high), 2 (medium) or 3 (low)"
	}
	if in.Urgency < 1 || in.Urgency > 3 {
		f["urgency"] = "must be 1 (high), 2 (medium) or 3 (low)"
	}
	if len(in.Labels) > 50 {
		f["labels"] = "at most 50 labels"
	}
	if in.Custom == nil {
		in.Custom = json.RawMessage(`{}`)
	} else if !isJSONObject(in.Custom) {
		f["custom"] = "must be a JSON object"
	}
	if in.Labels == nil {
		in.Labels = []string{}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	return nil
}

func isJSONObject(b json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(b, &m) == nil && m != nil && len(b) <= 64*1024
}

// nextNumber allocates a per-workspace, per-kind sequence number in its own
// tiny transaction, so the counter row lock is held for microseconds and never
// serializes the (larger) ticket-creation transaction. Failed creates leave gaps.
func (s *Service) nextNumber(ctx context.Context, ws uuid.UUID, k Kind) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO ticket_counters (workspace_id, kind, next) VALUES ($1, $2, 2)
		ON CONFLICT (workspace_id, kind) DO UPDATE SET next = ticket_counters.next + 1
		RETURNING next - 1`, ws, string(k)).Scan(&n)
	return n, err
}

func (s *Service) Create(ctx context.Context, p *auth.Principal, in CreateInput) (*Ticket, error) {
	if in.TemplateID != nil {
		if err := s.applyTemplate(ctx, p, &in); err != nil {
			return nil, err
		}
	}
	templateTeam, templateAssignee := in.TeamID, in.AssigneeID
	if e := in.normalize(); e != nil {
		return nil, e
	}
	if p.IsRequester() {
		// End users raise incidents/requests for themselves, nothing else.
		if in.Kind != string(Incident) && in.Kind != string(Request) {
			return nil, httpx.Forbidden("requesters may only create incidents and requests")
		}
		forOther := in.RequesterID
		in.RequesterID, in.AssigneeID, in.TeamID, in.ParentID = &p.UserID, nil, nil, nil
		if forOther != nil && *forOther != p.UserID {
			if err := s.checkOnBehalf(ctx, p, *forOther); err != nil {
				return nil, err
			}
			in.RequesterID = forOther
		}
		if in.TemplateID != nil { // admin-authored template routing is trusted
			in.TeamID, in.AssigneeID = templateTeam, templateAssignee
		}
	}
	if in.RequesterID == nil {
		in.RequesterID = &p.UserID
	}
	var submittedBy *uuid.UUID
	if *in.RequesterID != p.UserID {
		submittedBy = &p.UserID
	}
	kind := Kind(in.Kind)
	// Custom fields are validated before a number is allocated, so rejected
	// requests never burn a ticket number.
	defs, err := fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ticket")
	if err != nil {
		return nil, err
	}
	res, err := fields.Merge(defs, in.Kind, !p.IsRequester(), true, nil, in.Custom)
	if err != nil {
		return nil, err
	}
	if err := s.checkFields(ctx, s.pool, p.WorkspaceID, res); err != nil {
		return nil, err
	}
	in.Custom = res.Merged
	routedBy := ""
	if in.TeamID == nil {
		if in.TeamID, routedBy, err = s.routeTeam(ctx, p.WorkspaceID, &in, defs); err != nil {
			return nil, err
		}
	}
	if in.TeamID == nil {
		// Nothing routed it: the workspace's default service desk takes it.
		var def *uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT default_team_id FROM workspaces WHERE id=$1`, p.WorkspaceID).Scan(&def); err != nil {
			return nil, err
		}
		if def != nil {
			in.TeamID, routedBy = def, "default service desk"
		}
	}
	if in.DryRun {
		return &Ticket{Kind: kind, Title: in.Title, Description: in.Description, TeamID: in.TeamID}, nil
	}
	if err := checkStaged(ctx, s.pool, p, in.FileIDs); err != nil {
		return nil, err
	}
	num, err := s.nextNumber(ctx, p.WorkspaceID, kind)
	if err != nil {
		return nil, err
	}
	id := uuid.Must(uuid.NewV7())
	var out *Ticket
	created := map[string]any{"title": in.Title}
	if submittedBy != nil {
		created["submitted_by"] = submittedBy
	}
	if routedBy != "" {
		created["routed_team_by"] = routedBy
	}
	if in.TemplateID != nil {
		created["template_id"] = in.TemplateID
	}
	err = db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		t, err := scan(tx.QueryRow(ctx, `
			INSERT INTO tickets (id, workspace_id, kind, number, title, description, impact, urgency,
				requester_id, assignee_id, team_id, ci_id, parent_id, category, labels, custom, submitted_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
			RETURNING `+strings.ReplaceAll(cols, "t.", ""),
			id, p.WorkspaceID, in.Kind, num, in.Title, in.Description, in.Impact, in.Urgency,
			in.RequesterID, in.AssigneeID, in.TeamID, in.CIID, in.ParentID, in.Category, in.Labels, in.Custom, submittedBy))
		if err != nil {
			return err
		}
		created["priority"] = t.Priority
		if err := s.record(ctx, tx, p, t, "ticket.created", created); err != nil {
			return err
		}
		if err := sla.Apply(ctx, tx, t.slaRef()); err != nil {
			return err
		}
		if err := attachStaged(ctx, tx, p, t, in.FileIDs); err != nil {
			return err
		}
		out = t
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, s.present(ctx, p, out)
}

// checkFields turns validation errors and unresolved references into a 422.
func (s *Service) checkFields(ctx context.Context, q db.Querier, ws uuid.UUID, res *fields.Result) error {
	errs := res.Errors
	if len(res.Refs) > 0 {
		refErrs, err := fields.VerifyRefs(ctx, q, ws, res.Refs)
		if err != nil {
			return err
		}
		for k, v := range refErrs {
			errs[k] = v
		}
	}
	if len(errs) > 0 {
		return httpx.Invalid(errs)
	}
	return nil
}

// present hides agent-only custom fields from requesters. It is applied to
// outbound tickets only; internal read-modify-write paths always see everything.
func (s *Service) present(ctx context.Context, p *auth.Principal, ts ...*Ticket) error {
	if !p.IsRequester() || len(ts) == 0 {
		return nil
	}
	defs, err := fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ticket")
	if err != nil {
		return err
	}
	for _, t := range ts {
		t.Custom = fields.StripAgentOnly(defs, t.Custom)
	}
	return nil
}

// record writes the timeline entry, audit row and outbox event for a change.
func (s *Service) record(ctx context.Context, tx pgx.Tx, p *auth.Principal, t *Ticket, typ string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.Must(uuid.NewV7()), t.workspaceID, t.ID, p.UserID, typ, b); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, t.workspaceID, p, audit.Entry{Action: typ, EntityType: "ticket", EntityID: &t.ID,
		Data: map[string]any{"number": t.Number, "change": json.RawMessage(b)}}); err != nil {
		return err
	}
	return events.EmitBy(ctx, tx, t.workspaceID, typ, "ticket", t.ID, t, &p.UserID, data)
}

// --------------------------------------------------------------------- get

// Lookup resolves a ticket reference for a caller with the usual visibility
// rules (requesters only see their own), returning just what attachment
// handling needs. It is much cheaper than Get.
func (s *Service) Lookup(ctx context.Context, p *auth.Principal, ref string) (id uuid.UUID, number, status string, err error) {
	t, err := s.get(ctx, s.pool, p, ref, false)
	if err != nil {
		return uuid.Nil, "", "", err
	}
	return t.ID, t.Number, t.Status, nil
}

// ref is a UUID or a number such as INC-000123.
func (s *Service) Get(ctx context.Context, p *auth.Principal, ref string) (*Ticket, error) {
	t, err := s.get(ctx, s.pool, p, ref, false)
	if err != nil {
		return nil, err
	}
	return t, s.present(ctx, p, t)
}

func (s *Service) get(ctx context.Context, q db.Querier, p *auth.Principal, ref string, lock bool) (*Ticket, error) {
	sql := `SELECT ` + cols + ` FROM tickets t WHERE t.workspace_id = $1 AND `
	args := []any{p.WorkspaceID}
	if id, err := uuid.Parse(ref); err == nil {
		sql += `t.id = $2`
		args = append(args, id)
	} else if kind, n, ok := ParseNumber(ref); ok {
		sql += `t.kind = $2 AND t.number = $3`
		args = append(args, string(kind), n)
	} else {
		return nil, httpx.NotFound("ticket")
	}
	if p.IsRequester() { // end users only ever see their own tickets (404, not 403)
		args = append(args, p.UserID)
		sql += ` AND (t.requester_id = $` + itoa(len(args)) + ` OR t.submitted_by = $` + itoa(len(args)) + `)`
	} else if Restricted(p) {
		args = append(args, p.UserID)
		sql += ` AND ` + VisibleCond("t", "$"+itoa(len(args)))
	}
	if lock {
		sql += ` FOR UPDATE OF t`
	}
	t, err := scan(q.QueryRow(ctx, sql, args...))
	if err == pgx.ErrNoRows {
		return nil, httpx.NotFound("ticket")
	}
	return t, err
}

// -------------------------------------------------------------------- list

type ListFilter struct {
	Kinds       []string
	Statuses    []string
	Priorities  []int
	AssigneeID  *uuid.UUID
	RequesterID *uuid.UUID
	TeamID      *uuid.UUID
	CIID        *uuid.UUID
	OpenOnly    bool
	Unassigned  bool
	Q           string
	Cursor      *uuid.UUID
	Limit       int
	// CustomRaw holds ?cf.<key>=<value> filters; they are typed against the
	// field definitions and matched with jsonb containment (GIN-indexed).
	CustomRaw map[string]string
	customObj json.RawMessage
	scopeMine *uuid.UUID // set for end users: tickets they are the requester of or filed themselves
	scopeUser *uuid.UUID // set for staff without tickets:all: see VisibleCond
}

// Restricted reports whether p sees only part of the workspace's tickets: staff
// without "tickets:all" are limited to their teams' tickets and their own.
func Restricted(p *auth.Principal) bool { return !p.IsRequester() && !p.Has("tickets:all") }

// VisibleCond is the SQL condition (on alias a of tickets) that limits a
// restricted principal; ph is the placeholder holding the user id, e.g. "$3".
func VisibleCond(a, ph string) string {
	return `(` + a + `.assignee_id = ` + ph + ` OR ` + a + `.requester_id = ` + ph +
		` OR ` + a + `.team_id IN (SELECT team_id FROM team_members WHERE user_id = ` + ph + `))`
}

// SeenBy is the SQL condition (on alias a of tickets) for the tickets p may see, whoever p is. Use it wherever
// a query reaches a ticket without going through get; ph is the placeholder holding p's user id, and the
// condition always mentions it.
func SeenBy(p *auth.Principal, a, ph string) string {
	switch {
	case p.IsRequester():
		return `(` + a + `.requester_id = ` + ph + ` OR ` + a + `.submitted_by = ` + ph + `)`
	case Restricted(p):
		return VisibleCond(a, ph)
	}
	return `(` + ph + `::uuid IS NOT NULL)`
}

// searchWindow bounds stage 1 of text search (see List).
const searchWindow = 500

func (s *Service) List(ctx context.Context, p *auth.Principal, f ListFilter) (httpx.Page[*Ticket], error) {
	page, err := s.list(ctx, p, f)
	if err != nil {
		return page, err
	}
	return page, s.present(ctx, p, page.Data...)
}

func (s *Service) list(ctx context.Context, p *auth.Principal, f ListFilter) (httpx.Page[*Ticket], error) {
	if p.IsRequester() {
		f.RequesterID, f.scopeMine = nil, &p.UserID // "mine" covers filed-for-others too
	} else if Restricted(p) {
		f.scopeUser = &p.UserID
	}
	if len(f.CustomRaw) > 0 {
		defs, err := fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ticket")
		if err != nil {
			return httpx.Page[*Ticket]{}, err
		}
		if f.customObj, err = fields.FilterObject(defs, !p.IsRequester(), f.CustomRaw); err != nil {
			return httpx.Page[*Ticket]{}, httpx.BadRequest(err.Error())
		}
	}
	q := strings.TrimSpace(f.Q)
	if _, _, isNumber := ParseNumber(q); q == "" || isNumber {
		return s.runList(ctx, f, p.WorkspaceID, "", "", nil)
	}
	// Text search is two bounded stages instead of one planner gamble. A plain
	// "ORDER BY id DESC LIMIT n" lets Postgres walk the whole newest-first
	// index filtering as it goes, which is fast for common words and a full
	// scan (seconds at millions of rows) for rare ones.
	//   stage 1: look only at the newest `searchWindow` rows before the cursor.
	//            Common terms fill the page here in a few milliseconds.
	//   stage 2: if the page is not full, use the GIN indexes. Cost is
	//            proportional to the number of matches, not the table size.
	// One GIN-indexed tsquery combining websearch syntax (quotes, -exclude, or,
	// emails) with every word as a prefix, so "print vpn" finds "Printer broke
	// over VPN". provost_search_query is IMMUTABLE so it is evaluated once.
	match := "t.tsv @@ provost_search_query($%d, $%d)"
	args := []any{q, prefixQuery(q)}
	page, err := s.runList(ctx, f, p.WorkspaceID, match, "window", args)
	if err != nil || page.NextCursor != "" {
		return page, err
	}
	return s.runList(ctx, f, p.WorkspaceID, match, "gin", args)
}

// runList executes one list query. mode "" = no text search; "window" / "gin"
// select the search stage described above. searchArgs are [query, likePattern].
func (s *Service) runList(ctx context.Context, f ListFilter, ws uuid.UUID, match, mode string, searchArgs []any) (httpx.Page[*Ticket], error) {
	args := []any{ws}
	cursorCond := ""
	if f.Cursor != nil {
		args = append(args, *f.Cursor)
		cursorCond = " AND t.id < $2"
	}
	// Conditions on t, shared by every mode. Args are appended in the order
	// they are referenced, so placeholder numbers are stable.
	conds := ""
	add := func(cond string, v any) {
		args = append(args, v)
		conds += " AND " + strings.ReplaceAll(cond, "?", "$"+itoa(len(args)))
	}
	if mode != "" {
		args = append(args, searchArgs...)
		conds += " AND " + fmt.Sprintf(match, len(args)-1, len(args))
	}
	if len(f.Kinds) > 0 {
		add("t.kind = ANY(?)", f.Kinds)
	}
	if len(f.Statuses) > 0 {
		add("t.status = ANY(?)", f.Statuses)
	}
	if len(f.Priorities) > 0 {
		add("t.priority = ANY(?)", f.Priorities)
	}
	if f.AssigneeID != nil {
		add("t.assignee_id = ?", *f.AssigneeID)
	}
	if f.Unassigned {
		conds += " AND t.assignee_id IS NULL"
	}
	if f.RequesterID != nil {
		add("t.requester_id = ?", *f.RequesterID)
	}
	if f.TeamID != nil {
		add("t.team_id = ?", *f.TeamID)
	}
	if f.CIID != nil {
		add("t.ci_id = ?", *f.CIID)
	}
	if f.scopeMine != nil {
		args = append(args, *f.scopeMine)
		conds += " AND (t.requester_id = $" + itoa(len(args)) + " OR t.submitted_by = $" + itoa(len(args)) + ")"
	}
	if f.scopeUser != nil {
		args = append(args, *f.scopeUser)
		conds += " AND " + VisibleCond("t", "$"+itoa(len(args)))
	}
	if f.OpenOnly {
		conds += " AND t.status NOT IN ('closed','cancelled')"
	}
	if f.customObj != nil {
		add("t.custom @> ?::jsonb", string(f.customObj))
	}
	if kind, n, ok := ParseNumber(strings.TrimSpace(f.Q)); ok && mode == "" {
		args = append(args, string(kind), n)
		conds += " AND t.kind = $" + itoa(len(args)-1) + " AND t.number = $" + itoa(len(args))
	}
	args = append(args, f.Limit+1)
	limit := "$" + itoa(len(args))

	var sql string
	switch mode {
	case "window": // newest N rows only: bounded, fast for common terms.
		// Fetch the window by key array: a join here lets the planner pick a
		// merge join that walks the whole table when it expects matches to be
		// plentiful; "id = ANY(array)" can only ever read these rows.
		sql = `WITH w AS MATERIALIZED (
			SELECT t.id FROM tickets t WHERE t.workspace_id = $1` + cursorCond + ` ORDER BY t.id DESC LIMIT ` + itoa(searchWindow) + `)
			SELECT ` + cols + ` FROM tickets t
			WHERE t.workspace_id = $1 AND t.id = ANY(ARRAY(SELECT id FROM w))` + conds + ` ORDER BY t.id DESC LIMIT ` + limit
	case "gin": // index-driven: cost ~ matches. Sort+limit the ids BEFORE joining so
		// the planner does a few primary-key lookups instead of an ordered scan of the table.
		sql = `WITH m AS MATERIALIZED (
			SELECT t.id FROM tickets t WHERE t.workspace_id = $1` + cursorCond + conds + `)
			SELECT ` + cols + ` FROM (SELECT id FROM m ORDER BY id DESC LIMIT ` + limit + `) x
			JOIN tickets t ON t.id = x.id ORDER BY t.id DESC`
	default:
		sql = `SELECT ` + cols + ` FROM tickets t WHERE t.workspace_id = $1` + cursorCond + conds +
			` ORDER BY t.id DESC LIMIT ` + limit
	}

	rows, err := s.pool.Query(ctx, sql, append([]any{db.PlanEachTime}, args...)...)
	if err != nil {
		return httpx.Page[*Ticket]{}, err
	}
	defer rows.Close()
	out := []*Ticket{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return httpx.Page[*Ticket]{}, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return httpx.Page[*Ticket]{}, err
	}
	page := httpx.Page[*Ticket]{Data: out}
	if len(out) > f.Limit {
		page.Data = out[:f.Limit]
		page.NextCursor = out[f.Limit-1].ID.String()
	}
	return page, nil
}

var wordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

// prefixQuery turns free text into "word1:* & word2:*" for to_tsquery. Words
// contain only letters and digits, so user input can never inject tsquery syntax.
func prefixQuery(q string) string {
	words := wordRe.FindAllString(strings.ToLower(q), 8)
	for i, w := range words {
		words[i] = w + ":*"
	}
	return strings.Join(words, " & ")
}

func itoa(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return digits[n : n+1]
	}
	return itoa(n/10) + digits[n%10:n%10+1]
}

// ------------------------------------------------------------------ update

type PatchInput struct {
	Title       *string              `json:"title"`
	Description *string              `json:"description"`
	Impact      *int                 `json:"impact"`
	Urgency     *int                 `json:"urgency"`
	AssigneeID  httpx.Opt[uuid.UUID] `json:"assignee_id"`
	TeamID      httpx.Opt[uuid.UUID] `json:"team_id"`
	CIID        httpx.Opt[uuid.UUID] `json:"ci_id"`
	Category    httpx.Opt[string]    `json:"category"`
	Labels      *[]string            `json:"labels"`
	Custom      *json.RawMessage     `json:"custom"`
}

type change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// Update applies a partial update. ifMatch > 0 enables optimistic concurrency
// (the client's last-seen version); the row is locked either way.
func (s *Service) Update(ctx context.Context, p *auth.Principal, ref string, in PatchInput, ifMatch int) (*Ticket, error) {
	if p.IsRequester() {
		return nil, httpx.Forbidden("requesters cannot edit tickets; add a comment instead")
	}
	f := map[string]string{}
	if in.Title != nil {
		*in.Title = strings.TrimSpace(*in.Title)
		if n := len([]rune(*in.Title)); n == 0 || n > 300 {
			f["title"] = "required, at most 300 characters"
		}
	}
	if in.Description != nil && len(*in.Description) > 100000 {
		f["description"] = "at most 100000 characters"
	}
	if in.Impact != nil && (*in.Impact < 1 || *in.Impact > 3) {
		f["impact"] = "must be 1, 2 or 3"
	}
	if in.Urgency != nil && (*in.Urgency < 1 || *in.Urgency > 3) {
		f["urgency"] = "must be 1, 2 or 3"
	}
	if in.Custom != nil && !isJSONObject(*in.Custom) {
		f["custom"] = "must be a JSON object"
	}
	if in.Labels != nil && len(*in.Labels) > 50 {
		f["labels"] = "at most 50 labels"
	}
	if len(f) > 0 {
		return nil, httpx.Invalid(f)
	}

	var out *Ticket
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		cur, err := s.get(ctx, tx, p, ref, true)
		if err != nil {
			return err
		}
		if ifMatch > 0 && ifMatch != cur.Version {
			return httpx.NewError(412, "version_mismatch", "the ticket was modified since you read it; refetch and retry")
		}
		if IsTerminal(cur.Status) {
			return httpx.Conflict("ticket_closed", "closed and cancelled tickets cannot be edited")
		}
		n := *cur
		changes := map[string]change{}
		set := func(field string, from, to any, apply func()) {
			changes[field] = change{from, to}
			apply()
		}
		if in.Title != nil && *in.Title != n.Title {
			set("title", n.Title, *in.Title, func() { n.Title = *in.Title })
		}
		if in.Description != nil && *in.Description != n.Description {
			set("description", "(changed)", "(changed)", func() { n.Description = *in.Description })
		}
		if in.Impact != nil && *in.Impact != n.Impact {
			set("impact", n.Impact, *in.Impact, func() { n.Impact = *in.Impact })
		}
		if in.Urgency != nil && *in.Urgency != n.Urgency {
			set("urgency", n.Urgency, *in.Urgency, func() { n.Urgency = *in.Urgency })
		}
		if in.AssigneeID.Set && !sameUUID(in.AssigneeID.Val, n.AssigneeID) {
			set("assignee_id", n.AssigneeID, in.AssigneeID.Val, func() { n.AssigneeID = in.AssigneeID.Val })
		}
		if in.TeamID.Set && !sameUUID(in.TeamID.Val, n.TeamID) {
			set("team_id", n.TeamID, in.TeamID.Val, func() { n.TeamID = in.TeamID.Val })
		}
		if in.CIID.Set && !sameUUID(in.CIID.Val, n.CIID) {
			set("ci_id", n.CIID, in.CIID.Val, func() { n.CIID = in.CIID.Val })
		}
		if in.Category.Set {
			set("category", n.Category, in.Category.Val, func() { n.Category = in.Category.Val })
		}
		if in.Labels != nil {
			set("labels", n.Labels, *in.Labels, func() { n.Labels = *in.Labels })
		}
		if in.Custom != nil {
			// JSON-merge-patch: provided keys are set, null removes a key, others are untouched.
			defs, err := fields.LoadAll(ctx, tx, cur.workspaceID, "ticket")
			if err != nil {
				return err
			}
			res, err := fields.Merge(defs, string(cur.Kind), true, false, cur.Custom, *in.Custom)
			if err != nil {
				return err
			}
			if err := s.checkFields(ctx, tx, cur.workspaceID, res); err != nil {
				return err
			}
			for k, c := range res.Changes { // real before/after values, per field
				changes[k] = change{c.From, c.To}
			}
			n.Custom = res.Merged
		}
		if _, ciChanged := changes["ci_id"]; n.TeamID == nil && !in.TeamID.Set && (ciChanged || in.Custom != nil) {
			// Unrouted ticket whose application changed: route to the owner team.
			defs, err := fields.LoadAll(ctx, tx, cur.workspaceID, "ticket")
			if err != nil {
				return err
			}
			if t, by, err := s.routeTeam(ctx, cur.workspaceID, &CreateInput{CIID: n.CIID, Custom: n.Custom}, defs); err != nil {
				return err
			} else if t != nil {
				set("team_id", n.TeamID, t, func() { n.TeamID = t })
				changes["routed_team_by"] = change{nil, by}
			}
		}
		if len(changes) == 0 {
			out = cur
			return nil
		}
		upd, err := scan(tx.QueryRow(ctx, `
			UPDATE tickets t SET title=$3, description=$4, impact=$5, urgency=$6, assignee_id=$7, team_id=$8,
			       ci_id=$9, category=$10, labels=$11, custom=$12, version = version + 1, updated_at = now()
			WHERE t.workspace_id = $1 AND t.id = $2
			RETURNING `+cols,
			cur.workspaceID, cur.ID, n.Title, n.Description, n.Impact, n.Urgency, n.AssigneeID, n.TeamID,
			n.CIID, n.Category, n.Labels, n.Custom))
		if err != nil {
			return err
		}
		if err := s.record(ctx, tx, p, upd, "ticket.updated", map[string]any{"changes": changes}); err != nil {
			return err
		}
		if err := s.reopenApprovals(ctx, tx, p, upd); err != nil {
			return err
		}
		if upd.Priority != cur.Priority {
			if err := sla.Apply(ctx, tx, upd.slaRef()); err != nil {
				return err
			}
		}
		out = upd
		return nil
	})
	return out, err
}

func sameUUID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// -------------------------------------------------------------- transitions

type TransitionInput struct {
	To         string  `json:"to"`
	Resolution *string `json:"resolution"`
	Comment    *string `json:"comment"`
	// Custom is merged (like PATCH) before the transition's required-field
	// check, so a client can supply "root_cause" while resolving in one call.
	Custom *json.RawMessage `json:"custom"`
}

func (s *Service) Transition(ctx context.Context, p *auth.Principal, ref string, in TransitionInput, ifMatch int) (*Ticket, error) {
	var out *Ticket
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		cur, err := s.get(ctx, tx, p, ref, true)
		if err != nil {
			return err
		}
		if ifMatch > 0 && ifMatch != cur.Version {
			return httpx.NewError(412, "version_mismatch", "the ticket was modified since you read it; refetch and retry")
		}
		if !CanTransition(cur.Kind, cur.Status, in.To) {
			return httpx.Conflict("invalid_transition", "a "+string(cur.Kind)+" cannot move from "+cur.Status+" to "+in.To)
		}
		if p.IsRequester() && !RequesterMayTransition(cur.Status, in.To) {
			return httpx.Forbidden("requesters may only cancel, accept or reopen their own tickets")
		}
		if in.To == Resolved && (in.Resolution == nil || strings.TrimSpace(*in.Resolution) == "") && cur.Resolution == nil {
			return httpx.Invalid(map[string]string{"resolution": "required when resolving a ticket"})
		}
		custom := cur.Custom
		var customChanges map[string]fields.Change
		if in.Custom != nil || in.To == Resolved {
			if in.Custom != nil && !isJSONObject(*in.Custom) {
				return httpx.Invalid(map[string]string{"custom": "must be a JSON object"})
			}
			defs, err := fields.LoadAll(ctx, tx, cur.workspaceID, "ticket")
			if err != nil {
				return err
			}
			errs := map[string]string{}
			if in.Custom != nil {
				res, err := fields.Merge(defs, string(cur.Kind), !p.IsRequester(), false, cur.Custom, *in.Custom)
				if err != nil {
					return err
				}
				if err := s.checkFields(ctx, tx, cur.workspaceID, res); err != nil {
					return err
				}
				custom, customChanges = res.Merged, res.Changes
			}
			if in.To == Resolved { // gate: required / required-to-resolve fields must be filled
				for k, v := range fields.MissingToResolve(defs, string(cur.Kind), custom) {
					errs[k] = v
				}
			}
			if len(errs) > 0 {
				return httpx.Invalid(errs)
			}
		}
		// The approval gate runs on the custom fields this call leaves the change
		// with, so a plan cannot be swapped in alongside the transition. It runs again when work
		// starts: a scheduled change can still be edited, which sends its approvals back.
		if cur.Kind == Change && (in.To == Scheduled || in.To == Implementing) {
			if err := checkApprovals(ctx, tx, cur, custom); err != nil {
				return err
			}
		}
		now := time.Now()
		upd, err := scan(tx.QueryRow(ctx, `
			UPDATE tickets t SET status = $3, custom = $6,
			   resolution = CASE WHEN $4::text IS NOT NULL THEN $4 ELSE resolution END,
			   resolved_at = CASE WHEN $3 = 'resolved' THEN $5::timestamptz
			                      WHEN $3 IN ('open') AND status = 'resolved' THEN NULL ELSE resolved_at END,
			   closed_at   = CASE WHEN $3 = 'closed' THEN $5::timestamptz ELSE closed_at END,
			   version = version + 1, updated_at = $5
			WHERE t.workspace_id = $1 AND t.id = $2
			RETURNING `+cols, cur.workspaceID, cur.ID, in.To, in.Resolution, now, custom))
		if err != nil {
			return err
		}
		if in.Comment != nil && strings.TrimSpace(*in.Comment) != "" {
			if err := insertComment(ctx, tx, p, upd, *in.Comment, false); err != nil {
				return err
			}
		}
		// SLA side effects.
		switch {
		case in.To == Pending:
			err = sla.Pause(ctx, tx, upd.ID, now)
		case cur.Status == Pending:
			err = sla.Resume(ctx, tx, upd.ID, now)
		}
		if err == nil && cur.Status == New && !p.IsRequester() {
			err = sla.MarkMet(ctx, tx, upd.ID, "response", now) // first agent touch answers the clock
		}
		if err == nil && in.To == Resolved {
			if err = sla.MarkMet(ctx, tx, upd.ID, "response", now); err == nil {
				err = sla.MarkMet(ctx, tx, upd.ID, "resolution", now)
			}
		}
		if err == nil && cur.Status == Resolved && in.To == Open {
			// Reopened: restart resolution tracking from now under the current policy.
			upd2 := upd.slaRef()
			upd2.CreatedAt = now
			if _, err = tx.Exec(ctx, `DELETE FROM ticket_sla_timers WHERE ticket_id = $1 AND metric = 'resolution'`, upd.ID); err == nil {
				err = sla.Apply(ctx, tx, upd2)
			}
		}
		if err != nil {
			return err
		}
		evt := map[string]any{"from": cur.Status, "to": in.To}
		if len(customChanges) > 0 {
			evt["custom_changes"] = customChanges
		}
		if err := s.record(ctx, tx, p, upd, "ticket.transitioned", evt); err != nil {
			return err
		}
		if len(customChanges) > 0 {
			if err := s.reopenApprovals(ctx, tx, p, upd); err != nil {
				return err
			}
		}
		out = upd
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, s.present(ctx, p, out)
}

// ----------------------------------------------------------------- comments

type Comment struct {
	ID        uuid.UUID `json:"id"`
	TicketID  uuid.UUID `json:"ticket_id"`
	AuthorID  uuid.UUID `json:"author_id"`
	Body      string    `json:"body"`
	Internal  bool      `json:"internal"`
	CreatedAt time.Time `json:"created_at"`
	// Files posted with this comment.
	Attachments []CommentFile `json:"attachments"`
}

// CommentFile is the slice of an attachment a conversation needs to render it.
type CommentFile struct {
	ID          uuid.UUID `json:"id"`
	CommentID   uuid.UUID `json:"comment_id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size_bytes"`
	DownloadURL string    `json:"download_url"`
}

func insertComment(ctx context.Context, tx pgx.Tx, p *auth.Principal, t *Ticket, body string, internal bool) error {
	_, err := tx.Exec(ctx, `INSERT INTO ticket_comments (id, workspace_id, ticket_id, author_id, body, internal)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.Must(uuid.NewV7()), t.workspaceID, t.ID, p.UserID, body, internal)
	return err
}

func (s *Service) AddComment(ctx context.Context, p *auth.Principal, ref, body string, internal bool, attachmentIDs []uuid.UUID) (*Comment, error) {
	body = strings.TrimSpace(body)
	if len(attachmentIDs) > 10 {
		return nil, httpx.Invalid(map[string]string{"attachment_ids": "at most 10 files per comment"})
	}
	if body == "" && len(attachmentIDs) > 0 {
		body = "(attached files)"
	}
	if body == "" || len(body) > 100000 {
		return nil, httpx.Invalid(map[string]string{"body": "required, at most 100000 characters"})
	}
	if internal && p.IsRequester() {
		return nil, httpx.Forbidden("requesters cannot post internal notes")
	}
	var c Comment
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		t, err := s.get(ctx, tx, p, ref, true)
		if err != nil {
			return err
		}
		if IsTerminal(t.Status) {
			return httpx.Conflict("ticket_closed", "closed and cancelled tickets cannot be commented on")
		}
		c = Comment{ID: uuid.Must(uuid.NewV7()), TicketID: t.ID, AuthorID: p.UserID, Body: body, Internal: internal, Attachments: []CommentFile{}}
		if err := tx.QueryRow(ctx, `INSERT INTO ticket_comments (id, workspace_id, ticket_id, author_id, body, internal)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at`,
			c.ID, t.workspaceID, t.ID, p.UserID, body, internal).Scan(&c.CreatedAt); err != nil {
			return err
		}
		if len(attachmentIDs) > 0 {
			// Only your own, not-yet-used uploads on this ticket; internal files only on internal notes.
			rows, err := tx.Query(ctx, `UPDATE ticket_attachments SET comment_id = $1, internal = internal OR $6
				WHERE id = ANY($2) AND ticket_id = $3 AND workspace_id = $4 AND uploader_id = $5 AND comment_id IS NULL AND (NOT internal OR $6)
				RETURNING id, filename, content_type, size_bytes`, c.ID, attachmentIDs, t.ID, t.workspaceID, p.UserID, internal)
			if err != nil {
				return err
			}
			for rows.Next() {
				f := CommentFile{CommentID: c.ID}
				if err := rows.Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size); err != nil {
					rows.Close()
					return err
				}
				f.DownloadURL = "/api/v1/attachments/" + f.ID.String()
				c.Attachments = append(c.Attachments, f)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(c.Attachments) != len(uniqueIDs(attachmentIDs)) {
				return httpx.Invalid(map[string]string{"attachment_ids": "must be your own uploads on this ticket that are not already used"})
			}
		}
		if !p.IsRequester() && !internal {
			if err := sla.MarkMet(ctx, tx, t.ID, "response", c.CreatedAt); err != nil {
				return err
			}
		}
		if internal { // internal notes stay off the outbox: they must never reach external subscribers
			return audit.Record(ctx, tx, t.workspaceID, p, audit.Entry{Action: "ticket.commented", EntityType: "ticket", EntityID: &t.ID,
				Data: map[string]any{"comment_id": c.ID, "internal": true}})
		}
		return s.record(ctx, tx, p, t, "ticket.commented", map[string]any{"comment_id": c.ID, "internal": false, "body": body})
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Service) Comments(ctx context.Context, p *auth.Principal, ref string, cursor *uuid.UUID, limit int) (httpx.Page[Comment], error) {
	t, err := s.Get(ctx, p, ref)
	if err != nil {
		return httpx.Page[Comment]{}, err
	}
	sql := `SELECT id, ticket_id, author_id, body, internal, created_at FROM ticket_comments WHERE ticket_id = $1`
	args := []any{t.ID}
	if p.IsRequester() {
		sql += " AND NOT internal"
	}
	if cursor != nil {
		args = append(args, *cursor)
		sql += " AND id > $" + itoa(len(args))
	}
	args = append(args, limit+1)
	sql += " ORDER BY id LIMIT $" + itoa(len(args))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return httpx.Page[Comment]{}, err
	}
	defer rows.Close()
	out := []Comment{}
	for rows.Next() {
		var c Comment
		if err := rows.Scan(&c.ID, &c.TicketID, &c.AuthorID, &c.Body, &c.Internal, &c.CreatedAt); err != nil {
			return httpx.Page[Comment]{}, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return httpx.Page[Comment]{}, err
	}
	page := httpx.Page[Comment]{Data: out}
	if len(out) > limit {
		page.Data = out[:limit]
		page.NextCursor = out[limit-1].ID.String()
	}
	for i := range page.Data {
		page.Data[i].Attachments = []CommentFile{}
	}
	if len(page.Data) == 0 {
		return page, nil
	}
	// One query for the whole page of comments, never one per comment.
	ids := make([]uuid.UUID, len(page.Data))
	at := map[uuid.UUID]int{}
	for i, c := range page.Data {
		ids[i], at[c.ID] = c.ID, i
	}
	fr, err := s.pool.Query(ctx, `SELECT comment_id, id, filename, content_type, size_bytes FROM ticket_attachments
		WHERE comment_id = ANY($1) AND ($2 OR NOT internal) ORDER BY id`, ids, !p.IsRequester())
	if err != nil {
		return page, err
	}
	defer fr.Close()
	for fr.Next() {
		var f CommentFile
		if err := fr.Scan(&f.CommentID, &f.ID, &f.Filename, &f.ContentType, &f.Size); err != nil {
			return page, err
		}
		f.DownloadURL = "/api/v1/attachments/" + f.ID.String()
		page.Data[at[f.CommentID]].Attachments = append(page.Data[at[f.CommentID]].Attachments, f)
	}
	return page, fr.Err()
}

// ----------------------------------------------------------- timeline & SLA

type Event struct {
	ID        uuid.UUID       `json:"id"`
	ActorID   *uuid.UUID      `json:"actor_id"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

func (s *Service) Timeline(ctx context.Context, p *auth.Principal, ref string, cursor *uuid.UUID, limit int) (httpx.Page[Event], error) {
	t, err := s.Get(ctx, p, ref)
	if err != nil {
		return httpx.Page[Event]{}, err
	}
	sql := `SELECT id, actor_id, type, data, created_at FROM ticket_events WHERE ticket_id = $1`
	if p.IsRequester() { // end users see the milestones, never routing or field changes
		sql += ` AND type IN ('ticket.created','ticket.transitioned','ticket.commented')`
	}
	args := []any{t.ID}
	if cursor != nil {
		args = append(args, *cursor)
		sql += " AND id > $2"
	}
	args = append(args, limit+1)
	sql += " ORDER BY id LIMIT $" + itoa(len(args))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return httpx.Page[Event]{}, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Type, &e.Data, &e.CreatedAt); err != nil {
			return httpx.Page[Event]{}, err
		}
		if p.IsRequester() {
			e.Data = requesterEventData(e)
			if e.ActorID != nil && *e.ActorID != p.UserID {
				e.ActorID = nil // staff stay anonymous: "the service desk"
			}
		}
		out = append(out, e)
	}
	page := httpx.Page[Event]{Data: out}
	if len(out) > limit {
		page.Data = out[:limit]
		page.NextCursor = out[limit-1].ID.String()
	}
	return page, rows.Err()
}

// requesterEventData keeps only what an end user may see of an event.
func requesterEventData(e Event) json.RawMessage {
	var in map[string]any
	_ = json.Unmarshal(e.Data, &in)
	keep := map[string]any{}
	switch e.Type {
	case "ticket.transitioned":
		keep["from"], keep["to"] = in["from"], in["to"]
	case "ticket.commented":
		keep["body"] = in["body"]
	}
	b, _ := json.Marshal(keep)
	return b
}

func (s *Service) SLA(ctx context.Context, p *auth.Principal, ref string) ([]sla.Timer, error) {
	t, err := s.Get(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	return sla.ForTicket(ctx, s.pool, t.ID)
}

// -------------------------------------------------------------------- links

type Link struct {
	LinkedID  uuid.UUID `json:"linked_id"`
	Number    string    `json:"number"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	Type      string    `json:"type"`
	Direction string    `json:"direction"` // out: this ticket points at it; in: it points at this ticket
}

func (s *Service) AddLink(ctx context.Context, p *auth.Principal, ref string, linkedRef, typ string) error {
	if p.IsRequester() {
		return httpx.Forbidden("requesters cannot link tickets")
	}
	return db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		a, err := s.get(ctx, tx, p, ref, false)
		if err != nil {
			return err
		}
		b, err := s.get(ctx, tx, p, linkedRef, false)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO ticket_links (workspace_id, ticket_id, linked_id, type)
			VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, a.workspaceID, a.ID, b.ID, typ)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := linkHistory(ctx, tx, p, "ticket.linked", a, b, typ); err != nil {
				return err
			}
		}
		return audit.Record(ctx, tx, a.workspaceID, p, audit.Entry{Action: "ticket.linked", EntityType: "ticket", EntityID: &a.ID,
			Data: map[string]any{"linked": b.Number, "type": typ}})
	})
}

// linkHistory puts a link being made or removed into both tickets' histories (a link shows on both).
func linkHistory(ctx context.Context, tx pgx.Tx, p *auth.Principal, typ string, a, b *Ticket, linkType string) error {
	for _, e := range []struct {
		on        *Ticket
		other     *Ticket
		direction string
	}{{a, b, "out"}, {b, a, "in"}} {
		data, _ := json.Marshal(map[string]any{"linked": e.other.Number, "link_type": linkType, "direction": e.direction})
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data)
			VALUES ($1,$2,$3,$4,$5,$6)`, uuid.Must(uuid.NewV7()), e.on.workspaceID, e.on.ID, p.UserID, typ, data); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) RemoveLink(ctx context.Context, p *auth.Principal, ref, linkedRef, typ string) error {
	if p.IsRequester() {
		return httpx.Forbidden("requesters cannot link tickets")
	}
	return db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		a, err := s.get(ctx, tx, p, ref, false)
		if err != nil {
			return err
		}
		b, err := s.get(ctx, tx, p, linkedRef, false)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM ticket_links WHERE ticket_id = $1 AND linked_id = $2 AND type = $3`, a.ID, b.ID, typ)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if err := linkHistory(ctx, tx, p, "ticket.unlinked", a, b, typ); err != nil {
			return err
		}
		return audit.Record(ctx, tx, a.workspaceID, p, audit.Entry{Action: "ticket.unlinked", EntityType: "ticket", EntityID: &a.ID,
			Data: map[string]any{"linked": b.Number, "type": typ}})
	})
}

// Links lists both directions, so a link made from either ticket shows on both. Tickets this person may not
// see are left out.
func (s *Service) Links(ctx context.Context, p *auth.Principal, ref string) ([]Link, error) {
	a, err := s.Get(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	vis := " AND " + SeenBy(p, "t", "$2")
	rows, err := s.pool.Query(ctx, `
		SELECT id, kind, number, title, status, type, direction FROM (
			SELECT t.id, t.kind, t.number, t.title, t.status, l.type, 'out' AS direction, l.created_at
			  FROM ticket_links l JOIN tickets t ON t.id = l.linked_id WHERE l.ticket_id = $1`+vis+`
			UNION ALL
			SELECT t.id, t.kind, t.number, t.title, t.status, l.type, 'in', l.created_at
			  FROM ticket_links l JOIN tickets t ON t.id = l.ticket_id WHERE l.linked_id = $1`+vis+`
		) x ORDER BY created_at LIMIT 100`, a.ID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		var k Kind
		var n int64
		if err := rows.Scan(&l.LinkedID, &k, &n, &l.Title, &l.Status, &l.Type, &l.Direction); err != nil {
			return nil, err
		}
		l.Number = FormatNumber(k, n)
		out = append(out, l)
	}
	return out, rows.Err()
}

// Merge folds a duplicate into another ticket: the duplicate is linked, an internal note on the surviving ticket
// carries over who raised it and what they said, and the duplicate is cancelled with a reply that tells its
// requester where the work continues. Both tickets are checked before anything is written.
func (s *Service) Merge(ctx context.Context, p *auth.Principal, ref, intoRef string) (*Ticket, error) {
	if p.IsRequester() {
		return nil, httpx.Forbidden("requesters cannot merge tickets")
	}
	dup, err := s.Get(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	into, err := s.Get(ctx, p, intoRef)
	if err != nil {
		return nil, err
	}
	switch {
	case dup.ID == into.ID:
		return nil, httpx.Invalid(map[string]string{"into": "a ticket cannot be merged into itself"})
	case IsTerminal(into.Status):
		return nil, httpx.Conflict("ticket_closed", into.Number+" is closed or cancelled; merge into an open ticket")
	case !CanTransition(dup.Kind, dup.Status, Cancelled):
		return nil, httpx.Conflict("cannot_merge", dup.Number+" is "+dup.Status+" and can no longer be merged away")
	}
	if err := s.AddLink(ctx, p, dup.Number, into.Number, "duplicate_of"); err != nil {
		return nil, err
	}
	note := "Merged from " + dup.Number + ": " + dup.Title
	if dup.Description != "" {
		d := dup.Description
		if r := []rune(d); len(r) > 2000 {
			d = string(r[:2000]) + "…"
		}
		note += "\n\n" + d
	}
	if _, err := s.AddComment(ctx, p, into.Number, note, true, nil); err != nil {
		return nil, err
	}
	reply := "This is a duplicate of " + into.Number + ", so we have merged it there. You will hear back on " + into.Number + "."
	return s.Transition(ctx, p, dup.Number, TransitionInput{To: Cancelled, Comment: &reply}, 0)
}

func uniqueIDs(in []uuid.UUID) map[uuid.UUID]bool {
	m := make(map[uuid.UUID]bool, len(in))
	for _, id := range in {
		m[id] = true
	}
	return m
}

// checkOnBehalf lets an end user file a ticket for a colleague when the workspace allows it.
// The person must be an active human in the same workspace; nothing else about the ticket changes.
func (s *Service) checkOnBehalf(ctx context.Context, p *auth.Principal, who uuid.UUID) error {
	var allowed, ok bool
	if err := s.pool.QueryRow(ctx, `SELECT w.requesters_submit_for_others,
		EXISTS (SELECT 1 FROM users u WHERE u.workspace_id = w.id AND u.id = $2 AND u.active AND u.kind = 'human')
		FROM workspaces w WHERE w.id = $1`, p.WorkspaceID, who).Scan(&allowed, &ok); err != nil {
		return err
	}
	if !allowed {
		return httpx.Forbidden("your service desk does not allow raising tickets for other people")
	}
	if !ok {
		return httpx.Invalid(map[string]string{"requester_id": "unknown person"})
	}
	return nil
}
