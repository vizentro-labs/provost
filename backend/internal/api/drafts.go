package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Draft tickets: a half-filled form a person can come back to. Private to the owner, capped, and
// kept out of the ticket tables entirely (no number, no routing, no SLA) until it is sent.

const maxOwnedDrafts = 25

type draftDTO struct {
	ID        uuid.UUID       `json:"id"`
	Form      string          `json:"form"`
	Title     string          `json:"title"`
	Data      json.RawMessage `json:"data"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type draftInput struct {
	Form  *string         `json:"form"`
	Title *string         `json:"title"`
	Data  json.RawMessage `json:"data"`
}

func (s *Server) listDrafts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT id, form, title, data, updated_at FROM ticket_drafts
		WHERE workspace_id = $1 AND owner_id = $2 ORDER BY updated_at DESC LIMIT $3`, p.WorkspaceID, p.UserID, maxOwnedDrafts)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []draftDTO{}
	for rows.Next() {
		var d draftDTO
		if err := rows.Scan(&d.ID, &d.Form, &d.Title, &d.Data, &d.UpdatedAt); err != nil {
			return err
		}
		out = append(out, d)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) saveDraft(create bool) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in draftInput
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		cur := draftDTO{Data: json.RawMessage(`{}`)}
		id := uuid.New()
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
			if err = s.pool.QueryRow(ctx, `SELECT form, title, data FROM ticket_drafts WHERE workspace_id=$1 AND owner_id=$2 AND id=$3`,
				p.WorkspaceID, p.UserID, id).Scan(&cur.Form, &cur.Title, &cur.Data); err != nil {
				return httpx.NotFound("draft")
			}
		} else {
			var n int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ticket_drafts WHERE workspace_id=$1 AND owner_id=$2`, p.WorkspaceID, p.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= maxOwnedDrafts {
				return httpx.NewError(http.StatusUnprocessableEntity, "limit_reached", fmt.Sprintf("you can keep at most %d drafts; send or delete one first", maxOwnedDrafts))
			}
		}
		form, title, data := cur.Form, cur.Title, cur.Data
		if in.Form != nil {
			form = strings.TrimSpace(*in.Form)
		}
		if in.Title != nil {
			title = strings.TrimSpace(*in.Title)
		}
		if in.Data != nil {
			data = in.Data
		}
		f := map[string]string{}
		if n := len(form); n == 0 || n > 120 {
			f["form"] = "required, at most 120 characters"
		}
		if len([]rune(title)) > 300 {
			f["title"] = "at most 300 characters"
		}
		var obj map[string]json.RawMessage
		if len(data) > 60*1024 || json.Unmarshal(data, &obj) != nil || obj == nil {
			f["data"] = "must be a JSON object of at most 60 KB"
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		var err error
		if create {
			_, err = s.pool.Exec(ctx, `INSERT INTO ticket_drafts (id, workspace_id, owner_id, form, title, data) VALUES ($1,$2,$3,$4,$5,$6)`,
				id, p.WorkspaceID, p.UserID, form, title, data)
		} else {
			_, err = s.pool.Exec(ctx, `UPDATE ticket_drafts SET form=$4, title=$5, data=$6, updated_at=now() WHERE workspace_id=$1 AND owner_id=$2 AND id=$3`,
				p.WorkspaceID, p.UserID, id, form, title, data)
		}
		if err != nil {
			return err
		}
		out := draftDTO{ID: id, Form: form, Title: title, Data: data, UpdatedAt: time.Now()}
		if create {
			httpx.WriteJSON(w, 201, out)
		} else {
			httpx.WriteJSON(w, 200, out)
		}
		return nil
	}
}

func (s *Server) deleteDraft(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM ticket_drafts WHERE workspace_id=$1 AND owner_id=$2 AND id=$3`, p.WorkspaceID, p.UserID, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// findPeople is the small directory end users use to say who a ticket is for. It is gated by the
// workspace switch, needs three characters, returns at most eight active people and only name and email.
func (s *Server) findPeople(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := []map[string]any{}
	if len([]rune(q)) < 3 {
		httpx.WriteJSON(w, 200, map[string]any{"data": out})
		return nil
	}
	if p.IsRequester() {
		var allowed bool
		if err := s.pool.QueryRow(r.Context(), `SELECT requesters_submit_for_others FROM workspaces WHERE id=$1`, p.WorkspaceID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return httpx.Forbidden("your service desk does not allow raising tickets for other people")
		}
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	rows, err := s.pool.Query(r.Context(), `SELECT id, name, email FROM users
		WHERE workspace_id = $1 AND active AND kind = 'human' AND id <> $2 AND (name ILIKE $3 OR name ILIKE $4 OR email ILIKE $3)
		ORDER BY lower(name), email LIMIT 8`, p.WorkspaceID, p.UserID, esc+"%", "% "+esc+"%")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var name, email string
		if err := rows.Scan(&id, &name, &email); err != nil {
			return err
		}
		out = append(out, map[string]any{"id": id, "name": name, "email": email})
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}
