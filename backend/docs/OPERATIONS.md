# Operating Provost

Postgres 16 is the only stateful dependency. Everything below is about keeping that one database safe and observable.

## Backups and restore

**Logical backups** (`scripts/backup.sh`) write a `pg_dump` custom-format file plus a checksum. Run it from cron or a Kubernetes CronJob and ship the
files off the host.

```bash
PROVOST_DATABASE_URL=postgres://... scripts/backup.sh /var/backups/provost
```

**Restore drill** (`scripts/restore-verify.sh`) restores a dump into a throwaway database, verifies the checksum, runs sanity queries (migrations
recorded, no tickets without a requester) and drops it. Schedule it (weekly is a good start) and alert on a non-zero exit. A backup that has never been restored is not a backup.

```bash
ADMIN_DATABASE_URL=postgres://.../postgres scripts/restore-verify.sh /var/backups/provost/provost-20260101T000000Z.dump
```

**Point-in-time recovery**: for a recovery point objective of minutes rather than hours, use continuous WAL archiving (`archive_mode=on`, pgBackRest or
WAL-G) on top of base backups, or a managed Postgres that provides it (RDS, Cloud SQL, Azure Flexible Server). Provost needs nothing special: the audit log,
outbox, jobs and sessions all live in the same database, so a restore brings them back together consistently.

**What a restore changes**: API tokens and sessions issued after the backup are gone (users sign in again); webhooks pending in the outbox are redelivered.
Keep `PROVOST_SECRET_KEY` (and any `PROVOST_SECRET_KEY_PREVIOUS`) in your secret manager, not in the backup: without it stored IdP client secrets cannot be decrypted.

**Restoring for real**: stop the app, `pg_restore --clean --if-exists --no-owner --dbname=$URL dump`, start the app (it applies any newer migrations itself).

## Migrations

Applied automatically at startup (`PROVOST_AUTO_MIGRATE=false` to disable) or with `provost migrate`. Each has a matching script in
`internal/db/migrations/down/`. Revert the newest N:

```bash
provost migrate down --steps 1 --yes
```

Down scripts **drop tables and columns**: take a backup first, and deploy the previous binary afterwards (an older binary refuses nothing, but queries a newer
schema removed will fail). CI applies every migration, reverts them all and reapplies them, so the scripts cannot silently rot.

## Observability

- **Logs**: JSON to stdout, one line per request with `request_id` (and `trace_id` when tracing is on). `GET /metrics` is Prometheus format.
- **Tracing** (OpenTelemetry): off by default. Set the standard variable and traces are exported over OTLP/HTTP:

  ```
  OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318
  OTEL_SERVICE_NAME=provost            # optional
  OTEL_TRACES_SAMPLER=parentbased_traceidratio  OTEL_TRACES_SAMPLER_ARG=0.1   # optional sampling
  ```
  Incoming W3C `traceparent` headers are honoured, so Provost joins your callers' traces. Each request is one server span named after its route. Database
  and outbound-webhook calls are **not** yet separate child spans.
- **Audit**: `GET /api/v1/audit/export` for SIEM collectors; `PROVOST_AUDIT_RETENTION_DAYS` bounds growth (see README).

## Scaling notes

Run several `api` replicas behind a load balancer (`PROVOST_ROLE=api`) and one or more `worker` replicas (`PROVOST_ROLE=worker`); jobs use `FOR UPDATE SKIP LOCKED`.
Set `PROVOST_TRUST_PROXY=true` only behind exactly one trusted proxy. Token and rate-limit caches are per replica: a revoked token can stay valid for up to
15 seconds on replicas that did not process the revocation.
