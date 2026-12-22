package api

import (
	"context"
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

// ------------------------------------------------------------------ workspace

type workspaceDTO struct {
	ID              uuid.UUID       `json:"id"`
	Slug            string          `json:"slug"`
	Name            string          `json:"name"`
	SSOEnforcement  string          `json:"sso_enforcement"`
	Inbound         inboundSettings `json:"inbound_email"`
	ChangeApproval  bool            `json:"change_approval_required"`
	DefaultTeamID   *uuid.UUID      `json:"default_team_id"`
	SubmitForOthers bool            `json:"requesters_submit_for_others"`
}

// inboundSettings are the workspace's email-to-ticket settings (see inboundEmail).
type inboundSettings struct {
	Enabled     bool   `json:"enabled"`
	AutoCreate  bool   `json:"auto_create_users"`
	RequireAuth bool   `json:"require_sender_auth"`
	DefaultKind string `json:"default_kind"`
}

const workspaceCols = `id, slug, name, sso_enforcement, inbound_email_enabled, inbound_auto_create, inbound_require_auth, inbound_default_kind, change_approval_required, default_team_id, requesters_submit_for_others`

func (d *workspaceDTO) scan(r pgx.Row) error {
	return r.Scan(&d.ID, &d.Slug, &d.Name, &d.SSOEnforcement, &d.Inbound.Enabled, &d.Inbound.AutoCreate, &d.Inbound.RequireAuth, &d.Inbound.DefaultKind, &d.ChangeApproval, &d.DefaultTeamID, &d.SubmitForOthers)
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var d workspaceDTO
	if err := d.scan(s.pool.QueryRow(r.Context(), `SELECT `+workspaceCols+` FROM workspaces WHERE id=$1`, p.WorkspaceID)); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

// patchWorkspace changes the workspace name and SSO enforcement. Enforcement is
// guarded against locking everyone out: it needs an active SSO provider, and
// "all" cannot be set from a human's own personal access token (which it would
// immediately kill).
func (s *Server) patchWorkspace(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name            *string              `json:"name"`
		SSOEnforcement  *string              `json:"sso_enforcement"`
		ChangeApproval  *bool                `json:"change_approval_required"`
		SubmitForOthers *bool                `json:"requesters_submit_for_others"`
		DefaultTeamID   httpx.Opt[uuid.UUID] `json:"default_team_id"`
		Inbound         *struct {
			Enabled     *bool   `json:"enabled"`
			AutoCreate  *bool   `json:"auto_create_users"`
			RequireAuth *bool   `json:"require_sender_auth"`
			DefaultKind *string `json:"default_kind"`
		} `json:"inbound_email"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name != nil && (strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 200) {
		f["name"] = "required, at most 200 characters"
	}
	if in.SSOEnforcement != nil && !slices.Contains([]string{"off", "members", "all"}, *in.SSOEnforcement) {
		f["sso_enforcement"] = "must be off, members or all"
	}
	if in.Inbound != nil && in.Inbound.DefaultKind != nil && *in.Inbound.DefaultKind != "incident" && *in.Inbound.DefaultKind != "request" {
		f["inbound_email.default_kind"] = "must be incident or request"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	var d workspaceDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := d.scan(tx.QueryRow(r.Context(), `SELECT `+workspaceCols+` FROM workspaces WHERE id=$1 FOR UPDATE`, p.WorkspaceID)); err != nil {
			return err
		}
		if in.ChangeApproval != nil {
			d.ChangeApproval = *in.ChangeApproval
		}
		if in.SubmitForOthers != nil {
			d.SubmitForOthers = *in.SubmitForOthers
		}
		if in.Inbound != nil {
			if in.Inbound.Enabled != nil {
				d.Inbound.Enabled = *in.Inbound.Enabled
			}
			if in.Inbound.AutoCreate != nil {
				d.Inbound.AutoCreate = *in.Inbound.AutoCreate
			}
			if in.Inbound.RequireAuth != nil {
				d.Inbound.RequireAuth = *in.Inbound.RequireAuth
			}
			if in.Inbound.DefaultKind != nil {
				d.Inbound.DefaultKind = *in.Inbound.DefaultKind
			}
		}
		if in.DefaultTeamID.Set {
			if in.DefaultTeamID.Val != nil {
				var n int
				if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM teams WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, *in.DefaultTeamID.Val).Scan(&n); err != nil {
					return err
				}
				if n == 0 {
					return httpx.Invalid(map[string]string{"default_team_id": "unknown team"})
				}
			}
			d.DefaultTeamID = in.DefaultTeamID.Val
		}
		before := d.SSOEnforcement
		if in.Name != nil {
			d.Name = strings.TrimSpace(*in.Name)
		}
		if in.SSOEnforcement != nil {
			d.SSOEnforcement = *in.SSOEnforcement
		}
		if d.SSOEnforcement != "off" {
			var n int
			if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sso_providers WHERE workspace_id=$1 AND active`, p.WorkspaceID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return httpx.Invalid(map[string]string{"sso_enforcement": "configure and activate an SSO provider first, or nobody could sign in"})
			}
			var ownPassword bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM api_tokens WHERE id=$1 AND name=$2)`, p.TokenID, auth.PasswordSession).Scan(&ownPassword); err != nil {
				return err
			}
			if p.Kind == "human" && (p.TokenKind == "pat" || ownPassword) && auth.PATBlocked(d.SSOEnforcement, p.Kind, p.Role) {
				return httpx.Invalid(map[string]string{"sso_enforcement": "this would end your own sign-in; make the change from an SSO session, or use 'members', which keeps admin tokens as break-glass"})
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE workspaces SET name=$2, sso_enforcement=$3, inbound_email_enabled=$4, inbound_auto_create=$5,
			inbound_require_auth=$6, inbound_default_kind=$7, change_approval_required=$8, default_team_id=$9, requesters_submit_for_others=$10 WHERE id=$1`, p.WorkspaceID, d.Name, d.SSOEnforcement,
			d.Inbound.Enabled, d.Inbound.AutoCreate, d.Inbound.RequireAuth, d.Inbound.DefaultKind, d.ChangeApproval, d.DefaultTeamID, d.SubmitForOthers); err != nil {
			return err
		}
		if d.SSOEnforcement != "off" {
			if _, err := tx.Exec(r.Context(), `UPDATE api_tokens t SET revoked_at=now() FROM users u
				WHERE u.id = t.user_id AND t.workspace_id=$1 AND t.name=$2 AND t.kind='session' AND t.revoked_at IS NULL
				AND ($3 = 'all' OR u.role <> 'admin')`, p.WorkspaceID, auth.PasswordSession, d.SSOEnforcement); err != nil {
				return err
			}
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "workspace.updated", EntityType: "workspace", EntityID: &p.WorkspaceID,
			Data: map[string]any{"name": d.Name, "sso_enforcement": d.SSOEnforcement, "sso_enforcement_before": before, "inbound_email": d.Inbound}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	httpx.WriteJSON(w, 200, d)
	return nil
}

// ------------------------------------------------------------------- sessions

type sessionDTO struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	Current    bool       `json:"current"`
}

// listSessions shows the caller's live sign-in sessions (SSO and key-pair).
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, name, kind, created_at, last_used_at, expires_at FROM api_tokens
		WHERE workspace_id=$1 AND user_id=$2 AND kind IN ('session','assertion') AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())
		ORDER BY id DESC LIMIT 100`, p.WorkspaceID, p.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []sessionDTO{}
	for rows.Next() {
		var d sessionDTO
		if err := rows.Scan(&d.ID, &d.Name, &d.Kind, &d.CreatedAt, &d.LastUsedAt, &d.ExpiresAt); err != nil {
			return err
		}
		d.Current = d.ID == p.TokenID
		out = append(out, d)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

// logout ends the session the request was made with.
func (s *Server) logout(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.TokenKind != "session" && p.TokenKind != "assertion" {
		return httpx.BadRequest("only sign-in sessions can be logged out; revoke a personal access token with DELETE /tokens/{id}")
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, p.TokenID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "auth.logout", EntityType: "token", EntityID: &p.TokenID})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	w.WriteHeader(204)
	return nil
}

// revokeSessions ends all of the caller's sign-in sessions ("log out everywhere"), and the access of the apps
// connected from them: an app approved in a stolen session would otherwise keep refreshing its access.
func (s *Server) revokeSessions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.ViaApp() {
		return httpx.Forbidden("a connected app cannot end the person's sessions")
	}
	n, err := s.revokeKinds(r, p, p.UserID, []string{"session", "assertion", "oauth"})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"revoked": n})
	return nil
}

// tokenKinds are the kinds of token a person or service account can hold.
var tokenKinds = []string{"pat", "service", "session", "assertion", "oauth"}

// revokeUserTokens is the offboarding switch: end a user's sessions and, by
// default, every other token they hold, immediately.
func (s *Server) revokeUserTokens(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Kinds []string `json:"kinds"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
	}
	if len(in.Kinds) == 0 {
		in.Kinds = tokenKinds
	}
	for _, k := range in.Kinds {
		if !slices.Contains(tokenKinds, k) {
			return httpx.Invalid(map[string]string{"kinds": "unknown token kind: " + k})
		}
	}
	var exists bool
	if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$2)`, p.WorkspaceID, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return httpx.NotFound("user")
	}
	n, err := s.revokeKinds(r, p, id, in.Kinds)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"revoked": n})
	return nil
}

// dropOAuthGrants removes what a connected app could still turn into a new access token for user.
func dropOAuthGrants(ctx context.Context, tx pgx.Tx, ws, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM oauth_refresh_tokens WHERE workspace_id=$1 AND user_id=$2`, ws, user); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM oauth_codes WHERE workspace_id=$1 AND user_id=$2`, ws, user)
	return err
}

func (s *Server) revokeKinds(r *http.Request, p *auth.Principal, user uuid.UUID, kinds []string) (int64, error) {
	var n int64
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at=now()
			WHERE workspace_id=$1 AND user_id=$2 AND kind = ANY($3) AND revoked_at IS NULL`, p.WorkspaceID, user, kinds)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		if slices.Contains(kinds, "oauth") {
			if err := dropOAuthGrants(r.Context(), tx, p.WorkspaceID, user); err != nil {
				return err
			}
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "tokens.bulk_revoked", EntityType: "user", EntityID: &user,
			Data: map[string]any{"kinds": kinds, "count": n}})
	})
	if err == nil {
		s.auth.InvalidateAll()
	}
	return n, err
}
