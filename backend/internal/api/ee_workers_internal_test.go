// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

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
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/parquet-go/parquet-go"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/secrets"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// These run the background work directly, so that each step can be seen. The database is the one
// TestMain in package api_test has already migrated.

type bench struct {
	t     *testing.T
	pool  *pgxpool.Pool
	e     *eeWorker
	ws    uuid.UUID
	admin *auth.Principal
}

func newBench(t *testing.T) *bench {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("PROVOST_TEST_DATABASE_URL"))
	ok(t, err)
	t.Cleanup(pool.Close)
	box, err := secrets.New("test-secret-key-that-is-long-enough")
	ok(t, err)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{AllowPrivateWebhooks: true}
	b := &bench{t: t, pool: pool, ws: uuid.Must(uuid.NewV7()), e: newEEWorker(cfg, pool, box, newLicence(cfg, pool, log), log)}
	b.admin = &auth.Principal{WorkspaceID: b.ws, UserID: uuid.Must(uuid.NewV7()), Role: "admin", Kind: "human", Scopes: []string{"admin"}}
	b.exec(`INSERT INTO workspaces (id, slug, name) VALUES ($1,$2,'t')`, b.ws, "b-"+b.ws.String())
	b.exec(`INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1,$2,$3,'Admin','admin')`, b.admin.UserID, b.ws, "admin@"+b.ws.String()+".test")
	return b
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	_, err := b.pool.Exec(context.Background(), sql, args...)
	ok(b.t, err)
}

func (b *bench) one(sql string, dst any, args ...any) {
	b.t.Helper()
	ok(b.t, b.pool.QueryRow(context.Background(), sql, args...).Scan(dst))
}

// ------------------------------------------------------------ audit streams

type sink struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	max    int // refuse more rows than this with 413
	bodies []string
	hdr    http.Header
	path   string
}

func newSink(t *testing.T) *sink {
	s := &sink{status: 200}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.max > 0 && strings.Count(string(b), `"entity_type"`) > s.max {
			w.WriteHeader(413)
			return
		}
		if s.status == 200 {
			s.bodies, s.hdr, s.path = append(s.bodies, string(b)), r.Header, r.URL.Path
		}
		w.WriteHeader(s.status)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *sink) all() string { s.mu.Lock(); defer s.mu.Unlock(); return strings.Join(s.bodies, "") }

// auditRow adds a row as if it had been written some time ago.
func (b *bench) auditRow(action string, ago time.Duration) uuid.UUID {
	id := idBefore(time.Now().Add(-ago))
	copy(id[9:], uuid.New().NodeID())
	b.exec(`INSERT INTO audit_log (id, workspace_id, action, entity_type, data) VALUES ($1,$2,$3,'x','{}')`, id, b.ws, action)
	return id
}

func (b *bench) addStream(typ, url string, cursor *uuid.UUID) uuid.UUID {
	id := uuid.Must(uuid.NewV7())
	b.exec(`INSERT INTO audit_streams (id, workspace_id, name, type, url, secret_enc, cursor_id, active) VALUES ($1,$2,$3,$4,$5,$6,$7,false)`, id, b.ws, "s"+id.String(), typ, url, b.e.box.Seal([]byte("tok"), id[:]), cursor)
	return id
}

func TestAuditStreamDeliversEachRowInOrder(t *testing.T) {
	b, s := newBench(t), newSink(t)
	ctx := context.Background()
	id := b.addStream("http", s.URL+"/in", nil)
	var want []string
	for i := range 450 {
		a := fmt.Sprintf("a.%03d", i)
		b.auditRow(a, time.Hour-time.Duration(i)*time.Second)
		want = append(want, a)
	}
	b.auditRow("too.recent", time.Second)
	b.e.streamAudit(ctx, id)
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(s.all()), "\n") {
		var r audit.Row
		ok(t, json.Unmarshal([]byte(l), &r))
		got = append(got, r.Action)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %d rows, want %d in order, without the one that may not have settled", len(got), len(want))
	}
	if s.hdr.Get("Authorization") != "Bearer tok" || len(s.bodies) != 3 {
		t.Fatalf("header %q, %d requests", s.hdr.Get("Authorization"), len(s.bodies))
	}

	// An outage loses nothing, and says what is wrong.
	s.mu.Lock()
	s.status, s.bodies = 503, nil
	s.mu.Unlock()
	b.auditRow("later", 2*time.Minute)
	b.e.streamAudit(ctx, id)
	var msg string
	b.one(`SELECT last_error FROM audit_streams WHERE id=$1 AND failures=1 AND next_at > now() + interval '20 seconds'`, &msg, id)
	if !strings.Contains(msg, "503") {
		t.Fatalf("last_error %q", msg)
	}
	s.mu.Lock()
	s.status = 200
	s.mu.Unlock()
	b.e.streamAudit(ctx, id)
	if strings.Count(s.all(), "\n") != 1 || !strings.Contains(s.all(), "later") {
		t.Fatalf("after the outage: %s", s.all())
	}

	// A receiver that takes fewer rows at a time gets fewer.
	s.mu.Lock()
	s.max, s.bodies = 3, nil
	s.mu.Unlock()
	id = b.addStream("http", s.URL, nil)
	b.e.streamAudit(ctx, id)
	if n := strings.Count(s.all(), "\n"); n != 451 {
		t.Fatalf("%d rows got through in small batches", n)
	}
	// Other workspaces' rows never appear.
	other := newBench(t)
	other.auditRow("secret.other", time.Hour)
	if strings.Contains(s.all(), "secret.other") {
		t.Fatal("rows crossed workspaces")
	}
}

func TestAuditStreamFormats(t *testing.T) {
	b, s := newBench(t), newSink(t)
	b.auditRow("one", time.Hour)
	b.auditRow("two", time.Hour-time.Second)
	for typ, check := range map[string]func(string) bool{
		"splunk": func(body string) bool {
			d := json.NewDecoder(strings.NewReader(body))
			n := 0
			for d.More() {
				var v struct {
					Time  float64
					Event audit.Row
				}
				if d.Decode(&v) != nil || v.Time == 0 || v.Event.Action == "" {
					return false
				}
				n++
			}
			return n == 2 && s.hdr.Get("Authorization") == "Splunk tok" && s.path == "/services/collector/event"
		},
		"datadog": func(body string) bool {
			var v []struct {
				Message string
				Audit   audit.Row
			}
			return json.Unmarshal([]byte(body), &v) == nil && len(v) == 2 && v[0].Message == "one" && s.hdr.Get("DD-API-KEY") == "tok" && s.path == "/api/v2/logs"
		},
	} {
		s.bodies = nil
		addr, err := streamURL(typ, s.URL, true)
		ok(t, err)
		b.e.streamAudit(context.Background(), b.addStream(typ, addr, nil))
		if len(s.bodies) != 1 || !check(s.bodies[0]) {
			t.Fatalf("%s: path %s, body %v", typ, s.path, s.bodies)
		}
	}
}

// ---------------------------------------------------------- Parquet exports

type store struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	fail  string // answer 403 to paths holding this
}

func newStore(t *testing.T) *store {
	k := &store{files: map[string][]byte{}}
	k.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.fail != "" && strings.Contains(r.URL.Path, k.fail) {
			w.WriteHeader(403)
			fmt.Fprint(w, "<Error><Code>AccessDenied</Code></Error>")
			return
		}
		k.files[r.URL.Path] = b
	}))
	t.Cleanup(k.Close)
	return k
}

func (b *bench) addExport(typ, endpoint, bucket, keyID, secret string) uuid.UUID {
	id := uuid.Must(uuid.NewV7())
	b.exec(`INSERT INTO data_exports (id, workspace_id, name, type, endpoint, region, bucket, prefix, key_id, secret_enc, next_at, active) VALUES ($1,$2,$3,$4,$5,'us-east-1',$6,'provost/x',$7,$8,now(),false)`,
		id, b.ws, "e"+id.String(), typ, endpoint, bucket, keyID, b.e.box.Seal([]byte(secret), id[:]))
	return id
}

func (b *bench) sampleData() *ticket.Ticket {
	ctx := context.Background()
	svc := ticket.NewService(b.pool)
	tk, err := svc.Create(ctx, b.admin, ticket.CreateInput{Title: "Drucker kaputt — 打印机", Description: "Line one\nLine two", Impact: 2, Urgency: 2, Labels: []string{"a", "b"}})
	ok(b.t, err)
	_, err = svc.AddComment(ctx, b.admin, tk.ID.String(), "hello", false, nil)
	ok(b.t, err)
	_, err = b.e.cmdb.Create(ctx, b.admin, cmdb.CreateInput{Class: "server", Name: "db-1", Attributes: json.RawMessage(`{"cpu":4}`)})
	ok(b.t, err)
	return tk
}

func readParquet[T any](t *testing.T, b []byte) []T {
	t.Helper()
	rows, err := parquet.Read[T](bytes.NewReader(b), int64(len(b)))
	ok(t, err)
	return rows
}

func TestParquetExport(t *testing.T) {
	b, k := newBench(t), newStore(t)
	ctx := context.Background()
	tk := b.sampleData()
	far := newBench(t)
	far.sampleData()
	id := b.addExport("s3", k.URL, "lake", "AK", "SK")
	b.e.runExport(ctx, id)
	var msg string
	b.one(`SELECT last_error FROM data_exports WHERE id=$1`, &msg, id)
	if msg != "" {
		t.Fatal(msg)
	}
	dir := "/lake/provost/x/"
	day := "dt=" + time.Now().UTC().Format("2006-01-02")
	rows := readParquet[ticketRow](t, k.files[dir+"tickets/"+day+"/part-00000.parquet"])
	if len(rows) != 1 || rows[0].ID != tk.ID.String() || rows[0].Number != tk.Number || rows[0].Title != tk.Title || !reflect.DeepEqual(rows[0].Labels, []string{"a", "b"}) ||
		rows[0].AssigneeID != nil || rows[0].ClosedAt != nil || rows[0].CreatedAt.Sub(tk.CreatedAt).Abs() > time.Millisecond {
		t.Fatalf("%+v", rows)
	}
	if c := readParquet[commentRow](t, k.files[dir+"ticket_comments/"+day+"/part-00000.parquet"]); len(c) != 1 || c[0].Body != "hello" {
		t.Fatalf("%+v", c)
	}
	if a := readParquet[assetRow](t, k.files[dir+"assets/"+day+"/part-00000.parquet"]); len(a) != 1 || !strings.Contains(a[0].Attributes, "cpu") {
		t.Fatalf("%+v", a)
	}
	if k.files[dir+"help_articles/"+day+"/part-00000.parquet"] == nil {
		t.Fatal("an empty table should still have a file with its columns")
	}
	if len(k.files) != len(parquetTables)+1 || !bytes.Contains(k.files[dir+"_manifests/"+day+".json"], []byte(`"tickets": 1`)) {
		t.Fatalf("%d files, manifest %s", len(k.files), k.files[dir+"_manifests/"+day+".json"])
	}

	// Running the same day again after a longer run leaves no rows counted twice.
	b.exec(`UPDATE data_exports SET last_parts = last_parts || '{"tickets": 3}' WHERE id=$1`, id)
	k.files[dir+"tickets/"+day+"/part-00002.parquet"] = []byte("old")
	b.e.runExport(ctx, id)
	if n := len(readParquet[ticketRow](t, k.files[dir+"tickets/"+day+"/part-00002.parquet"])); n != 0 {
		t.Fatalf("%d rows left in a part of the earlier run", n)
	}

	// A failure is told to the admin, writes no manifest, and is tried again.
	k.files, k.fail = map[string][]byte{}, "/ticket_events/"
	b.e.runExport(ctx, id)
	b.one(`SELECT last_error FROM data_exports WHERE id=$1 AND failures=1 AND next_at < now() + interval '1 hour'`, &msg, id)
	if !strings.Contains(msg, "AccessDenied") || k.files[dir+"_manifests/"+day+".json"] != nil {
		t.Fatalf("%q", msg)
	}
}

func TestParquetSplitsLargeTables(t *testing.T) {
	b, k := newBench(t), newStore(t)
	b.exec(`INSERT INTO teams (id, workspace_id, name) SELECT gen_random_uuid(), $1, 't' || g FROM generate_series(1, $2) g`, b.ws, partRows+700)
	tab := parquetTables[6]
	n, parts, err := tab.run(context.Background(), b.e, target{Type: "s3", Endpoint: k.URL, Region: "r", Bucket: "b", http: b.e.http, now: time.Now}, b.ws, "dt=x")
	ok(t, err)
	seen := map[string]bool{}
	for _, f := range k.files {
		for _, r := range readParquet[teamRow](t, f) {
			seen[r.ID] = true
		}
	}
	if tab.name != "teams" || n != partRows+700 || parts != 2 || len(seen) != partRows+700 {
		t.Fatalf("%s: %d rows in %d parts, %d distinct", tab.name, n, parts, len(seen))
	}
}

// The signature AWS publishes for its "PUT object" example in the Signature Version 4 docs uses
// headers this client never sends, so the check against real servers is below: it runs when they
// are given, as in  PROVOST_TEST_S3="http://localhost:9000 bucket key secret"
// and               PROVOST_TEST_AZURE="http://localhost:10000/account/container?sas".
func TestParquetExportToRealStorage(t *testing.T) {
	s3, azure := os.Getenv("PROVOST_TEST_S3"), os.Getenv("PROVOST_TEST_AZURE")
	if s3 == "" && azure == "" {
		t.Skip("no storage given")
	}
	b := newBench(t)
	b.sampleData()
	run := func(id uuid.UUID) {
		b.e.runExport(context.Background(), id)
		var msg string
		b.one(`SELECT last_error FROM data_exports WHERE id=$1`, &msg, id)
		if msg != "" {
			t.Fatal(msg)
		}
	}
	if f := strings.Fields(s3); len(f) == 4 {
		run(b.addExport("s3", f[0], f[1], f[2], f[3]))
		bad := b.addExport("s3", f[0], f[1], f[2], "wrong")
		b.e.runExport(context.Background(), bad)
		var msg string
		b.one(`SELECT last_error FROM data_exports WHERE id=$1`, &msg, bad)
		if !strings.Contains(msg, "SignatureDoesNotMatch") {
			t.Fatalf("a wrong key: %q", msg)
		}
	}
	if addr, sas, found := strings.Cut(azure, "?"); found {
		run(b.addExport("azure", addr, "", "", sas))
	}
}

// --------------------------------------------------------------- asset sync

type graphFake struct {
	*httptest.Server
	mu      sync.Mutex
	devices []map[string]any
	evil    bool // point the next page at another host
	status  int
	slow    int // answer 429 this often
}

func newGraph(t *testing.T) *graphFake {
	g := &graphFake{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/token") {
			if r.FormValue("client_secret") != "shh" {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: 1"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"t0k"}`)
			return
		}
		if g.slow > 0 {
			g.slow--
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		if r.Header.Get("Authorization") != "Bearer t0k" || g.status != 0 {
			w.WriteHeader(max(g.status, 401))
			fmt.Fprint(w, `{"error":{"code":"Forbidden"}}`)
			return
		}
		at := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("skip"), &at)
		out := map[string]any{"value": g.devices[at:min(at+2, len(g.devices))]}
		if at+2 < len(g.devices) {
			out["@odata.nextLink"] = fmt.Sprintf("%s%s?skip=%d", g.URL, r.URL.Path, at+2)
			if g.evil {
				out["@odata.nextLink"] = "https://evil.example/next"
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(g.Close)
	return g
}

func (b *bench) addSource(g *graphFake, secret string) uuid.UUID {
	b.e.loginURL, b.e.graphURL = g.URL, g.URL
	id := uuid.Must(uuid.NewV7())
	b.exec(`INSERT INTO asset_sources (id, workspace_id, name, type, tenant_id, client_id, secret_enc, active) VALUES ($1,$2,$3,'intune','contoso.com','c',$4,false)`, id, b.ws, id.String(), b.e.box.Seal([]byte(secret), id[:]))
	return id
}

type syncState struct {
	Result syncResult
	Error  string
}

func (b *bench) sync(id uuid.UUID) (s syncState) {
	b.t.Helper()
	b.e.syncAssets(context.Background(), id)
	ok(b.t, b.pool.QueryRow(context.Background(), `SELECT last_result, last_error FROM asset_sources WHERE id=$1`, id).Scan(&s.Result, &s.Error))
	return s
}

func dev(id, name, serial, os string) map[string]any {
	return map[string]any{"id": id, "deviceName": name, "serialNumber": serial, "operatingSystem": os, "model": "M", "complianceState": "compliant", "lastSyncDateTime": time.Now()}
}

func TestIntuneSync(t *testing.T) {
	b, g := newBench(t), newGraph(t)
	ctx := context.Background()
	manual, err := b.e.cmdb.Create(ctx, b.admin, cmdb.CreateInput{Class: "computer", Name: "LAPTOP-1", Status: "maintenance", Attributes: json.RawMessage(`{"room":"4.12"}`)})
	ok(t, err)
	_, err = b.e.cmdb.Create(ctx, b.admin, cmdb.CreateInput{Class: "computer", Name: "SHARED", Attributes: json.RawMessage(`{"serial_number":"OTHER"}`)})
	ok(t, err)
	g.devices = []map[string]any{dev("d1", "LAPTOP-1", "S1", "Windows"), dev("d2", "SHARED", "S2", "macOS"), dev("d3", "SHARED", "S3", "Windows"), dev("d4", "Phone", "S4", "iOS"), dev("d5", "", "S5", "Linux")}
	g.slow = 1
	id := b.addSource(g, "shh")
	if s := b.sync(id); s.Result != (syncResult{Devices: 5, Created: 4, Updated: 1}) || s.Error != "" {
		t.Fatalf("%+v", s)
	}
	asset := func(name string) (*cmdb.CI, map[string]any) {
		t.Helper()
		var cid uuid.UUID
		b.one(`SELECT id FROM cis WHERE workspace_id=$1 AND name=$2`, &cid, b.ws, name)
		c, err := b.e.cmdb.Get(ctx, b.admin, cid)
		ok(t, err)
		m := map[string]any{}
		ok(t, json.Unmarshal(c.Attributes, &m))
		return c, m
	}
	// The asset people already had is taken over, with what they wrote on it.
	if c, m := asset("LAPTOP-1"); c.ID != manual.ID || c.Status != "maintenance" || m["room"] != "4.12" || m["serial_number"] != "S1" {
		t.Fatalf("%+v %v", c, m)
	}
	if _, m := asset("SHARED"); m["serial_number"] != "OTHER" {
		t.Fatal("another machine's asset was taken over")
	}
	asset("SHARED (S2)")
	asset("SHARED (S3)")
	if c, _ := asset("Phone"); c.Class != "mobile" {
		t.Fatalf("%+v", c)
	}
	asset("M S5")

	// Nothing changed: nothing is written, whatever the check-in time says.
	var before, after int
	b.one(`SELECT count(*) FROM audit_log WHERE workspace_id=$1`, &before, b.ws)
	g.devices[0]["lastSyncDateTime"] = time.Now().Add(time.Hour)
	if s := b.sync(id); s.Result != (syncResult{Devices: 5}) {
		t.Fatalf("%+v", s)
	}
	b.one(`SELECT count(*) FROM audit_log WHERE workspace_id=$1`, &after, b.ws)
	if before != after {
		t.Fatal("an unchanged device was written")
	}
	var actors int
	b.one(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action='ci.created' AND actor_id IS NULL`, &actors, b.ws)
	if actors != 4 {
		t.Fatalf("%d rows show the system as actor", actors)
	}

	// One is renamed and one is gone.
	g.devices = []map[string]any{dev("d1", "LAPTOP-ONE", "S1", "Windows"), g.devices[1], g.devices[2], g.devices[4]}
	if s := b.sync(id); s.Result != (syncResult{Devices: 4, Updated: 1, Retired: 1}) {
		t.Fatalf("%+v", s)
	}
	if c, m := asset("LAPTOP-ONE"); c.ID != manual.ID || m["room"] != "4.12" {
		t.Fatalf("%+v", c)
	}
	if c, _ := asset("Phone"); c.Status != "retired" {
		t.Fatalf("%+v", c)
	}
	// It comes back.
	g.devices = append(g.devices, dev("d4", "Phone", "S4", "iOS"))
	b.sync(id)
	if c, _ := asset("Phone"); c.Status != "active" {
		t.Fatalf("%+v", c)
	}

	// Nothing is retired on an empty list, an error or a bad page, and the token stays with Microsoft.
	retired := func() (n int) {
		b.one(`SELECT count(*) FROM cis WHERE workspace_id=$1 AND status='retired'`, &n, b.ws)
		return n
	}
	all := g.devices
	g.devices = nil
	if s := b.sync(id); retired() != 0 || !strings.Contains(s.Error, "no devices") {
		t.Fatalf("%+v", s)
	}
	g.devices, g.evil = all, true
	if s := b.sync(id); retired() != 0 || !strings.Contains(s.Error, "unexpected next page") {
		t.Fatalf("%+v", s)
	}
	g.evil, g.status = false, 403
	if s := b.sync(id); retired() != 0 || !strings.Contains(s.Error, "DeviceManagementManagedDevices.Read.All") {
		t.Fatalf("%+v", s)
	}
	g.status = 0
	if s := b.sync(b.addSource(g, "wrong")); !strings.Contains(s.Error, "Invalid client secret") || strings.Contains(s.Error, "Trace ID") {
		t.Fatalf("%+v", s)
	}
}

func TestDueClaimsEachRowOnce(t *testing.T) {
	b := newBench(t)
	b.exec(`UPDATE asset_sources SET active=false`)
	for range 5 {
		b.exec(`UPDATE asset_sources SET active=true WHERE id=$1`, b.addSource(&graphFake{Server: httptest.NewUnstartedServer(nil)}, "x"))
	}
	var mu sync.Mutex
	got := map[uuid.UUID]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.e.due(context.Background(), "asset_sources", "asset_sync", time.Minute, func(_ context.Context, id uuid.UUID) {
				mu.Lock()
				got[id]++
				mu.Unlock()
			})
		}()
	}
	wg.Wait()
	b.exec(`UPDATE asset_sources SET active=false`)
	for id, n := range got {
		if n != 1 {
			t.Fatalf("%s ran %d times", id, n)
		}
	}
	if len(got) != 5 {
		t.Fatalf("%d of 5 ran", len(got))
	}
}
