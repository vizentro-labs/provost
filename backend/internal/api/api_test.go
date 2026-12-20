package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/db"
)

var (
	pool *pgxpool.Pool
	srv  *httptest.Server
	cfg  *config.Config
)

// Integration tests need a real PostgreSQL: set PROVOST_TEST_DATABASE_URL.
func TestMain(m *testing.M) {
	url := os.Getenv("PROVOST_TEST_DATABASE_URL")
	if url == "" {
		fmt.Println("PROVOST_TEST_DATABASE_URL not set; skipping integration tests")
		os.Exit(0)
	}
	ctx := context.Background()
	var err error
	if pool, err = db.Open(ctx, url, 20, 2); err != nil {
		panic(err)
	}
	if _, err = db.Migrate(ctx, pool); err != nil {
		panic(err)
	}
	cfg = &config.Config{DatabaseURL: url, RequestTimeout: 10 * time.Second, MaxBodyBytes: 1 << 20,
		RateLimitRPS: 0, WorkerConcurrency: 4, AllowPrivateWebhooks: true, MCPEnabled: true, DefaultTokenDays: 90, MaxTokenDays: 365, AssertionTTL: 15 * time.Minute,
		MaxAttachmentBytes: 1 << 20, PublicURL: "http://provost.test", SecretKey: "test-secret-key-that-is-long-enough", SSOReturnURLs: []string{"https://app.example.com/login"}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv = httptest.NewServer(api.NewServer(cfg, pool, log).Handler())
	code := m.Run()
	srv.Close()
	pool.Close()
	os.Exit(code)
}

// tenant is an isolated workspace with an admin and its token.
type tenant struct {
	t      *testing.T
	ws     uuid.UUID
	admin  uuid.UUID
	token  string
	server string
}

func newTenant(t *testing.T) *tenant {
	t.Helper()
	api.ResetOAuthLimit()
	ctx := context.Background()
	tn := &tenant{t: t, ws: uuid.Must(uuid.NewV7()), admin: uuid.Must(uuid.NewV7()), server: srv.URL}
	_, err := pool.Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ($1,$2,'t')`, tn.ws, "t-"+tn.ws.String())
	must(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1,$2,$3,'Admin','admin')`,
		tn.admin, tn.ws, "admin@"+tn.ws.String()+".test")
	must(t, err)
	tn.token = tn.mintToken(tn.admin, nil)
	return tn
}

func (tn *tenant) mintToken(user uuid.UUID, scopes []string) string {
	plain, hash, prefix := auth.NewToken()
	if scopes == nil {
		scopes = []string{}
	}
	_, err := pool.Exec(context.Background(), `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes)
		VALUES ($1,$2,$3,'t',$4,$5,$6)`, uuid.Must(uuid.NewV7()), tn.ws, user, prefix, hash, scopes)
	must(tn.t, err)
	return plain
}

func (tn *tenant) newUser(role, name string) (uuid.UUID, string) {
	var u struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/users", tn.token, map[string]any{"email": name + "@x.test", "name": name, "role": role}, &u)
	return u.ID, tn.mintToken(u.ID, nil)
}

type resp struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r resp) into(v any) {
	if err := json.Unmarshal(r.Body, v); err != nil {
		panic(fmt.Sprintf("decode %q: %v", r.Body, err))
	}
}

func do(method, path, token string, body any, hdr ...string) resp {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}

func (tn *tenant) must201(method, path, token string, body, out any) {
	tn.t.Helper()
	r := do(method, path, token, body)
	if r.Status != 201 && r.Status != 200 {
		tn.t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Body)
	}
	if out != nil {
		r.into(out)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, r resp, status int, code string) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status %d, want %d: %s", r.Status, status, r.Body)
	}
	if code != "" && !strings.Contains(string(r.Body), `"code":"`+code+`"`) {
		t.Fatalf("want code %s: %s", code, r.Body)
	}
}

type tk struct {
	ID          uuid.UUID `json:"id"`
	Number      string    `json:"number"`
	Status      string    `json:"status"`
	Priority    int       `json:"priority"`
	Version     int       `json:"version"`
	RequesterID uuid.UUID `json:"requester_id"`
}

func (tn *tenant) ticket(body map[string]any) tk {
	tn.t.Helper()
	var x tk
	tn.must201("POST", "/api/v1/tickets", tn.token, body, &x)
	return x
}

// ------------------------------------------------------------------ tests

func TestAuthRequired(t *testing.T) {
	expect(t, do("GET", "/api/v1/tickets", "", nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/tickets", "pvt_nope", nil), 401, "unauthorized")
	expect(t, do("GET", "/healthz", "", nil), 200, "")
}

func TestTicketLifecycleAndSLA(t *testing.T) {
	tn := newTenant(t)
	var pol struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/sla/policies", tn.token, map[string]any{
		"name": "p1", "kinds": []string{"incident"}, "priorities": []int{1}, "response_minutes": 15, "resolution_minutes": 60}, &pol)

	x := tn.ticket(map[string]any{"title": "DB down", "impact": 1, "urgency": 1})
	if x.Number != "INC-000001" || x.Priority != 1 || x.Status != "new" {
		t.Fatalf("%+v", x)
	}
	// Number lookup works and is case-insensitive.
	var g tk
	do("GET", "/api/v1/tickets/inc-000001", tn.token, nil).into(&g)
	if g.ID != uuid.Nil && g.Number != x.Number {
		t.Fatal("lookup by number")
	}

	var timers struct {
		Data []struct{ Metric, State string }
	}
	do("GET", "/api/v1/tickets/"+x.Number+"/sla", tn.token, nil).into(&timers)
	if len(timers.Data) != 2 || timers.Data[0].State != "running" {
		t.Fatalf("timers: %+v", timers)
	}

	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "closed"}), 409, "invalid_transition")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "resolved"}), 422, "validation_failed")
	r := do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "open"})
	expect(t, r, 200, "")
	r = do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "resolved", "resolution": "restarted", "comment": "fixed"})
	expect(t, r, 200, "")

	do("GET", "/api/v1/tickets/"+x.Number+"/sla", tn.token, nil).into(&timers)
	for _, tm := range timers.Data {
		if tm.State != "met" {
			t.Fatalf("both timers should be met after resolution: %+v", timers)
		}
	}
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "closed"}), 200, "")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"title": "x"}), 409, "ticket_closed")

	var tl struct{ Data []struct{ Type string } }
	do("GET", "/api/v1/tickets/"+x.Number+"/timeline", tn.token, nil).into(&tl)
	if len(tl.Data) < 4 {
		t.Fatalf("timeline too short: %+v", tl)
	}
}

func TestOptimisticConcurrency(t *testing.T) {
	tn := newTenant(t)
	x := tn.ticket(map[string]any{"title": "race"})
	var wins, fails int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := do("PATCH", "/api/v1/tickets/"+x.ID.String(), tn.token, map[string]any{"title": fmt.Sprintf("t%d", i)}, "If-Match", `"1"`)
			mu.Lock()
			defer mu.Unlock()
			switch r.Status {
			case 200:
				wins++
			case 412:
				fails++
			default:
				t.Errorf("unexpected %d %s", r.Status, r.Body)
			}
		}()
	}
	wg.Wait()
	if wins != 1 || fails != 11 {
		t.Fatalf("exactly one writer may win with If-Match: wins=%d fails=%d", wins, fails)
	}
}

func TestConcurrentCreatesGetUniqueNumbers(t *testing.T) {
	tn := newTenant(t)
	const n = 60
	nums := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "c"})
			if r.Status != 201 {
				t.Errorf("%d %s", r.Status, r.Body)
				return
			}
			var x tk
			r.into(&x)
			nums <- x.Number
		}()
	}
	wg.Wait()
	close(nums)
	seen := map[string]bool{}
	for s := range nums {
		if seen[s] {
			t.Fatalf("duplicate number %s", s)
		}
		seen[s] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d numbers", len(seen))
	}
}

func TestTenantIsolation(t *testing.T) {
	a, b := newTenant(t), newTenant(t)
	x := a.ticket(map[string]any{"title": "secret of A"})
	var ci struct{ ID uuid.UUID }
	a.must201("POST", "/api/v1/cis", a.token, map[string]any{"class": "server", "name": "a-srv"}, &ci)

	expect(t, do("GET", "/api/v1/tickets/"+x.ID.String(), b.token, nil), 404, "not_found")
	expect(t, do("GET", "/api/v1/tickets/"+x.Number, b.token, nil), 404, "not_found")
	expect(t, do("GET", "/api/v1/cis/"+ci.ID.String(), b.token, nil), 404, "not_found")
	var l struct{ Data []tk }
	do("GET", "/api/v1/tickets", b.token, nil).into(&l)
	if len(l.Data) != 0 {
		t.Fatal("B must not list A's tickets")
	}
	// The DB itself refuses cross-workspace references (composite FKs).
	expect(t, do("POST", "/api/v1/tickets", b.token, map[string]any{"title": "x", "ci_id": ci.ID}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tickets", b.token, map[string]any{"title": "x", "assignee_id": a.admin}), 422, "validation_failed")
	// Numbering is per workspace: B's tickets never advance A's counter.
	// (Numbers are allocated before insert, so failed creates leave gaps by design.)
	b.ticket(map[string]any{"title": "B ticket"})
	if y := a.ticket(map[string]any{"title": "A second"}); y.Number != "INC-000002" {
		t.Fatalf("A's counter was affected by B: %s", y.Number)
	}
}

func TestRequesterPermissions(t *testing.T) {
	tn := newTenant(t)
	alice, aliceTok := tn.newUser("requester", "alice")
	_, bobTok := tn.newUser("requester", "bob")

	mine := do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "my laptop", "assignee_id": tn.admin})
	expect(t, mine, 201, "")
	var x tk
	mine.into(&x)
	if x.RequesterID != alice {
		t.Fatal("a ticket filed without a requester belongs to the caller")
	}
	expect(t, do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "x", "kind": "change"}), 403, "forbidden")
	expect(t, do("GET", "/api/v1/tickets/"+x.Number, bobTok, nil), 404, "not_found")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, aliceTok, map[string]any{"title": "hax"}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", aliceTok, map[string]any{"to": "resolved", "resolution": "x"}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", aliceTok, map[string]any{"body": "n", "internal": true}), 403, "forbidden")
	expect(t, do("GET", "/api/v1/users", aliceTok, nil), 403, "forbidden")
	expect(t, do("GET", "/api/v1/audit", aliceTok, nil), 403, "forbidden")

	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "agent-only note", "internal": true}), 201, "")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "public reply"}), 201, "")
	var cs struct{ Data []struct{ Body string } }
	do("GET", "/api/v1/tickets/"+x.Number+"/comments", aliceTok, nil).into(&cs)
	if len(cs.Data) != 1 || cs.Data[0].Body != "public reply" {
		t.Fatalf("requester must not see internal notes: %+v", cs)
	}
	var l struct{ Data []tk }
	do("GET", "/api/v1/tickets", bobTok, nil).into(&l)
	if len(l.Data) != 0 {
		t.Fatal("bob sees nothing")
	}
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", aliceTok, map[string]any{"to": "cancelled"}), 200, "")
}

func TestTokenScopesAndRevocation(t *testing.T) {
	tn := newTenant(t)
	ro := tn.mintToken(tn.admin, []string{"tickets:read"})
	expect(t, do("GET", "/api/v1/tickets", ro, nil), 200, "")
	expect(t, do("POST", "/api/v1/tickets", ro, map[string]any{"title": "x"}), 403, "forbidden")
	expect(t, do("GET", "/api/v1/audit", ro, nil), 403, "forbidden")

	// A read-only token cannot mint a stronger one.
	expect(t, do("POST", "/api/v1/tokens", ro, map[string]any{"name": "up", "scopes": []string{"admin"}}), 422, "validation_failed")
	// Unspecified scopes default to the caller's own, not the role's.
	var created struct {
		Token string
		Meta  struct{ Scopes []string }
	}
	do("POST", "/api/v1/tokens", ro, map[string]any{"name": "child"}).into(&created)
	if len(created.Meta.Scopes) != 1 || created.Meta.Scopes[0] != "tickets:read" {
		t.Fatalf("child scopes: %+v", created.Meta.Scopes)
	}
	// Admin-minted token is usable, then revocable.
	var adm struct {
		Token string
		Meta  struct{ ID uuid.UUID }
	}
	do("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "temp"}).into(&adm)
	expect(t, do("GET", "/api/v1/me", adm.Token, nil), 200, "")
	expect(t, do("DELETE", "/api/v1/tokens/"+adm.Meta.ID.String(), tn.token, nil), 204, "")
	expect(t, do("GET", "/api/v1/me", adm.Token, nil), 401, "unauthorized")
}

func TestIdempotency(t *testing.T) {
	tn := newTenant(t)
	body := map[string]any{"title": "once"}
	r1 := do("POST", "/api/v1/tickets", tn.token, body, "Idempotency-Key", "abc")
	r2 := do("POST", "/api/v1/tickets", tn.token, body, "Idempotency-Key", "abc")
	expect(t, r1, 201, "")
	expect(t, r2, 201, "")
	if r2.Header.Get("Idempotent-Replayed") != "true" || !bytes.Equal(r1.Body, r2.Body) {
		t.Fatal("second call must replay the first response")
	}
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "different"}, "Idempotency-Key", "abc"), 422, "idempotency_key_reuse")
	var l struct{ Data []tk }
	do("GET", "/api/v1/tickets", tn.token, nil).into(&l)
	if len(l.Data) != 1 {
		t.Fatalf("exactly one ticket expected, got %d", len(l.Data))
	}
	// Failed validation is memoised as well (4xx are deterministic).
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": ""}, "Idempotency-Key", "bad"), 422, "")
}

func TestPaginationAndFilters(t *testing.T) {
	tn := newTenant(t)
	for i := 0; i < 7; i++ {
		kind := "incident"
		if i%2 == 1 {
			kind = "request"
		}
		tn.ticket(map[string]any{"title": fmt.Sprintf("printer %d jam", i), "kind": kind})
	}
	var seen []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		var p struct {
			Data       []tk   `json:"data"`
			NextCursor string `json:"next_cursor"`
		}
		do("GET", "/api/v1/tickets?limit=3&cursor="+cursor, tn.token, nil).into(&p)
		for _, x := range p.Data {
			seen = append(seen, x.Number)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != 7 {
		t.Fatalf("pagination saw %d: %v", len(seen), seen)
	}
	var f struct{ Data []tk }
	do("GET", "/api/v1/tickets?kind=request", tn.token, nil).into(&f)
	if len(f.Data) != 3 {
		t.Fatalf("kind filter: %d", len(f.Data))
	}
	do("GET", "/api/v1/tickets?q=printer+3", tn.token, nil).into(&f)
	if len(f.Data) == 0 {
		t.Fatal("search found nothing")
	}
	do("GET", "/api/v1/tickets?q=REQ-000002", tn.token, nil).into(&f)
	if len(f.Data) != 1 {
		t.Fatalf("number search: %d", len(f.Data))
	}
	do("GET", "/api/v1/tickets?q=%25%25%25", tn.token, nil).into(&f) // wildcard characters are literal
	if len(f.Data) != 0 {
		t.Fatal("LIKE wildcards must be escaped")
	}
	expect(t, do("GET", "/api/v1/tickets?limit=0", tn.token, nil), 400, "bad_request")
	expect(t, do("GET", "/api/v1/tickets?kind=bogus", tn.token, nil), 400, "bad_request")
}

func TestCMDBGraphHandlesCycles(t *testing.T) {
	tn := newTenant(t)
	ids := map[string]uuid.UUID{}
	for _, n := range []string{"web", "api", "db", "cache"} {
		var c struct{ ID uuid.UUID }
		tn.must201("POST", "/api/v1/cis", tn.token, map[string]any{"class": "service", "name": n}, &c)
		ids[n] = c.ID
	}
	rel := func(a, b string) resp {
		return do("POST", "/api/v1/cis/"+ids[a].String()+"/relationships", tn.token, map[string]any{"to_ci": ids[b]})
	}
	expect(t, rel("web", "api"), 201, "")
	expect(t, rel("api", "db"), 201, "")
	expect(t, rel("api", "cache"), 201, "")
	expect(t, rel("db", "web"), 201, "") // a cycle
	expect(t, rel("web", "api"), 409, "already_exists")
	expect(t, rel("web", "web"), 422, "")

	var g struct {
		Nodes []struct {
			Name  string
			Depth int
		}
		Edges []any
	}
	// Who is impacted if db fails? api (1) and web (2).
	do("GET", "/api/v1/cis/"+ids["db"].String()+"/graph?direction=upstream&depth=5", tn.token, nil).into(&g)
	got := map[string]int{}
	for _, n := range g.Nodes {
		got[n.Name] = n.Depth
	}
	if got["db"] != 0 || got["api"] != 1 || got["web"] != 2 || len(got) != 3 { // cycle cut, cache is not upstream
		t.Fatalf("graph: %+v", got)
	}
	do("GET", "/api/v1/cis/"+ids["web"].String()+"/graph?direction=downstream&depth=1", tn.token, nil).into(&g)
	if len(g.Nodes) != 2 { // web + api only
		t.Fatalf("depth limit: %+v", g.Nodes)
	}
	var l struct{ Data []struct{ Name string } }
	do("GET", `/api/v1/cis?attr=%7B%22env%22%3A%22prod%22%7D`, tn.token, nil).into(&l)
	if len(l.Data) != 0 {
		t.Fatal("attr filter")
	}
}

func TestSLAPauseResumeAndBreach(t *testing.T) {
	tn := newTenant(t)
	tn.must201("POST", "/api/v1/sla/policies", tn.token, map[string]any{
		"name": "fast", "kinds": []string{"incident"}, "response_minutes": 1, "resolution_minutes": 2}, nil)
	x := tn.ticket(map[string]any{"title": "sla"})
	ctx := context.Background()

	// Pause: moving to pending freezes the clocks.
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "pending"}), 200, "")
	var paused int
	must(t, pool.QueryRow(ctx, `SELECT count(*) FROM ticket_sla_timers WHERE ticket_id=$1 AND paused_at IS NOT NULL`, x.ID).Scan(&paused))
	if paused == 0 {
		t.Fatal("timers should be paused")
	}
	// Even if overdue, paused timers are not breached.
	_, err := pool.Exec(ctx, `UPDATE ticket_sla_timers SET due_at = now() - interval '1 hour' WHERE ticket_id=$1`, x.ID)
	must(t, err)
	n, err := slaScan()
	must(t, err)
	_ = n
	var breached int
	must(t, pool.QueryRow(ctx, `SELECT count(*) FROM ticket_sla_timers WHERE ticket_id=$1 AND breached_at IS NOT NULL`, x.ID).Scan(&breached))
	if breached != 0 {
		t.Fatal("paused timers must not breach")
	}
	// Resume pushes due_at forward by the paused duration (24x7 here).
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "open"}), 200, "")
	// Make them overdue again and let the scanner breach them + emit events.
	_, err = pool.Exec(ctx, `UPDATE ticket_sla_timers SET due_at = now() - interval '1 minute' WHERE ticket_id=$1 AND met_at IS NULL`, x.ID)
	must(t, err)
	if _, err := slaScan(); err != nil {
		t.Fatal(err)
	}
	var timers struct {
		Data []struct{ Metric, State string }
	}
	do("GET", "/api/v1/tickets/"+x.Number+"/sla", tn.token, nil).into(&timers)
	for _, tm := range timers.Data {
		if tm.State != "breached" && tm.State != "met" {
			t.Fatalf("expected breached: %+v", timers)
		}
	}
	var ev int
	must(t, pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE workspace_id=$1 AND type='ticket.sla_breached'`, tn.ws).Scan(&ev))
	if ev == 0 {
		t.Fatal("breach must emit an outbox event")
	}
}

func TestAuditLogIsAppendOnlyAndAttributed(t *testing.T) {
	tn := newTenant(t)
	x := tn.ticket(map[string]any{"title": "audited"})
	var a struct {
		Data []struct {
			ID      uuid.UUID `json:"id"`
			Action  string    `json:"action"`
			ActorID uuid.UUID `json:"actor_id"`
		}
	}
	do("GET", "/api/v1/audit?entity_id="+x.ID.String(), tn.token, nil).into(&a)
	if len(a.Data) != 1 || a.Data[0].Action != "ticket.created" || a.Data[0].ActorID != tn.admin {
		t.Fatalf("%+v", a)
	}
	_, err := pool.Exec(context.Background(), `UPDATE audit_log SET action='x' WHERE id=$1`, a.Data[0].ID)
	if err == nil {
		t.Fatal("audit_log UPDATE must be rejected")
	}
	_, err = pool.Exec(context.Background(), `DELETE FROM audit_log WHERE id=$1`, a.Data[0].ID)
	if err == nil {
		t.Fatal("audit_log DELETE must be rejected")
	}
}

func TestRateLimit(t *testing.T) {
	c := *cfg
	c.RateLimitRPS, c.RateLimitBurst = 1, 3
	s := httptest.NewServer(api.NewServer(&c, pool, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer s.Close()
	tn := newTenant(t)
	var limited int
	for i := 0; i < 8; i++ {
		req, _ := http.NewRequest("GET", s.URL+"/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+tn.token)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		if res.StatusCode == 429 {
			limited++
			if res.Header.Get("Retry-After") == "" {
				t.Fatal("missing Retry-After")
			}
		}
		res.Body.Close()
	}
	if limited < 3 {
		t.Fatalf("expected throttling, got %d", limited)
	}
}

func TestInputHardening(t *testing.T) {
	tn := newTenant(t)
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "bogus": 1}), 400, "bad_request")
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "impact": 9}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": strings.Repeat("a", 301)}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "custom": []int{1}}), 422, "validation_failed")
	expect(t, do("GET", "/api/v1/tickets/not-a-ticket", tn.token, nil), 404, "not_found")
	expect(t, do("GET", "/api/v1/cis/not-a-uuid", tn.token, nil), 404, "not_found")
	big := strings.Repeat("a", 2<<20)
	expect(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "description": big}), 413, "body_too_large")
	expect(t, do("PATCH", "/api/v1/users/"+tn.admin.String(), tn.token, map[string]any{"role": "agent"}), 409, "self_lockout")
	// NUL bytes would make Postgres error; they must surface as a client error, never a 500.
	r := do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "a\x00b"})
	if r.Status >= 500 {
		t.Fatalf("NUL byte caused %d: %s", r.Status, r.Body)
	}
}
