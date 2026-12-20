// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/secrets"
)

// eeWorker runs the licensed background work: audit streams, scheduled exports and asset sync.
// Each row carries its own lease, so replicas share the work and none is done twice at once. These
// do not use the jobs table, whose jobs may take two minutes at most.
type eeWorker struct {
	pool *pgxpool.Pool
	box  *secrets.Box
	lic  *licence.Manager
	log  *slog.Logger
	http *http.Client
	cmdb *cmdb.Service

	loginURL, graphURL string // Microsoft's, replaced in tests
}

func newEEWorker(cfg *config.Config, pool *pgxpool.Pool, box *secrets.Box, lic *licence.Manager, log *slog.Logger) *eeWorker {
	c := *events.SafeHTTPClient(cfg.AllowPrivateWebhooks)
	c.Timeout = 2 * time.Minute // for uploads; a stalled audit stream holds up only its own turn
	return &eeWorker{pool: pool, box: box, lic: lic, log: log, http: &c, cmdb: cmdb.NewService(pool),
		loginURL: "https://login.microsoftonline.com", graphURL: "https://graph.microsoft.com"}
}

// due runs f for every row of table whose time has come, one after the other.
func (e *eeWorker) due(ctx context.Context, table, feature string, lease time.Duration, f func(context.Context, uuid.UUID)) {
	if e.box == nil {
		return
	}
	for ctx.Err() == nil && e.lic.Allows(feature) {
		var id uuid.UUID
		err := e.pool.QueryRow(ctx, `UPDATE `+table+` SET lease_until = now() + $1::interval WHERE id = (
			SELECT id FROM `+table+` WHERE active AND next_at <= now() AND (lease_until IS NULL OR lease_until < now())
			ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id`, lease.String()).Scan(&id)
		if err == pgx.ErrNoRows {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				e.log.Error("claiming work", "table", table, "err", err)
			}
			return
		}
		wctx, cancel := context.WithTimeout(ctx, lease-10*time.Second)
		f(wctx, id)
		cancel()
	}
}

// waitAfter spaces out retries: 30 seconds, doubling, at most an hour.
func waitAfter(failures int) time.Duration {
	return min(time.Hour, 30*time.Second<<min(failures, 8))
}
