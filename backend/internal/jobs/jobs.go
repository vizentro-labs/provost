// Package jobs is a durable, multi-worker job queue on top of Postgres using
// FOR UPDATE SKIP LOCKED. It removes the need for Redis or a message broker.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/db"
)

type Job struct {
	ID       int64
	Kind     string
	Payload  json.RawMessage
	Attempts int
}

type Handler func(ctx context.Context, j Job) error

// ErrPermanent wraps an error that must not be retried.
var ErrPermanent = errors.New("permanent failure")

type opts struct {
	runAt       time.Time
	uniqueKey   *string
	maxAttempts int
}
type Option func(*opts)

func RunAt(t time.Time) Option  { return func(o *opts) { o.runAt = t } }
func UniqueKey(k string) Option { return func(o *opts) { o.uniqueKey = &k } }
func MaxAttempts(n int) Option  { return func(o *opts) { o.maxAttempts = n } }

// Enqueue inserts a job using q (pass a pgx.Tx to make it transactional).
// A duplicate UniqueKey is silently ignored.
func Enqueue(ctx context.Context, q db.Querier, kind string, payload any, options ...Option) error {
	o := opts{runAt: time.Now(), maxAttempts: 8}
	for _, f := range options {
		f(&o)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO jobs (kind, payload, run_at, max_attempts, unique_key)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (unique_key) DO NOTHING`, kind, b, o.runAt, o.maxAttempts, o.uniqueKey)
	return err
}

type Runner struct {
	pool        *pgxpool.Pool
	handlers    map[string]Handler
	concurrency int
	id          string
	log         *slog.Logger
	poll        time.Duration
}

func NewRunner(pool *pgxpool.Pool, concurrency int, log *slog.Logger) *Runner {
	host, _ := os.Hostname()
	return &Runner{
		pool: pool, handlers: map[string]Handler{}, concurrency: max(concurrency, 1),
		id: fmt.Sprintf("%s/%d", host, os.Getpid()), log: log, poll: time.Second,
	}
}

func (r *Runner) Register(kind string, h Handler) { r.handlers[kind] = h }

const (
	lockFor    = 5 * time.Minute
	jobTimeout = 2 * time.Minute
)

// Run blocks until ctx is cancelled, then waits for in-flight jobs to finish.
func (r *Runner) Run(ctx context.Context) {
	sem := make(chan struct{}, r.concurrency)
	wake := make(chan struct{}, 1) // a finished job frees a slot: claim again immediately
	var wg sync.WaitGroup
	lastReap := time.Time{}
	for {
		if ctx.Err() != nil {
			break
		}
		if time.Since(lastReap) > 30*time.Second {
			if err := r.reap(ctx); err != nil && ctx.Err() == nil {
				r.log.Error("job reaper", "err", err)
			}
			lastReap = time.Now()
		}
		free := r.concurrency - len(sem)
		var claimed []Job
		if free > 0 {
			var err error
			if claimed, err = r.claim(ctx, free); err != nil && ctx.Err() == nil {
				r.log.Error("claim jobs", "err", err)
			}
		}
		for _, j := range claimed {
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() {
					<-sem
					wg.Done()
					select {
					case wake <- struct{}{}:
					default:
					}
				}()
				r.execute(ctx, j)
			}()
		}
		if len(claimed) < free || free == 0 {
			select {
			case <-ctx.Done():
			case <-wake:
			case <-time.After(r.poll):
			}
		}
	}
	wg.Wait()
}

// claim only takes kinds this runner has a handler for, so a mixed fleet
// (rolling deploy, api/worker split) never dead-letters another version's jobs.
func (r *Runner) claim(ctx context.Context, n int) ([]Job, error) {
	if len(r.handlers) == 0 {
		return nil, nil
	}
	kinds := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	rows, err := r.pool.Query(ctx, `
		UPDATE jobs SET state = 'running', locked_by = $1, locked_until = now() + $2::interval, attempts = attempts + 1
		WHERE id IN (
			SELECT id FROM jobs WHERE state = 'queued' AND run_at <= now() AND kind = ANY($4)
			ORDER BY run_at, id LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING id, kind, payload, attempts`, r.id, fmt.Sprintf("%d seconds", int(lockFor.Seconds())), n, kinds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.Kind, &j.Payload, &j.Attempts); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (r *Runner) execute(parent context.Context, j Job) {
	// Finish bookkeeping even during shutdown.
	bg := context.WithoutCancel(parent)
	h, ok := r.handlers[j.Kind]
	var err error
	if !ok {
		err = fmt.Errorf("%w: no handler for kind %q", ErrPermanent, j.Kind)
	} else {
		ctx, cancel := context.WithTimeout(parent, jobTimeout)
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					err = fmt.Errorf("panic: %v", rec)
				}
			}()
			err = h(ctx, j)
		}()
		cancel()
	}
	if err == nil {
		if _, e := r.pool.Exec(bg, `DELETE FROM jobs WHERE id = $1`, j.ID); e != nil {
			r.log.Error("delete finished job", "id", j.ID, "err", e)
		}
		return
	}
	r.log.Warn("job failed", "id", j.ID, "kind", j.Kind, "attempt", j.Attempts, "err", err)
	msg := err.Error()
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, e := r.pool.Exec(bg, `
		UPDATE jobs SET last_error = $2, locked_by = NULL, locked_until = NULL,
		  state  = CASE WHEN $4 OR attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
		  run_at = now() + $3::interval
		WHERE id = $1`, j.ID, msg, fmt.Sprintf("%d milliseconds", backoff(j.Attempts).Milliseconds()), errors.Is(err, ErrPermanent))
	if e != nil {
		r.log.Error("record job failure", "id", j.ID, "err", e)
	}
}

// reap returns jobs whose worker vanished (crash, OOM, deploy) to the queue.
func (r *Runner) reap(ctx context.Context) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE jobs SET state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
		       locked_by = NULL, locked_until = NULL, last_error = coalesce(last_error, 'worker lost')
		WHERE state = 'running' AND locked_until < now()`)
	return err
}

// backoff: 5s, 10s, 20s ... capped at 1h, with +-20% jitter.
func backoff(attempt int) time.Duration {
	d := time.Duration(5*math.Pow(2, float64(max(attempt-1, 0)))) * time.Second
	d = min(d, time.Hour)
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}
