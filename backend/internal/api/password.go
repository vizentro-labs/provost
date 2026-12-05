package api

import (
	"context"
	"mime"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// passwordSession names the sessions made by password sign-in, so SSO enforcement can end exactly those.
const passwordSession = "Password session"

// dummyHash is verified when no account matches, so a missing account takes as long as a wrong password.
var dummyHash = auth.HashPassword("no account has this password")

// setupNeeded is true only for a completely empty install. Once a workspace exists, setup is closed for good.
func setupNeeded(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (needed bool, err error) {
	err = q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM workspaces)`).Scan(&needed)
	return needed, err
}

// requireJSON refuses anything a web page on another site could send without the browser asking first
// (a plain form), so visiting a hostile page cannot set up or sign in to a server on your network.
func requireJSON(r *http.Request) error {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return httpx.NewError(415, "unsupported_media_type", "send Content-Type: application/json")
	}
	return nil
}

// authStatus tells the sign-in screen what to show, without asking anyone for a workspace name.
// SSO buttons are listed when the install has a single workspace.
func (s *Server) authStatus(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	needed, err := setupNeeded(r.Context(), s.pool)
	if err != nil {
		return err
	}
	type provider struct {
		Name     string `json:"name"`
		LoginURL string `json:"login_url"`
	}
	providers := []provider{}
	rows, err := s.pool.Query(r.Context(), `SELECT id, name FROM sso_providers
		WHERE active AND (SELECT count(*) FROM workspaces) = 1 ORDER BY name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var p provider
		if err := rows.Scan(&id, &p.Name); err != nil {
			return err
		}
		p.LoginURL = "/api/v1/auth/sso/" + id.String() + "/login"
		providers = append(providers, p)
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 200, map[string]any{"setup_required": needed, "providers": providers})
	return rows.Err()
}

func (s *Server) newPasswordSession(ctx context.Context, tx pgx.Tx, ws, user uuid.UUID) (string, time.Time, error) {
	plain, hash, prefix := auth.NewToken()
	ttl := s.cfg.SessionTTL
	if ttl <= 0 {
		ttl = 8 * time.Hour
	}
	expires := time.Now().Add(ttl)
	_, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind)
		VALUES ($1,$2,$3,$4,$5,$6,'{}',$7,'session')`, uuid.Must(uuid.NewV7()), ws, user, passwordSession, prefix, hash, expires)
	return plain, expires, err
}

func writeSession(w http.ResponseWriter, status int, token string, expires time.Time) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, status, map[string]any{"token": token, "expires_at": expires})
}

// setup creates the organisation and its first admin on an empty install, then signs them in.
func (s *Server) setup(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	if err := requireJSON(r); err != nil {
		return err
	}
	var in struct {
		Organisation string `json:"organisation"`
		Name         string `json:"name"`
		Email        string `json:"email"`
		Password     string `json:"password"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	in.Organisation, in.Name, in.Email = strings.TrimSpace(in.Organisation), strings.TrimSpace(in.Name), strings.TrimSpace(in.Email)
	f := map[string]string{}
	if in.Organisation == "" || len(in.Organisation) > 200 {
		f["organisation"] = "required, at most 200 characters"
	}
	if in.Name == "" || len(in.Name) > 200 {
		f["name"] = "required, at most 200 characters"
	}
	if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > 254 {
		f["email"] = "must be a valid email address"
	}
	if why := auth.CheckPasswordRules(in.Password); why != "" {
		f["password"] = why
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	hash := auth.HashPassword(in.Password)
	var token string
	var expires time.Time
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		// One setup at a time: two people submitting together must not both become admin.
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext('provost.setup'))`); err != nil {
			return err
		}
		needed, err := setupNeeded(r.Context(), tx)
		if err != nil {
			return err
		}
		if !needed {
			return httpx.Forbidden("this server is already set up; sign in instead")
		}
		ws, desk, user := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO workspaces (id, slug, name) VALUES ($1,'default',$2)`, []any{ws, in.Organisation}},
			{`INSERT INTO teams (id, workspace_id, name) VALUES ($1,$2,'Service Desk')`, []any{desk, ws}},
			{`UPDATE workspaces SET default_team_id = $2 WHERE id = $1`, []any{ws, desk}},
			{`INSERT INTO users (id, workspace_id, email, name, kind, role, password_hash) VALUES ($1,$2,$3,$4,'human','admin',$5)`, []any{user, ws, in.Email, in.Name, hash}},
		} {
			if _, err := tx.Exec(r.Context(), q.sql, q.args...); err != nil {
				return err
			}
		}
		actor := &auth.Principal{UserID: user, WorkspaceID: ws, RequestID: httpx.RequestID(r.Context()), IP: s.clientIP(r)}
		if err := audit.Record(r.Context(), tx, ws, actor, audit.Entry{Action: "setup.completed", EntityType: "user", EntityID: &user,
			Data: map[string]any{"email": in.Email}}); err != nil {
			return err
		}
		token, expires, err = s.newPasswordSession(r.Context(), tx, ws, user)
		return err
	})
	if err != nil {
		return err
	}
	s.log.Info("first-run setup completed", "ip", s.clientIP(r))
	writeSession(w, 201, token, expires)
	return nil
}

// passwordLogin exchanges an email and password for a session. Every failure reads the same.
func (s *Server) passwordLogin(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if err := requireJSON(r); err != nil {
		return err
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	email, ip := strings.ToLower(strings.TrimSpace(in.Email)), s.clientIP(r)
	// Ten tries per address and account, then one every ten seconds; a looser cap per address across accounts.
	// Always on, whatever the general API rate limit is set to.
	for _, l := range []struct {
		lim *Limiter
		key string
	}{{s.loginRate, ip + "|" + email}, {s.loginIPRate, ip}} {
		if ok, retry := l.lim.Allow(uuid.NewSHA1(uuid.NameSpaceURL, []byte(l.key))); !ok {
			w.Header().Set("Retry-After", retry)
			return httpx.NewError(429, "rate_limited", "too many sign-in attempts; wait a moment and try again")
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT u.id, u.workspace_id, u.password_hash, u.role, w.sso_enforcement
		FROM users u JOIN workspaces w ON w.id = u.workspace_id
		WHERE u.email = $1 AND u.kind = 'human' AND u.active AND u.password_hash IS NOT NULL ORDER BY u.created_at LIMIT 5`, email)
	if err != nil {
		return err
	}
	type account struct {
		user, ws                uuid.UUID
		hash, role, enforcement string
	}
	accounts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a account, err error) {
		return a, row.Scan(&a.user, &a.ws, &a.hash, &a.role, &a.enforcement)
	})
	if err != nil {
		return err
	}
	var match *account
	for i := range accounts {
		if auth.VerifyPassword(accounts[i].hash, in.Password) && match == nil {
			match = &accounts[i]
		}
	}
	if len(accounts) == 0 {
		auth.VerifyPassword(dummyHash, in.Password)
	}
	if match == nil {
		s.log.Warn("password sign-in rejected", "ip", ip)
		return httpx.Unauthorized("that email and password do not match")
	}
	if auth.PATBlocked(match.enforcement, "human", match.role) {
		return httpx.Forbidden("your organisation requires single sign-on")
	}
	var token string
	var expires time.Time
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		actor := &auth.Principal{UserID: match.user, WorkspaceID: match.ws, RequestID: httpx.RequestID(r.Context()), IP: ip}
		if err := audit.Record(r.Context(), tx, match.ws, actor, audit.Entry{Action: "auth.password_login", EntityType: "user", EntityID: &match.user}); err != nil {
			return err
		}
		token, expires, err = s.newPasswordSession(r.Context(), tx, match.ws, match.user)
		return err
	})
	if err != nil {
		return err
	}
	writeSession(w, 200, token, expires)
	return nil
}

// storePassword saves a new hash and signs the person out everywhere else they used the old one.
func (s *Server) storePassword(r *http.Request, p *auth.Principal, user uuid.UUID, password, action string) error {
	hash := auth.HashPassword(password)
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE users SET password_hash=$3, updated_at=now() WHERE id=$1 AND workspace_id=$2 AND kind='human'`, user, p.WorkspaceID, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("person not found")
		}
		if _, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at=now()
			WHERE user_id=$1 AND workspace_id=$2 AND kind='session' AND name=$3 AND id<>$4 AND revoked_at IS NULL`,
			user, p.WorkspaceID, passwordSession, p.TokenID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "user", EntityID: &user})
	})
	if err == nil {
		s.auth.InvalidateAll()
	}
	return err
}

// setUserPassword lets an admin give a person a password, or replace a forgotten one.
func (s *Server) setUserPassword(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if why := auth.CheckPasswordRules(in.Password); why != "" {
		return httpx.Invalid(map[string]string{"password": why})
	}
	if err := s.storePassword(r, p, id, in.Password, "user.password_set"); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// changeMyPassword requires the current password, so a borrowed session cannot take the account over.
func (s *Server) changeMyPassword(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.TokenKind != "session" {
		return httpx.Forbidden("sign in to change your password")
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if ok, retry := s.loginRate.Allow(p.UserID); !ok {
		w.Header().Set("Retry-After", retry)
		return httpx.NewError(429, "rate_limited", "too many attempts; wait a moment and try again")
	}
	var hash *string
	if err := s.pool.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id=$1 AND workspace_id=$2`, p.UserID, p.WorkspaceID).Scan(&hash); err != nil {
		return err
	}
	if hash == nil || !auth.VerifyPassword(*hash, in.Current) {
		return httpx.Invalid(map[string]string{"current_password": "that is not your current password"})
	}
	if why := auth.CheckPasswordRules(in.New); why != "" {
		return httpx.Invalid(map[string]string{"new_password": why})
	}
	if err := s.storePassword(r, p, p.UserID, in.New, "user.password_changed"); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
