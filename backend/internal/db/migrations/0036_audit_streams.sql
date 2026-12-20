-- Sends the audit log to a customer's SIEM as it is written. Each stream remembers the last row it
-- delivered, so nothing is skipped after an outage; a row can arrive twice.
CREATE TABLE audit_streams (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    type         text NOT NULL CHECK (type IN ('http', 'splunk', 'datadog')),
    url          text NOT NULL CHECK (length(url) <= 500),
    secret_enc   bytea,                                  -- token or API key, AES-256-GCM (aad = id)
    active       boolean NOT NULL DEFAULT true,
    cursor_id    uuid,                                   -- last audit row delivered
    sent         bigint NOT NULL DEFAULT 0,
    failures     integer NOT NULL DEFAULT 0,             -- in a row; spaces out the retries
    next_at      timestamptz NOT NULL DEFAULT now(),
    lease_until  timestamptz,
    last_ok_at   timestamptz,
    last_error   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);
CREATE INDEX audit_streams_due ON audit_streams (next_at) WHERE active;
