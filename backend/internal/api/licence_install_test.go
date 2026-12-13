package api_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/licence"
)

func TestLicenceInstall(t *testing.T) {
	tn := newTenant(t)
	_, agent := tn.newUser("agent", "lic-agent")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key := base64.StdEncoding.EncodeToString(pub)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `DELETE FROM instance_licence`)
	must(t, err)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM instance_licence`) })

	start := func(env string) *httptest.Server {
		c := *cfg
		c.LicenceVendorKey, c.Licence = key, env
		s := httptest.NewServer(api.NewServer(&c, pool, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
		t.Cleanup(s.Close)
		return s
	}
	now := time.Now()
	good := licence.Sign(priv, licence.Payload{Customer: "Acme", Features: []string{licence.CustomRoles}, IssuedAt: now, ExpiresAt: now.Add(time.Hour)})
	a := start("")

	expect(t, gatedDo(a.URL, "PUT", "/api/v1/licence", agent, map[string]any{"licence": good}), 403, "")
	expect(t, gatedDo(a.URL, "PUT", "/api/v1/licence", tn.token, map[string]any{"licence": "nonsense"}), 422, "")
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	forged := licence.Sign(other, licence.Payload{Customer: "Acme", Features: licence.AllFeatures, IssuedAt: now, ExpiresAt: now.Add(time.Hour)})
	expect(t, gatedDo(a.URL, "PUT", "/api/v1/licence", tn.token, map[string]any{"licence": forged}), 422, "")
	stale := licence.Sign(priv, licence.Payload{Customer: "Acme", Features: licence.AllFeatures, IssuedAt: now.Add(-90 * 24 * time.Hour), ExpiresAt: now.Add(-30 * 24 * time.Hour)})
	expect(t, gatedDo(a.URL, "PUT", "/api/v1/licence", tn.token, map[string]any{"licence": stale}), 422, "")
	expect(t, gatedDo(a.URL, "GET", "/api/v1/roles", tn.token, nil), 402, "licence_required")

	// install; a key wrapped across lines is accepted
	wrapped := good[:40] + "\n" + good[40:]
	r := gatedDo(a.URL, "PUT", "/api/v1/licence", tn.token, map[string]any{"licence": wrapped})
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), `"source":"console"`) || !strings.Contains(string(r.Body), `"customer":"Acme"`) {
		t.Fatalf("%s", r.Body)
	}
	expect(t, gatedDo(a.URL, "GET", "/api/v1/roles", tn.token, nil), 200, "")

	// another server (a replica, or after a restart) loads it from the database
	b := start("")
	expect(t, gatedDo(b.URL, "GET", "/api/v1/roles", tn.token, nil), 200, "")

	// an environment licence takes precedence and cannot be changed from the console
	envLic := licence.Sign(priv, licence.Payload{Customer: "Env Co", Features: []string{licence.AuditExport}, IssuedAt: now, ExpiresAt: now.Add(time.Hour)})
	e := start(envLic)
	r = gatedDo(e.URL, "GET", "/api/v1/licence", tn.token, nil)
	if !strings.Contains(string(r.Body), `"source":"environment"`) || !strings.Contains(string(r.Body), "Env Co") {
		t.Fatalf("%s", r.Body)
	}
	expect(t, gatedDo(e.URL, "PUT", "/api/v1/licence", tn.token, map[string]any{"licence": good}), 409, "managed_by_environment")
	expect(t, gatedDo(e.URL, "DELETE", "/api/v1/licence", tn.token, nil), 409, "managed_by_environment")

	// the community build has nothing to install
	expect(t, do("PUT", "/api/v1/licence", tn.token, map[string]any{"licence": good}), 409, "community_build")

	// remove
	r = gatedDo(a.URL, "DELETE", "/api/v1/licence", tn.token, nil)
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), "no licence installed") {
		t.Fatalf("%s", r.Body)
	}
	expect(t, gatedDo(a.URL, "GET", "/api/v1/roles", tn.token, nil), 402, "licence_required")

	var n int
	must(t, pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action IN ('licence.installed','licence.removed')`, tn.ws).Scan(&n))
	if n != 2 {
		t.Fatalf("audit entries = %d, want 2", n)
	}
}
