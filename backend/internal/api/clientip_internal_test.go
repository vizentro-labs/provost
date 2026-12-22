package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vizentro-labs/provost/internal/config"
)

// A platform proxy that always overwrites its client-IP header (Fly-Client-IP) is the
// most reliable source; without the setting, behaviour is unchanged.
func TestClientIPHeader(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.16.0.9:4000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.7")
	req.Header.Set("Fly-Client-IP", "192.0.2.44")

	cases := []struct {
		name string
		cfg  config.Config
		want string
	}{
		{"no proxy settings: the socket address", config.Config{}, "172.16.0.9"},
		{"trusted proxy: last X-Forwarded-For entry", config.Config{TrustProxy: true}, "198.51.100.7"},
		{"client IP header wins", config.Config{TrustProxy: true, ClientIPHeader: "Fly-Client-IP"}, "192.0.2.44"},
	}
	for _, c := range cases {
		s := &Server{cfg: &c.cfg}
		if got := s.clientIP(req); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}

	// A missing or malformed header falls back instead of trusting junk.
	s := &Server{cfg: &config.Config{ClientIPHeader: "Fly-Client-IP"}}
	for _, v := range []string{"", "not-an-ip", "192.0.2.44, 10.0.0.1"} {
		req.Header.Set("Fly-Client-IP", v)
		if got := s.clientIP(req); got != "172.16.0.9" {
			t.Errorf("header %q: got %s, want the socket address", v, got)
		}
	}
}

// A proxy may add its entry as a header line of its own; the client's line comes first and must not win.
func TestClientIPRepeatedForwardedHeader(t *testing.T) {
	s := &Server{cfg: &config.Config{TrustProxy: true}}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.16.0.9:4000"
	req.Header["X-Forwarded-For"] = []string{"10.0.0.1", "203.0.113.9, 198.51.100.7"}
	if got := s.clientIP(req); got != "198.51.100.7" {
		t.Errorf("got %s, want the proxy's entry", got)
	}
}

func TestHSTSOnlyOverHTTPS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	for url, want := range map[string]bool{"https://desk.example.com": true, "http://localhost:8080": false, "": false} {
		s := &Server{cfg: &config.Config{PublicURL: url}}
		rec := httptest.NewRecorder()
		s.withHSTS(ok).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if got := rec.Header().Get("Strict-Transport-Security") != ""; got != want {
			t.Errorf("%q: HSTS sent = %v, want %v", url, got, want)
		}
	}
}
