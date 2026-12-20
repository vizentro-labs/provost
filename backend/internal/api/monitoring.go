package api

import (
	"context"
	"math"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// The admin monitoring page: request volume, errors and p50/p95/p99 latency over the last day, read from the same
// histograms /metrics exposes. It is a view of THIS process; with several API replicas each shows its own traffic, and a
// real Prometheus is the place for fleet-wide history.

const (
	sampleEvery   = time.Minute
	samplesToKeep = 24 * 60
)

// point is one minute of traffic. Latencies are milliseconds; zero when nothing was served that minute.
type point struct {
	At       time.Time `json:"at"`
	Requests int64     `json:"requests"`
	Errors   int64     `json:"errors"` // 5xx
	P50      float64   `json:"p50_ms"`
	P95      float64   `json:"p95_ms"`
	P99      float64   `json:"p99_ms"`
}

type routeRow struct {
	Route    string  `json:"route"`
	Requests int64   `json:"requests"`
	Errors   int64   `json:"errors"`
	P95      float64 `json:"p95_ms"`
}

// totals is a cumulative snapshot of every route together.
type totals struct {
	buckets [14]int64 // one more than the bucket bounds: the last is +Inf
	count   int64
	errors  int64
}

func (m *Metrics) snapshot() (all totals, byRoute map[string]totals) {
	byRoute = map[string]totals{}
	m.mu.RLock()
	names := make([]string, 0, len(m.routes))
	for r := range m.routes {
		names = append(names, r)
	}
	m.mu.RUnlock()
	for _, r := range names {
		rs := m.stats(r)
		var t totals
		for i := range t.buckets {
			t.buckets[i] = rs.buckets[i].Load()
			all.buckets[i] += t.buckets[i]
		}
		t.count = rs.count.Load()
		all.count += t.count
		rs.counts.Range(func(k, v any) bool {
			if k.(int) >= 500 {
				n := v.(interface{ Load() int64 }).Load()
				t.errors += n
				all.errors += n
			}
			return true
		})
		byRoute[r] = t
	}
	return all, byRoute
}

// quantile estimates a latency in ms from histogram bucket counts by interpolating inside the bucket that holds it.
func quantile(b [14]int64, q float64) float64 {
	var total int64
	for _, n := range b {
		total += n
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	var cum float64
	for i, n := range b {
		next := cum + float64(n)
		if next >= rank && n > 0 {
			lo := 0.0
			if i > 0 {
				lo = buckets[i-1]
			}
			hi := buckets[len(buckets)-1] // the overflow bucket is reported at its lower edge
			if i < len(buckets) {
				hi = buckets[i]
			}
			return (lo + (hi-lo)*(rank-cum)/float64(n)) * 1000
		}
		cum = next
	}
	return buckets[len(buckets)-1] * 1000
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Monitor keeps the last day of per-minute points.
type Monitor struct {
	mu     sync.Mutex
	start  time.Time
	last   totals
	points []point
}

func newMonitor() *Monitor { return &Monitor{start: time.Now()} }

// Sample records what happened since the previous sample.
func (mo *Monitor) Sample(m *Metrics, now time.Time) {
	cur, _ := m.snapshot()
	mo.mu.Lock()
	defer mo.mu.Unlock()
	var d totals
	for i := range d.buckets {
		d.buckets[i] = cur.buckets[i] - mo.last.buckets[i]
	}
	d.count, d.errors = cur.count-mo.last.count, cur.errors-mo.last.errors
	mo.last = cur
	mo.points = append(mo.points, point{At: now.UTC().Truncate(time.Second), Requests: d.count, Errors: d.errors,
		P50: round1(quantile(d.buckets, 0.50)), P95: round1(quantile(d.buckets, 0.95)), P99: round1(quantile(d.buckets, 0.99))})
	if len(mo.points) > samplesToKeep {
		mo.points = mo.points[len(mo.points)-samplesToKeep:]
	}
}

// RunMonitor samples once a minute, and reloads a console-installed licence, until ctx ends. Call it once per API process.
func (s *Server) RunMonitor(ctx context.Context) {
	t := time.NewTicker(sampleEvery)
	defer t.Stop()
	lt := time.NewTicker(licenceReloadEvery) // pick up a licence another replica installed
	defer lt.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.monitor.Sample(s.metrics, now)
		case <-lt.C:
			loadLicence(ctx, s.lic, s.pool, s.log)
		}
	}
}

func (s *Server) adminMonitoring(w http.ResponseWriter, _ *http.Request, _ *auth.Principal) error {
	_, byRoute := s.metrics.snapshot()
	routes := make([]routeRow, 0, len(byRoute))
	for r, t := range byRoute {
		if t.count > 0 {
			routes = append(routes, routeRow{r, t.count, t.errors, round1(quantile(t.buckets, 0.95))})
		}
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].P95 > routes[j].P95 })
	if len(routes) > 15 {
		routes = routes[:15]
	}
	s.monitor.mu.Lock()
	pts := append([]point{}, s.monitor.points...)
	started := s.monitor.start
	s.monitor.mu.Unlock()
	httpx.WriteJSON(w, 200, map[string]any{"since": started.UTC(), "interval_seconds": int(sampleEvery.Seconds()), "points": pts, "slowest_routes": routes})
	return nil
}

// SampleMonitor takes a sample now. RunMonitor does this every minute; tests and tooling can call it directly.
func (s *Server) SampleMonitor() { s.monitor.Sample(s.metrics, time.Now()) }
