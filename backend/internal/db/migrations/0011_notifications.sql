-- Notifications: chat channels (Slack, Teams) and per-user email preferences.
-- The outbox now remembers who caused an event and the change itself, so
-- notifications can say "Ann commented: ..." without re-reading the timeline.
-- Neither field is part of the webhook payload.
ALTER TABLE outbox_events ADD COLUMN actor_id uuid, ADD COLUMN detail jsonb;

CREATE TABLE notification_channels (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    type         text NOT NULL CHECK (type IN ('slack', 'teams')),
    url_enc      bytea NOT NULL,           -- the incoming-webhook URL is a bearer secret: AES-256-GCM, see internal/secrets
    url_host     text NOT NULL,            -- for display only
    events       text[] NOT NULL DEFAULT '{ticket.*}',
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE notification_prefs (
    workspace_id  uuid NOT NULL,
    user_id       uuid NOT NULL,
    email_enabled boolean NOT NULL DEFAULT true,
    events        text[] NOT NULL DEFAULT '{ticket.created,ticket.assigned,ticket.transitioned,ticket.commented,ticket.sla_breached}',
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
