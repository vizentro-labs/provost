package api

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Metrics is a tiny dependency-free Prometheus exposition: request counts and
// a latency histogram per route.
type Metrics struct {
	mu     sync.RWMutex
	routes map[string]*routeStats
}

var buckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type routeStats struct {
	counts  sync.Map // status code -> *atomic.Int64
	buckets [14]atomic.Int64
	sumNs   atomic.Int64
	count   atomic.Int64
}

func NewMetrics() *Metrics { return &Metrics{routes: map[string]*routeStats{}} }

func (m *Metrics) stats(route string) *routeStats {
	m.mu.RLock()
	rs := m.routes[route]
	m.mu.RUnlock()
	if rs != nil {
		return rs
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if rs = m.routes[route]; rs == nil {
		rs = &routeStats{}
		m.routes[route] = rs
	}
	return rs
}

func (m *Metrics) Observe(route string, status int, d time.Duration) {
	rs := m.stats(route)
	c, _ := rs.counts.LoadOrStore(status, new(atomic.Int64))
	c.(*atomic.Int64).Add(1)
	sec := d.Seconds()
	i := 0
	for i < len(buckets) && sec > buckets[i] {
		i++
	}
	rs.buckets[i].Add(1)
	rs.sumNs.Add(d.Nanoseconds())
	rs.count.Add(1)
}

func (m *Metrics) Write(w io.Writer) {
	m.mu.RLock()
	names := make([]string, 0, len(m.routes))
	for r := range m.routes {
		names = append(names, r)
	}
	m.mu.RUnlock()
	sort.Strings(names)
	fmt.Fprintln(w, "# TYPE provost_http_requests_total counter")
	for _, r := range names {
		m.stats(r).counts.Range(func(k, v any) bool {
			fmt.Fprintf(w, "provost_http_requests_total{route=%q,status=\"%d\"} %d\n", r, k.(int), v.(*atomic.Int64).Load())
			return true
		})
	}
	fmt.Fprintln(w, "# TYPE provost_http_request_duration_seconds histogram")
	for _, r := range names {
		rs := m.stats(r)
		var cum int64
		for i, le := range buckets {
			cum += rs.buckets[i].Load()
			fmt.Fprintf(w, "provost_http_request_duration_seconds_bucket{route=%q,le=%q} %d\n", r, strconv.FormatFloat(le, 'g', -1, 64), cum)
		}
		cum += rs.buckets[len(buckets)].Load()
		fmt.Fprintf(w, "provost_http_request_duration_seconds_bucket{route=%q,le=\"+Inf\"} %d\n", r, cum)
		fmt.Fprintf(w, "provost_http_request_duration_seconds_sum{route=%q} %g\n", r, float64(rs.sumNs.Load())/1e9)
		fmt.Fprintf(w, "provost_http_request_duration_seconds_count{route=%q} %d\n", r, rs.count.Load())
	}
}

// ---------------------------------------------------------------- limiter

// Limiter is a per-token token bucket. It is per-process: with N API replicas
// the effective limit is N x rate, which is the usual trade-off for avoiding a
// shared store. Put a gateway in front if you need a strict global limit.
type Limiter struct {
	rate  float64
	burst float64
	mu    sync.Mutex
	b     map[uuid.UUID]*bucket
	last  time.Time
}
type bucket struct {
	tokens float64
	at     time.Time
}

func NewLimiter(rps float64, burst int) *Limiter {
	return &Limiter{rate: rps, burst: float64(max(burst, 1)), b: map[uuid.UUID]*bucket{}, last: time.Now()}
}

func (l *Limiter) Allow(id uuid.UUID) (bool, string) {
	if l.rate <= 0 {
		return true, ""
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.last) > 5*time.Minute { // drop idle buckets
		for k, v := range l.b {
			if now.Sub(v.at) > 5*time.Minute {
				delete(l.b, k)
			}
		}
		l.last = now
	}
	b := l.b[id]
	if b == nil {
		b = &bucket{tokens: l.burst, at: now}
		l.b[id] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.tokens < 1 {
		wait := (1 - b.tokens) / l.rate
		return false, strconv.Itoa(int(wait) + 1)
	}
	b.tokens--
	return true, ""
}
