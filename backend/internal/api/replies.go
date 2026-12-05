package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Canned replies: saved text staff can drop into a comment. Shared like saved views (only me, a team, everyone).
// The text is stored as written; the console fills in a closed set of placeholders when it is inserted.

const maxOwnedReplies = 50

type replyDTO struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Body       string     `json:"body"`
	Visibility string     `json:"visibility"`
	TeamID     *uuid.UUID `json:"team_id"`
	TeamName   *string    `json:"team_name"`
	OwnerID    uuid.UUID  `json:"owner_id"`
	Mine       bool       `json:"mine"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

type replyInput struct {
	Name       *string              `json:"name"`
	Body       *string              `json:"body"`
	Visibility *string              `json:"visibility"`
	TeamID     httpx.Opt[uuid.UUID] `json:"team_id"`
}

const replyCols = `r.id, r.name, r.body, r.visibility, r.team_id, tm.name, r.owner_id, r.updated_at`
const replyJoin = ` FROM canned_replies r LEFT JOIN teams tm ON tm.workspace_id = r.workspace_id AND tm.id = r.team_id `

func (s *Server) listReplies(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("saved replies are for staff")
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+replyCols+replyJoin+`
		WHERE r.workspace_id = $1 AND (r.owner_id = $2 OR r.visibility = 'workspace'
		   OR (r.visibility = 'team' AND r.team_id IN (SELECT team_id FROM team_members WHERE user_id = $2)))
		ORDER BY lower(r.name) LIMIT 300`, p.WorkspaceID, p.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []replyDTO{}
	for rows.Next() {
		var x replyDTO
		if err := rows.Scan(&x.ID, &x.Name, &x.Body, &x.Visibility, &x.TeamID, &x.TeamName, &x.OwnerID, &x.UpdatedAt); err != nil {
			return err
		}
		x.Mine = x.OwnerID == p.UserID
		out = append(out, x)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) saveReply(create bool) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if p.IsRequester() {
			return httpx.Forbidden("saved replies are for staff")
		}
		var in replyInput
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		cur := replyDTO{Visibility: "private"}
		id := uuid.New()
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
			err = s.pool.QueryRow(ctx, `SELECT `+replyCols+replyJoin+`WHERE r.workspace_id = $1 AND r.id = $2`, p.WorkspaceID, id).
				Scan(&cur.ID, &cur.Name, &cur.Body, &cur.Visibility, &cur.TeamID, &cur.TeamName, &cur.OwnerID, &cur.UpdatedAt)
			if err != nil {
				return httpx.NotFound("reply")
			}
			if cur.OwnerID != p.UserID && !p.IsAdmin() {
				return httpx.Forbidden("only the owner can change this reply")
			}
		} else {
			var n int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM canned_replies WHERE workspace_id=$1 AND owner_id=$2`, p.WorkspaceID, p.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= maxOwnedReplies {
				return httpx.NewError(http.StatusUnprocessableEntity, "limit_reached", fmt.Sprintf("you can keep at most %d saved replies; delete one first", maxOwnedReplies))
			}
		}
		name, body, vis, team := cur.Name, cur.Body, cur.Visibility, cur.TeamID
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Body != nil {
			body = strings.TrimSpace(*in.Body)
		}
		if in.Visibility != nil {
			vis = *in.Visibility
		}
		if in.TeamID.Set {
			team = in.TeamID.Val
		}
		if vis != "team" {
			team = nil
		}
		f := map[string]string{}
		if n := len([]rune(name)); n == 0 || n > 120 {
			f["name"] = "required, at most 120 characters"
		}
		if n := len([]rune(body)); n == 0 || n > 5000 {
			f["body"] = "required, at most 5000 characters"
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if create || vis != cur.Visibility || !sameID(team, cur.TeamID) {
			if err := s.checkShare(ctx, p, vis, team); err != nil {
				return err
			}
		}
		var err error
		if create {
			_, err = s.pool.Exec(ctx, `INSERT INTO canned_replies (id, workspace_id, owner_id, name, body, visibility, team_id) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				id, p.WorkspaceID, p.UserID, name, body, vis, team)
		} else {
			_, err = s.pool.Exec(ctx, `UPDATE canned_replies SET name=$3, body=$4, visibility=$5, team_id=$6, updated_at=now() WHERE workspace_id=$1 AND id=$2`,
				p.WorkspaceID, id, name, body, vis, team)
		}
		if err != nil {
			return err
		}
		out := replyDTO{ID: id, Name: name, Body: body, Visibility: vis, TeamID: team, OwnerID: p.UserID, Mine: true, UpdatedAt: time.Now()}
		status := 200
		if create {
			status = 201
		}
		httpx.WriteJSON(w, status, out)
		return nil
	}
}

func (s *Server) deleteReply(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var owner uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT owner_id FROM canned_replies WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id).Scan(&owner); err != nil {
		return httpx.NotFound("reply")
	}
	if owner != p.UserID && !p.IsAdmin() {
		return httpx.Forbidden("only the owner can delete this reply")
	}
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM canned_replies WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
