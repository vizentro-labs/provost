package licence

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestLicence(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key := base64.StdEncoding.EncodeToString(pub)
	now := time.Now()
	good := Sign(priv, Payload{Customer: "Acme", Features: []string{MultiSSO, SCIM}, IssuedAt: now, ExpiresAt: now.Add(24 * time.Hour)})

	if m := New("", ""); !m.Allows(MultiSSO) || m.Enforced() {
		t.Fatal("community build must allow everything")
	}
	if m := New(key, ""); m.Allows(MultiSSO) || m.Status().Message != "no licence installed" {
		t.Fatal("missing licence must gate")
	}
	m := New(key, good)
	if !m.Allows(MultiSSO) || !m.Allows(SCIM) || m.Allows(CustomRoles) {
		t.Fatalf("feature set wrong: %+v", m.Status())
	}

	// tampering and foreign keys
	body, sig, _ := strings.Cut(good, ".")
	forged := base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(mustDecode(body)), "multi_sso", "multi_sso\",\"custom_roles", 1))) + "." + sig
	if New(key, forged).Allows(CustomRoles) {
		t.Fatal("tampered payload accepted")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if New(key, Sign(other, Payload{Features: AllFeatures, ExpiresAt: now.Add(time.Hour)})).Allows(MultiSSO) {
		t.Fatal("licence signed by another key accepted")
	}
	if New("bogus", good).Status().Valid {
		t.Fatal("bad vendor key accepted")
	}

	// expiry and grace
	m.now = func() time.Time { return now.Add(24*time.Hour + Grace/2) }
	if !m.Allows(MultiSSO) || !m.Status().InGrace {
		t.Fatal("grace period not honoured")
	}
	m.now = func() time.Time { return now.Add(24*time.Hour + Grace + time.Minute) }
	if m.Allows(MultiSSO) || !m.Status().Expired {
		t.Fatal("expired licence still allowed")
	}
}

func mustDecode(s string) []byte {
	b, _ := base64.RawURLEncoding.DecodeString(s)
	return b
}
