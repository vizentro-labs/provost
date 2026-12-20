-- A daily copy of a workspace's records as Parquet files in the customer's own storage.
CREATE TABLE data_exports (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    type         text NOT NULL CHECK (type IN ('s3', 'azure')),
    endpoint     text NOT NULL DEFAULT '' CHECK (length(endpoint) <= 500),  -- empty: AWS; for azure, the container URL
    region       text NOT NULL DEFAULT '' CHECK (length(region) <= 60),
    bucket       text NOT NULL DEFAULT '' CHECK (length(bucket) <= 200),
    prefix       text NOT NULL DEFAULT '' CHECK (length(prefix) <= 300),
    key_id       text NOT NULL DEFAULT '' CHECK (length(key_id) <= 200),
    secret_enc   bytea NOT NULL,                         -- secret key or SAS token, AES-256-GCM (aad = id)
    hour_utc     smallint NOT NULL DEFAULT 2 CHECK (hour_utc BETWEEN 0 AND 23),
    active       boolean NOT NULL DEFAULT true,
    next_at      timestamptz NOT NULL,
    lease_until  timestamptz,
    failures     integer NOT NULL DEFAULT 0,
    last_run_at  timestamptz,
    last_ok_at   timestamptz,
    last_rows    bigint NOT NULL DEFAULT 0,
    last_error   text NOT NULL DEFAULT '',
    last_day     date,                                   -- day and parts of the last run, so that running a day
    last_parts   jsonb NOT NULL DEFAULT '{}',            -- again leaves no files behind from the longer run
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);
CREATE INDEX data_exports_due ON data_exports (next_at) WHERE active;
