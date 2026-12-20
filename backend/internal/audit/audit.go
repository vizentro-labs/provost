// Package audit writes the append-only audit log. Writes happen inside the
// caller's transaction so a change and its audit record commit atomically.
package audit

import (
	"context"
	"encoding/json"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type Entry struct {
	Action     string
	EntityType string
	EntityID   *uuid.UUID
	Data       any
}

// Record inserts an audit row attributed to p (nil p = system action).
func Record(ctx context.Context, q db.Querier, workspaceID uuid.UUID, p *auth.Principal, e Entry) error {
	data := json.RawMessage(`{}`)
	if e.Data != nil {
		b, err := json.Marshal(e.Data)
		if err != nil {
			return err
		}
		data = b
	}
	var actor, token *uuid.UUID
	var reqID *string
	var ip *netip.Addr
	if p != nil {
		if p.UserID != uuid.Nil { // none for work the system does in a workspace, such as asset sync
			actor = &p.UserID
		}
		if p.TokenID != uuid.Nil {
			token = &p.TokenID
		}
		if p.RequestID != "" {
			reqID = &p.RequestID
		}
		if a, err := netip.ParseAddr(p.IP); err == nil {
			ip = &a
		}
	}
	_, err := q.Exec(ctx, `
		INSERT INTO audit_log (id, workspace_id, actor_id, token_id, action, entity_type, entity_id, request_id, ip, data)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		uuid.Must(uuid.NewV7()), workspaceID, actor, token, e.Action, e.EntityType, e.EntityID, reqID, ip, data)
	return err
}

type Row struct {
	ID         uuid.UUID       `json:"id"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	TokenID    *uuid.UUID      `json:"token_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id"`
	RequestID  *string         `json:"request_id"`
	IP         *string         `json:"ip"`
	Data       json.RawMessage `json:"data"`
	CreatedAt  time.Time       `json:"created_at"`
}

type Filter struct {
	Action, EntityType string
	EntityID, ActorID  *uuid.UUID
	Since, Until       *time.Time
	Cursor             *uuid.UUID
	Limit              int
}

func List(ctx context.Context, q db.Querier, ws uuid.UUID, f Filter) (httpx.Page[Row], error) {
	sql := `SELECT id, actor_id, token_id, action, entity_type, entity_id, request_id, host(ip), data, created_at
	        FROM audit_log WHERE workspace_id = $1`
	args := []any{ws}
	add := func(cond string, v any) {
		args = append(args, v)
		sql += " AND " + cond + "$" + itoa(len(args))
	}
	if f.Action != "" {
		add("action = ", f.Action)
	}
	if f.EntityType != "" {
		add("entity_type = ", f.EntityType)
	}
	if f.EntityID != nil {
		add("entity_id = ", *f.EntityID)
	}
	if f.ActorID != nil {
		add("actor_id = ", *f.ActorID)
	}
	if f.Since != nil {
		add("created_at >= ", *f.Since)
	}
	if f.Until != nil {
		add("created_at < ", *f.Until)
	}
	if f.Cursor != nil {
		add("id < ", *f.Cursor)
	}
	args = append(args, f.Limit+1)
	sql += " ORDER BY id DESC LIMIT $" + itoa(len(args))

	rows, err := q.Query(ctx, sql, append([]any{db.PlanEachTime}, args...)...)
	if err != nil {
		return httpx.Page[Row]{}, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.ID, &r.ActorID, &r.TokenID, &r.Action, &r.EntityType, &r.EntityID, &r.RequestID, &r.IP, &r.Data, &r.CreatedAt); err != nil {
			return httpx.Page[Row]{}, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return httpx.Page[Row]{}, err
	}
	page := httpx.Page[Row]{Data: out}
	if len(out) > f.Limit {
		page.Data = out[:f.Limit]
		page.NextCursor = out[f.Limit-1].ID.String()
	}
	return page, nil
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// ListAfter returns up to f.Limit rows with id > f.Cursor in ascending (oldest
// first) order, for exports. UUIDv7 ids sort by creation time.
func ListAfter(ctx context.Context, q db.Querier, ws uuid.UUID, f Filter) ([]Row, error) {
	sql := `SELECT id, actor_id, token_id, action, entity_type, entity_id, request_id, host(ip), data, created_at
	        FROM audit_log WHERE workspace_id = $1`
	args := []any{ws}
	add := func(cond string, v any) {
		args = append(args, v)
		sql += " AND " + cond + "$" + itoa(len(args))
	}
	if f.Action != "" {
		add("action = ", f.Action)
	}
	if f.EntityType != "" {
		add("entity_type = ", f.EntityType)
	}
	if f.Since != nil {
		add("created_at >= ", *f.Since)
	}
	if f.Until != nil {
		add("created_at < ", *f.Until)
	}
	if f.Cursor != nil {
		add("id > ", *f.Cursor)
	}
	args = append(args, f.Limit)
	sql += " ORDER BY id ASC LIMIT $" + itoa(len(args))
	rows, err := q.Query(ctx, sql, append([]any{db.PlanEachTime}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.ID, &r.ActorID, &r.TokenID, &r.Action, &r.EntityType, &r.EntityID, &r.RequestID, &r.IP, &r.Data, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
