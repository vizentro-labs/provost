package api_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/licence"
)

// gatedDo calls a server built with a vendor key (an official, licence-enforcing build).
func gatedDo(url, method, path, token string, body any) resp {
	old := srv.URL
	srv.URL = url
	defer func() { srv.URL = old }()
	return do(method, path, token, body)
}

func TestLicenceGating(t *testing.T) {
	tn := newTenant(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key := base64.StdEncoding.EncodeToString(pub)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	start := func(lic string) *httptest.Server {
		c := *cfg
		c.LicenceVendorKey, c.Licence = key, lic
		return httptest.NewServer(api.NewServer(&c, pool, log).Handler())
	}
	// no licence: community features work, enterprise ones answer 402
	none := start("")
	defer none.Close()
	expect(t, gatedDo(none.URL, "GET", "/api/v1/tickets", tn.token, nil), 200, "")
	expect(t, gatedDo(none.URL, "GET", "/api/v1/roles", tn.token, nil), 402, "licence_required")
	expect(t, gatedDo(none.URL, "GET", "/api/v1/audit/export", tn.token, nil), 402, "licence_required")
	if r := gatedDo(none.URL, "GET", "/api/v1/auth/saml/"+tn.ws.String()+"/metadata", "", nil); r.Status == 402 {
		t.Fatalf("SAML endpoints are free and must not answer 402: %s", r.Body)
	}
	r := gatedDo(none.URL, "GET", "/api/v1/licence", tn.token, nil)
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), `"enforced":true`) || !strings.Contains(string(r.Body), "no licence installed") {
		t.Fatalf("%s", r.Body)
	}

	// a licence with only custom_roles
	now := time.Now()
	one := start(licence.Sign(priv, licence.Payload{Customer: "Acme", Features: []string{licence.CustomRoles}, IssuedAt: now, ExpiresAt: now.Add(time.Hour)}))
	defer one.Close()
	expect(t, gatedDo(one.URL, "GET", "/api/v1/roles", tn.token, nil), 200, "")
	expect(t, gatedDo(one.URL, "GET", "/api/v1/audit/export", tn.token, nil), 402, "licence_required")
	// one sign-in provider is free; a second needs multi_sso
	idp := newSAMLIdP(t)
	mk := func(url, name string) resp {
		return gatedDo(url, "POST", "/api/v1/sso/providers", tn.token, map[string]any{"type": "saml", "name": name, "metadata_xml": idp.metadataXML()})
	}
	expect(t, mk(one.URL, "First"), 201, "")
	expect(t, mk(one.URL, "Second"), 402, "licence_required")
	multi := start(licence.Sign(priv, licence.Payload{Customer: "Acme", Features: []string{licence.MultiSSO}, IssuedAt: now, ExpiresAt: now.Add(time.Hour)}))
	defer multi.Close()
	expect(t, mk(multi.URL, "Second"), 201, "")

	// expired beyond grace
	old := start(licence.Sign(priv, licence.Payload{Customer: "Acme", Features: licence.AllFeatures, IssuedAt: now.Add(-90 * 24 * time.Hour), ExpiresAt: now.Add(-30 * 24 * time.Hour)}))
	defer old.Close()
	expect(t, gatedDo(old.URL, "GET", "/api/v1/roles", tn.token, nil), 402, "licence_required")

	// the shared community-build server is unaffected
	expect(t, do("GET", "/api/v1/roles", tn.token, nil), 200, "")
	_ = http.StatusOK
}
