package api_test

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/vizentro-labs/provost/internal/api"
)

func TestAdminMonitoring(t *testing.T) {
	tn := newTenant(t)
	s := api.NewServer(cfg, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	for i := 0; i < 20; i++ {
		gatedDo(ts.URL, "GET", "/api/v1/tickets", tn.token, nil)
	}
	s.SampleMonitor()

	var m struct {
		Points []struct {
			Requests int64   `json:"requests"`
			P95      float64 `json:"p95_ms"`
		}
		Slowest []struct {
			Route    string `json:"route"`
			Requests int64  `json:"requests"`
		} `json:"slowest_routes"`
	}
	r := gatedDo(ts.URL, "GET", "/api/v1/admin/monitoring", tn.token, nil)
	expect(t, r, 200, "")
	r.into(&m)
	if len(m.Points) != 1 || m.Points[0].Requests < 20 || m.Points[0].P95 <= 0 {
		t.Fatalf("one minute with the 20 requests we made: %+v", m.Points)
	}
	found := false
	for _, x := range m.Slowest {
		found = found || (x.Route == "GET /api/v1/tickets" && x.Requests >= 20)
	}
	if !found {
		t.Fatalf("the busy route should be listed: %+v", m.Slowest)
	}
	// admins only
	_, agent := tn.newUser("agent", "ann")
	expect(t, gatedDo(ts.URL, "GET", "/api/v1/admin/monitoring", agent, nil), 403, "forbidden")
}
