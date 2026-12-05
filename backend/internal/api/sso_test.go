package api_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
)

// fakeIdP is a minimal OpenID Provider: discovery, JWKS and a token endpoint
// that enforces PKCE and the client secret, like a real IdP.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	grants map[string]grant
}
type grant struct {
	nonce, challenge string
	claims           map[string]any
}

const idpClient, idpSecret = "provost-client", "idp-client-secret-xyz"

func newIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	f := &fakeIdP{key: key, grants: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		id, sec, _ := r.BasicAuth()
		if id == "" {
			id, sec = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		f.mu.Lock()
		g, ok := f.grants[r.Form.Get("code")]
		delete(f.grants, r.Form.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || id != idpClient || sec != idpSecret || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		claims := map[string]any{"iss": f.srv.URL, "aud": idpClient, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": g.nonce}
		for k, v := range g.claims {
			claims[k] = v
		}
		sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}}, (&jose.SignerOptions{}).WithType("JWT"))
		payload, _ := json.Marshal(claims)
		obj, _ := sig.Sign(payload)
		jwt, _ := obj.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": jwt, "expires_in": 3600})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

var noFollow = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// login drives the browser flow: /login -> IdP (we act as the IdP, issuing a
// code carrying `claims`) -> /callback. Returns the callback response.
func (f *fakeIdP) login(t *testing.T, tn *tenant, provider uuid.UUID, returnTo string, claims map[string]any, tamper func(state *string, cookie *string, nonce *string)) *http.Response {
	t.Helper()
	u := tn.server + "/api/v1/auth/sso/" + provider.String() + "/login"
	if returnTo != "" {
		u += "?return_to=" + url.QueryEscape(returnTo)
	}
	resp, err := noFollow.Get(u)
	must(t, err)
	if resp.StatusCode != 302 {
		t.Fatalf("login start: %d", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	q := loc.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("response_type") != "code" {
		t.Fatalf("authorization request must use code flow + PKCE + nonce: %v", q)
	}
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == "provost_sso" {
			cookie = c.Value
			if !c.HttpOnly {
				t.Fatal("state cookie must be HttpOnly")
			}
		}
	}
	state, nonce := q.Get("state"), q.Get("nonce")
	if tamper != nil {
		tamper(&state, &cookie, &nonce)
	}
	code := uuid.NewString()
	f.mu.Lock()
	f.grants[code] = grant{nonce: nonce, challenge: q.Get("code_challenge"), claims: claims}
	f.mu.Unlock()
	req, _ := http.NewRequest("GET", tn.server+"/api/v1/auth/sso/callback?code="+code+"&state="+url.QueryEscape(state), nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "provost_sso", Value: cookie})
	}
	cb, err := noFollow.Do(req)
	must(t, err)
	return cb
}

func readJSON(t *testing.T, r *http.Response, v any) {
	t.Helper()
	defer r.Body.Close()
	must(t, json.NewDecoder(r.Body).Decode(v))
}

func TestSSO(t *testing.T) {
	idp := newIdP(t)
	tn := newTenant(t)
	domain := "corp-" + uuid.NewString()[:8] + ".test"

	// ---- provider configuration
	good := map[string]any{"name": "Corp IdP", "type": "oidc", "issuer": idp.srv.URL, "client_id": idpClient, "client_secret": idpSecret,
		"allowed_domains": []string{domain}, "group_claim": "groups", "default_role": "requester",
		"role_mappings": map[string]string{"it-admins": "admin", "helpdesk": "agent"}}
	_, agentTok := tn.newUser("agent", "ann")
	expect(t, do("POST", "/api/v1/sso/providers", agentTok, good), 403, "forbidden")
	for name, mut := range map[string]map[string]any{
		"secret required":       {"client_secret": nil},
		"google needs domains":  {"type": "google", "allowed_domains": []string{}},
		"azure multi-tenant":    {"type": "azure", "tenant_id": "common"},
		"unreachable issuer":    {"issuer": "http://127.0.0.1:1"},
		"admin default role":    {"default_role": "admin"},
		"mapping needs a claim": {"group_claim": ""},
		"bad mapping role":      {"role_mappings": map[string]string{"x": "root"}},
		"scopes need openid":    {"scopes": []string{"email"}},
	} {
		b := map[string]any{}
		for k, v := range good {
			b[k] = v
		}
		b["name"] = name
		for k, v := range mut {
			if v == nil {
				delete(b, k)
			} else {
				b[k] = v
			}
		}
		if r := do("POST", "/api/v1/sso/providers", tn.token, b); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	var prov struct{ ID uuid.UUID }
	r := do("POST", "/api/v1/sso/providers", tn.token, good)
	expect(t, r, 201, "")
	r.into(&prov)
	if strings.Contains(string(r.Body), idpSecret) {
		t.Fatal("client secret leaked in API response")
	}
	var stored []byte
	must(t, pool.QueryRow(t.Context(), `SELECT client_secret_enc FROM sso_providers WHERE id=$1`, prov.ID).Scan(&stored))
	if strings.Contains(string(stored), idpSecret) || len(stored) < 30 {
		t.Fatal("client secret must be encrypted at rest")
	}
	if l := do("GET", "/api/v1/sso/providers", tn.token, nil); strings.Contains(string(l.Body), idpSecret) {
		t.Fatal("secret leaked in list")
	}
	// Okta preset: groups scope and claim by default.
	var okta struct {
		Scopes     []string
		GroupClaim string `json:"group_claim"`
	}
	r = do("POST", "/api/v1/sso/providers", tn.token, map[string]any{"name": "Okta", "type": "okta", "issuer": idp.srv.URL, "client_id": "c", "client_secret": "s"})
	expect(t, r, 201, "")
	r.into(&okta)
	if okta.GroupClaim != "groups" || !contains(okta.Scopes, "groups") {
		t.Fatalf("okta defaults: %+v", okta)
	}
	// Public button list.
	var ws string
	must(t, pool.QueryRow(t.Context(), `SELECT slug FROM workspaces WHERE id=$1`, tn.ws).Scan(&ws))
	var opts struct {
		Data []struct {
			Name     string
			LoginURL string `json:"login_url"`
		}
	}
	do("GET", "/api/v1/auth/sso/providers?workspace="+ws, "", nil).into(&opts)
	if len(opts.Data) != 2 {
		t.Fatalf("%+v", opts)
	}

	claimsFor := func(sub, email string, groups ...string) map[string]any {
		return map[string]any{"sub": sub, "email": email, "email_verified": true, "name": "Test " + sub, "groups": groups}
	}
	token := func(cb *http.Response) (string, int) {
		var out struct{ Token string }
		defer cb.Body.Close()
		b, _ := io.ReadAll(cb.Body)
		_ = json.Unmarshal(b, &out)
		if cb.StatusCode != 200 {
			t.Logf("login response: %s", b)
		}
		return out.Token, cb.StatusCode
	}
	me := func(tok string) (role, email string) {
		var m struct{ User struct{ Role, Email string } }
		do("GET", "/api/v1/me", tok, nil).into(&m)
		return m.User.Role, m.User.Email
	}

	// ---- JIT provisioning with group -> role mapping
	tok, st := token(idp.login(t, tn, prov.ID, "", claimsFor("sub-alice", "alice@"+domain, "it-admins", "everyone"), nil))
	if st != 200 || tok == "" {
		t.Fatalf("login failed: %d", st)
	}
	if role, email := me(tok); role != "admin" || email != "alice@"+domain {
		t.Fatalf("role=%s email=%s", role, email)
	}
	// Same subject, different email at the IdP: same account (subject, not email, is the identity).
	var n1, n2 int
	pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1`, tn.ws).Scan(&n1)
	tok2, _ := token(idp.login(t, tn, prov.ID, "", claimsFor("sub-alice", "alice.new@"+domain, "it-admins"), nil))
	pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1`, tn.ws).Scan(&n2)
	if tok2 == "" || n1 != n2 {
		t.Fatalf("relogin must reuse the account (%d -> %d)", n1, n2)
	}
	// Unmatched groups fall back to the default role (least privilege); no mapping => requester.
	tok, _ = token(idp.login(t, tn, prov.ID, "", claimsFor("sub-bob", "bob@"+domain, "random"), nil))
	if role, _ := me(tok); role != "requester" {
		t.Fatalf("bob role %s", role)
	}
	// Existing account is linked by verified email and keeps its role (sync_role off)...
	_, _ = tn.newUser("agent", "carol")
	pool.Exec(t.Context(), `UPDATE users SET email = 'carol@'||$2 WHERE workspace_id=$1 AND email='carol@x.test'`, tn.ws, domain)
	tok, _ = token(idp.login(t, tn, prov.ID, "", claimsFor("sub-carol", "carol@"+domain), nil))
	if role, _ := me(tok); role != "agent" {
		t.Fatalf("carol keeps agent role, got %s", role)
	}
	// ...and with sync_role on, IdP changes (e.g. leaving it-admins) propagate at next login.
	expect(t, do("PATCH", "/api/v1/sso/providers/"+prov.ID.String(), tn.token, map[string]any{"sync_role": true}), 200, "")
	tok, _ = token(idp.login(t, tn, prov.ID, "", claimsFor("sub-alice", "alice@"+domain, "everyone"), nil))
	if role, _ := me(tok); role != "requester" {
		t.Fatalf("demotion must sync, got %s", role)
	}

	// ---- refusals
	deny := func(name string, cb *http.Response) {
		t.Helper()
		defer cb.Body.Close()
		if cb.StatusCode != 403 {
			t.Errorf("%s: want 403 got %d", name, cb.StatusCode)
		}
	}
	deny("unverified email", idp.login(t, tn, prov.ID, "", map[string]any{"sub": "u1", "email": "u1@" + domain, "email_verified": false}, nil))
	deny("missing email_verified", idp.login(t, tn, prov.ID, "", map[string]any{"sub": "u2", "email": "u2@" + domain}, nil))
	deny("foreign domain", idp.login(t, tn, prov.ID, "", claimsFor("u3", "mallory@evil.test"), nil))
	deny("wrong audience", idp.login(t, tn, prov.ID, "", map[string]any{"sub": "u4", "email": "u4@" + domain, "email_verified": true, "aud": "someone-else"}, nil))
	deny("nonce mismatch", idp.login(t, tn, prov.ID, "", claimsFor("u5", "u5@"+domain), func(_, _, nonce *string) { *nonce = "forged" }))
	deny("cookie missing (login CSRF)", idp.login(t, tn, prov.ID, "", claimsFor("u6", "u6@"+domain), func(_, cookie, _ *string) { *cookie = "" }))
	deny("cookie from another login", idp.login(t, tn, prov.ID, "", claimsFor("u7", "u7@"+domain), func(_, cookie, _ *string) { *cookie = "other" }))
	deny("unknown state", idp.login(t, tn, prov.ID, "", claimsFor("u8", "u8@"+domain), func(state, cookie, _ *string) { *state, *cookie = "nope", "nope" }))
	// A deactivated user cannot sign in, and auto_provision=false blocks strangers.
	pool.Exec(t.Context(), `UPDATE users SET active=false WHERE workspace_id=$1 AND email = 'bob@'||$2`, tn.ws, domain)
	deny("deactivated", idp.login(t, tn, prov.ID, "", claimsFor("sub-bob", "bob@"+domain), nil))
	expect(t, do("PATCH", "/api/v1/sso/providers/"+prov.ID.String(), tn.token, map[string]any{"auto_provision": false}), 200, "")
	deny("no auto-provision", idp.login(t, tn, prov.ID, "", claimsFor("sub-new", "new@"+domain), nil))
	expect(t, do("PATCH", "/api/v1/sso/providers/"+prov.ID.String(), tn.token, map[string]any{"auto_provision": true}), 200, "")

	// ---- front-end flow: redirect with a one-time code, exchanged for a session token
	if resp, _ := noFollow.Get(tn.server + "/api/v1/auth/sso/" + prov.ID.String() + "/login?return_to=" + url.QueryEscape("https://evil.example/login")); resp.StatusCode != 400 {
		t.Fatalf("open redirect: %d", resp.StatusCode)
	}
	for _, bad := range []string{"https://app.example.com.evil.test/login", "https://app.example.com/other", "javascript:alert(1)"} {
		if resp, _ := noFollow.Get(tn.server + "/api/v1/auth/sso/" + prov.ID.String() + "/login?return_to=" + url.QueryEscape(bad)); resp.StatusCode != 400 {
			t.Fatalf("return_to %q accepted: %d", bad, resp.StatusCode)
		}
	}
	cb := idp.login(t, tn, prov.ID, "https://app.example.com/login/done", claimsFor("sub-dave", "dave@"+domain), nil)
	if cb.StatusCode != 302 {
		t.Fatalf("callback: %d", cb.StatusCode)
	}
	loc, _ := url.Parse(cb.Header.Get("Location"))
	if loc.Host != "app.example.com" || loc.Query().Get("code") == "" || strings.Contains(loc.String(), "pvt_") {
		t.Fatalf("redirect must carry a one-time code, never the token: %s", loc)
	}
	ex := func(code string) resp { return do("POST", "/api/v1/auth/sso/token", "", map[string]any{"code": code}) }
	r = ex(loc.Query().Get("code"))
	expect(t, r, 200, "")
	var sess struct {
		Token     string
		ExpiresAt time.Time `json:"expires_at"`
	}
	r.into(&sess)
	if !strings.HasPrefix(sess.Token, "pvt_") || time.Until(sess.ExpiresAt) > 9*time.Hour || time.Until(sess.ExpiresAt) < time.Hour {
		t.Fatalf("session: %+v", sess)
	}
	if role, email := me(sess.Token); role != "requester" || email != "dave@"+domain {
		t.Fatalf("%s %s", role, email)
	}
	expect(t, ex(loc.Query().Get("code")), 401, "unauthorized") // single use
	expect(t, ex("garbage"), 401, "unauthorized")

	// ---- audit trail and isolation
	var au struct{ Data []struct{ Action string } }
	do("GET", "/api/v1/audit?entity_type=user", tn.token, nil).into(&au)
	var logins, prov_ int
	for _, e := range au.Data {
		switch e.Action {
		case "auth.sso_login":
			logins++
		case "auth.sso_user_provisioned":
			prov_++
		}
	}
	if logins < 3 || prov_ < 3 {
		t.Fatalf("sso logins must be audited: logins=%d provisioned=%d", logins, prov_)
	}
	other := newTenant(t) // another workspace cannot use or see this provider's users
	if cb := idp.login(t, other, prov.ID, "", claimsFor("x", "x@"+domain), nil); cb.StatusCode == 200 {
		// The provider belongs to tn; login via another workspace's URL still lands in tn, never in `other`.
		var n int
		pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1`, other.ws).Scan(&n)
		if n != 1 {
			t.Fatalf("users leaked into another workspace: %d", n)
		}
	}
	// Deleting the provider ends the sign-in method.
	expect(t, do("DELETE", "/api/v1/sso/providers/"+prov.ID.String(), tn.token, nil), 204, "")
	if resp, _ := noFollow.Get(tn.server + "/api/v1/auth/sso/" + prov.ID.String() + "/login"); resp.StatusCode != 404 {
		t.Fatalf("deleted provider login: %d", resp.StatusCode)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
