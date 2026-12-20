package api_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func formPost(path string, form url.Values) (int, map[string]any) {
	res, err := http.Post(srv.URL+path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return res.StatusCode, m
}

func TestOAuthForMCP(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "oauthann")

	// ---- discovery; 401 advertises the metadata
	res, _ := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if wa := res.Header.Get("WWW-Authenticate"); !strings.Contains(wa, "resource_metadata=") {
		t.Fatalf("challenge %q", wa)
	}
	var prm struct {
		Resource string
		Servers  []string `json:"authorization_servers"`
	}
	r := do("GET", "/.well-known/oauth-protected-resource", "", nil)
	expect(t, r, 200, "")
	r.into(&prm)
	if !strings.HasSuffix(prm.Resource, "/mcp") || len(prm.Servers) != 1 {
		t.Fatalf("%+v", prm)
	}
	var asm struct {
		Methods []string `json:"code_challenge_methods_supported"`
		Reg     string   `json:"registration_endpoint"`
	}
	do("GET", "/.well-known/oauth-authorization-server", "", nil).into(&asm)
	if len(asm.Methods) != 1 || asm.Methods[0] != "S256" || asm.Reg == "" {
		t.Fatalf("%+v", asm)
	}

	// ---- dynamic client registration validation
	expect(t, do("POST", "/oauth/register", "", map[string]any{"client_name": "x", "redirect_uris": []string{"http://evil.example/cb"}}), 400, "")
	expect(t, do("POST", "/oauth/register", "", map[string]any{"client_name": "x", "redirect_uris": []string{"javascript:alert(1)"}}), 400, "")
	expect(t, do("POST", "/oauth/register", "", map[string]any{"client_name": "x", "redirect_uris": []string{"https://a.example/cb"}, "token_endpoint_auth_method": "client_secret_basic"}), 400, "")
	var cl struct {
		ClientID string `json:"client_id"`
	}
	const redirect = "http://127.0.0.1:8765/callback"
	r = do("POST", "/oauth/register", "", map[string]any{"client_name": "Test Agent", "redirect_uris": []string{redirect}})
	expect(t, r, 201, "")
	r.into(&cl)

	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	approve := func(extra map[string]any) resp {
		b := map[string]any{"client_id": cl.ClientID, "redirect_uri": redirect, "code_challenge": challenge, "code_challenge_method": "S256", "state": "xyz"}
		for k, v := range extra {
			b[k] = v
		}
		return do("POST", "/api/v1/oauth/authorize", agentTok, b)
	}

	// ---- authorize endpoint: bad redirect is an error page, never a redirect
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	good := "/oauth/authorize?response_type=code&client_id=" + cl.ClientID + "&redirect_uri=" + url.QueryEscape(redirect) + "&code_challenge=" + challenge + "&code_challenge_method=S256&state=xyz"
	if res, _ := noFollow.Get(srv.URL + good); res.StatusCode != 302 || !strings.Contains(res.Header.Get("Location"), "/oauth/consent") {
		t.Fatalf("authorize: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := noFollow.Get(srv.URL + strings.Replace(good, "127.0.0.1", "evil.example", 1)); res.StatusCode != 400 {
		t.Fatalf("bad redirect got %d", res.StatusCode)
	}
	if res, _ := noFollow.Get(srv.URL + strings.Replace(good, "S256", "plain", 1)); res.StatusCode != 400 {
		t.Fatalf("plain pkce got %d", res.StatusCode)
	}

	// ---- consent: apps can never get admin-class scopes; requesters can't consent for more than they hold
	expect(t, approve(map[string]any{"scope": "admin"}), 422, "validation_failed")
	expect(t, approve(map[string]any{"code_challenge_method": "plain"}), 400, "bad_request")
	expect(t, do("POST", "/api/v1/oauth/authorize", "", map[string]any{}), 401, "")
	var ap struct {
		RedirectTo string `json:"redirect_to"`
		Scope      string
	}
	r = approve(map[string]any{"scope": "tickets:read kb:read"})
	expect(t, r, 200, "")
	r.into(&ap)
	u, _ := url.Parse(ap.RedirectTo)
	code := u.Query().Get("code")
	if code == "" || u.Query().Get("state") != "xyz" || ap.Scope != "tickets:read kb:read" {
		t.Fatalf("%+v", ap)
	}

	// ---- token exchange: wrong verifier burns the code
	st, _ := formPost("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {cl.ClientID}, "redirect_uri": {redirect}, "code_verifier": {strings.Repeat("w", 50)}})
	if st != 400 {
		t.Fatalf("bad verifier %d", st)
	}
	st, _ = formPost("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {cl.ClientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if st != 400 {
		t.Fatalf("burned code reusable: %d", st)
	}
	u, _ = url.Parse(mustApprove(t, approve, map[string]any{"scope": "tickets:read kb:read"}))
	code = u.Query().Get("code")
	st, tok := formPost("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {cl.ClientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if st != 200 || tok["token_type"] != "Bearer" || tok["refresh_token"] == nil {
		t.Fatalf("exchange %d %v", st, tok)
	}
	access, refresh := tok["access_token"].(string), tok["refresh_token"].(string)

	// access token works on REST and MCP, bounded by granted scopes
	expect(t, do("GET", "/api/v1/tickets", access, nil), 200, "")
	expect(t, do("POST", "/api/v1/tickets", access, map[string]any{"title": "no"}), 403, "forbidden")
	expect(t, do("GET", "/api/v1/cis", access, nil), 403, "forbidden")
	if got := mcpCall(t, access, "tools/list", map[string]any{}); len(got.Result.Tools) == 0 {
		t.Fatal("no tools")
	}

	// ---- refresh rotates; reusing the old refresh token revokes the family
	st, tok2 := formPost("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {cl.ClientID}})
	if st != 200 {
		t.Fatalf("refresh %d %v", st, tok2)
	}
	access2 := tok2["access_token"].(string)
	expect(t, do("GET", "/api/v1/tickets", access, nil), 401, "")
	expect(t, do("GET", "/api/v1/tickets", access2, nil), 200, "")
	st, _ = formPost("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {cl.ClientID}})
	if st != 400 {
		t.Fatalf("reuse %d", st)
	}
	expect(t, do("GET", "/api/v1/tickets", access2, nil), 401, "")

	// ---- revoke
	u, _ = url.Parse(mustApprove(t, approve, nil))
	_, tok3 := formPost("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")}, "client_id": {cl.ClientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	a3 := tok3["access_token"].(string)
	expect(t, do("GET", "/api/v1/tickets", a3, nil), 200, "")
	// an app token cannot approve further apps
	expect(t, do("POST", "/api/v1/oauth/authorize", a3, map[string]any{}), 403, "forbidden")
	formPost("/oauth/revoke", url.Values{"token": {a3}})
	expect(t, do("GET", "/api/v1/tickets", a3, nil), 401, "")
}

func mustApprove(t *testing.T, f func(map[string]any) resp, extra map[string]any) string {
	t.Helper()
	r := f(extra)
	if r.Status != 200 {
		t.Fatalf("approve: %d %s", r.Status, r.Body)
	}
	var ap struct {
		RedirectTo string `json:"redirect_to"`
	}
	r.into(&ap)
	return ap.RedirectTo
}

func TestMCPResourcesAndPrompts(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "mcpann")
	_, reqTok := tn.newUser("requester", "mcprita")
	tk := tn.ticket(map[string]any{"title": "printer"})

	var out struct {
		Result struct {
			Resources []struct {
				URITemplate string `json:"uriTemplate"`
			} `json:"resourceTemplates"`
			Contents []struct{ Text string }
			Prompts  []struct{ Name string }
			Messages []struct{ Role string }
		}
		Error *struct{ Message string }
	}
	call := func(tok, method string, params any) {
		out.Result.Contents, out.Result.Prompts, out.Result.Messages, out.Result.Resources, out.Error = nil, nil, nil, nil, nil
		r := do("POST", "/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err := json.Unmarshal(r.Body, &out); err != nil {
			t.Fatal(err, string(r.Body))
		}
	}
	call(agentTok, "resources/templates/list", nil)
	if len(out.Result.Resources) != 3 {
		t.Fatalf("templates %+v", out.Result.Resources)
	}
	call(agentTok, "resources/read", map[string]any{"uri": "provost://ticket/" + tk.Number})
	if len(out.Result.Contents) != 1 || !strings.Contains(out.Result.Contents[0].Text, "printer") {
		t.Fatalf("read %+v %v", out.Result.Contents, out.Error)
	}
	call(agentTok, "resources/read", map[string]any{"uri": "provost://ticket/INC-999999"})
	if out.Error == nil {
		t.Fatal("expected not found")
	}
	// requester cannot read a ticket they don't own via a resource either
	call(reqTok, "resources/read", map[string]any{"uri": "provost://ticket/" + tk.Number})
	if out.Error == nil {
		t.Fatal("requester read someone else's ticket")
	}
	call(agentTok, "resources/read", map[string]any{"uri": "https://example.com/x"})
	if out.Error == nil {
		t.Fatal("foreign URI accepted")
	}
	call(agentTok, "prompts/list", nil)
	if len(out.Result.Prompts) != 4 {
		t.Fatalf("prompts %+v", out.Result.Prompts)
	}
	call(agentTok, "prompts/get", map[string]any{"name": "triage_ticket", "arguments": map[string]any{"ticket": tk.Number}})
	if len(out.Result.Messages) != 1 {
		t.Fatalf("prompt %+v %v", out.Result, out.Error)
	}
	call(agentTok, "prompts/get", map[string]any{"name": "triage_ticket"})
	if out.Error == nil {
		t.Fatal("missing arg accepted")
	}
}

// oauthToken connects an app through the real flow (register, consent, PKCE exchange)
// and returns its access token for the person holding userTok.
func (tn *tenant) oauthToken(userTok, scope string) string {
	tn.t.Helper()
	const redirect = "http://127.0.0.1:8765/callback"
	var cl struct {
		ClientID string `json:"client_id"`
	}
	tn.must201("POST", "/oauth/register", "", map[string]any{"client_name": "Test App", "redirect_uris": []string{redirect}}, &cl)
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	var ap struct {
		RedirectTo string `json:"redirect_to"`
	}
	tn.must201("POST", "/api/v1/oauth/authorize", userTok, map[string]any{"client_id": cl.ClientID, "redirect_uri": redirect, "scope": scope,
		"code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "code_challenge_method": "S256"}, &ap)
	u, err := url.Parse(ap.RedirectTo)
	must(tn.t, err)
	st, tok := formPost("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")},
		"client_id": {cl.ClientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	access, _ := tok["access_token"].(string)
	if st != 200 || access == "" {
		tn.t.Fatalf("token exchange: %d %v", st, tok)
	}
	return access
}

// A connected app must not turn its access into a personal token: that would outlive
// the app's own access and drop the limits placed on OAuth tokens.
func TestOAuthClientCannotObtainPersonalTokens(t *testing.T) {
	tn := newTenant(t)
	_, annTok := tn.newUser("agent", "ann")
	app := tn.oauthToken(annTok, "tickets:read tickets:write")
	expect(t, do("POST", "/api/v1/tokens", app, map[string]any{"name": "copy"}), 403, "forbidden")

	// Nor by rotating a token the person already has, even one no broader than the app's.
	var pat struct{ Meta struct{ ID string } }
	tn.must201("POST", "/api/v1/tokens", annTok, map[string]any{"name": "script", "scopes": []string{"tickets:read"}}, &pat)
	expect(t, do("POST", "/api/v1/tokens/"+pat.Meta.ID+"/rotate", app, nil), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tokens/"+pat.Meta.ID+"/rotate", annTok, nil), 201, "")
}

// An admin holds the single scope "admin", which implies the others. They can connect an app like
// anyone else, and the app still gets no administrative power.
func TestAdminCanConnectAnApp(t *testing.T) {
	tn := newTenant(t)
	scopes := func(tok string) string {
		var me struct{ Scopes []string }
		r := do("GET", "/api/v1/me", tok, nil)
		expect(t, r, 200, "")
		r.into(&me)
		return strings.Join(me.Scopes, " ")
	}

	app := tn.oauthToken(tn.token, "tickets:read tickets:write")
	if got := scopes(app); got != "tickets:read tickets:write" {
		t.Fatalf("asked for two scopes, got %q", got)
	}
	expect(t, do("POST", "/api/v1/tickets", app, map[string]any{"title": "from the app"}), 201, "")
	expect(t, do("GET", "/api/v1/cis", app, nil), 403, "forbidden")
	expect(t, do("GET", "/api/v1/audit", app, nil), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tokens", app, map[string]any{"name": "copy"}), 403, "forbidden")

	// Asking for nothing in particular gives read access only.
	if got := scopes(tn.oauthToken(tn.token, "")); got != "tickets:read cmdb:read users:read teams:read sla:read kb:read reports:read" {
		t.Fatalf("default scopes: %q", got)
	}

	// A narrow token of an admin cannot hand out more than it holds.
	if got := scopes(tn.oauthToken(tn.mintToken(tn.admin, []string{"tickets:read"}), "tickets:read tickets:write")); got != "tickets:read" {
		t.Fatalf("from a narrow token: %q", got)
	}

	// The administration scopes stay out of reach, also next to an ordinary one.
	var cl struct {
		ClientID string `json:"client_id"`
	}
	tn.must201("POST", "/oauth/register", "", map[string]any{"client_name": "Greedy", "redirect_uris": []string{"http://127.0.0.1/cb"}}, &cl)
	for _, sc := range []string{"admin", "scim", "inbound"} {
		expect(t, do("POST", "/api/v1/oauth/authorize", tn.token, map[string]any{"client_id": cl.ClientID, "redirect_uri": "http://127.0.0.1/cb",
			"scope": "tickets:read " + sc, "code_challenge": strings.Repeat("c", 43), "code_challenge_method": "S256"}), 422, "validation_failed")
	}
}
