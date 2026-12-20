-- Assets kept up to date from a device management service (Microsoft Intune).
CREATE TABLE asset_sources (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    type         text NOT NULL CHECK (type IN ('intune')),
    tenant_id    text NOT NULL CHECK (length(tenant_id) <= 100),
    client_id    text NOT NULL CHECK (length(client_id) <= 100),
    secret_enc   bytea NOT NULL,                         -- AES-256-GCM (aad = id)
    every_hours  smallint NOT NULL DEFAULT 24 CHECK (every_hours BETWEEN 1 AND 168),
    retire       boolean NOT NULL DEFAULT true,          -- retire assets whose device is gone
    active       boolean NOT NULL DEFAULT true,
    next_at      timestamptz NOT NULL DEFAULT now(),
    lease_until  timestamptz,
    failures     integer NOT NULL DEFAULT 0,
    last_run_at  timestamptz,
    last_ok_at   timestamptz,
    last_error   text NOT NULL DEFAULT '',
    last_result  jsonb NOT NULL DEFAULT '{}',            -- counts: devices, created, updated, retired, skipped
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);
CREATE INDEX asset_sources_due ON asset_sources (next_at) WHERE active;

CREATE TABLE asset_source_links (
    source_id    uuid NOT NULL,
    external_id  text NOT NULL CHECK (length(external_id) <= 200),
    workspace_id uuid NOT NULL,
    ci_id        uuid NOT NULL,
    hash         bytea NOT NULL,                         -- of what was last written; unchanged devices are skipped
    missing      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (source_id, external_id),
    FOREIGN KEY (workspace_id, source_id) REFERENCES asset_sources (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, ci_id) REFERENCES cis (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX asset_source_links_ci ON asset_source_links (workspace_id, ci_id);
