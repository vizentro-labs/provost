-- Platform plumbing that keeps Postgres the ONLY required stateful service:
-- append-only audit log, durable job queue, transactional outbox, webhooks
-- and idempotency keys.

-- ----------------------------------------------------------- Audit log
-- Range-partitioned by month so retention is `DROP TABLE` (instant) and the
-- working set stays small. Rows are immutable: UPDATE/DELETE raise.
CREATE TABLE audit_log (
    id           uuid NOT NULL,
    workspace_id uuid NOT NULL,
    actor_id     uuid,
    token_id     uuid,
    action       text NOT NULL,
    entity_type  text NOT NULL,
    entity_id    uuid,
    request_id   text,
    ip           inet,
    data         jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);

CREATE TABLE audit_log_default PARTITION OF audit_log DEFAULT;
CREATE INDEX audit_log_ws ON audit_log (workspace_id, id DESC);
CREATE INDEX audit_log_entity ON audit_log (workspace_id, entity_id, id DESC) WHERE entity_id IS NOT NULL;
CREATE INDEX audit_log_actor ON audit_log (workspace_id, actor_id, id DESC) WHERE actor_id IS NOT NULL;

CREATE FUNCTION provost_audit_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only' USING ERRCODE = 'restrict_violation';
END $$;

CREATE TRIGGER audit_log_no_mutation BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION provost_audit_immutable();

-- Creates the current and next N monthly partitions. Idempotent; called at
-- startup and by a periodic job. Skips a month whose range already has rows in
-- the default partition rather than failing.
CREATE FUNCTION provost_ensure_audit_partitions(months_ahead integer) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    m    date;
    i    integer;
    part text;
BEGIN
    FOR i IN 0..months_ahead LOOP
        m := (date_trunc('month', now() AT TIME ZONE 'UTC') + make_interval(months => i))::date;
        part := 'audit_log_' || to_char(m, 'YYYY_MM');
        IF to_regclass(part) IS NULL THEN
            BEGIN
                EXECUTE format(
                    'CREATE TABLE %I PARTITION OF audit_log FOR VALUES FROM (%L) TO (%L)',
                    part,
                    (m::text || ' 00:00:00+00')::timestamptz,
                    ((m + interval '1 month')::date::text || ' 00:00:00+00')::timestamptz);
            EXCEPTION WHEN others THEN
                RAISE NOTICE 'skipping partition %: %', part, SQLERRM;
            END;
        END IF;
    END LOOP;
END $$;

SELECT provost_ensure_audit_partitions(3);

-- --------------------------------------------------------- Job queue
-- Claimed with FOR UPDATE SKIP LOCKED, so any number of workers/replicas can
-- pull concurrently without blocking each other. Finished jobs are deleted.
CREATE TABLE jobs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind         text NOT NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    state        text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'dead')),
    run_at       timestamptz NOT NULL DEFAULT now(),
    attempts     integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL DEFAULT 8,
    locked_by    text,
    locked_until timestamptz,
    last_error   text,
    unique_key   text UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_ready   ON jobs (run_at, id) WHERE state = 'queued';
CREATE INDEX jobs_running ON jobs (locked_until) WHERE state = 'running';

-- ----------------------------------------------------------- Outbox
-- Domain events are inserted in the SAME transaction as the change that caused
-- them, then relayed to webhook subscribers: no lost or phantom events.
CREATE TABLE outbox_events (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id  uuid NOT NULL,
    type          text NOT NULL,
    entity_type   text NOT NULL,
    entity_id     uuid,
    payload       jsonb NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    dispatched_at timestamptz
);
CREATE INDEX outbox_pending ON outbox_events (id) WHERE dispatched_at IS NULL;
CREATE INDEX outbox_dispatched ON outbox_events (dispatched_at) WHERE dispatched_at IS NOT NULL;

CREATE TABLE webhook_subscriptions (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    url          text NOT NULL,
    secret       text NOT NULL,
    events       text[] NOT NULL DEFAULT '{*}',
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_subs_ws ON webhook_subscriptions (workspace_id) WHERE active;

-- ------------------------------------------------------ Idempotency
CREATE TABLE idempotency_keys (
    workspace_id  uuid NOT NULL,
    user_id       uuid NOT NULL,
    key           text NOT NULL,
    request_hash  bytea NOT NULL,
    status_code   integer,
    content_type  text,
    response      bytea,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, key)
);
CREATE INDEX idempotency_created ON idempotency_keys (created_at);
