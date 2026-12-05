// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type roleDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	BaseRole    string    `json:"base_role"`
	Scopes      []string  `json:"scopes"`
	Users       int       `json:"user_count"`
	CreatedAt   time.Time `json:"created_at"`
}

const roleCols = `r.id, r.name, r.description, r.base_role, r.scopes, r.created_at,
	(SELECT count(*) FROM users u WHERE u.custom_role_id = r.id)`

func scanRole(r pgx.Row) (*roleDTO, error) {
	var d roleDTO
	err := r.Scan(&d.ID, &d.Name, &d.Description, &d.BaseRole, &d.Scopes, &d.CreatedAt, &d.Users)
	return &d, err
}

// checkRoleScopes validates a custom role's scopes against its base role.
func checkRoleScopes(base string, scopes []string, f map[string]string) {
	if len(scopes) == 0 {
		f["scopes"] = "at least one scope is required"
		return
	}
	allowed := auth.CustomRoleScopes(base)
	for _, sc := range scopes {
		if !slices.Contains(allowed, sc) {
			f["scopes"] = "not allowed for a " + base + "-based role: " + sc + " (allowed: " + strings.Join(allowed, ", ") + ")"
			return
		}
	}
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+roleCols+` FROM custom_roles r WHERE r.workspace_id=$1 ORDER BY r.name`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*roleDTO{}
	for rows.Next() {
		d, err := scanRole(rows)
		if err != nil {
			return err
		}
		out = append(out, d)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out, "built_in": []map[string]any{
		{"name": "admin", "scopes": []string{"admin"}},
		{"name": "agent", "scopes": auth.EffectiveScopes("agent", nil)},
		{"name": "requester", "scopes": auth.EffectiveScopes("requester", nil)},
	}})
	return rows.Err()
}

func (s *Server) getRole(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	d, err := scanRole(s.pool.QueryRow(r.Context(), `SELECT `+roleCols+` FROM custom_roles r WHERE r.workspace_id=$1 AND r.id=$2`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows {
		return httpx.NotFound("role")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		BaseRole    string   `json:"base_role"`
		Scopes      []string `json:"scopes"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	if len(in.Description) > 500 {
		f["description"] = "at most 500 characters"
	}
	if in.BaseRole == "" {
		in.BaseRole = "agent"
	}
	if in.BaseRole != "agent" && in.BaseRole != "requester" {
		f["base_role"] = "must be agent or requester (decides which tickets the role can see)"
	} else {
		checkRoleScopes(in.BaseRole, in.Scopes, f)
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	id := uuid.Must(uuid.NewV7())
	var d *roleDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `INSERT INTO custom_roles (id, workspace_id, name, description, base_role, scopes) VALUES ($1,$2,$3,$4,$5,$6)`,
			id, p.WorkspaceID, in.Name, in.Description, in.BaseRole, in.Scopes); err != nil {
			return err
		}
		var err error
		if d, err = scanRole(tx.QueryRow(r.Context(), `SELECT `+roleCols+` FROM custom_roles r WHERE r.id=$1`, id)); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "role.created", EntityType: "role", EntityID: &id,
			Data: map[string]any{"name": d.Name, "base_role": d.BaseRole, "scopes": d.Scopes}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, d)
	return nil
}

func (s *Server) patchRole(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		Scopes      *[]string `json:"scopes"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var d *roleDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := scanRole(tx.QueryRow(r.Context(), `SELECT `+roleCols+` FROM custom_roles r WHERE r.workspace_id=$1 AND r.id=$2 FOR UPDATE OF r`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("role")
		}
		if err != nil {
			return err
		}
		f := map[string]string{}
		if in.Name != nil {
			if n := strings.TrimSpace(*in.Name); n == "" || len(n) > 100 {
				f["name"] = "required, at most 100 characters"
			} else {
				cur.Name = n
			}
		}
		if in.Description != nil {
			if len(*in.Description) > 500 {
				f["description"] = "at most 500 characters"
			}
			cur.Description = *in.Description
		}
		if in.Scopes != nil {
			cur.Scopes = *in.Scopes
		}
		checkRoleScopes(cur.BaseRole, cur.Scopes, f)
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if _, err := tx.Exec(r.Context(), `UPDATE custom_roles SET name=$3, description=$4, scopes=$5, updated_at=now() WHERE workspace_id=$1 AND id=$2`,
			p.WorkspaceID, id, cur.Name, cur.Description, cur.Scopes); err != nil {
			return err
		}
		d = cur
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "role.updated", EntityType: "role", EntityID: &id,
			Data: map[string]any{"name": cur.Name, "scopes": cur.Scopes, "affected_users": cur.Users}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll() // scope changes apply on the next request here (within 15 s on other replicas)
	httpx.WriteJSON(w, 200, d)
	return nil
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1 AND custom_role_id=$2`, p.WorkspaceID, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return httpx.Conflict("role_in_use", "reassign the users holding this role first")
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM custom_roles WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("role")
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "role.deleted", EntityType: "role", EntityID: &id})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
