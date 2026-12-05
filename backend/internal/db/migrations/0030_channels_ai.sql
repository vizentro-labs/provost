-- More chat/mail channel types, and a per-workspace AI key (bring your own key) set by an admin.
ALTER TABLE notification_channels DROP CONSTRAINT notification_channels_type_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_type_check
    CHECK (type IN ('slack', 'teams', 'discord', 'email'));

CREATE TABLE workspace_ai (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    provider     text NOT NULL CHECK (provider IN ('anthropic', 'openai')),
    model        text NOT NULL DEFAULT '' CHECK (length(model) <= 200),
    base_url     text NOT NULL DEFAULT '' CHECK (length(base_url) <= 500),
    api_key_enc  bytea,                       -- AES-256-GCM, see internal/secrets (aad = workspace id)
    key_hint     text NOT NULL DEFAULT '',    -- last characters, for display only
    updated_by   uuid,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
