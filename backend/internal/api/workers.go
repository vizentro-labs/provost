package api

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/automation"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/jobs"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/notify"
	"github.com/vizentro-labs/provost/internal/secrets"
	"github.com/vizentro-labs/provost/internal/sla"
)

// RunWorkers starts the background machinery and blocks until ctx is done:
// the job runner (webhook delivery), the outbox relay and periodic tasks.
// Every component is safe to run on any number of replicas.
func RunWorkers(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) {
	runner := jobs.NewRunner(pool, cfg.WorkerConcurrency, log)
	runner.Register(events.KindWebhookDeliver, events.NewDeliverer(pool, cfg.AllowPrivateWebhooks).Handle)
	relay := events.NewRelay(pool, log)
	lic := newLicence(cfg, pool, log)
	var box *secrets.Box
	if cfg.SecretKey != "" {
		if b, err := secrets.New(cfg.SecretKey, cfg.SecretKeyPrevious...); err == nil {
			box = b
		}
	}
	n := NewNotifier(cfg, pool, box, log, lic)
	ee := newEEWorker(cfg, pool, box, lic, log)
	runner.Register(notify.KindChannel, n.HandleChannel)
	runner.Register(notify.KindEmail, n.HandleEmail)
	relay.AddHook(n.Hook)
	engine := automation.New(pool)
	runner.Register(automation.KindRun, engine.Handle)
	relay.AddHook(engine.Hook)

	var wg sync.WaitGroup
	start := func(f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	start(func() { runner.Run(ctx) })
	start(func() { relay.Run(ctx) })
	start(func() {
		every(ctx, licenceReloadEvery, func(ctx context.Context) { loadLicence(ctx, lic, pool, log) })
	})
	start(func() {
		every(ctx, 5*time.Second, func(ctx context.Context) {
			ee.due(ctx, "audit_streams", licence.AuditExport, 2*time.Minute, ee.streamAudit)
		})
	})
	start(func() {
		every(ctx, 10*time.Second, func(ctx context.Context) {
			ee.due(ctx, "data_exports", licence.DataExport, 3*time.Hour, ee.runExport)
		})
	})
	start(func() {
		every(ctx, 10*time.Second, func(ctx context.Context) {
			ee.due(ctx, "asset_sources", licence.AssetSync, time.Hour, ee.syncAssets)
		})
	})
	start(func() {
		every(ctx, 15*time.Second, func(ctx context.Context) {
			if _, err := sla.ScanWarnings(ctx, pool, 500); err != nil {
				log.Error("sla warning scan", "err", err)
			}
			for { // drain a backlog quickly
				n, err := sla.ScanBreaches(ctx, pool, 500)
				if err != nil {
					log.Error("sla breach scan", "err", err)
					return
				}
				if n < 500 {
					return
				}
			}
		})
	})
	start(func() {
		every(ctx, 10*time.Minute, func(ctx context.Context) {
			if err := events.Cleanup(ctx, pool); err != nil {
				log.Error("cleanup", "err", err)
			}
			if err := cleanAgentData(ctx, pool); err != nil {
				log.Error("agent data cleanup", "err", err)
			}
			if _, err := pool.Exec(ctx, `SELECT provost_ensure_audit_partitions(3)`); err != nil {
				log.Error("audit partitions", "err", err)
			}
			if cfg.AuditRetentionDays > 0 {
				var dropped int
				if err := pool.QueryRow(ctx, `SELECT provost_drop_audit_partitions($1)`, cfg.AuditRetentionDays).Scan(&dropped); err != nil {
					log.Error("audit retention", "err", err)
				} else if dropped > 0 {
					log.Info("audit retention dropped partitions", "count", dropped, "retention_days", cfg.AuditRetentionDays)
				}
			}
		})
	})
	wg.Wait()
}

func every(ctx context.Context, d time.Duration, f func(context.Context)) {
	t := time.NewTicker(d)
	defer t.Stop()
	f(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f(ctx)
		}
	}
}
