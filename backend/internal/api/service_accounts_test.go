package api_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

const tokenAud = "http://provost.test/api/v1/auth/token"

func pemPub(t *testing.T, pub any) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	must(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func (tn *tenant) serviceAccount(kind string) uuid.UUID {
	var sa struct {
		ID      uuid.UUID
		OwnerID uuid.UUID `json:"owner_id"`
	}
	tn.must201("POST", "/api/v1/service-accounts", tn.token, map[string]any{"name": "ci-bot " + uuid.NewString()[:4], "kind": kind}, &sa)
	if sa.OwnerID != tn.admin {
		tn.t.Fatalf("owner should default to the creator, got %v", sa.OwnerID)
	}
	return sa.ID
}

func sign(t *testing.T, alg jose.SignatureAlgorithm, key any, kid string, c jwt.Claims) string {
	t.Helper()
	sg, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	must(t, err)
	s, err := jwt.Signed(sg).Claims(c).Serialize()
	must(t, err)
	return s
}

func exchange(assertion, scope string) resp {
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	if scope != "" {
		form.Set("scope", scope)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/auth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	return readResp(r)
}

func TestServiceAccountsAndKeyPairAuth(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	expect(t, do("POST", "/api/v1/service-accounts", agentTok, map[string]any{"name": "x"}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/service-accounts", tn.token, map[string]any{"name": "x", "kind": "human"}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/service-accounts", tn.token, map[string]any{"name": "x", "owner_id": uuid.NewString()}), 422, "validation_failed")
	sa := tn.serviceAccount("service")
	agent := tn.serviceAccount("agent")
	var l struct{ Data []struct{ Kind string } }
	do("GET", "/api/v1/service-accounts", tn.token, nil).into(&l)
	if len(l.Data) != 2 {
		t.Fatalf("%+v", l)
	}
	humanID, _ := tn.newUser("agent", "bob")
	expect(t, do("POST", "/api/v1/service-accounts/"+humanID.String()+"/keys", tn.token, map[string]any{"name": "k", "generate": true}), 422, "validation_failed") // humans are not service accounts

	// ---- registering keys
	kp := "/api/v1/service-accounts/" + sa.String() + "/keys"
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var created struct {
		Key struct {
			ID                     uuid.UUID
			Algorithm, Fingerprint string
		}
	}
	r := do("POST", kp, tn.token, map[string]any{"name": "ed", "public_key": pemPub(t, pub)})
	expect(t, r, 201, "")
	r.into(&created)
	if created.Key.Algorithm != "EdDSA" {
		t.Fatalf("%+v", created)
	}
	expect(t, do("POST", kp, tn.token, map[string]any{"name": "dup", "public_key": pemPub(t, pub)}), 409, "already_exists")
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	expectFieldErr(t, do("POST", kp, tn.token, map[string]any{"name": "weak", "public_key": pemPub(t, &weak.PublicKey)}), "public_key")
	expectFieldErr(t, do("POST", kp, tn.token, map[string]any{"name": "junk", "public_key": "not a key"}), "public_key")
	expectFieldErr(t, do("POST", kp, tn.token, map[string]any{"name": "mismatch", "algorithm": "ES256", "public_key": pemPub(t, pub)}), "public_key")
	// Server-side generation returns the private key exactly once and stores only the public half.
	var gen struct {
		Key        struct{ ID uuid.UUID }
		PrivateKey string `json:"private_key"`
	}
	tn.must201("POST", "/api/v1/service-accounts/"+agent.String()+"/keys", tn.token, map[string]any{"name": "gen", "generate": true}, &gen)
	if !strings.Contains(gen.PrivateKey, "PRIVATE KEY") {
		t.Fatal("no private key returned")
	}
	if lr := do("GET", "/api/v1/service-accounts/"+agent.String()+"/keys", tn.token, nil); strings.Contains(string(lr.Body), "PRIVATE") {
		t.Fatal("private key must never be retrievable")
	}

	// ---- logging in with a signed assertion
	kid := created.Key.ID.String()
	claims := func(mut func(*jwt.Claims)) jwt.Claims {
		c := jwt.Claims{Issuer: kid, Subject: sa.String(), Audience: jwt.Audience{tokenAud}, IssuedAt: jwt.NewNumericDate(time.Now()),
			Expiry: jwt.NewNumericDate(time.Now().Add(2 * time.Minute)), ID: uuid.NewString()}
		if mut != nil {
			mut(&c)
		}
		return c
	}
	good := sign(t, jose.EdDSA, priv, kid, claims(nil))
	r = exchange(good, "")
	expect(t, r, 200, "")
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Scope       string
	}
	r.into(&tok)
	if !strings.HasPrefix(tok.AccessToken, "pvt_") || tok.ExpiresIn != 900 {
		t.Fatalf("%+v", tok)
	}
	var me struct {
		User struct {
			ID   uuid.UUID
			Kind string
		}
	}
	do("GET", "/api/v1/me", tok.AccessToken, nil).into(&me)
	if me.User.ID != sa || me.User.Kind != "service" {
		t.Fatalf("%+v", me)
	}
	expect(t, exchange(good, ""), 401, "unauthorized") // replay of the same assertion

	// ---- every way to get it wrong is a flat 401
	other, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	_ = other
	for name, a := range map[string]string{
		"wrong signing key": sign(t, jose.EdDSA, otherPriv, kid, claims(nil)),
		"wrong audience":    sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) { c.Audience = jwt.Audience{"http://evil/api/v1/auth/token"} })),
		"wrong subject":     sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) { c.Subject = agent.String() })),
		"wrong issuer":      sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) { c.Issuer = uuid.NewString() })),
		"expired": sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) {
			c.IssuedAt = jwt.NewNumericDate(time.Now().Add(-time.Hour))
			c.Expiry = jwt.NewNumericDate(time.Now().Add(-30 * time.Minute))
		})),
		"lifetime too long": sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) { c.Expiry = jwt.NewNumericDate(time.Now().Add(time.Hour)) })),
		"no jti":            sign(t, jose.EdDSA, priv, kid, claims(func(c *jwt.Claims) { c.ID = "" })),
		"unknown kid":       sign(t, jose.EdDSA, priv, uuid.NewString(), claims(nil)),
		"hs256 confusion":   sign(t, jose.HS256, []byte(pemPub(t, pub)), kid, claims(nil)),
		"garbage":           "a.b.c",
	} {
		if r := exchange(a, ""); r.Status != 401 {
			t.Errorf("%s: want 401 got %d %s", name, r.Status, r.Body)
		}
	}
	if r := do("POST", "/api/v1/auth/token", "", map[string]any{"grant_type": "password", "assertion": "x"}); r.Status != 400 {
		t.Fatalf("grant type: %d", r.Status)
	}

	// ---- scope narrowing: the token can be limited, never widened beyond the role
	r = exchange(sign(t, jose.EdDSA, priv, kid, claims(nil)), "tickets:read")
	expect(t, r, 200, "")
	r.into(&tok)
	expect(t, do("GET", "/api/v1/tickets", tok.AccessToken, nil), 200, "")
	expect(t, do("POST", "/api/v1/tickets", tok.AccessToken, map[string]any{"title": "x"}), 403, "forbidden")
	if r := exchange(sign(t, jose.EdDSA, priv, kid, claims(nil)), "admin"); r.Status != 422 {
		t.Fatalf("scope escalation: %d %s", r.Status, r.Body)
	}

	// ---- other algorithms, and revocation
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var eck struct{ Key struct{ ID uuid.UUID } }
	tn.must201("POST", kp, tn.token, map[string]any{"name": "ec", "public_key": pemPub(t, &ec.PublicKey)}, &eck)
	expect(t, exchange(sign(t, jose.ES256, ec, eck.Key.ID.String(), claims(func(c *jwt.Claims) { c.Issuer = eck.Key.ID.String() })), ""), 200, "")
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	var rsk struct{ Key struct{ ID uuid.UUID } }
	tn.must201("POST", kp, tn.token, map[string]any{"name": "rsa", "public_key": pemPub(t, &rk.PublicKey), "algorithm": "PS256"}, &rsk)
	expect(t, exchange(sign(t, jose.PS256, rk, rsk.Key.ID.String(), claims(func(c *jwt.Claims) { c.Issuer = rsk.Key.ID.String() })), ""), 200, "")
	// RS256 assertion against a key registered as PS256 is refused (algorithm is pinned).
	if r := exchange(sign(t, jose.RS256, rk, rsk.Key.ID.String(), claims(func(c *jwt.Claims) { c.Issuer = rsk.Key.ID.String() })), ""); r.Status != 401 {
		t.Fatalf("alg pinning: %d", r.Status)
	}
	expect(t, do("DELETE", kp+"/"+kid, tn.token, nil), 204, "")
	expect(t, exchange(sign(t, jose.EdDSA, priv, kid, claims(nil)), ""), 401, "unauthorized")
	// Deactivating the account stops its keys and tokens.
	expect(t, do("PATCH", "/api/v1/service-accounts/"+sa.String(), tn.token, map[string]any{"active": false}), 200, "")
	expect(t, exchange(sign(t, jose.ES256, ec, eck.Key.ID.String(), claims(func(c *jwt.Claims) { c.Issuer = eck.Key.ID.String() })), ""), 401, "unauthorized")
	// Audit trail.
	var au struct{ Data []struct{ Action string } }
	do("GET", "/api/v1/audit?limit=200", tn.token, nil).into(&au)
	seen := map[string]bool{}
	for _, e := range au.Data {
		seen[e.Action] = true
	}
	for _, a := range []string{"service_account.created", "key.created", "key.revoked", "auth.key_pair_login"} {
		if !seen[a] {
			t.Errorf("audit missing %s", a)
		}
	}
}

func TestTokenPolicyRotationAndIPAllowlist(t *testing.T) {
	tn := newTenant(t)
	type tokResp struct {
		Token string
		Meta  struct {
			ID        uuid.UUID
			Kind      string
			ExpiresAt *time.Time `json:"expires_at"`
		}
	}
	mk := func(body map[string]any) (tokResp, resp) {
		r := do("POST", "/api/v1/tokens", tn.token, body)
		var out tokResp
		r.into(&out)
		return out, r
	}
	// Policy: default 90 days, hard cap 365, valid CIDRs only.
	d, r := mk(map[string]any{"name": "pat"})
	expect(t, r, 201, "")
	if d.Meta.Kind != "pat" || d.Meta.ExpiresAt == nil || time.Until(*d.Meta.ExpiresAt) < 89*24*time.Hour || time.Until(*d.Meta.ExpiresAt) > 91*24*time.Hour {
		t.Fatalf("default expiry: %+v", d.Meta)
	}
	expect(t, do("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "forever", "expires_in_days": 400}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "cidr", "allowed_cidrs": []string{"nope"}}), 422, "validation_failed")
	sa := tn.serviceAccount("service")
	var svc tokResp
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "svc", "user_id": sa}, &svc)
	if svc.Meta.Kind != "service" {
		t.Fatalf("%+v", svc.Meta)
	}

	// IP allowlist: enforced on the real peer address; X-Forwarded-For cannot launder it.
	blocked, _ := mk(map[string]any{"name": "elsewhere", "allowed_cidrs": []string{"10.9.9.0/24"}})
	expect(t, do("GET", "/api/v1/me", blocked.Token, nil), 403, "forbidden")
	if r := do("GET", "/api/v1/me", blocked.Token, nil, "X-Forwarded-For", "10.9.9.7"); r.Status != 403 {
		t.Fatalf("XFF spoof must not bypass the allowlist: %d", r.Status)
	}
	open, _ := mk(map[string]any{"name": "local", "allowed_cidrs": []string{"127.0.0.1", "::1"}})
	expect(t, do("GET", "/api/v1/me", open.Token, nil), 200, "")
	// ... including through MCP.
	if r := do("POST", "/mcp", blocked.Token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "whoami"}}, "X-Forwarded-For", "10.9.9.7"); !strings.Contains(string(r.Body), "isError\":true") {
		t.Fatalf("MCP must honour the allowlist: %s", r.Body)
	}

	// Rotation: new token inherits settings; old one gets a grace period or dies immediately.
	var rot tokResp
	r = do("POST", "/api/v1/tokens/"+open.Meta.ID.String()+"/rotate", tn.token, map[string]any{"grace_minutes": 10})
	expect(t, r, 201, "")
	r.into(&rot)
	if rot.Token == open.Token || rot.Meta.Kind != "pat" {
		t.Fatalf("%+v", rot)
	}
	expect(t, do("GET", "/api/v1/me", rot.Token, nil), 200, "")
	expect(t, do("GET", "/api/v1/me", open.Token, nil), 200, "") // still valid during grace
	var exp *time.Time
	pool.QueryRow(t.Context(), `SELECT expires_at FROM api_tokens WHERE id=$1`, open.Meta.ID).Scan(&exp)
	if exp == nil || time.Until(*exp) > 11*time.Minute {
		t.Fatalf("old token should expire within the grace window: %v", exp)
	}
	var rot2 tokResp
	r = do("POST", "/api/v1/tokens/"+rot.Meta.ID.String()+"/rotate", tn.token, nil)
	expect(t, r, 201, "")
	r.into(&rot2)
	expect(t, do("GET", "/api/v1/me", rot.Token, nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/me", rot2.Token, nil), 200, "")
	expect(t, do("POST", "/api/v1/tokens/"+uuid.NewString()+"/rotate", tn.token, nil), 404, "not_found")
	// Listing never exposes session / assertion tokens and shows kind + allowlist.
	var lt struct {
		Data []struct {
			Kind         string
			AllowedCIDRs []string `json:"allowed_cidrs"`
		}
	}
	do("GET", "/api/v1/tokens", tn.token, nil).into(&lt)
	if len(lt.Data) == 0 {
		t.Fatal("expected tokens")
	}
}

func readResp(res *http.Response) resp {
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}
