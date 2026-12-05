// Package cmdb manages configuration items and their dependency graph.
package cmdb

import (
	"context"
	"encoding/json"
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
)

type CI struct {
	ID          uuid.UUID       `json:"id"`
	Class       string          `json:"class"`
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	OwnerTeamID *uuid.UUID      `json:"owner_team_id"`
	Attributes  json.RawMessage `json:"attributes"`
	Custom      json.RawMessage `json:"custom"`
	Version     int             `json:"version"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

const cols = `id, class, name, status, owner_team_id, attributes, custom, version, created_at, updated_at`

func scan(r pgx.Row) (*CI, error) {
	var c CI
	err := r.Scan(&c.ID, &c.Class, &c.Name, &c.Status, &c.OwnerTeamID, &c.Attributes, &c.Custom, &c.Version, &c.CreatedAt, &c.UpdatedAt)
	return &c, err
}

type Service struct{ pool *pgxpool.Pool }

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

var statuses = map[string]bool{"planned": true, "active": true, "maintenance": true, "retired": true}

type CreateInput struct {
	Class       string          `json:"class"`
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	OwnerTeamID *uuid.UUID      `json:"owner_team_id"`
	Attributes  json.RawMessage `json:"attributes"`
	Custom      json.RawMessage `json:"custom"`
	DryRun      bool            `json:"-"`
}

func validObject(b json.RawMessage) bool {
	var m map[string]json.RawMessage
	return len(b) <= 256*1024 && json.Unmarshal(b, &m) == nil && m != nil
}

func (s *Service) Create(ctx context.Context, p *auth.Principal, in CreateInput) (*CI, error) {
	f := map[string]string{}
	in.Class, in.Name = strings.TrimSpace(in.Class), strings.TrimSpace(in.Name)
	if in.Class == "" || len(in.Class) > 64 {
		f["class"] = "required, at most 64 characters"
	}
	if in.Name == "" || len(in.Name) > 200 {
		f["name"] = "required, at most 200 characters"
	}
	if in.Status == "" {
		in.Status = "active"
	}
	if !statuses[in.Status] {
		f["status"] = "must be planned, active, maintenance or retired"
	}
	if in.Attributes == nil {
		in.Attributes = json.RawMessage(`{}`)
	} else if !validObject(in.Attributes) {
		f["attributes"] = "must be a JSON object under 256 KiB"
	}
	if len(f) > 0 {
		return nil, httpx.Invalid(f)
	}
	defs, err := fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ci")
	if err != nil {
		return nil, err
	}
	res, err := fields.Merge(defs, in.Class, true, true, nil, in.Custom)
	if err != nil {
		return nil, httpx.Invalid(map[string]string{"custom": "must be a JSON object"})
	}
	if err := fields.Check(ctx, s.pool, p.WorkspaceID, res); err != nil {
		return nil, err
	}
	if in.DryRun {
		return &CI{Class: in.Class, Name: in.Name, Status: in.Status, Attributes: in.Attributes, Custom: res.Merged}, nil
	}
	var out *CI
	err = db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		c, err := scan(tx.QueryRow(ctx, `
			INSERT INTO cis (id, workspace_id, class, name, status, owner_team_id, attributes, custom)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+cols,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, in.Class, in.Name, in.Status, in.OwnerTeamID, in.Attributes, string(res.Merged)))
		if err != nil {
			return err
		}
		out = c
		return s.record(ctx, tx, p, c, "ci.created")
	})
	return out, err
}

func (s *Service) recordChanges(ctx context.Context, tx pgx.Tx, p *auth.Principal, c *CI, typ string, ch map[string]fields.Change) error {
	if len(ch) == 0 {
		return s.record(ctx, tx, p, c, typ)
	}
	if err := audit.Record(ctx, tx, p.WorkspaceID, p, audit.Entry{Action: typ, EntityType: "ci", EntityID: &c.ID,
		Data: map[string]any{"class": c.Class, "name": c.Name, "status": c.Status, "changes": ch}}); err != nil {
		return err
	}
	return events.Emit(ctx, tx, p.WorkspaceID, typ, "ci", c.ID, c)
}

func (s *Service) record(ctx context.Context, tx pgx.Tx, p *auth.Principal, c *CI, typ string) error {
	if err := audit.Record(ctx, tx, p.WorkspaceID, p, audit.Entry{Action: typ, EntityType: "ci", EntityID: &c.ID,
		Data: map[string]any{"class": c.Class, "name": c.Name, "status": c.Status}}); err != nil {
		return err
	}
	return events.Emit(ctx, tx, p.WorkspaceID, typ, "ci", c.ID, c)
}

func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID) (*CI, error) {
	c, err := scan(s.pool.QueryRow(ctx, `SELECT `+cols+` FROM cis WHERE workspace_id = $1 AND id = $2`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows {
		return nil, httpx.NotFound("configuration item")
	}
	return c, err
}

type ListFilter struct {
	Class, Status, Q string
	Attr             json.RawMessage   // jsonb containment filter
	CustomRaw        map[string]string // ?cf.<key>=<value>
	Cursor           *uuid.UUID
	Limit            int
}

func (s *Service) List(ctx context.Context, p *auth.Principal, f ListFilter) (httpx.Page[*CI], error) {
	var customObj json.RawMessage
	if len(f.CustomRaw) > 0 {
		defs, err := fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ci")
		if err != nil {
			return httpx.Page[*CI]{}, err
		}
		if customObj, err = fields.FilterObject(defs, true, f.CustomRaw); err != nil {
			return httpx.Page[*CI]{}, httpx.BadRequest(err.Error())
		}
	}
	sql := `SELECT ` + cols + ` FROM cis WHERE workspace_id = $1`
	args := []any{p.WorkspaceID}
	add := func(cond string, v any) {
		args = append(args, v)
		sql += " AND " + strings.ReplaceAll(cond, "?", "$"+itoa(len(args)))
	}
	if f.Class != "" {
		add("class = ?", f.Class)
	}
	if f.Status != "" {
		add("status = ?", f.Status)
	}
	if f.Attr != nil {
		add("attributes @> ?::jsonb", string(f.Attr))
	}
	if customObj != nil {
		add("custom @> ?::jsonb", string(customObj))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		args = append(args, q, "%"+esc+"%")
		sql += " AND (tsv @@ websearch_to_tsquery('simple', $" + itoa(len(args)-1) + ") OR name ILIKE $" + itoa(len(args)) + ")"
	}
	if f.Cursor != nil {
		add("id < ?", *f.Cursor)
	}
	args = append(args, f.Limit+1)
	sql += " ORDER BY id DESC LIMIT $" + itoa(len(args))
	rows, err := s.pool.Query(ctx, sql, append([]any{db.PlanEachTime}, args...)...)
	if err != nil {
		return httpx.Page[*CI]{}, err
	}
	defer rows.Close()
	out := []*CI{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return httpx.Page[*CI]{}, err
		}
		out = append(out, c)
	}
	page := httpx.Page[*CI]{Data: out}
	if len(out) > f.Limit {
		page.Data = out[:f.Limit]
		page.NextCursor = out[f.Limit-1].ID.String()
	}
	return page, rows.Err()
}

type PatchInput struct {
	Name        *string              `json:"name"`
	Status      *string              `json:"status"`
	OwnerTeamID httpx.Opt[uuid.UUID] `json:"owner_team_id"`
	Attributes  *json.RawMessage     `json:"attributes"`
	Custom      *json.RawMessage     `json:"custom"` // merge patch; null removes a key
}

func (s *Service) Update(ctx context.Context, p *auth.Principal, id uuid.UUID, in PatchInput, ifMatch int) (*CI, error) {
	f := map[string]string{}
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
		if *in.Name == "" || len(*in.Name) > 200 {
			f["name"] = "required, at most 200 characters"
		}
	}
	if in.Status != nil && !statuses[*in.Status] {
		f["status"] = "must be planned, active, maintenance or retired"
	}
	if in.Attributes != nil && !validObject(*in.Attributes) {
		f["attributes"] = "must be a JSON object under 256 KiB"
	}
	if len(f) > 0 {
		return nil, httpx.Invalid(f)
	}
	var out *CI
	var customChanges map[string]fields.Change
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		cur, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM cis WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("configuration item")
		}
		if err != nil {
			return err
		}
		if ifMatch > 0 && ifMatch != cur.Version {
			return httpx.NewError(412, "version_mismatch", "the item was modified since you read it; refetch and retry")
		}
		if in.Name != nil {
			cur.Name = *in.Name
		}
		if in.Status != nil {
			cur.Status = *in.Status
		}
		if in.OwnerTeamID.Set {
			cur.OwnerTeamID = in.OwnerTeamID.Val
		}
		if in.Attributes != nil {
			cur.Attributes = *in.Attributes
		}
		if in.Custom != nil {
			defs, err := fields.LoadAll(ctx, tx, p.WorkspaceID, "ci")
			if err != nil {
				return err
			}
			res, err := fields.Merge(defs, cur.Class, true, false, cur.Custom, *in.Custom)
			if err != nil {
				return httpx.Invalid(map[string]string{"custom": "must be a JSON object"})
			}
			if err := fields.Check(ctx, tx, p.WorkspaceID, res); err != nil {
				return err
			}
			cur.Custom = res.Merged
			customChanges = res.Changes
		}
		c, err := scan(tx.QueryRow(ctx, `
			UPDATE cis SET name=$3, status=$4, owner_team_id=$5, attributes=$6, custom=$7, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 RETURNING `+cols,
			p.WorkspaceID, id, cur.Name, cur.Status, cur.OwnerTeamID, cur.Attributes, string(cur.Custom)))
		if err != nil {
			return err
		}
		out = c
		return s.recordChanges(ctx, tx, p, c, "ci.updated", customChanges)
	})
	return out, err
}

func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID) error {
	return db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		c, err := scan(tx.QueryRow(ctx, `DELETE FROM cis WHERE workspace_id = $1 AND id = $2 RETURNING `+cols, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("configuration item")
		}
		if err != nil {
			return err
		}
		return s.record(ctx, tx, p, c, "ci.deleted")
	})
}

// ------------------------------------------------------------ relationships

type Relationship struct {
	ID     uuid.UUID `json:"id"`
	FromCI uuid.UUID `json:"from_ci"`
	ToCI   uuid.UUID `json:"to_ci"`
	Type   string    `json:"type"`
}

func (s *Service) AddRelationship(ctx context.Context, p *auth.Principal, from, to uuid.UUID, typ string) (*Relationship, error) {
	if typ == "" {
		typ = "depends_on"
	}
	if len(typ) > 64 {
		return nil, httpx.Invalid(map[string]string{"type": "at most 64 characters"})
	}
	if from == to {
		return nil, httpx.Invalid(map[string]string{"to_ci": "a configuration item cannot relate to itself"})
	}
	r := &Relationship{ID: uuid.Must(uuid.NewV7()), FromCI: from, ToCI: to, Type: typ}
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO ci_relationships (id, workspace_id, from_ci, to_ci, type) VALUES ($1,$2,$3,$4,$5)`,
			r.ID, p.WorkspaceID, from, to, typ); err != nil {
			return err
		}
		return audit.Record(ctx, tx, p.WorkspaceID, p, audit.Entry{Action: "ci.related", EntityType: "ci", EntityID: &from,
			Data: map[string]any{"to": to, "type": typ}})
	})
	return r, err
}

func (s *Service) RemoveRelationship(ctx context.Context, p *auth.Principal, id uuid.UUID) error {
	return db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var from, to uuid.UUID
		err := tx.QueryRow(ctx, `DELETE FROM ci_relationships WHERE workspace_id = $1 AND id = $2 RETURNING from_ci, to_ci`,
			p.WorkspaceID, id).Scan(&from, &to)
		if err == pgx.ErrNoRows {
			return httpx.NotFound("relationship")
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, p.WorkspaceID, p, audit.Entry{Action: "ci.unrelated", EntityType: "ci", EntityID: &from,
			Data: map[string]any{"to": to}})
	})
}

type GraphNode struct {
	CI    `json:",inline"`
	Depth int `json:"depth"`
}

type Graph struct {
	Root  uuid.UUID      `json:"root"`
	Nodes []GraphNode    `json:"nodes"`
	Edges []Relationship `json:"edges"`
}

// Impact walks the dependency graph from a CI with a recursive CTE.
//
//	direction "downstream": what this CI depends on        (follows from -> to)
//	direction "upstream":   what depends on this CI, i.e.   (follows to -> from)
//	                        the blast radius if it fails.
//
// Depth is bounded and cycles are cut, so it is safe on arbitrary graphs.
func (s *Service) Impact(ctx context.Context, p *auth.Principal, id uuid.UUID, direction string, depth int) (*Graph, error) {
	if _, err := s.Get(ctx, p, id); err != nil {
		return nil, err
	}
	fromCol, toCol := "from_ci", "to_ci"
	if direction == "upstream" {
		fromCol, toCol = "to_ci", "from_ci"
	}
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE walk(ci_id, depth, path) AS (
			SELECT $2::uuid, 0, ARRAY[$2::uuid]
			UNION ALL
			SELECT r.`+toCol+`, w.depth + 1, w.path || r.`+toCol+`
			FROM walk w
			JOIN ci_relationships r ON r.`+fromCol+` = w.ci_id AND r.workspace_id = $1
			WHERE w.depth < $3 AND NOT r.`+toCol+` = ANY(w.path)
		), nearest AS (
			SELECT ci_id, min(depth) AS depth FROM walk GROUP BY ci_id
		)
		SELECT c.id, c.class, c.name, c.status, c.owner_team_id, c.attributes, c.custom, c.version, c.created_at, c.updated_at, n.depth
		FROM nearest n JOIN cis c ON c.id = n.ci_id AND c.workspace_id = $1
		ORDER BY n.depth, c.name`, p.WorkspaceID, id, depth)
	if err != nil {
		return nil, err
	}
	g := &Graph{Root: id, Nodes: []GraphNode{}, Edges: []Relationship{}}
	ids := []uuid.UUID{}
	for rows.Next() {
		var n GraphNode
		if err := rows.Scan(&n.ID, &n.Class, &n.Name, &n.Status, &n.OwnerTeamID, &n.Attributes, &n.Custom, &n.Version, &n.CreatedAt, &n.UpdatedAt, &n.Depth); err != nil {
			rows.Close()
			return nil, err
		}
		g.Nodes = append(g.Nodes, n)
		ids = append(ids, n.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	erows, err := s.pool.Query(ctx, `
		SELECT id, from_ci, to_ci, type FROM ci_relationships
		WHERE workspace_id = $1 AND from_ci = ANY($2) AND to_ci = ANY($2)`, p.WorkspaceID, ids)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		var r Relationship
		if err := erows.Scan(&r.ID, &r.FromCI, &r.ToCI, &r.Type); err != nil {
			return nil, err
		}
		g.Edges = append(g.Edges, r)
	}
	return g, erows.Err()
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
