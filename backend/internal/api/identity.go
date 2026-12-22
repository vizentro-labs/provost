package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type userDTO struct {
	ID         uuid.UUID  `json:"id"`
	Email      string     `json:"email"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Role       string     `json:"role"`
	CustomRole *uuid.UUID `json:"custom_role_id"`
	Active     bool       `json:"active"`
	CreatedAt  time.Time  `json:"created_at"`
}

const userCols = `id, email, name, kind, role, custom_role_id, active, created_at`

func scanUser(r pgx.Row) (*userDTO, error) {
	var u userDTO
	err := r.Scan(&u.ID, &u.Email, &u.Name, &u.Kind, &u.Role, &u.CustomRole, &u.Active, &u.CreatedAt)
	return &u, err
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	u, err := scanUser(s.pool.QueryRow(r.Context(), `SELECT `+userCols+` FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, p.UserID))
	if err != nil {
		return err
	}
	type myTeam struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
		Lead bool      `json:"lead"`
	}
	teams := []myTeam{}
	rows, err := s.pool.Query(r.Context(), `SELECT t.id, t.name, m.is_lead FROM team_members m JOIN teams t ON t.workspace_id = m.workspace_id AND t.id = m.team_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 ORDER BY lower(t.name) LIMIT 100`, p.WorkspaceID, p.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t myTeam
		if err := rows.Scan(&t.ID, &t.Name, &t.Lead); err != nil {
			return err
		}
		teams = append(teams, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var hasPassword bool
	if err := s.pool.QueryRow(r.Context(), `SELECT password_hash IS NOT NULL FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, p.UserID).Scan(&hasPassword); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"user": u, "workspace_id": p.WorkspaceID, "scopes": p.Scopes, "teams": teams, "has_password": hasPassword})
	return nil
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	sql := `SELECT ` + userCols + ` FROM users WHERE workspace_id = $1`
	args := []any{p.WorkspaceID}
	if role := r.URL.Query().Get("role"); role != "" {
		args = append(args, role)
		sql += " AND role = $" + string(rune('0'+len(args)))
	}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		args = append(args, "%"+esc+"%")
		sql += " AND (email ILIKE $" + string(rune('0'+len(args))) + " OR name ILIKE $" + string(rune('0'+len(args))) + ")"
	}
	if cursor != nil {
		args = append(args, *cursor)
		sql += " AND id < $" + string(rune('0'+len(args)))
	}
	args = append(args, limit+1)
	sql += " ORDER BY id DESC LIMIT $" + string(rune('0'+len(args)))
	rows, err := s.pool.Query(r.Context(), sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*userDTO{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	page := httpx.Page[*userDTO]{Data: out}
	if len(out) > limit {
		page.Data = out[:limit]
		page.NextCursor = out[limit-1].ID.String()
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	u, err := scanUser(s.pool.QueryRow(r.Context(), `SELECT `+userCols+` FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows {
		return httpx.NotFound("user")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, u)
	return nil
}

var (
	roles = []string{"admin", "agent", "requester"}
	kinds = []string{"human", "agent", "service"}
)

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Role     string `json:"role"`
		Password string `json:"password"` // optional; without one the person signs in with SSO
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	in.Email, in.Name = strings.TrimSpace(in.Email), strings.TrimSpace(in.Name)
	if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > 254 {
		f["email"] = "must be a valid email address"
	}
	if in.Name == "" || len(in.Name) > 200 {
		f["name"] = "required, at most 200 characters"
	}
	if in.Kind == "" {
		in.Kind = "human"
	}
	if in.Role == "" {
		in.Role = "requester"
	}
	if !slices.Contains(kinds, in.Kind) {
		f["kind"] = "must be human, agent or service"
	}
	if !slices.Contains(roles, in.Role) {
		f["role"] = "must be admin, agent or requester"
	}
	var passwordHash *string
	if in.Password != "" {
		if why := auth.CheckPasswordRules(in.Password); why != "" {
			f["password"] = why
		} else if in.Kind != "human" {
			f["password"] = "only people can have a password"
		} else {
			h := auth.HashPassword(in.Password)
			passwordHash = &h
		}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	var u *userDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(r.Context(), `
			INSERT INTO users (id, workspace_id, email, name, kind, role, password_hash) VALUES ($1,$2,$3,$4,$5,$6,$7)
			RETURNING `+userCols, uuid.Must(uuid.NewV7()), p.WorkspaceID, in.Email, in.Name, in.Kind, in.Role, passwordHash))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "user.created", EntityType: "user", EntityID: &u.ID,
			Data: map[string]any{"email": u.Email, "role": u.Role, "kind": u.Kind}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, u)
	return nil
}

func (s *Server) patchUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name         *string         `json:"name"`
		Role         *string         `json:"role"`
		CustomRoleID json.RawMessage `json:"custom_role_id"` // a role id, or null to go back to the built-in role
		Active       *bool           `json:"active"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var customID *uuid.UUID
	setCustom := in.CustomRoleID != nil
	if setCustom && string(in.CustomRoleID) != "null" {
		var cid uuid.UUID
		if err := json.Unmarshal(in.CustomRoleID, &cid); err != nil {
			return httpx.Invalid(map[string]string{"custom_role_id": "must be a role id or null"})
		}
		customID = &cid
		if in.Role != nil {
			return httpx.Invalid(map[string]string{"role": "set either role or custom_role_id, not both"})
		}
		if id == p.UserID {
			return httpx.Conflict("self_lockout", "you cannot give yourself a custom role (it would remove admin)")
		}
	}
	if in.Role != nil && !slices.Contains(roles, *in.Role) {
		return httpx.Invalid(map[string]string{"role": "must be admin, agent or requester"})
	}
	if in.Name != nil && (strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 200) {
		return httpx.Invalid(map[string]string{"name": "required, at most 200 characters"})
	}
	if id == p.UserID && ((in.Active != nil && !*in.Active) || (in.Role != nil && *in.Role != "admin")) {
		return httpx.Conflict("self_lockout", "you cannot deactivate or demote yourself")
	}
	var u *userDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		role := in.Role
		clear := in.Role != nil // choosing a built-in role drops any custom role
		if customID != nil {
			var base string
			if err := tx.QueryRow(r.Context(), `SELECT base_role FROM custom_roles WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, *customID).Scan(&base); err == pgx.ErrNoRows {
				return httpx.Invalid(map[string]string{"custom_role_id": "no such role"})
			} else if err != nil {
				return err
			}
			var kind string
			if err := tx.QueryRow(r.Context(), `SELECT kind FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id).Scan(&kind); err == pgx.ErrNoRows {
				return httpx.NotFound("user")
			}
			role = &base
		} else if setCustom {
			clear = true
		}
		u, err = scanUser(tx.QueryRow(r.Context(), `
			UPDATE users SET name = coalesce($3, name), role = coalesce($4, role), active = coalesce($5, active),
			       custom_role_id = CASE WHEN $6 THEN $7::uuid WHEN $8 THEN NULL ELSE custom_role_id END, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 RETURNING `+userCols, p.WorkspaceID, id, in.Name, role, in.Active, customID != nil, customID, clear))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("user")
		}
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "user.updated", EntityType: "user", EntityID: &u.ID,
			Data: map[string]any{"name": in.Name, "role": in.Role, "custom_role_id": customID, "active": in.Active}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll() // role / activation changes take effect immediately on this replica
	httpx.WriteJSON(w, 200, u)
	return nil
}

// ----------------------------------------------------------------- tokens

type tokenDTO struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"user_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
	Kind       string     `json:"kind"`
	AllowedIPs []string   `json:"allowed_cidrs"`
}

// tokenExpiry applies the lifetime policy: a default when none is requested and
// a hard cap (PROVOST_MAX_TOKEN_DAYS). Long-lived credentials are a liability.
func (s *Server) tokenExpiry(days *int, f map[string]string) *time.Time {
	d := s.cfg.DefaultTokenDays
	if days != nil {
		d = *days
	} else if d == 0 { // policy allows non-expiring tokens
		return nil
	}
	if d < 1 || d > 3650 || (s.cfg.MaxTokenDays > 0 && d > s.cfg.MaxTokenDays) {
		max := 3650
		if s.cfg.MaxTokenDays > 0 {
			max = s.cfg.MaxTokenDays
		}
		f["expires_in_days"] = "must be between 1 and " + strconv.Itoa(max)
		return nil
	}
	t := time.Now().AddDate(0, 0, d)
	return &t
}

func parseCIDRs(in []string, f map[string]string) []netip.Prefix {
	out := []netip.Prefix{}
	if len(in) > 50 {
		f["allowed_cidrs"] = "at most 50 entries"
	}
	for _, c := range in {
		pfx, err := netip.ParsePrefix(c)
		if err != nil {
			a, aerr := netip.ParseAddr(c) // a bare address means /32 or /128
			if aerr != nil {
				f["allowed_cidrs"] = "must be CIDR ranges or addresses: " + c
				return nil
			}
			pfx = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, pfx.Masked())
	}
	return out
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.ViaApp() { // it would outlive the app's access and shed the limits on OAuth tokens
		return httpx.Forbidden("a connected app cannot create or rotate tokens")
	}
	var in struct {
		Name          string     `json:"name"`
		UserID        *uuid.UUID `json:"user_id"`
		Scopes        []string   `json:"scopes"`
		ExpiresInDays *int       `json:"expires_in_days"`
		AllowedCIDRs  []string   `json:"allowed_cidrs"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	target := p.UserID
	if in.UserID != nil && *in.UserID != p.UserID {
		if !p.IsAdmin() {
			return httpx.Forbidden("only admins can create tokens for other users")
		}
		target = *in.UserID
	}
	if p.TokenKind == "assertion" && target == p.UserID { // it would outlive the key pair behind it
		return httpx.Forbidden("a key-pair access token cannot create long-lived tokens for its own account")
	}
	// A token can never mint a more powerful token than itself.
	scopes := in.Scopes
	if len(scopes) == 0 && !p.IsAdmin() {
		scopes = slices.Clone(p.Scopes)
	}
	if scopes == nil {
		scopes = []string{} // a nil slice would be stored as SQL NULL
	}
	for _, sc := range scopes {
		if !auth.ValidScope(sc) {
			f["scopes"] = "unknown scope: " + sc
		} else if !p.Has(sc) {
			f["scopes"] = "you cannot grant a scope you do not hold: " + sc
		}
	}
	expires := s.tokenExpiry(in.ExpiresInDays, f)
	nets := parseCIDRs(in.AllowedCIDRs, f)
	if len(in.AllowedCIDRs) == 0 {
		nets = append(nets, p.AllowedNets...) // same limits as the token making it
	}
	if f["allowed_cidrs"] == "" && !p.Narrower(nets) {
		f["allowed_cidrs"] = "must be within the ranges your own token is limited to"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	plain, hash, prefix := auth.NewToken()
	dto := tokenDTO{ID: uuid.Must(uuid.NewV7()), UserID: target, Name: in.Name, Prefix: prefix, ExpiresAt: expires, AllowedIPs: []string{}}
	for _, n := range nets {
		dto.AllowedIPs = append(dto.AllowedIPs, n.String())
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var role, ukind, enforce string
		var custom []string
		if err := tx.QueryRow(r.Context(), `SELECT u.role, u.kind, w.sso_enforcement, (SELECT cr.scopes FROM custom_roles cr WHERE cr.id = u.custom_role_id)
			FROM users u JOIN workspaces w ON w.id = u.workspace_id
			WHERE u.workspace_id=$1 AND u.id=$2 AND u.active`, p.WorkspaceID, target).Scan(&role, &ukind, &enforce, &custom); err != nil {
			if err == pgx.ErrNoRows {
				return httpx.NotFound("user")
			}
			return err
		}
		if auth.PATBlocked(enforce, ukind, role) {
			return httpx.Forbidden("this workspace requires SSO sign-in; personal access tokens are disabled for that user")
		}
		dto.Scopes = auth.ScopesFor(role, custom, scopes)
		dto.Kind = "pat"
		if ukind != "human" {
			dto.Kind = "service"
		}
		if err := tx.QueryRow(r.Context(), `
			INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind, allowed_cidrs, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING created_at`,
			dto.ID, p.WorkspaceID, target, in.Name, prefix, hash, scopes, expires, dto.Kind, nets, p.UserID).Scan(&dto.CreatedAt); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "token.created", EntityType: "token", EntityID: &dto.ID,
			Data: map[string]any{"user_id": target, "name": in.Name, "scopes": dto.Scopes, "kind": dto.Kind, "expires_at": expires, "allowed_cidrs": dto.AllowedIPs}})
	})
	if err != nil {
		return err
	}
	// The plaintext token is returned exactly once and never stored.
	httpx.WriteJSON(w, 201, map[string]any{"token": plain, "meta": dto})
	return nil
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	target := p.UserID
	if v := r.URL.Query().Get("user_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.BadRequest("user_id must be a UUID")
		}
		if id != p.UserID && !p.IsAdmin() {
			return httpx.Forbidden("only admins can list other users' tokens")
		}
		target = id
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, user_id, name, prefix, scopes, expires_at, last_used_at, created_at, kind, allowed_cidrs::text[] FROM api_tokens
		WHERE workspace_id = $1 AND user_id = $2 AND revoked_at IS NULL AND kind IN ('pat','service')
		ORDER BY id DESC LIMIT 200`, p.WorkspaceID, target)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []tokenDTO{}
	for rows.Next() {
		var t tokenDTO
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scopes, &t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt, &t.Kind, &t.AllowedIPs); err != nil {
			return err
		}
		out = append(out, t)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if p.ViaApp() && id != p.TokenID {
		return httpx.Forbidden("a connected app can only revoke its own token")
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var family *uuid.UUID
		err := tx.QueryRow(r.Context(), `
			UPDATE api_tokens SET revoked_at = now()
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL AND ($3 OR user_id = $4) RETURNING oauth_family`,
			p.WorkspaceID, id, p.IsAdmin(), p.UserID).Scan(&family)
		if err == pgx.ErrNoRows {
			return httpx.NotFound("token")
		}
		if err != nil {
			return err
		}
		if family != nil { // or the app would refresh its way to a new one
			if _, err := tx.Exec(r.Context(), `DELETE FROM oauth_refresh_tokens WHERE family_id=$1`, *family); err != nil {
				return err
			}
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "token.revoked", EntityType: "token", EntityID: &id})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	w.WriteHeader(204)
	return nil
}

// rotateToken issues a replacement with the same owner, scopes, kind and IP
// allowlist, and lets the old token live for `grace_minutes` (default 0 = revoked now)
// so deployments can roll over without downtime.
func (s *Server) rotateToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.ViaApp() { // it would outlive the app's access and shed the limits on OAuth tokens
		return httpx.Forbidden("a connected app cannot create or rotate tokens")
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		GraceMinutes  int  `json:"grace_minutes"`
		ExpiresInDays *int `json:"expires_in_days"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
	}
	f := map[string]string{}
	if in.GraceMinutes < 0 || in.GraceMinutes > 7*24*60 {
		f["grace_minutes"] = "must be between 0 and 10080"
	}
	expires := s.tokenExpiry(in.ExpiresInDays, f)
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	plain, hash, prefix := auth.NewToken()
	var dto tokenDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var scopes []string
		var nets []netip.Prefix
		var name string
		err := tx.QueryRow(r.Context(), `SELECT user_id, name, scopes, kind, allowed_cidrs FROM api_tokens
			WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL AND kind IN ('pat','service') AND ($3 OR user_id=$4)
			AND (expires_at IS NULL OR expires_at > now()) FOR UPDATE`, p.WorkspaceID, id, p.IsAdmin(), p.UserID).
			Scan(&dto.UserID, &name, &scopes, &dto.Kind, &nets)
		if err == pgx.ErrNoRows {
			return httpx.NotFound("token")
		}
		if err != nil {
			return err
		}
		if p.TokenKind == "assertion" && dto.UserID == p.UserID {
			return httpx.Forbidden("a key-pair access token cannot rotate its own account's long-lived tokens")
		}
		if id != p.TokenID && !p.Narrower(nets) {
			return httpx.Forbidden("this token works from more addresses than yours; rotate it with that token or one without an address limit")
		}
		// A token may rotate itself, an admin may rotate anything, but a narrower
		// token must not mint a copy of a broader sibling (which would escalate).
		if id != p.TokenID && !p.IsAdmin() {
			if len(scopes) == 0 {
				return httpx.Forbidden("this token has the user's full role; rotate it with a token of equal power or an admin")
			}
			for _, sc := range scopes {
				if !p.Has(sc) {
					return httpx.Forbidden("you cannot rotate a token holding a scope you do not hold: " + sc)
				}
			}
		}
		dto.ID, dto.Name, dto.Prefix, dto.ExpiresAt, dto.Scopes = uuid.Must(uuid.NewV7()), name, prefix, expires, scopes
		dto.AllowedIPs = []string{}
		for _, n := range nets {
			dto.AllowedIPs = append(dto.AllowedIPs, n.String())
		}
		if err := tx.QueryRow(r.Context(), `
			INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind, allowed_cidrs, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING created_at`,
			dto.ID, p.WorkspaceID, dto.UserID, name, prefix, hash, scopes, expires, dto.Kind, nets, p.UserID).Scan(&dto.CreatedAt); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = CASE WHEN $3 = 0 THEN now() ELSE revoked_at END,
			expires_at = CASE WHEN $3 > 0 THEN least(coalesce(expires_at, 'infinity'), now() + make_interval(mins => $3)) ELSE expires_at END
			WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id, in.GraceMinutes); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "token.rotated", EntityType: "token", EntityID: &id,
			Data: map[string]any{"replaced_by": dto.ID, "grace_minutes": in.GraceMinutes}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	httpx.WriteJSON(w, 201, map[string]any{"token": plain, "meta": dto})
	return nil
}

// ------------------------------------------------------------------ teams

func (s *Server) listTeams(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `
		SELECT t.id, t.name, t.created_at, (SELECT count(*) FROM team_members m WHERE m.team_id = t.id)
		FROM teams t WHERE t.workspace_id = $1 ORDER BY t.name LIMIT 500`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type team struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		CreatedAt   time.Time `json:"created_at"`
		MemberCount int       `json:"member_count"`
	}
	out := []team{}
	for rows.Next() {
		var t team
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.MemberCount); err != nil {
			return err
		}
		out = append(out, t)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		return httpx.Invalid(map[string]string{"name": "required, at most 100 characters"})
	}
	id := uuid.Must(uuid.NewV7())
	var created time.Time
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `INSERT INTO teams (id, workspace_id, name) VALUES ($1,$2,$3) RETURNING created_at`,
			id, p.WorkspaceID, in.Name).Scan(&created); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "team.created", EntityType: "team", EntityID: &id, Data: map[string]any{"name": in.Name}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"id": id, "name": in.Name, "created_at": created})
	return nil
}

// renameTeam changes a team's name. Tickets, members, rules and dashboards refer to the team by id, so they follow it.
func (s *Server) renameTeam(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		return httpx.Invalid(map[string]string{"name": "required, at most 100 characters"})
	}
	var created time.Time
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var old string
		if err := tx.QueryRow(r.Context(), `SELECT name FROM teams WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).Scan(&old); err != nil {
			if err == pgx.ErrNoRows {
				return httpx.NotFound("team")
			}
			return err
		}
		if err := tx.QueryRow(r.Context(), `UPDATE teams SET name=$3 WHERE workspace_id=$1 AND id=$2 RETURNING created_at`,
			p.WorkspaceID, id, in.Name).Scan(&created); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "team.renamed", EntityType: "team", EntityID: &id, Data: map[string]any{"from": old, "to": in.Name}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"id": id, "name": in.Name, "created_at": created})
	return nil
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM teams WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("team")
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "team.deleted", EntityType: "team", EntityID: &id})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) listTeamMembers(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT u.id, u.email, u.name, u.kind, u.role, u.custom_role_id, u.active, u.created_at, m.is_lead
		FROM team_members m JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1 AND m.team_id = $2 ORDER BY u.name LIMIT 1000`, p.WorkspaceID, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	type member struct {
		userDTO
		Lead bool `json:"lead"`
	}
	out := []*member{}
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.ID, &m.Email, &m.Name, &m.Kind, &m.Role, &m.CustomRole, &m.Active, &m.CreatedAt, &m.Lead); err != nil {
			return err
		}
		out = append(out, &m)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

// canManageTeam: admins, and members flagged as lead of that team. Requesters never.
func (s *Server) canManageTeam(ctx context.Context, p *auth.Principal, team uuid.UUID) (bool, error) {
	if p.IsAdmin() {
		return true, nil
	}
	if p.IsRequester() {
		return false, nil
	}
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE workspace_id=$1 AND team_id=$2 AND user_id=$3 AND is_lead)`,
		p.WorkspaceID, team, p.UserID).Scan(&ok)
	return ok, err
}

func (s *Server) addTeamMember(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	tid, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	uid, err := pathUUID(r, "user_id")
	if err != nil {
		return err
	}
	ok, err := s.canManageTeam(r.Context(), p, tid)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.Forbidden("only an admin or a lead of this team can change its members")
	}
	// An optional body {"lead": true|false} sets the lead flag. Only admins may, so leads cannot appoint leads.
	var in struct {
		Lead *bool `json:"lead"`
	}
	if r.ContentLength > 0 {
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
	}
	if in.Lead != nil && !p.IsAdmin() {
		return httpx.Forbidden("only an admin can appoint team leads")
	}
	if !p.IsAdmin() { // leads can only add staff
		var role string
		if err := s.pool.QueryRow(r.Context(), `SELECT role FROM users WHERE workspace_id=$1 AND id=$2 AND active`, p.WorkspaceID, uid).Scan(&role); err != nil {
			return httpx.NotFound("user")
		}
		if role == "requester" {
			return httpx.Invalid(map[string]string{"user_id": "only staff can join a team"})
		}
	}
	lead := in.Lead != nil && *in.Lead
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if in.Lead != nil {
			if _, err := tx.Exec(r.Context(), `INSERT INTO team_members (workspace_id, team_id, user_id, is_lead) VALUES ($1,$2,$3,$4)
				ON CONFLICT (team_id, user_id) DO UPDATE SET is_lead = EXCLUDED.is_lead`, p.WorkspaceID, tid, uid, lead); err != nil {
				return err
			}
		} else if _, err := tx.Exec(r.Context(), `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			p.WorkspaceID, tid, uid); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "team.member_added", EntityType: "team", EntityID: &tid, Data: map[string]any{"user_id": uid, "lead": lead}})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) removeTeamMember(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	tid, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	uid, err := pathUUID(r, "user_id")
	if err != nil {
		return err
	}
	ok, err := s.canManageTeam(r.Context(), p, tid)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.Forbidden("only an admin or a lead of this team can change its members")
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM team_members WHERE workspace_id=$1 AND team_id=$2 AND user_id=$3`, p.WorkspaceID, tid, uid); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "team.member_removed", EntityType: "team", EntityID: &tid, Data: map[string]any{"user_id": uid}})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
