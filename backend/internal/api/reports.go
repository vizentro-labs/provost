package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// Reports run a structured query, never SQL. Every field, operator, grouping and
// metric below is chosen from a closed list and every value is a bind
// parameter, so a saved view or dashboard cannot reach anything the list does
// not name. The viewer's own visibility (ticket.Restricted) is applied when the
// query runs, so sharing a dashboard never shares data.

type reportFilter struct {
	Field string          `json:"field"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value,omitempty"`
}

type reportQuery struct {
	Filters []reportFilter `json:"filters"`
	GroupBy string         `json:"group_by"` // "" = a single total, or the dimension of an aggregate
	Metric  string         `json:"metric"`   // count | avg_resolution_hours
	Days    int            `json:"days"`     // created in the last N days; 0 = any time
	Sort    string         `json:"sort"`     // rows mode: newest | oldest | priority | updated | urgent | sla
	Limit   int            `json:"limit"`
	Offset  int            `json:"offset"`  // rows mode paging
	Columns []string       `json:"columns"` // rows mode: which columns a list shows, from reportColumns
	Mode    string         `json:"mode"`    // aggregate (default) | rows
}

type reportField struct {
	col  string // SQL expression on t
	kind string // enum | int | uuid | text | time
	ops  []string
	enum []string
}

var (
	opsSet   = []string{"eq", "ne", "in", "not_in"}
	opsNull  = []string{"eq", "ne", "in", "not_in", "is_null", "not_null"}
	opsTime  = []string{"gte", "lte"}
	opsMatch = []string{"contains"}
)

var reportFields = map[string]reportField{
	"kind":         {"t.kind", "enum", opsSet, []string{"incident", "request", "problem", "change"}},
	"status":       {"t.status", "enum", opsSet, []string{"new", "open", "pending", "resolved", "closed", "cancelled", "known_error", "scheduled", "implementing", "review"}},
	"priority":     {"t.priority", "int", opsSet, nil},
	"team_id":      {"t.team_id", "uuid", opsNull, nil},
	"assignee_id":  {"t.assignee_id", "uuid", opsNull, nil},
	"requester_id": {"t.requester_id", "uuid", opsSet, nil},
	"category":     {"t.category", "text", opsNull, nil},
	"title":        {"t.title", "text", opsMatch, nil},
	"created_at":   {"t.created_at", "time", opsTime, nil},
	"resolved_at":  {"t.resolved_at", "time", append(slices.Clone(opsTime), "is_null", "not_null"), nil},
	// sla is virtual: a closed list of named conditions on the resolution timer, never raw times.
	"sla": {"", "sla", []string{"in", "not_in"}, []string{"breached", "due_1h", "due_4h", "due_24h", "paused", "none"}},
}

// The only columns a list may show, and the only orders it may use.
var reportColumns = []string{"number", "title", "kind", "priority", "status", "team", "assignee", "sla", "category", "created", "updated"}
var reportSorts = []string{"newest", "oldest", "priority", "updated", "urgent", "sla"}

const (
	maxViewColumns = 8
	maxOwnedViews  = 50
	maxOwnedBoards = 30
	slaJoin        = " LEFT JOIN ticket_sla_timers s ON s.ticket_id = t.id AND s.metric = 'resolution' "
)

// slaCond is the SQL for one named SLA condition (no user input reaches it).
var slaCond = map[string]string{
	"breached": "(s.breached_at IS NOT NULL AND s.met_at IS NULL)",
	"due_1h":   "(s.met_at IS NULL AND s.breached_at IS NULL AND s.paused_at IS NULL AND s.due_at <= now() + interval '1 hour')",
	"due_4h":   "(s.met_at IS NULL AND s.breached_at IS NULL AND s.paused_at IS NULL AND s.due_at <= now() + interval '4 hours')",
	"due_24h":  "(s.met_at IS NULL AND s.breached_at IS NULL AND s.paused_at IS NULL AND s.due_at <= now() + interval '24 hours')",
	"paused":   "(s.met_at IS NULL AND s.paused_at IS NOT NULL)",
	"none":     "s.id IS NULL",
}

func (q *reportQuery) usesSLA() bool {
	if q.Mode == "rows" {
		return true
	}
	for _, f := range q.Filters {
		if f.Field == "sla" {
			return true
		}
	}
	return false
}

// dimension -> SQL (value, label) and extra join
type reportDim struct{ key, label, join string }

var reportDims = map[string]reportDim{
	"kind":          {"t.kind", "t.kind", ""},
	"status":        {"t.status", "t.status", ""},
	"priority":      {"t.priority::text", "'P' || t.priority", ""},
	"category":      {"coalesce(t.category,'')", "coalesce(t.category,'Uncategorised')", ""},
	"team":          {"coalesce(t.team_id::text,'')", "coalesce(tm.name,'No team')", "LEFT JOIN teams tm ON tm.workspace_id = t.workspace_id AND tm.id = t.team_id"},
	"assignee":      {"coalesce(t.assignee_id::text,'')", "coalesce(au.name,'Unassigned')", "LEFT JOIN users au ON au.workspace_id = t.workspace_id AND au.id = t.assignee_id"},
	"created_day":   {"to_char(date_trunc('day', t.created_at), 'YYYY-MM-DD')", "to_char(date_trunc('day', t.created_at), 'YYYY-MM-DD')", ""},
	"created_week":  {"to_char(date_trunc('week', t.created_at), 'YYYY-MM-DD')", "to_char(date_trunc('week', t.created_at), 'YYYY-MM-DD')", ""},
	"created_month": {"to_char(date_trunc('month', t.created_at), 'YYYY-MM')", "to_char(date_trunc('month', t.created_at), 'YYYY-MM')", ""},
}

var timeDims = []string{"created_day", "created_week", "created_month"}

type reportPoint struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

type reportRow struct {
	ID         uuid.UUID  `json:"id"`
	Number     string     `json:"number"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	Priority   int        `json:"priority"`
	Title      string     `json:"title"`
	Team       string     `json:"team"`
	Assignee   string     `json:"assignee"`
	AssigneeID *uuid.UUID `json:"assignee_id"`
	Category   string     `json:"category"`
	SLADue     *time.Time `json:"sla_due_at"`
	SLAState   string     `json:"sla_state"` // none | running | paused | breached | met
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// validate returns per-field problems; it is also run when a view or dashboard is saved.
func (q *reportQuery) validate() map[string]string {
	f := map[string]string{}
	if q.Filters == nil {
		q.Filters = []reportFilter{} // saved as a list, never null: clients iterate it
	}
	if q.Mode == "" {
		q.Mode = "aggregate"
	}
	if q.Mode != "aggregate" && q.Mode != "rows" {
		f["mode"] = "must be aggregate or rows"
	}
	if q.Metric == "" {
		q.Metric = "count"
	}
	if q.Metric != "count" && q.Metric != "avg_resolution_hours" {
		f["metric"] = "must be count or avg_resolution_hours"
	}
	if q.GroupBy != "" {
		if _, ok := reportDims[q.GroupBy]; !ok {
			f["group_by"] = "unknown dimension"
		}
	}
	if q.Days < 0 || q.Days > 3650 {
		f["days"] = "must be between 0 and 3650"
	}
	if q.Sort == "" {
		q.Sort = "newest"
	}
	if !slices.Contains(reportSorts, q.Sort) {
		f["sort"] = "must be one of " + strings.Join(reportSorts, ", ")
	}
	if q.Offset < 0 || q.Offset > 5000 {
		f["offset"] = "between 0 and 5000"
	}
	if len(q.Columns) > maxViewColumns {
		f["columns"] = fmt.Sprintf("at most %d columns", maxViewColumns)
	}
	for _, c := range q.Columns {
		if !slices.Contains(reportColumns, c) {
			f["columns"] = "unknown column " + c
		}
	}
	if q.Limit <= 0 {
		q.Limit = 25
	}
	if q.Limit > 200 {
		f["limit"] = "at most 200"
	}
	if len(q.Filters) > 20 {
		f["filters"] = "at most 20 filters"
	}
	for i, fl := range q.Filters {
		name := fmt.Sprintf("filters[%d]", i)
		def, ok := reportFields[fl.Field]
		if !ok {
			f[name] = "unknown field " + fl.Field
			continue
		}
		if !slices.Contains(def.ops, fl.Op) {
			f[name] = fl.Op + " is not allowed on " + fl.Field
			continue
		}
		if fl.Op == "is_null" || fl.Op == "not_null" {
			continue
		}
		if _, err := fl.args(def, uuid.Nil); err != nil {
			f[name] = err.Error()
		}
	}
	return f
}

// args decodes the filter value into bind parameters. "me" is accepted for user fields.
func (fl reportFilter) args(def reportField, me uuid.UUID) ([]any, error) {
	list := fl.Op == "in" || fl.Op == "not_in"
	var raws []json.RawMessage
	if list {
		if err := json.Unmarshal(fl.Value, &raws); err != nil || len(raws) == 0 || len(raws) > 50 {
			return nil, fmt.Errorf("value must be a list of 1 to 50 items")
		}
	} else {
		raws = []json.RawMessage{fl.Value}
	}
	out := make([]any, 0, len(raws))
	for _, raw := range raws {
		switch def.kind {
		case "int":
			var n int
			if err := json.Unmarshal(raw, &n); err != nil || n < 1 || n > 4 {
				return nil, fmt.Errorf("value must be 1 to 4")
			}
			out = append(out, n)
		case "uuid":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("value must be an id")
			}
			if s == "me" {
				out = append(out, me)
				continue
			}
			id, err := uuid.Parse(s)
			if err != nil {
				return nil, fmt.Errorf("value must be an id")
			}
			out = append(out, id)
		case "time":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("value must be a date")
			}
			t, err := time.Parse(time.RFC3339, s)
			if err != nil {
				if t, err = time.Parse("2006-01-02", s); err != nil {
					return nil, fmt.Errorf("value must be a date (YYYY-MM-DD)")
				}
			}
			out = append(out, t)
		default:
			var s string
			if err := json.Unmarshal(raw, &s); err != nil || len(s) == 0 || len(s) > 200 {
				return nil, fmt.Errorf("value must be text up to 200 characters")
			}
			if (def.kind == "enum" || def.kind == "sla") && !slices.Contains(def.enum, s) {
				return nil, fmt.Errorf("%q is not a valid value", s)
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// build produces "FROM … WHERE …" for the principal and its bind arguments.
func (q *reportQuery) build(p *auth.Principal, extraJoin string) (string, []any, error) {
	args := []any{p.WorkspaceID}
	add := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	where := "t.workspace_id = $1"
	if ticket.Restricted(p) {
		where += " AND " + ticket.VisibleCond("t", add(p.UserID))
	}
	if q.Days > 0 {
		where += " AND t.created_at >= now() - " + add(q.Days) + "::int * interval '1 day'"
	}
	for _, fl := range q.Filters {
		def := reportFields[fl.Field]
		if def.kind == "sla" {
			a, err := fl.args(def, p.UserID)
			if err != nil {
				return "", nil, httpx.BadRequest(err.Error())
			}
			parts := make([]string, len(a))
			for i, v := range a {
				parts[i] = slaCond[v.(string)]
			}
			c := "(" + strings.Join(parts, " OR ") + ")"
			if fl.Op == "not_in" {
				c = "NOT " + c
			}
			where += " AND " + c
			continue
		}
		switch fl.Op {
		case "is_null":
			where += " AND " + def.col + " IS NULL"
		case "not_null":
			where += " AND " + def.col + " IS NOT NULL"
		case "eq", "ne", "gte", "lte":
			a, err := fl.args(def, p.UserID)
			if err != nil {
				return "", nil, httpx.BadRequest(err.Error())
			}
			op := map[string]string{"eq": "=", "ne": "IS DISTINCT FROM", "gte": ">=", "lte": "<="}[fl.Op]
			where += " AND " + def.col + " " + op + " " + add(a[0])
		case "in", "not_in":
			a, err := fl.args(def, p.UserID)
			if err != nil {
				return "", nil, httpx.BadRequest(err.Error())
			}
			not, end := "", ""
			if fl.Op == "not_in" {
				not, end = "NOT (", ")"
			}
			// col::text keeps one bind type for enums, ints and ids alike.
			strs := make([]string, len(a))
			for i, v := range a {
				strs[i] = fmt.Sprint(v)
			}
			where += " AND " + not + "coalesce(" + def.col + "::text,'') = ANY(" + add(strs) + "::text[])" + end
		case "contains":
			a, _ := fl.args(def, p.UserID)
			esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(a[0].(string))
			where += " AND " + def.col + " ILIKE " + add("%"+esc+"%")
		}
	}
	if q.usesSLA() {
		extraJoin += slaJoin
	}
	return " FROM tickets t " + extraJoin + " WHERE " + where, args, nil
}

// runReport executes q for p. Aggregate results are capped and ordered:
// time dimensions chronologically, others by value.
func (s *Server) runReport(ctx context.Context, p *auth.Principal, q *reportQuery) (any, error) {
	if f := q.validate(); len(f) > 0 {
		return nil, httpx.Invalid(f)
	}
	if q.Mode == "rows" {
		from, args, err := q.build(p, "LEFT JOIN teams tm ON tm.workspace_id = t.workspace_id AND tm.id = t.team_id LEFT JOIN users au ON au.workspace_id = t.workspace_id AND au.id = t.assignee_id")
		if err != nil {
			return nil, err
		}
		// A timer that is running sorts by its due time; paused, met and absent ones come after.
		open := "(s.met_at IS NULL AND s.paused_at IS NULL)"
		order := map[string]string{
			"newest": "t.id DESC", "oldest": "t.id ASC", "priority": "t.priority ASC, t.id DESC", "updated": "t.updated_at DESC",
			"sla":    "CASE WHEN " + open + " THEN 0 ELSE 1 END, s.due_at ASC NULLS LAST, t.id DESC",
			"urgent": "t.priority ASC, CASE WHEN " + open + " THEN 0 ELSE 1 END, s.due_at ASC NULLS LAST, t.id DESC",
		}[q.Sort]
		rows, err := s.pool.Query(ctx, `SELECT t.id, t.kind, t.number, t.status, t.priority, t.title, coalesce(tm.name,''), coalesce(au.name,''), t.assignee_id, coalesce(t.category,''), s.due_at,
			CASE WHEN s.id IS NULL THEN 'none' WHEN s.met_at IS NOT NULL THEN 'met' WHEN s.breached_at IS NOT NULL THEN 'breached' WHEN s.paused_at IS NOT NULL THEN 'paused' ELSE 'running' END,
			t.created_at, t.updated_at`+from+` ORDER BY `+order+` LIMIT `+fmt.Sprint(q.Limit)+` OFFSET `+fmt.Sprint(q.Offset), args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []reportRow{}
		for rows.Next() {
			var x reportRow
			var n int64
			if err := rows.Scan(&x.ID, &x.Kind, &n, &x.Status, &x.Priority, &x.Title, &x.Team, &x.Assignee, &x.AssigneeID, &x.Category, &x.SLADue, &x.SLAState, &x.CreatedAt, &x.UpdatedAt); err != nil {
				return nil, err
			}
			x.Number = ticket.FormatNumber(ticket.Kind(x.Kind), n)
			out = append(out, x)
		}
		return map[string]any{"mode": "rows", "rows": out}, rows.Err()
	}

	metric := "count(*)::float8"
	if q.Metric == "avg_resolution_hours" {
		metric = "coalesce(avg(extract(epoch FROM (t.resolved_at - t.created_at)) / 3600) FILTER (WHERE t.resolved_at IS NOT NULL), 0)::float8"
	}
	dim, grouped := reportDims[q.GroupBy]
	from, args, err := q.build(p, dim.join)
	if err != nil {
		return nil, err
	}
	if !grouped {
		var v float64
		if err := s.pool.QueryRow(ctx, `SELECT `+metric+from, args...).Scan(&v); err != nil {
			return nil, err
		}
		return map[string]any{"mode": "aggregate", "points": []reportPoint{{Key: "total", Label: "Total", Value: v}}}, nil
	}
	order, limit := "3 DESC, 1", 30
	if slices.Contains(timeDims, q.GroupBy) {
		order, limit = "1", 400
	} else if q.GroupBy == "priority" || q.GroupBy == "status" || q.GroupBy == "kind" {
		order = "1"
	}
	rows, err := s.pool.Query(ctx, `SELECT `+dim.key+`, `+dim.label+`, `+metric+from+
		` GROUP BY 1, 2 ORDER BY `+order+` LIMIT `+fmt.Sprint(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pts := []reportPoint{}
	for rows.Next() {
		var x reportPoint
		if err := rows.Scan(&x.Key, &x.Label, &x.Value); err != nil {
			return nil, err
		}
		pts = append(pts, x)
	}
	return map[string]any{"mode": "aggregate", "points": pts}, rows.Err()
}

func (s *Server) runReportHandler(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var q reportQuery
	if err := httpx.Decode(r, &q); err != nil {
		return err
	}
	out, err := s.runReport(r.Context(), p, &q)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

// ------------------------------------------------------- views & dashboards

type widget struct {
	ID    string      `json:"id"`
	Type  string      `json:"type"` // stat | bar | line | table
	Title string      `json:"title"`
	Span  int         `json:"span"` // columns of 3
	Query reportQuery `json:"query"`
}

type shareInput struct {
	Name       *string              `json:"name"`
	Visibility *string              `json:"visibility"`
	TeamID     httpx.Opt[uuid.UUID] `json:"team_id"`
	Query      *reportQuery         `json:"query"`
	Widgets    *[]widget            `json:"widgets"`
}

type sharedItem struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name"`
	OwnerID    uuid.UUID       `json:"owner_id"`
	OwnerName  string          `json:"owner_name"`
	Visibility string          `json:"visibility"`
	TeamID     *uuid.UUID      `json:"team_id"`
	TeamName   *string         `json:"team_name"`
	Body       json.RawMessage `json:"-"`
	Query      json.RawMessage `json:"query,omitempty"`
	Widgets    json.RawMessage `json:"widgets,omitempty"`
	Version    int             `json:"version,omitempty"`
	Mine       bool            `json:"mine"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// sharedKind abstracts the two near-identical tables.
type sharedKind struct {
	table, bodyCol, label string
}

var (
	viewKind = sharedKind{"saved_views", "query", "view"}
	dashKind = sharedKind{"dashboards", "widgets", "dashboard"}
)

func (k sharedKind) cols() string {
	ver := "0"
	if k.table == "dashboards" {
		ver = "x.version"
	}
	return `x.id, x.name, x.owner_id, coalesce(o.name, o.email), x.visibility, x.team_id, tm.name, x.` + k.bodyCol + `, ` + ver + `, x.updated_at`
}

const sharedJoin = ` LEFT JOIN users o ON o.workspace_id = x.workspace_id AND o.id = x.owner_id
	LEFT JOIN teams tm ON tm.workspace_id = x.workspace_id AND tm.id = x.team_id`

func (k sharedKind) scan(row pgx.Row, me uuid.UUID) (*sharedItem, error) {
	var it sharedItem
	if err := row.Scan(&it.ID, &it.Name, &it.OwnerID, &it.OwnerName, &it.Visibility, &it.TeamID, &it.TeamName, &it.Body, &it.Version, &it.UpdatedAt); err != nil {
		return nil, err
	}
	it.Mine = it.OwnerID == me
	if k.table == "dashboards" {
		it.Widgets = it.Body
	} else {
		it.Query = it.Body
	}
	return &it, nil
}

// visibleCond: what a user may read - their own, the workspace's, their teams'.
const visibleShared = `(x.owner_id = $2 OR x.visibility = 'workspace' OR
	(x.visibility = 'team' AND x.team_id IN (SELECT team_id FROM team_members WHERE user_id = $2)))`

func (s *Server) listShared(k sharedKind) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		rows, err := s.pool.Query(r.Context(), `SELECT `+k.cols()+` FROM `+k.table+` x`+sharedJoin+
			` WHERE x.workspace_id = $1 AND `+visibleShared+` ORDER BY x.name`, p.WorkspaceID, p.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []*sharedItem{}
		for rows.Next() {
			it, err := k.scan(rows, p.UserID)
			if err != nil {
				return err
			}
			out = append(out, it)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		resp := map[string]any{"data": out}
		if k.table == "dashboards" {
			var home *uuid.UUID
			_ = s.pool.QueryRow(r.Context(), `SELECT home_dashboard_id FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, p.UserID).Scan(&home)
			resp["home_id"] = home
		}
		httpx.WriteJSON(w, 200, resp)
		return rows.Err()
	}
}

func (s *Server) getShared(ctx context.Context, k sharedKind, p *auth.Principal, id uuid.UUID) (*sharedItem, error) {
	it, err := k.scan(s.pool.QueryRow(ctx, `SELECT `+k.cols()+` FROM `+k.table+` x`+sharedJoin+
		` WHERE x.workspace_id = $1 AND x.id = $3 AND `+visibleShared, p.WorkspaceID, p.UserID, id), p.UserID)
	if err == pgx.ErrNoRows {
		return nil, httpx.NotFound(k.label)
	}
	return it, err
}

// checkShare enforces who may publish to whom: workspace-wide needs admin, a
// team needs membership (or admin).
func (s *Server) checkShare(ctx context.Context, p *auth.Principal, vis string, team *uuid.UUID) error {
	switch vis {
	case "private":
		return nil
	case "workspace":
		if !p.IsAdmin() {
			return httpx.Forbidden("only admins can share with the whole workspace")
		}
	case "team":
		if team == nil {
			return httpx.Invalid(map[string]string{"team_id": "required when sharing with a team"})
		}
		if p.IsAdmin() {
			return nil
		}
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE workspace_id=$1 AND team_id=$2 AND user_id=$3)`,
			p.WorkspaceID, *team, p.UserID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.Forbidden("you can only share with a team you belong to")
		}
	default:
		return httpx.Invalid(map[string]string{"visibility": "must be private, team or workspace"})
	}
	return nil
}

func validateWidgets(ws []widget) error {
	if len(ws) > 24 {
		return httpx.Invalid(map[string]string{"widgets": "at most 24 widgets"})
	}
	seen := map[string]bool{}
	for i := range ws {
		w := &ws[i]
		name := fmt.Sprintf("widgets[%d]", i)
		switch {
		case w.ID == "" || len(w.ID) > 40 || seen[w.ID]:
			return httpx.Invalid(map[string]string{name: "needs a unique id up to 40 characters"})
		case !slices.Contains([]string{"stat", "bar", "line", "table"}, w.Type):
			return httpx.Invalid(map[string]string{name: "type must be stat, bar, line or table"})
		case len(w.Title) > 120:
			return httpx.Invalid(map[string]string{name: "title is at most 120 characters"})
		}
		seen[w.ID] = true
		if w.Span < 1 || w.Span > 3 {
			w.Span = 1
		}
		if w.Type == "table" {
			w.Query.Mode = "rows"
		} else {
			w.Query.Mode = "aggregate"
		}
		if f := w.Query.validate(); len(f) > 0 {
			for k, v := range f {
				return httpx.Invalid(map[string]string{name + "." + k: v})
			}
		}
		if w.Type == "line" && !slices.Contains(timeDims, w.Query.GroupBy) {
			return httpx.Invalid(map[string]string{name: "a line widget groups by a time dimension"})
		}
	}
	return nil
}

func (s *Server) saveShared(k sharedKind, create bool) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in shareInput
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		var id uuid.UUID
		cur := &sharedItem{Visibility: "private"}
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
			if cur, err = s.getShared(r.Context(), k, p, id); err != nil {
				return err
			}
			if cur.OwnerID != p.UserID && !p.IsAdmin() {
				return httpx.Forbidden("only the owner can change this " + k.label)
			}
		} else {
			id = uuid.New()
			limit := maxOwnedViews
			if k.table == "dashboards" {
				limit = maxOwnedBoards
			}
			var owned int
			if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM `+k.table+` WHERE workspace_id=$1 AND owner_id=$2`, p.WorkspaceID, p.UserID).Scan(&owned); err != nil {
				return err
			}
			if owned >= limit {
				return httpx.NewError(http.StatusUnprocessableEntity, "limit_reached", fmt.Sprintf("you can keep at most %d saved %ss; delete one first", limit, k.label))
			}
		}
		name := cur.Name
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if n := len([]rune(name)); n == 0 || n > 120 {
			return httpx.Invalid(map[string]string{"name": "required, at most 120 characters"})
		}
		vis, team := cur.Visibility, cur.TeamID
		if in.Visibility != nil {
			vis = *in.Visibility
		}
		if in.TeamID.Set {
			team = in.TeamID.Val
		}
		if vis != "team" {
			team = nil
		}
		if vis != cur.Visibility || !sameID(team, cur.TeamID) {
			if err := s.checkShare(r.Context(), p, vis, team); err != nil {
				return err
			}
		}
		body := cur.Body
		if k.table == "dashboards" {
			if in.Widgets != nil {
				if err := validateWidgets(*in.Widgets); err != nil {
					return err
				}
				body, _ = json.Marshal(*in.Widgets)
			}
		} else if in.Query != nil {
			in.Query.Mode = "rows"
			if f := in.Query.validate(); len(f) > 0 {
				return httpx.Invalid(f)
			}
			body, _ = json.Marshal(in.Query)
		}
		if body == nil {
			if k.table == "dashboards" {
				body = []byte("[]")
			} else {
				return httpx.Invalid(map[string]string{"query": "required"})
			}
		}
		verBump := ""
		if k.table == "dashboards" {
			verBump = ", version = x.version + 1"
		}
		tx, err := s.pool.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if create {
			_, err = tx.Exec(r.Context(), `INSERT INTO `+k.table+` (id, workspace_id, owner_id, name, `+k.bodyCol+`, visibility, team_id)
				VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, p.WorkspaceID, p.UserID, name, body, vis, team)
		} else {
			_, err = tx.Exec(r.Context(), `UPDATE `+k.table+` x SET name=$3, `+k.bodyCol+`=$4, visibility=$5, team_id=$6, updated_at=now()`+verBump+
				` WHERE x.workspace_id=$1 AND x.id=$2`, p.WorkspaceID, id, name, body, vis, team)
		}
		if err != nil {
			return err
		}
		action := k.label + ".saved"
		if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: k.label, EntityID: &id,
			Data: map[string]any{"name": name, "visibility": vis}}); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		it, err := s.getShared(r.Context(), k, p, id)
		if err != nil {
			return err
		}
		status := 200
		if create {
			status = 201
		}
		httpx.WriteJSON(w, status, it)
		return nil
	}
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Server) getSharedHandler(k sharedKind) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathUUID(r, "id")
		if err != nil {
			return err
		}
		it, err := s.getShared(r.Context(), k, p, id)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, 200, it)
		return nil
	}
}

func (s *Server) deleteShared(k sharedKind) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathUUID(r, "id")
		if err != nil {
			return err
		}
		it, err := s.getShared(r.Context(), k, p, id)
		if err != nil {
			return err
		}
		if it.OwnerID != p.UserID && !p.IsAdmin() {
			return httpx.Forbidden("only the owner can delete this " + k.label)
		}
		tx, err := s.pool.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if _, err := tx.Exec(r.Context(), `DELETE FROM `+k.table+` WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id); err != nil {
			return err
		}
		if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: k.label + ".deleted", EntityType: k.label, EntityID: &id,
			Data: map[string]any{"name": it.Name}}); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// setHome stores the dashboard a user lands on (null clears it).
func (s *Server) setHome(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		ID *uuid.UUID `json:"dashboard_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.ID != nil {
		if _, err := s.getShared(r.Context(), dashKind, p, *in.ID); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET home_dashboard_id=$3 WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, p.UserID, in.ID); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"home_id": in.ID})
	return nil
}
