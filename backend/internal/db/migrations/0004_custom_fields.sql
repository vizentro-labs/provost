-- Admin-defined custom fields for tickets (typed, validated, filterable).
--
-- Values stay in tickets.custom (jsonb) so reads and writes need no joins; this
-- table is the schema that governs them. `key` and `type` are immutable once
-- created so stored values can never silently become invalid.
CREATE TABLE custom_field_defs (
    id                  uuid PRIMARY KEY,
    workspace_id        uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    key                 text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{0,39}$'),
    label               text NOT NULL CHECK (length(label) BETWEEN 1 AND 100),
    description         text NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    type                text NOT NULL CHECK (type IN
                        ('text', 'number', 'boolean', 'date', 'select', 'multiselect', 'user', 'ci')),
    options             text[] NOT NULL DEFAULT '{}',   -- select / multiselect choices
    ci_class            text,                           -- type 'ci': restrict to one CMDB class
    required            boolean NOT NULL DEFAULT false, -- must be present at creation (and to resolve)
    required_to_resolve boolean NOT NULL DEFAULT false, -- must be present before status -> resolved
    agent_only          boolean NOT NULL DEFAULT false, -- hidden from / unwritable by requesters
    kinds               text[] NOT NULL DEFAULT '{incident,request,problem,change}',
    position            integer NOT NULL DEFAULT 100,
    active              boolean NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, key),
    UNIQUE (workspace_id, id)
);
CREATE INDEX custom_field_defs_ws ON custom_field_defs (workspace_id, position, key);

-- Makes "tickets where custom.cost_center = X" (jsonb containment) index-driven.
CREATE INDEX tickets_custom ON tickets USING gin (custom jsonb_path_ops);
