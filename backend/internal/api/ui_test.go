package api_test

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/vizentro-labs/provost/internal/api"
)

func TestConsoleServedWithStrictHeaders(t *testing.T) {
	api.ResetOAuthLimit()
	for _, path := range []string{"/", "/oauth/consent?client_id=x", "/login", "/admin", "/admin/people", "/portal/f/vpn", "/ui/admin"} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(b), "<title>Provost</title>") {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		csp := res.Header.Get("Content-Security-Policy")
		// Scripts stay locked to our own origin; only styles may be inline (the component library positions popovers with style attributes).
		if !strings.Contains(csp, "script-src 'self';") || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'none'") {
			t.Fatalf("csp %q", csp)
		}
	}
	// The built app's script is served from the embedded assets.
	res, _ := http.Get(srv.URL + "/")
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	m := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindSubmatch(page)
	if m == nil {
		t.Fatalf("index.html does not reference a built script: %s", page)
	}
	res, _ = http.Get(srv.URL + string(m[1]))
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("script %d", res.StatusCode)
	}
	// The page routes must not swallow API mistakes.
	for _, path := range []string{"/api/v1/nope", "/nope"} {
		res, _ = http.Get(srv.URL + path)
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("%s: %d, want 404", path, res.StatusCode)
		}
	}
	// client info for the consent screen
	var cl struct {
		ClientID string `json:"client_id"`
	}
	r := do("POST", "/oauth/register", "", map[string]any{"client_name": "<b>x</b>", "redirect_uris": []string{"https://app.example/cb"}})
	expect(t, r, 201, "")
	r.into(&cl)
	expect(t, do("GET", "/oauth/clients/"+cl.ClientID, "", nil), 200, "")
	expect(t, do("GET", "/oauth/clients/nope", "", nil), 404, "")
}
