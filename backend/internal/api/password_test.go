package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
)

// call makes a request, requires a status and returns the decoded object, if any.
func call(t *testing.T, method, path, token string, body any, want int) map[string]any {
	t.Helper()
	r := do(method, path, token, body, "Content-Type", "application/json")
	expect(t, r, want, "")
	out := map[string]any{}
	if len(r.Body) > 0 {
		r.into(&out)
	}
	return out
}

func TestPasswordSignIn(t *testing.T) {
	tn := newTenant(t)
	email := "pw-" + uuid.NewString() + "@example.test"
	u := call(t, "POST", "/api/v1/users", tn.token, map[string]any{"email": email, "name": "Pat", "role": "agent", "password": "first password here"}, 201)
	id := u["id"].(string)
	login := func(password string, want int) string {
		b := call(t, "POST", "/api/v1/auth/login", "", map[string]any{"email": email, "password": password}, want)
		s, _ := b["token"].(string)
		return s
	}
	login("wrong password here", 401)
	session := login("first password here", 200)
	call(t, "GET", "/api/v1/me", session, nil, 200)

	// Changing it needs the current one, ends other password sessions and keeps this one.
	other := login("first password here", 200)
	call(t, "POST", "/api/v1/me/password", session, map[string]any{"current_password": "nope nope nope", "new_password": "second password here"}, 422)
	call(t, "POST", "/api/v1/me/password", session, map[string]any{"current_password": "first password here", "new_password": "short"}, 422)
	call(t, "POST", "/api/v1/me/password", session, map[string]any{"current_password": "first password here", "new_password": "second password here"}, 204)
	call(t, "GET", "/api/v1/me", other, nil, 401)
	call(t, "GET", "/api/v1/me", session, nil, 200)
	login("first password here", 401)

	// An admin reset signs the person out; a non-admin cannot reset anyone.
	call(t, "POST", "/api/v1/users/"+id+"/password", session, map[string]any{"password": "third password here"}, 403)
	call(t, "POST", "/api/v1/users/"+id+"/password", tn.token, map[string]any{"password": "third password here"}, 204)
	call(t, "GET", "/api/v1/me", session, nil, 401)

	// Another organisation's admin cannot set this person's password.
	tn2 := newTenant(t)
	call(t, "POST", "/api/v1/users/"+id+"/password", tn2.token, map[string]any{"password": "stolen password here"}, 404)

	// Requiring SSO closes password sign-in and ends the sessions already open.
	session = login("third password here", 200)
	_, err := pool.Exec(context.Background(), `INSERT INTO sso_providers (id, workspace_id, name, type, issuer, client_id, client_secret_enc, active) VALUES ($1,$2,'idp','oidc','https://idp.example.test','c','\x',true)`, uuid.Must(uuid.NewV7()), tn.ws)
	must(t, err)
	call(t, "PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "members"}, 200)
	call(t, "GET", "/api/v1/me", session, nil, 401)
	login("third password here", 403)

	// A deactivated person cannot sign in.
	call(t, "PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "off"}, 200)
	call(t, "PATCH", "/api/v1/users/"+id, tn.token, map[string]any{"active": false}, 200)
	login("third password here", 401)
}

func TestPasswordSignInIsThrottled(t *testing.T) {
	body := map[string]any{"email": "throttle-" + uuid.NewString() + "@example.test", "password": "wrong password here"}
	for range 10 {
		call(t, "POST", "/api/v1/auth/login", "", body, 401)
	}
	call(t, "POST", "/api/v1/auth/login", "", body, 429)
}

func TestDemotedAdminLosesPasswordSessionUnderSSO(t *testing.T) {
	tn := newTenant(t)
	email := "demote-" + uuid.NewString() + "@example.test"
	u := call(t, "POST", "/api/v1/users", tn.token, map[string]any{"email": email, "name": "Dee", "role": "admin", "password": "a long enough password"}, 201)
	_, err := pool.Exec(context.Background(), `INSERT INTO sso_providers (id, workspace_id, name, type, issuer, client_id, client_secret_enc, active) VALUES ($1,$2,'idp','oidc','https://idp.example.test','c','\x',true)`, uuid.Must(uuid.NewV7()), tn.ws)
	must(t, err)
	call(t, "PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "members"}, 200)
	session := call(t, "POST", "/api/v1/auth/login", "", map[string]any{"email": email, "password": "a long enough password"}, 200)["token"].(string)
	call(t, "GET", "/api/v1/me", session, nil, 200)
	call(t, "PATCH", "/api/v1/users/"+u["id"].(string), tn.token, map[string]any{"role": "agent"}, 200)
	call(t, "GET", "/api/v1/me", session, nil, 403)
}

func TestMCPHonoursTokenAddressAllowlist(t *testing.T) {
	tn := newTenant(t)
	token := tn.mintToken(tn.admin, nil)
	_, err := pool.Exec(context.Background(), `UPDATE api_tokens SET allowed_cidrs='{203.0.113.0/24}' WHERE token_hash=$1`, auth.Hash(token))
	must(t, err)
	r := do("POST", "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, "Content-Type", "application/json")
	expect(t, r, 403, "")
}

func TestCleanupDropsOnlyLongExpiredShortLivedTokens(t *testing.T) {
	tn := newTenant(t)
	ctx := context.Background()
	add := func(kind, age string) uuid.UUID {
		id := uuid.Must(uuid.NewV7())
		_, hash, prefix := auth.NewToken()
		_, err := pool.Exec(ctx, `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, kind, expires_at)
			VALUES ($1,$2,$3,'t',$4,$5,'{}',$6, now() - $7::interval)`, id, tn.ws, tn.admin, prefix, hash, kind, age)
		must(t, err)
		return id
	}
	gone := []uuid.UUID{add("session", "8 days"), add("oauth", "8 days"), add("assertion", "8 days")}
	kept := []uuid.UUID{add("session", "1 day"), add("pat", "30 days"), add("service", "30 days")}
	must(t, events.Cleanup(ctx, pool))
	count := func(ids []uuid.UUID) (n int) {
		must(t, pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE id = ANY($1)`, ids).Scan(&n))
		return n
	}
	if count(gone) != 0 || count(kept) != len(kept) {
		t.Fatalf("cleanup kept %d of the expired and %d of %d others", count(gone), count(kept), len(kept))
	}
}

func TestSignInRefusesCrossSiteForms(t *testing.T) {
	for _, path := range []string{"/api/v1/setup", "/api/v1/auth/login"} {
		expect(t, do("POST", path, "", map[string]any{}, "Content-Type", "text/plain"), 415, "unsupported_media_type")
	}
}

func TestSetupClosedOnceSetUp(t *testing.T) {
	newTenant(t)
	st := call(t, "GET", "/api/v1/auth/status", "", nil, 200)
	if st["setup_required"] != false {
		t.Fatal("setup must not be offered once a workspace exists")
	}
	call(t, "POST", "/api/v1/setup", "", map[string]any{"organisation": "Evil", "name": "Eve", "email": "eve@example.test", "password": "a long enough password"}, 403)
}

// First run needs a database with nothing in it, so this test makes its own.
func TestFirstRunSetup(t *testing.T) {
	ctx := context.Background()
	name := "setup_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err := pool.Exec(ctx, "CREATE DATABASE "+name)
	must(t, err)
	u, err := url.Parse(cfg.DatabaseURL)
	must(t, err)
	u.Path = "/" + name
	empty, err := db.Open(ctx, u.String(), 12, 1)
	must(t, err)
	t.Cleanup(func() {
		empty.Close()
		_, _ = pool.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
	})
	_, err = db.Migrate(ctx, empty)
	must(t, err)
	fresh := httptest.NewServer(api.NewServer(cfg, empty, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	t.Cleanup(fresh.Close)

	send := func(method, path, token string, body any) (int, map[string]any) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, fresh.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, nil
		}
		defer res.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}

	if _, st := send("GET", "/api/v1/auth/status", "", nil); st["setup_required"] != true {
		t.Fatalf("an empty install must ask for setup: %v", st)
	}
	if code, _ := send("POST", "/api/v1/setup", "", map[string]any{"organisation": "Acme", "name": "Ada", "email": "ada@acme.test", "password": "short"}); code != 422 {
		t.Fatalf("a short password: %d", code)
	}

	// Several submissions at once: exactly one wins.
	codes := make([]int, 6)
	tokens := make([]string, 6)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body := send("POST", "/api/v1/setup", "", map[string]any{"organisation": "Acme", "name": "Ada", "email": fmt.Sprintf("ada%d@acme.test", i), "password": "a long enough password"})
			codes[i] = code
			tokens[i], _ = body["token"].(string)
		}()
	}
	wg.Wait()
	winner := -1
	for i, c := range codes {
		switch {
		case c == 201 && winner < 0:
			winner = i
		case c != 403:
			t.Fatalf("setup must succeed exactly once: %v", codes)
		}
	}
	if winner < 0 {
		t.Fatalf("no setup succeeded: %v", codes)
	}
	code, me := send("GET", "/api/v1/me", tokens[winner], nil)
	if code != 200 || me["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("setup must sign in an admin: %d %v", code, me)
	}
	if code, body := send("POST", "/api/v1/auth/login", "", map[string]any{"email": fmt.Sprintf("ADA%d@acme.test", winner), "password": "a long enough password"}); code != 200 || body["token"] == nil {
		t.Fatalf("sign in afterwards: %d %v", code, body)
	}
	if _, st := send("GET", "/api/v1/auth/status", "", nil); st["setup_required"] != false {
		t.Fatalf("setup must close: %v", st)
	}
}
