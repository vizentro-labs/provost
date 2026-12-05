package api_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
)

// mintKind inserts a token of the given kind (pat | service | session | assertion).
func (tn *tenant) mintKind(user uuid.UUID, kind string) string {
	plain, hash, prefix := auth.NewToken()
	_, err := pool.Exec(context.Background(), `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, kind, expires_at)
		VALUES ($1,$2,$3,'t',$4,$5,'{}',$6, now() + interval '1 hour')`, uuid.Must(uuid.NewV7()), tn.ws, user, prefix, hash, kind)
	must(tn.t, err)
	return plain
}

func (tn *tenant) addProvider() {
	_, err := pool.Exec(context.Background(), `INSERT INTO sso_providers (id, workspace_id, name, type, issuer, client_id, client_secret_enc)
		VALUES ($1,$2,'IdP','oidc','https://idp.test','c','\x00')`, uuid.Must(uuid.NewV7()), tn.ws)
	must(tn.t, err)
}

func TestSSOEnforcement(t *testing.T) {
	tn := newTenant(t)
	agentID, agentPAT := tn.newUser("agent", "ann")
	expect(t, do("GET", "/api/v1/me", agentPAT, nil), 200, "")

	var w struct {
		SSOEnforcement string `json:"sso_enforcement"`
	}
	do("GET", "/api/v1/workspace", agentPAT, nil).into(&w)
	if w.SSOEnforcement != "off" {
		t.Fatalf("default should be off: %+v", w)
	}
	expect(t, do("PATCH", "/api/v1/workspace", agentPAT, map[string]any{"sso_enforcement": "members"}), 403, "forbidden")
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "bogus"}), 422, "validation_failed")
	// Without an active provider nobody could sign in, so enforcement is refused.
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "members"}), 422, "validation_failed")
	tn.addProvider()

	// 'all' from a human admin's own PAT would revoke that very token: refused.
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "all"}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"sso_enforcement": "members"}), 200, "")

	// Members lose their PATs; admins keep theirs as break-glass.
	expect(t, do("GET", "/api/v1/me", agentPAT, nil), 403, "forbidden")
	expect(t, do("GET", "/api/v1/me", tn.token, nil), 200, "")
	expect(t, do("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "x", "user_id": agentID}), 403, "forbidden")

	// SSO sessions and service accounts are unaffected.
	expect(t, do("GET", "/api/v1/me", tn.mintKind(agentID, "session"), nil), 200, "")
	sa := tn.serviceAccount("service")
	var st struct{ Token string }
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "ci", "user_id": sa}, &st)
	expect(t, do("GET", "/api/v1/me", st.Token, nil), 200, "")

	// A session may switch enforcement to 'all', which also ends admin PATs.
	adminSession := tn.mintKind(tn.admin, "session")
	expect(t, do("PATCH", "/api/v1/workspace", adminSession, map[string]any{"sso_enforcement": "all"}), 200, "")
	expect(t, do("GET", "/api/v1/me", tn.token, nil), 403, "forbidden")
	expect(t, do("GET", "/api/v1/me", adminSession, nil), 200, "")

	// Turning it off restores PATs immediately (the auth cache is flushed).
	expect(t, do("PATCH", "/api/v1/workspace", adminSession, map[string]any{"sso_enforcement": "off"}), 200, "")
	expect(t, do("GET", "/api/v1/me", agentPAT, nil), 200, "")
	expect(t, do("GET", "/api/v1/me", tn.token, nil), 200, "")
}

func TestSessionsLogoutAndRevokeAll(t *testing.T) {
	tn := newTenant(t)
	agentID, agentPAT := tn.newUser("agent", "sam")
	s1, s2 := tn.mintKind(agentID, "session"), tn.mintKind(agentID, "session")

	expect(t, do("POST", "/api/v1/auth/logout", agentPAT, nil), 400, "bad_request") // PATs are not sessions
	var l struct{ Data []struct{ Current bool } }
	do("GET", "/api/v1/sessions", s1, nil).into(&l)
	cur := 0
	for _, d := range l.Data {
		if d.Current {
			cur++
		}
	}
	if len(l.Data) != 2 || cur != 1 {
		t.Fatalf("want 2 sessions, 1 current: %+v", l)
	}
	expect(t, do("POST", "/api/v1/auth/logout", s1, nil), 204, "")
	expect(t, do("GET", "/api/v1/me", s1, nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/me", s2, nil), 200, "")

	s3 := tn.mintKind(agentID, "session")
	var rv struct{ Revoked int }
	do("DELETE", "/api/v1/sessions", s3, nil).into(&rv)
	if rv.Revoked != 2 { // s2 and s3
		t.Fatalf("revoked %d", rv.Revoked)
	}
	expect(t, do("GET", "/api/v1/me", s2, nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/me", agentPAT, nil), 200, "") // PATs untouched by "log out everywhere"

	// Admin offboarding: kills everything, including PATs.
	expect(t, do("POST", "/api/v1/users/"+agentID.String()+"/revoke-tokens", agentPAT, nil), 403, "forbidden")
	expect(t, do("POST", "/api/v1/users/"+uuid.NewString()+"/revoke-tokens", tn.token, nil), 404, "not_found")
	expect(t, do("POST", "/api/v1/users/"+agentID.String()+"/revoke-tokens", tn.token, map[string]any{"kinds": []string{"nope"}}), 422, "validation_failed")
	s4 := tn.mintKind(agentID, "session")
	var all struct{ Revoked int }
	do("POST", "/api/v1/users/"+agentID.String()+"/revoke-tokens", tn.token, nil).into(&all)
	if all.Revoked != 2 { // the PAT and s4
		t.Fatalf("revoked %d", all.Revoked)
	}
	expect(t, do("GET", "/api/v1/me", agentPAT, nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/me", s4, nil), 401, "unauthorized")
}

func TestAuditExportAndKeyLoginFailureAudit(t *testing.T) {
	tn := newTenant(t)
	sa := tn.serviceAccount("service")
	var gen struct{ Key struct{ ID uuid.UUID } }
	tn.must201("POST", "/api/v1/service-accounts/"+sa.String()+"/keys", tn.token, map[string]any{"name": "k", "generate": true}, &gen)

	// A well-formed assertion signed by the wrong key is recorded against the account.
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	kid := gen.Key.ID.String()
	bad := sign(t, jose.EdDSA, wrong, kid, jwt.Claims{Issuer: kid, Subject: sa.String(), Audience: jwt.Audience{tokenAud},
		IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Minute)), ID: uuid.NewString()})
	expect(t, exchange(bad, ""), 401, "unauthorized")

	r := do("GET", "/api/v1/audit/export", tn.token, nil)
	expect(t, r, 200, "")
	if ct := r.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content type %q", ct)
	}
	type row struct {
		ID     uuid.UUID
		Action string
		Data   map[string]any
	}
	var rows []row
	sc := bufio.NewScanner(bytes.NewReader(r.Body))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var x row
		must(t, json.Unmarshal(sc.Bytes(), &x))
		rows = append(rows, x)
	}
	if len(rows) < 2 {
		t.Fatalf("expected several rows, got %d", len(rows))
	}
	failed := false
	for i, x := range rows {
		if i > 0 && x.ID.String() < rows[i-1].ID.String() {
			t.Fatal("export must be oldest first")
		}
		if x.Action == "auth.key_pair_failed" && x.Data["reason"] == "bad signature" {
			failed = true
		}
	}
	if !failed {
		t.Fatalf("failed key login was not audited: %+v", rows)
	}
	// Resume after the first row, and limit.
	r = do("GET", "/api/v1/audit/export?limit=1&after="+rows[0].ID.String(), tn.token, nil)
	expect(t, r, 200, "")
	if n := bytes.Count(r.Body, []byte("\n")); n != 1 {
		t.Fatalf("limit=1 returned %d lines", n)
	}
	var first row
	must(t, json.Unmarshal(bytes.TrimSpace(r.Body), &first))
	if first.ID != rows[1].ID {
		t.Fatal("after= did not resume after the given row")
	}
	expect(t, do("GET", "/api/v1/audit/export?after=junk", tn.token, nil), 400, "bad_request")
	_, agentTok := tn.newUser("agent", "zed")
	expect(t, do("GET", "/api/v1/audit/export", agentTok, nil), 403, "forbidden")
	// Another workspace never sees these rows.
	other := newTenant(t)
	if o := do("GET", "/api/v1/audit/export?action=auth.key_pair_failed", other.token, nil); bytes.Contains(o.Body, []byte(sa.String())) {
		t.Fatal("audit export leaked across workspaces")
	}
	_ = http.StatusOK
}

func TestAuditRetentionDropsOldPartitionsOnly(t *testing.T) {
	ctx := context.Background()
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS audit_log_2019_03 PARTITION OF audit_log FOR VALUES FROM ('2019-03-01') TO ('2019-04-01')`)
	must(t, err)
	var n int
	must(t, pool.QueryRow(ctx, `SELECT provost_drop_audit_partitions(0)`).Scan(&n))
	if n != 0 {
		t.Fatal("retention 0 means keep forever")
	}
	must(t, pool.QueryRow(ctx, `SELECT provost_drop_audit_partitions(90)`).Scan(&n))
	if n < 1 {
		t.Fatal("old partition was not dropped")
	}
	var cur string
	must(t, pool.QueryRow(ctx, `SELECT coalesce(to_regclass('audit_log_' || to_char(now() AT TIME ZONE 'UTC','YYYY_MM'))::text,'')`).Scan(&cur))
	if cur == "" {
		t.Fatal("the current month's partition must survive retention")
	}
}

func TestSecretEndpointsRefuseIdempotencyAndRotationCannotEscalate(t *testing.T) {
	tn := newTenant(t)
	// Responses carrying a token or private key must never be stored for replay.
	r := do("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "x"}, "Idempotency-Key", "k1")
	expect(t, r, 400, "bad_request")
	var n int
	must(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM idempotency_keys WHERE workspace_id=$1 AND response IS NOT NULL AND convert_from(response,'UTF8') LIKE '%pvt_%'`, tn.ws).Scan(&n))
	if n != 0 {
		t.Fatal("a token was persisted by the idempotency store")
	}
	// Ordinary creates keep working with idempotency.
	expect(t, do("POST", "/api/v1/teams", tn.token, map[string]any{"name": "ops"}, "Idempotency-Key", "k2"), 201, "")

	// A read-only token cannot rotate its owner's broader token into a copy it holds.
	agentID, agentFull := tn.newUser("agent", "eve")
	var ro struct{ Token string }
	tn.must201("POST", "/api/v1/tokens", agentFull, map[string]any{"name": "ro", "scopes": []string{"tickets:read"}}, &ro)
	var list struct {
		Data []struct {
			ID     uuid.UUID
			Prefix string
		}
	}
	do("GET", "/api/v1/tokens", agentFull, nil).into(&list)
	var fullID uuid.UUID
	must(t, pool.QueryRow(context.Background(), `SELECT id FROM api_tokens WHERE user_id=$1 AND scopes='{}' LIMIT 1`, agentID).Scan(&fullID))
	expect(t, do("POST", "/api/v1/tokens/"+fullID.String()+"/rotate", ro.Token, nil), 403, "forbidden")
	// Rotating itself (or from the full token) is fine.
	expect(t, do("POST", "/api/v1/tokens/"+fullID.String()+"/rotate", agentFull, map[string]any{"grace_minutes": 5}), 201, "")
}
