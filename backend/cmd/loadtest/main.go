// Command loadtest drives a running Provost server with a mixed workload and
// reports throughput and latency percentiles. Development tool, not shipped.
//
//	PROVOST_URL=http://localhost:8080 PROVOST_TOKEN=pvt_... go run ./cmd/loadtest -c 64 -d 15s
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type sample struct {
	op string
	d  time.Duration
	ok bool
}

func main() {
	conc := flag.Int("c", 64, "concurrent clients")
	dur := flag.Duration("d", 15*time.Second, "duration")
	mix := flag.String("mix", "mixed", "mixed | read | write")
	flag.Parse()
	base, token := os.Getenv("PROVOST_URL"), os.Getenv("PROVOST_TOKEN")
	if base == "" || token == "" {
		fmt.Println("set PROVOST_URL and PROVOST_TOKEN")
		os.Exit(2)
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		MaxIdleConns: *conc * 2, MaxIdleConnsPerHost: *conc * 2, IdleConnTimeout: 90 * time.Second}}

	call := func(method, path string, body any) (int, []byte) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			return 0, nil
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}

	// Seed a pool of ticket refs to read/update.
	var refs []string
	_, b := call("GET", "/api/v1/tickets?open=true&limit=200", nil)
	var l struct{ Data []struct{ Number string } }
	_ = json.Unmarshal(b, &l)
	for _, t := range l.Data {
		refs = append(refs, t.Number)
	}
	// A fresh database has nothing to read or update: create a pool first, so every call below
	// targets a ticket that really exists (a hard-coded fallback ref used to 404 until the first POST landed).
	for len(refs) < 50 {
		code, b := call("POST", "/api/v1/tickets", map[string]any{"title": "seed ticket", "impact": 2, "urgency": 2})
		if code != 201 {
			fmt.Fprintf(os.Stderr, "cannot seed tickets (status %d): %s\n", code, b)
			os.Exit(1)
		}
		var t struct{ Number string }
		_ = json.Unmarshal(b, &t)
		refs = append(refs, t.Number)
	}
	words := []string{"printer", "vpn", "database", "checkout", "latency", "outage", "password", "laptop", "deploy", "timeout"}

	var mu sync.Mutex
	var all []sample
	var stop atomic.Bool
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < *conc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local []sample
			for !stop.Load() {
				var op string
				var code int
				t0 := time.Now()
				r := rand.IntN(100)
				pick := func() string {
					return refs[rand.IntN(len(refs))]
				}
				switch {
				case *mix == "write" || (*mix == "mixed" && r < 25):
					op = "POST /tickets"
					code, _ = call("POST", "/api/v1/tickets", map[string]any{"title": words[rand.IntN(10)] + " problem " + fmt.Sprint(rand.IntN(1e6)),
						"description": "load test", "impact": 1 + rand.IntN(3), "urgency": 1 + rand.IntN(3)})
				case r < 50:
					op = "GET /tickets/{ref}"
					code, _ = call("GET", "/api/v1/tickets/"+pick(), nil)
				case r < 70:
					op = "GET /tickets (list)"
					code, _ = call("GET", "/api/v1/tickets?open=true&limit=50", nil)
				case r < 85:
					op = "GET /tickets?q= (search)"
					code, _ = call("GET", "/api/v1/tickets?q="+words[rand.IntN(10)]+"&limit=25", nil)
				case r < 95:
					op = "PATCH /tickets/{ref}"
					code, _ = call("PATCH", "/api/v1/tickets/"+pick(), map[string]any{"labels": []string{words[rand.IntN(10)]}})
				default:
					op = "GET /tickets/stats"
					code, _ = call("GET", "/api/v1/tickets/stats", nil)
				}
				local = append(local, sample{op, time.Since(t0), code >= 200 && code < 300})
			}
			mu.Lock()
			all = append(all, local...)
			mu.Unlock()
		}()
	}
	time.Sleep(*dur)
	stop.Store(true)
	wg.Wait()
	el := time.Since(start)

	byOp := map[string][]time.Duration{}
	fails := map[string]int{}
	for _, s := range all {
		byOp[s.op] = append(byOp[s.op], s.d)
		if !s.ok {
			fails[s.op]++
		}
	}
	fmt.Printf("%d clients, %s, %d requests, %.0f req/s\n\n", *conc, el.Round(time.Millisecond), len(all), float64(len(all))/el.Seconds())
	fmt.Printf("%-28s %8s %8s %8s %8s %8s %6s\n", "operation", "count", "p50", "p95", "p99", "max", "errs")
	ops := make([]string, 0, len(byOp))
	for k := range byOp {
		ops = append(ops, k)
	}
	sort.Strings(ops)
	for _, op := range ops {
		d := byOp[op]
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		q := func(p float64) time.Duration { return d[min(int(float64(len(d))*p), len(d)-1)] }
		fmt.Printf("%-28s %8d %8s %8s %8s %8s %6d\n", op, len(d), q(.5).Round(10*time.Microsecond), q(.95).Round(10*time.Microsecond),
			q(.99).Round(10*time.Microsecond), d[len(d)-1].Round(10*time.Microsecond), fails[op])
	}
}
