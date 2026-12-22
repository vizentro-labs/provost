package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Staff without tickets:all see only their teams' tickets, files included.
func TestAttachmentsFollowTicketVisibility(t *testing.T) {
	tn := newTenant(t)
	annID, annTok := tn.newUser("agent", "ann")
	limited := tn.mintToken(annID, []string{"tickets:read", "tickets:write"})
	_, robTok := tn.newUser("requester", "rob")
	x := tn.ticket(map[string]any{"title": "Payroll"})
	var f struct{ ID uuid.UUID }
	r := upload(x.Number, tn.token, "salaries.txt", []byte("secret"), nil)
	expect(t, r, 201, "")
	r.into(&f)
	path := "/api/v1/attachments/" + f.ID.String()

	for _, tok := range []string{limited, robTok} {
		expect(t, do("GET", "/api/v1/tickets/"+x.Number, tok, nil), 404, "not_found")
		expect(t, do("GET", path, tok, nil), 404, "not_found")
		expect(t, do("DELETE", path, tok, nil), 404, "not_found")
	}
	expect(t, do("GET", path, annTok, nil), 200, "")

	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"assignee_id": annID}), 200, "")
	expect(t, do("GET", path, limited, nil), 200, "")
	expect(t, do("DELETE", path, limited, nil), 204, "")
}

func TestLinksHideOtherPeoplesTickets(t *testing.T) {
	tn := newTenant(t)
	_, robTok := tn.newUser("requester", "rob")
	var mine, second tk
	do("POST", "/api/v1/tickets", robTok, map[string]any{"title": "Cannot print"}).into(&mine)
	do("POST", "/api/v1/tickets", robTok, map[string]any{"title": "Still cannot print"}).into(&second)
	hidden := tn.ticket(map[string]any{"title": "Printer server breached"})
	for _, other := range []string{hidden.Number, second.Number} {
		if r := do("POST", "/api/v1/tickets/"+mine.Number+"/links", tn.token, map[string]any{"ticket": other, "type": "related"}); r.Status >= 300 {
			t.Fatalf("link: %d %s", r.Status, r.Body)
		}
	}
	r := do("GET", "/api/v1/tickets/"+mine.Number+"/links", robTok, nil)
	expect(t, r, 200, "")
	if b := string(r.Body); strings.Contains(b, "breached") || !strings.Contains(b, second.Number) {
		t.Fatalf("the requester should see only their own linked ticket: %s", b)
	}
	if b := string(do("GET", "/api/v1/tickets/"+mine.Number+"/links", tn.token, nil).Body); !strings.Contains(b, "breached") {
		t.Fatalf("staff see every link: %s", b)
	}
}

// Cutting someone's access also cuts the apps they connected, which could otherwise refresh for weeks.
func TestRevokingAccessEndsConnectedApps(t *testing.T) {
	refreshes := func(tn *tenant) (n int) {
		must(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM oauth_refresh_tokens WHERE workspace_id=$1`, tn.ws).Scan(&n))
		return n
	}
	for name, cut := range map[string]func(tn *tenant, id uuid.UUID, session, app string) resp{
		"offboarding": func(tn *tenant, id uuid.UUID, _, _ string) resp {
			return do("POST", "/api/v1/users/"+id.String()+"/revoke-tokens", tn.token, nil)
		},
		"sign out everywhere": func(_ *tenant, _ uuid.UUID, session, _ string) resp {
			return do("DELETE", "/api/v1/sessions", session, nil)
		},
		"revoking the app's token": func(tn *tenant, id uuid.UUID, session, _ string) resp {
			var tok uuid.UUID
			must(t, pool.QueryRow(context.Background(), `SELECT id FROM api_tokens WHERE user_id=$1 AND kind='oauth'`, id).Scan(&tok))
			return do("DELETE", "/api/v1/tokens/"+tok.String(), session, nil)
		},
	} {
		tn := newTenant(t)
		annID, _ := tn.newUser("agent", "ann")
		session := tn.mintKind(annID, "session")
		app := tn.oauthToken(session, "tickets:read")
		expect(t, do("GET", "/api/v1/me", app, nil), 200, "")
		// The app itself may not end the person's sessions.
		expect(t, do("DELETE", "/api/v1/sessions", app, nil), 403, "forbidden")
		if r := cut(tn, annID, session, app); r.Status >= 300 {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
		expect(t, do("GET", "/api/v1/me", app, nil), 401, "unauthorized")
		if n := refreshes(tn); n != 0 {
			t.Errorf("%s: %d refresh tokens left", name, n)
		}
	}
}

// Revoking a refresh token that was already rotated still ends the grant it belongs to.
func TestOAuthRevokeEndsTheWholeGrant(t *testing.T) {
	tn := newTenant(t)
	app := tn.oauthToken(tn.token, "tickets:read")
	ctx := context.Background()
	var family uuid.UUID
	must(t, pool.QueryRow(ctx, `UPDATE oauth_refresh_tokens SET used_at=now(), token_hash=sha256('pvr_old') WHERE workspace_id=$1 RETURNING family_id`, tn.ws).Scan(&family))
	_, err := pool.Exec(ctx, `INSERT INTO oauth_refresh_tokens (token_hash, family_id, client_id, workspace_id, user_id, scopes, expires_at)
		SELECT sha256('pvr_new'), family_id, client_id, workspace_id, user_id, scopes, expires_at FROM oauth_refresh_tokens WHERE family_id=$1`, family)
	must(t, err)
	if st, _ := formPost("/oauth/revoke", url.Values{"token": {"pvr_old"}}); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	var left int
	must(t, pool.QueryRow(ctx, `SELECT count(*) FROM oauth_refresh_tokens WHERE family_id=$1`, family).Scan(&left))
	if left != 0 {
		t.Fatalf("%d refresh tokens left", left)
	}
	expect(t, do("GET", "/api/v1/me", app, nil), 401, "unauthorized")
}

// What a token makes is never usable from more places, or for longer, than the token was meant to be.
func TestTokensCannotShedTheirLimits(t *testing.T) {
	tn := newTenant(t)
	type made struct {
		Token string
		Meta  struct {
			ID         uuid.UUID
			AllowedIPs []string `json:"allowed_cidrs"`
		}
	}
	create := func(tok string, cidrs ...string) (made, resp) {
		r := do("POST", "/api/v1/tokens", tok, map[string]any{"name": "t", "allowed_cidrs": cidrs})
		var m made
		if r.Status == 201 {
			r.into(&m)
		}
		return m, r
	}
	local, r := create(tn.token, "127.0.0.0/8", "::1")
	expect(t, r, 201, "")
	wide, _ := create(tn.token)

	child, r := create(local.Token)
	expect(t, r, 201, "")
	if strings.Join(child.Meta.AllowedIPs, " ") != "127.0.0.0/8 ::1/128" {
		t.Fatalf("limits not inherited: %v", child.Meta.AllowedIPs)
	}
	_, r = create(local.Token, "127.0.0.1")
	expect(t, r, 201, "")
	_, r = create(local.Token, "0.0.0.0/0")
	expect(t, r, 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tokens/"+wide.Meta.ID.String()+"/rotate", local.Token, nil), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tokens/"+local.Meta.ID.String()+"/rotate", local.Token, map[string]any{"grace_minutes": 5}), 201, "")
	expect(t, do("POST", "/api/v1/oauth/authorize", local.Token, map[string]any{"client_id": "x"}), 403, "forbidden")

	// A key pair gives access for minutes at a time; its token must not turn into one that lasts.
	sa := tn.serviceAccount("service")
	short := tn.mintKind(sa, "assertion")
	_, r = create(short)
	expect(t, r, 403, "forbidden")
	var lasting made
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "ci", "user_id": sa}, &lasting)
	expect(t, do("POST", "/api/v1/tokens/"+lasting.Meta.ID.String()+"/rotate", short, nil), 403, "forbidden")
}

// The approval gate holds until work starts: a change edited after it was scheduled needs approval again.
func TestScheduledChangeEditedNeedsApprovalAgain(t *testing.T) {
	tn := newTenant(t)
	_, annTok := tn.newUser("agent", "ann")
	bobID, bobTok := tn.newUser("agent", "bob")
	tn.field(map[string]any{"key": "rollback", "label": "Rollback plan", "type": "text"})
	var chg tk
	do("POST", "/api/v1/tickets", annTok, map[string]any{"kind": "change", "title": "Patch web server", "custom": map[string]any{"rollback": "snapshot"}}).into(&chg)
	path := "/api/v1/tickets/" + chg.Number
	move := func(to string, custom map[string]any) resp {
		b := map[string]any{"to": to}
		if custom != nil {
			b["custom"] = custom
		}
		return do("POST", path+"/transitions", annTok, b)
	}
	expect(t, move("open", nil), 200, "")
	var ap struct{ ID uuid.UUID }
	do("POST", path+"/approvals", annTok, map[string]any{"approver_id": bobID}).into(&ap)
	approve := func() {
		t.Helper()
		expect(t, do("POST", "/api/v1/approvals/"+ap.ID.String()+"/decision", bobTok, map[string]any{"decision": "approved"}), 200, "")
	}
	approve()
	expect(t, move("scheduled", nil), 200, "")

	expect(t, do("PATCH", path, annTok, map[string]any{"title": "Drop the database"}), 200, "")
	expect(t, move("implementing", nil), 409, "approval_pending")
	approve()
	expect(t, move("implementing", map[string]any{"rollback": "none"}), 409, "approval_stale")
	expect(t, move("implementing", nil), 200, "")

	// A plan changed along with a move that is not gated still goes back to the approver.
	expect(t, move("open", map[string]any{"rollback": "none"}), 200, "")
	expect(t, move("scheduled", nil), 409, "approval_pending")
}

// Changing someone's built-in role drops the custom role, whose scopes belonged to the old one.
func TestRoleChangeDropsCustomRole(t *testing.T) {
	tn := newTenant(t)
	sa := tn.serviceAccount("service")
	role := uuid.New()
	_, err := pool.Exec(context.Background(), `INSERT INTO custom_roles (id, workspace_id, name, base_role, scopes) VALUES ($1,$2,'Triage','agent','{tickets:read,users:read}')`, role, tn.ws)
	must(t, err)
	_, err = pool.Exec(context.Background(), `UPDATE users SET custom_role_id=$1, role='agent' WHERE id=$2`, role, sa)
	must(t, err)
	custom := func() (id *uuid.UUID) {
		must(t, pool.QueryRow(context.Background(), `SELECT custom_role_id FROM users WHERE id=$1`, sa).Scan(&id))
		return id
	}
	expect(t, do("PATCH", "/api/v1/service-accounts/"+sa.String(), tn.token, map[string]any{"description": "x"}), 200, "")
	if custom() == nil {
		t.Fatal("an unrelated edit must keep the custom role")
	}
	expect(t, do("PATCH", "/api/v1/service-accounts/"+sa.String(), tn.token, map[string]any{"role": "requester"}), 200, "")
	if custom() != nil {
		t.Fatal("the custom role outlived the role it was based on")
	}
}

// Google vouches only for Gmail addresses and for accounts a Workspace organisation manages.
func TestGoogleSignInNeedsAManagedAccount(t *testing.T) {
	tn := newTenant(t)
	idp := newIdP(t)
	const domain = "corp.example"
	var prov struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/sso/providers", tn.token, map[string]any{"name": "Google", "type": "oidc", "issuer": idp.srv.URL,
		"client_id": idpClient, "client_secret": idpSecret, "allowed_domains": []string{domain}}, &prov)
	_, err := pool.Exec(context.Background(), `UPDATE sso_providers SET type='google' WHERE id=$1`, prov.ID)
	must(t, err)
	login := func(claims map[string]any) int {
		res := idp.login(t, tn, prov.ID, "", claims, nil)
		defer res.Body.Close()
		return res.StatusCode
	}
	if st := login(map[string]any{"sub": "1", "email": "left@" + domain, "email_verified": true}); st != 403 {
		t.Fatalf("personal account under a work address: %d", st)
	}
	if st := login(map[string]any{"sub": "2", "email": "ann@" + domain, "email_verified": true, "hd": domain}); st != 200 {
		t.Fatalf("Workspace account: %d", st)
	}
	// Another address for the provider needs its secret again: the stored one would be sent there.
	other := newIdP(t)
	p := "/api/v1/sso/providers/" + prov.ID.String()
	_, err = pool.Exec(context.Background(), `UPDATE sso_providers SET type='oidc' WHERE id=$1`, prov.ID)
	must(t, err)
	expect(t, do("PATCH", p, tn.token, map[string]any{"issuer": other.srv.URL}), 422, "validation_failed")
	expect(t, do("PATCH", p, tn.token, map[string]any{"issuer": other.srv.URL, "client_secret": idpSecret}), 200, "")
}

// The model key is write-only, so it must not be sent to an address it was not entered for.
func TestAIKeyDoesNotFollowANewAddress(t *testing.T) {
	tn := newTenant(t)
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	one, two := httptest.NewServer(h), httptest.NewServer(h)
	defer one.Close()
	defer two.Close()
	put := func(provider, base, key string) resp {
		return do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": provider, "model": "m", "base_url": base, "api_key": key})
	}
	expect(t, put("openai", one.URL, "sk-1"), 200, "")
	expect(t, put("openai", one.URL+"/v1", ""), 200, "") // same server
	expect(t, put("openai", two.URL, ""), 422, "validation_failed")
	expect(t, put("anthropic", one.URL, ""), 422, "validation_failed")
	expect(t, put("openai", two.URL, "sk-2"), 200, "")
}

func TestSecretResponsesAreNotStoredForReplay(t *testing.T) {
	tn := newTenant(t)
	for _, path := range []string{"/api/v1/webhooks", "/api/v1/oauth/authorize"} {
		expect(t, do("POST", path, tn.token, map[string]any{}, "Idempotency-Key", "k"), 400, "bad_request")
	}
}
