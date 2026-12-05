package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/jobs"
)

var pool *pgxpool.Pool

func TestMain(m *testing.M) {
	url := os.Getenv("PROVOST_TEST_DATABASE_URL")
	if url == "" {
		fmt.Println("PROVOST_TEST_DATABASE_URL not set; skipping")
		os.Exit(0)
	}
	var err error
	if pool, err = db.Open(context.Background(), url, 20, 2); err != nil {
		panic(err)
	}
	if _, err = db.Migrate(context.Background(), pool); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Several competing runners must execute every job exactly once.
func TestEachJobRunsExactlyOnceAcrossWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	kind := fmt.Sprintf("test.once.%d", time.Now().UnixNano())
	const total = 300
	for i := 0; i < total; i++ {
		if err := jobs.Enqueue(ctx, pool, kind, map[string]int{"n": i}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[int]int{}
	var done atomic.Int32
	h := func(_ context.Context, j jobs.Job) error {
		var p struct{ N int }
		_ = json.Unmarshal(j.Payload, &p)
		mu.Lock()
		seen[p.N]++
		mu.Unlock()
		done.Add(1)
		return nil
	}
	runCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		r := jobs.NewRunner(pool, 8, logger())
		r.Register(kind, h)
		wg.Add(1)
		go func() { defer wg.Done(); r.Run(runCtx) }()
	}
	for done.Load() < total && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	wg.Wait()
	if len(seen) != total {
		t.Fatalf("processed %d distinct jobs, want %d", len(seen), total)
	}
	for n, c := range seen {
		if c != 1 {
			t.Fatalf("job %d ran %d times", n, c)
		}
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind=$1`, kind).Scan(&left)
	if left != 0 {
		t.Fatalf("%d finished jobs were not deleted", left)
	}
}

func TestRetryBackoffAndDeadLetter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	kind := fmt.Sprintf("test.fail.%d", time.Now().UnixNano())
	perm := kind + ".perm"
	if err := jobs.Enqueue(ctx, pool, kind, nil, jobs.MaxAttempts(3)); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Enqueue(ctx, pool, perm, nil); err != nil {
		t.Fatal(err)
	}
	r := jobs.NewRunner(pool, 2, logger())
	var attempts atomic.Int32
	r.Register(kind, func(context.Context, jobs.Job) error { attempts.Add(1); return errors.New("boom") })
	r.Register(perm, func(context.Context, jobs.Job) error { return fmt.Errorf("%w: bad", jobs.ErrPermanent) })
	runCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	r.Run(runCtx)

	var state string
	var n int
	var runAt time.Time
	if err := pool.QueryRow(ctx, `SELECT state, attempts, run_at FROM jobs WHERE kind=$1`, kind).Scan(&state, &n, &runAt); err != nil {
		t.Fatal(err)
	}
	if state != "queued" || n != 1 || !runAt.After(time.Now()) {
		t.Fatalf("failed job should be rescheduled with backoff: state=%s attempts=%d run_at=%v", state, n, runAt)
	}
	if err := pool.QueryRow(ctx, `SELECT state FROM jobs WHERE kind=$1`, perm).Scan(&state); err != nil || state != "dead" {
		t.Fatalf("permanent failure must dead-letter immediately: %s %v", state, err)
	}
}

func TestUniqueKeyDeduplicates(t *testing.T) {
	ctx := context.Background()
	key := fmt.Sprintf("k-%d", time.Now().UnixNano())
	for i := 0; i < 3; i++ {
		if err := jobs.Enqueue(ctx, pool, "test.unique", nil, jobs.UniqueKey(key)); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE unique_key=$1`, key).Scan(&n)
	if n != 1 {
		t.Fatalf("got %d", n)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM jobs WHERE unique_key=$1`, key)
}

func TestLostWorkerJobsAreReclaimed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	kind := fmt.Sprintf("test.reap.%d", time.Now().UnixNano())
	if err := jobs.Enqueue(ctx, pool, kind, nil); err != nil {
		t.Fatal(err)
	}
	// Simulate a crashed worker: the job is "running" with an expired lock.
	_, err := pool.Exec(ctx, `UPDATE jobs SET state='running', locked_by='ghost', locked_until=now()-interval '1 minute', attempts=1 WHERE kind=$1`, kind)
	if err != nil {
		t.Fatal(err)
	}
	var ran atomic.Bool
	r := jobs.NewRunner(pool, 2, logger())
	r.Register(kind, func(context.Context, jobs.Job) error { ran.Store(true); return nil })
	runCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	r.Run(runCtx)
	if !ran.Load() {
		t.Fatal("orphaned job was never re-run")
	}
}
