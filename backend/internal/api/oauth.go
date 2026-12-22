package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// OAuth 2.1 for MCP clients. Provost is both the protected resource and its own authorization
// server. There is no login page in the API server: /oauth/authorize hands the request to the
// consent UI (PROVOST_OAUTH_CONSENT_URL, default <public>/oauth/consent), which signs the
// user in (SSO or token) and calls POST /api/v1/oauth/authorize to obtain the redirect with the code.
const (
	oauthCodeTTL     = 5 * time.Minute
	oauthAccessTTL   = time.Hour
	oauthRefreshTTL  = 30 * 24 * time.Hour
	maxOAuthClients  = 20000
	oauthPublicLimit = 30 // requests per minute per source address, on the unauthenticated endpoints
)

// oauthDeniedScopes can never be granted through OAuth: they are administration channels.
var oauthDeniedScopes = []string{"admin", "scim", "inbound"}

type ipLimiter struct {
	mu   sync.Mutex
	hits map[string]int
	win  time.Time
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.win) > time.Minute || l.hits == nil {
		l.hits, l.win = map[string]int{}, time.Now()
	}
	l.hits[ip]++
	return l.hits[ip] <= oauthPublicLimit
}

var oauthLimit ipLimiter

func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL
	}
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func oauthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	httpx.WriteJSON(w, status, v)
}

func oauthErr(w http.ResponseWriter, status int, code, desc string) {
	oauthJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (s *Server) oauthPublic(h func(http.ResponseWriter, *http.Request)) handler {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
		if !oauthLimit.allow(s.clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			oauthErr(w, 429, "temporarily_unavailable", "too many requests")
			return nil
		}
		h(w, r)
		return nil
	}
}

func oauthScopes() []string {
	out := []string{}
	for _, sc := range auth.AllScopes {
		if !slices.Contains(oauthDeniedScopes, sc) {
			out = append(out, sc)
		}
	}
	return out
}

func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	base := s.baseURL(r)
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, 200, map[string]any{
		"resource": base + "/mcp", "authorization_servers": []string{base},
		"scopes_supported": oauthScopes(), "bearer_methods_supported": []string{"header"},
		"resource_name": "Provost",
	})
	return nil
}

func (s *Server) authServerMetadata(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	base := s.baseURL(r)
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, 200, map[string]any{
		"issuer": base, "authorization_endpoint": base + "/oauth/authorize", "token_endpoint": base + "/oauth/token",
		"registration_endpoint": base + "/oauth/register", "revocation_endpoint": base + "/oauth/revoke",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported": oauthScopes(),
	})
	return nil
}

// validRedirect: https, or http only to a loopback address (native apps, RFC 8252); no fragments.
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil || len(raw) > 500 {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme == "http" {
		h := u.Hostname()
		ip := net.ParseIP(h)
		return h == "localhost" || (ip != nil && ip.IsLoopback())
	}
	return false
}

// oauthClientInfo lets the consent screen show who is asking. Registration is open, so the name is
// attacker-chosen: the UI renders it as text and shows the redirect origin next to it.
func (s *Server) oauthClientInfo(w http.ResponseWriter, r *http.Request) {
	c, err := s.loadClient(r, r.PathValue("id"))
	if err != nil || c == nil {
		oauthErr(w, 404, "invalid_client", "unknown client")
		return
	}
	oauthJSON(w, 200, map[string]any{"client_id": c.ID, "client_name": c.Name, "redirect_uris": c.Redirect})
}

func (s *Server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(&in); err != nil {
		oauthErr(w, 400, "invalid_client_metadata", "invalid JSON")
		return
	}
	if in.AuthMethod != "" && in.AuthMethod != "none" {
		oauthErr(w, 400, "invalid_client_metadata", "only public clients (token_endpoint_auth_method none) are supported; use PKCE")
		return
	}
	in.ClientName = strings.TrimSpace(in.ClientName)
	if in.ClientName == "" || len(in.ClientName) > 100 || len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		oauthErr(w, 400, "invalid_client_metadata", "client_name and 1-10 redirect_uris are required")
		return
	}
	for _, u := range in.RedirectURIs {
		if !validRedirect(u) {
			oauthErr(w, 400, "invalid_redirect_uri", "redirect URIs must be https, or http on a loopback address")
			return
		}
	}
	var n int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM oauth_clients`).Scan(&n); err != nil || n >= maxOAuthClients {
		oauthErr(w, 503, "temporarily_unavailable", "client registry is full")
		return
	}
	id := "mcp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO oauth_clients (client_id, client_name, redirect_uris) VALUES ($1,$2,$3)`, id, in.ClientName, in.RedirectURIs); err != nil {
		oauthErr(w, 500, "server_error", "could not register client")
		return
	}
	oauthJSON(w, 201, map[string]any{
		"client_id": id, "client_name": in.ClientName, "redirect_uris": in.RedirectURIs,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	})
}

type oauthClient struct {
	ID, Name string
	Redirect []string
}

func (s *Server) loadClient(r *http.Request, id string) (*oauthClient, error) {
	c := &oauthClient{ID: id}
	err := s.pool.QueryRow(r.Context(), `SELECT client_name, redirect_uris FROM oauth_clients WHERE client_id=$1`, id).Scan(&c.Name, &c.Redirect)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return c, err
}

type authzParams struct {
	ClientID      string `json:"client_id"`
	RedirectURI   string `json:"redirect_uri"`
	CodeChallenge string `json:"code_challenge"`
	Method        string `json:"code_challenge_method"`
	Scope         string `json:"scope"`
	State         string `json:"state"`
}

func (s *Server) checkAuthz(r *http.Request, a authzParams) (*oauthClient, *httpx.Error) {
	c, err := s.loadClient(r, a.ClientID)
	if err != nil {
		return nil, httpx.NewError(500, "internal", "internal error")
	}
	if c == nil {
		return nil, httpx.BadRequest("unknown client_id")
	}
	if !slices.Contains(c.Redirect, a.RedirectURI) { // exact match only
		return nil, httpx.BadRequest("redirect_uri is not registered for this client")
	}
	if a.Method != "S256" || len(a.CodeChallenge) < 43 || len(a.CodeChallenge) > 128 {
		return nil, httpx.BadRequest("PKCE is required: code_challenge with code_challenge_method=S256")
	}
	return c, nil
}

// oauthAuthorize (GET /oauth/authorize) validates the request, then sends the browser to the consent UI.
// It never redirects to an unvalidated redirect_uri.
func (s *Server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a := authzParams{q.Get("client_id"), q.Get("redirect_uri"), q.Get("code_challenge"), q.Get("code_challenge_method"), q.Get("scope"), q.Get("state")}
	if q.Get("response_type") != "code" {
		http.Error(w, "response_type must be code", 400)
		return
	}
	if _, e := s.checkAuthz(r, a); e != nil {
		http.Error(w, e.Detail, 400)
		return
	}
	consent := s.cfg.OAuthConsentURL
	if consent == "" {
		consent = s.baseURL(r) + "/oauth/consent"
	}
	u, err := url.Parse(consent)
	if err != nil {
		http.Error(w, "consent UI misconfigured", 500)
		return
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func randToken(prefix string) (plain string, hash []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	plain = prefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(plain))
	return plain, sum[:]
}

func hashStr(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

// oauthApprove (POST /api/v1/oauth/authorize) is called by the consent UI with the signed-in user's
// own token. It issues a single-use code and returns where to send the browser.
func (s *Server) oauthApprove(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.Kind != "human" || (p.TokenKind != "pat" && p.TokenKind != "session") {
		return httpx.Forbidden("only a person signed in with a session or personal token can approve an app")
	}
	if len(p.AllowedNets) > 0 { // the app's own tokens carry no address limit
		return httpx.Forbidden("a token limited to certain addresses cannot approve an app; sign in instead")
	}
	var in authzParams
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	c, e := s.checkAuthz(r, in)
	if e != nil {
		return e
	}
	granted := []string{}
	want := strings.Fields(in.Scope)
	for _, sc := range want {
		if slices.Contains(oauthDeniedScopes, sc) || !slices.Contains(auth.AllScopes, sc) {
			return httpx.Invalid(map[string]string{"scope": "scope " + sc + " cannot be granted to apps"})
		}
	}
	for _, sc := range auth.AllScopes { // not p.Scopes: an admin holds only "admin", which implies the rest
		if slices.Contains(oauthDeniedScopes, sc) || !p.Has(sc) {
			continue
		}
		if len(want) == 0 || slices.Contains(want, sc) {
			granted = append(granted, sc)
		}
	}
	if len(want) == 0 { // default: read-only
		granted = slices.DeleteFunc(granted, func(sc string) bool { return !strings.HasSuffix(sc, ":read") })
	}
	if len(granted) == 0 {
		return httpx.Invalid(map[string]string{"scope": "you hold none of the requested scopes"})
	}
	code, hash := randToken("pvc_")
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `INSERT INTO oauth_codes (code_hash, client_id, workspace_id, user_id, redirect_uri, code_challenge, scopes, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, hash, c.ID, p.WorkspaceID, p.UserID, in.RedirectURI, in.CodeChallenge, granted, time.Now().Add(oauthCodeTTL)); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "oauth.consent_granted", EntityType: "user", EntityID: &p.UserID,
			Data: map[string]any{"client_id": c.ID, "client_name": c.Name, "scopes": granted}})
	})
	if err != nil {
		return err
	}
	u, _ := url.Parse(in.RedirectURI)
	q := u.Query()
	q.Set("code", code)
	if in.State != "" {
		q.Set("state", in.State)
	}
	u.RawQuery = q.Encode()
	httpx.WriteJSON(w, 200, map[string]any{"redirect_to": u.String(), "client_name": c.Name, "scope": strings.Join(granted, " ")})
	return nil
}

func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "form body required")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.grantCode(w, r)
	case "refresh_token":
		s.grantRefresh(w, r)
	default:
		oauthErr(w, 400, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

type issued struct {
	Access, Refresh string
}

// mintOAuth creates an access token and a fresh refresh token in one family.
func (s *Server) mintOAuth(r *http.Request, tx pgx.Tx, ws, user uuid.UUID, client string, family uuid.UUID, scopes []string) (*issued, error) {
	access, ahash := randToken(auth.TokenPrefix)
	refresh, rhash := randToken("pvr_")
	if _, err := tx.Exec(r.Context(), `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind, created_by, oauth_family, oauth_client)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'oauth',$3,$9,$10)`,
		uuid.Must(uuid.NewV7()), ws, user, "oauth: "+client, access[:len(auth.TokenPrefix)+6], ahash, scopes, time.Now().Add(oauthAccessTTL), family, client); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO oauth_refresh_tokens (token_hash, family_id, client_id, workspace_id, user_id, scopes, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, rhash, family, client, ws, user, scopes, time.Now().Add(oauthRefreshTTL)); err != nil {
		return nil, err
	}
	return &issued{access, refresh}, nil
}

func (s *Server) writeIssued(w http.ResponseWriter, i *issued, scopes []string) {
	oauthJSON(w, 200, map[string]any{"access_token": i.Access, "token_type": "Bearer", "expires_in": int(oauthAccessTTL.Seconds()),
		"refresh_token": i.Refresh, "scope": strings.Join(scopes, " ")})
}

func (s *Server) grantCode(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	var (
		ws, user               uuid.UUID
		client, redirect, chal string
		scopes                 []string
		exp                    time.Time
		out                    *issued
		bad                    string
	)
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		// DELETE ... RETURNING makes the code single-use even under concurrent redemption.
		err := tx.QueryRow(r.Context(), `DELETE FROM oauth_codes WHERE code_hash=$1 RETURNING client_id, workspace_id, user_id, redirect_uri, code_challenge, scopes, expires_at`,
			hashStr(f.Get("code"))).Scan(&client, &ws, &user, &redirect, &chal, &scopes, &exp)
		if err != nil {
			bad = "invalid or already used code"
			return nil
		}
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		want := base64.RawURLEncoding.EncodeToString(sum[:])
		switch {
		case time.Now().After(exp):
			bad = "code expired"
		case client != f.Get("client_id") || redirect != f.Get("redirect_uri"):
			bad = "client or redirect_uri mismatch"
		case len(f.Get("code_verifier")) < 43 || subtle.ConstantTimeCompare([]byte(want), []byte(chal)) != 1:
			bad = "PKCE verification failed"
		}
		if bad != "" {
			return nil // commit the delete: a failed attempt burns the code
		}
		out, err = s.mintOAuth(r, tx, ws, user, client, uuid.Must(uuid.NewV7()), scopes)
		return err
	})
	if err != nil {
		oauthErr(w, 500, "server_error", "could not issue token")
		return
	}
	if bad != "" {
		oauthErr(w, 400, "invalid_grant", bad)
		return
	}
	s.writeIssued(w, out, scopes)
}

func (s *Server) grantRefresh(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	var (
		out    *issued
		scopes []string
		bad    string
	)
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var (
			family, ws, user uuid.UUID
			client           string
			exp              time.Time
			used             *time.Time
		)
		err := tx.QueryRow(r.Context(), `SELECT family_id, client_id, workspace_id, user_id, scopes, expires_at, used_at FROM oauth_refresh_tokens WHERE token_hash=$1 FOR UPDATE`,
			hashStr(f.Get("refresh_token"))).Scan(&family, &client, &ws, &user, &scopes, &exp, &used)
		if err != nil {
			bad = "invalid refresh token"
			return nil
		}
		if used != nil { // reuse of a rotated token: assume theft, kill the whole family
			if _, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = now() WHERE oauth_family=$1 AND revoked_at IS NULL`, family); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `DELETE FROM oauth_refresh_tokens WHERE family_id=$1`, family); err != nil {
				return err
			}
			s.auth.InvalidateAll()
			bad = "refresh token reuse detected; the grant has been revoked"
			return nil
		}
		if client != f.Get("client_id") || time.Now().After(exp) {
			bad = "invalid refresh token"
			return nil
		}
		var active bool
		if err := tx.QueryRow(r.Context(), `SELECT active FROM users WHERE workspace_id=$1 AND id=$2`, ws, user).Scan(&active); err != nil || !active {
			bad = "user is no longer active"
			return nil
		}
		if _, err := tx.Exec(r.Context(), `UPDATE oauth_refresh_tokens SET used_at = now() WHERE token_hash=$1`, hashStr(f.Get("refresh_token"))); err != nil {
			return err
		}
		// Keep only one live access token per family.
		if _, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = now() WHERE oauth_family=$1 AND revoked_at IS NULL`, family); err != nil {
			return err
		}
		out, err = s.mintOAuth(r, tx, ws, user, client, family, scopes)
		return err
	})
	if err != nil {
		oauthErr(w, 500, "server_error", "could not issue token")
		return
	}
	s.auth.InvalidateAll()
	if bad != "" {
		oauthErr(w, 400, "invalid_grant", bad)
		return
	}
	s.writeIssued(w, out, scopes)
}

// oauthRevoke (RFC 7009): always 200, whether or not the token existed. A refresh token ends its whole grant,
// even one that was already rotated.
func (s *Server) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err == nil {
		tok := r.PostForm.Get("token")
		h := hashStr(tok)
		_, _ = s.pool.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = now() WHERE token_hash=$1 AND kind='oauth' AND revoked_at IS NULL`, h)
		_, _ = s.pool.Exec(r.Context(), `WITH f AS (DELETE FROM oauth_refresh_tokens WHERE family_id = (SELECT family_id FROM oauth_refresh_tokens WHERE token_hash=$1) RETURNING family_id)
			UPDATE api_tokens SET revoked_at = now() WHERE oauth_family IN (SELECT family_id FROM f) AND revoked_at IS NULL`, h)
		s.auth.InvalidateAll()
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
}
