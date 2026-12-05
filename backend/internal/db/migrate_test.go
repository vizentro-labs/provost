package db_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/db"
)

// Applies every migration, reverts them all, and applies them again on a
// scratch database, proving each down script matches its up script.
func TestMigrateUpDownUp(t *testing.T) {
	base := os.Getenv("PROVOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("PROVOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := fmt.Sprintf("provost_migtest_%d", os.Getpid())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	}()
	u.Path = "/" + name
	pool, err := db.Open(ctx, u.String(), 4, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	up, err := db.Migrate(ctx, pool)
	if err != nil || len(up) < 10 {
		t.Fatalf("up: %v %v", up, err)
	}
	down, err := db.MigrateDown(ctx, pool, len(up))
	if err != nil || len(down) != len(up) {
		t.Fatalf("down: %v %v", down, err)
	}
	if down[0] != up[len(up)-1] {
		t.Fatal("must revert newest first")
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name <> 'schema_migrations'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		var names []string
		rows, _ := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_name <> 'schema_migrations'`)
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			names = append(names, n)
		}
		t.Fatalf("down left tables behind: %s", strings.Join(names, ", "))
	}
	again, err := db.Migrate(ctx, pool)
	if err != nil || len(again) != len(up) {
		t.Fatalf("re-up: %v %v", again, err)
	}
	// One step back and forward works on a populated schema.
	if r, err := db.MigrateDown(ctx, pool, 1); err != nil || len(r) != 1 {
		t.Fatalf("single step: %v %v", r, err)
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateDown(ctx, pool, 0); err == nil {
		t.Fatal("steps < 1 must be rejected")
	}
}
