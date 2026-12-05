package demo_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/demo"
)

// The seed goes through the API, so a change to any request shape breaks it. This keeps it working.
// Needs a real PostgreSQL: set PROVOST_TEST_DATABASE_URL.
func TestSeed(t *testing.T) {
	base := os.Getenv("PROVOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("PROVOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	dsn := ownDatabase(t, base)
	pool, err := db.Open(ctx, dsn, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	ws := uuid.Must(uuid.NewV7())
	slug := "demo-" + ws.String()
	desk := uuid.Must(uuid.NewV7())
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO workspaces (id, slug, name) VALUES ($1,$2,'t')`, []any{ws, slug}},
		{`INSERT INTO teams (id, workspace_id, name) VALUES ($1,$2,'Service Desk')`, []any{desk, ws}},
		{`UPDATE workspaces SET default_team_id = $2 WHERE id = $1`, []any{ws, desk}},
		{`INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1,$2,'admin@harborline.example','Priya Raman','admin')`, []any{uuid.Must(uuid.NewV7()), ws}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{DatabaseURL: dsn, RequestTimeout: 30 * time.Second, MaxBodyBytes: 1 << 20, MaxAttachmentBytes: 1 << 20,
		DefaultTokenDays: 90, MaxTokenDays: 365}
	o := demo.Options{Workspace: slug, Tickets: 150, Days: 120, UserToken: "pvt_" + ws.String() + "-demo-user-token-0000000000"}
	if err := demo.Run(ctx, cfg, pool, o); err != nil {
		t.Fatal(err)
	}

	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for what, sql := range map[string]string{
		"open tickets":      `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND status IN ('new','open','pending')`,
		"closed tickets":    `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND status = 'closed'`,
		"old tickets":       `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND created_at < now() - interval '60 days'`,
		"met SLA timers":    `SELECT count(*) FROM ticket_sla_timers WHERE workspace_id = $1 AND met_at IS NOT NULL AND breached_at IS NULL`,
		"missed SLA timers": `SELECT count(*) FROM ticket_sla_timers WHERE workspace_id = $1 AND breached_at IS NOT NULL`,
		"pending approvals": `SELECT count(*) FROM ticket_approvals WHERE workspace_id = $1 AND status = 'pending'`,
		"known errors":      `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND status = 'known_error'`,
		"user's tickets":    `SELECT count(*) FROM tickets t JOIN users u ON u.id = t.requester_id WHERE t.workspace_id = $1 AND u.email = 'sam.okafor@harborline.example'`,
		"user's token":      `SELECT count(*) FROM api_tokens WHERE workspace_id = $1 AND name = 'demo'`,
	} {
		if count(sql) == 0 {
			t.Errorf("no %s", what)
		}
	}
	for what, sql := range map[string]string{
		"events waiting to fire rules or webhooks": `SELECT count(*) FROM outbox_events WHERE workspace_id = $1 AND dispatched_at IS NULL`,
		"dashboard widgets without a filter list (the console cannot draw them)": `SELECT count(*) FROM dashboards d, jsonb_array_elements(d.widgets) w
			WHERE d.workspace_id = $1 AND jsonb_typeof(w->'query'->'filters') IS DISTINCT FROM 'array'`,
		"leftover seeding tokens":      `SELECT count(*) FROM api_tokens WHERE workspace_id = $1 AND name = 'demo-seed'`,
		"history left at seeding time": `SELECT count(*) FROM ticket_events WHERE workspace_id = $1 AND created_at > now() - interval '30 seconds'`,
		"tickets numbered out of time order": `SELECT count(*) FROM (SELECT created_at, lag(created_at) OVER (PARTITION BY kind ORDER BY number) AS before
			FROM tickets WHERE workspace_id = $1) x WHERE created_at < before`,
		"tickets resolved before they were raised": `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND resolved_at < created_at`,
	} {
		if n := count(sql); n != 0 {
			t.Errorf("%d %s", n, what)
		}
	}

	if err := demo.Run(ctx, cfg, pool, o); !errors.Is(err, demo.ErrSeeded) {
		t.Errorf("second run: got %v, want ErrSeeded", err)
	}
}

// ownDatabase makes a database for this test alone. Packages test in parallel, and another package's workers would
// otherwise pick up the events of the history being written, and send mail or run rules for it.
func ownDatabase(t *testing.T, base string) string {
	t.Helper()
	ctx := context.Background()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "provost_demo_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := conn.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, `DROP DATABASE `+name+` WITH (FORCE)`); err != nil {
			t.Error(err)
		}
		_ = conn.Close(ctx)
	})
	u.Path = "/" + name
	return u.String()
}
