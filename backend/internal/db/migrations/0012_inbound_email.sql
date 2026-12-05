-- Email-to-ticket. Off by default; every safeguard defaults to the strict side.
ALTER TABLE workspaces
    ADD COLUMN inbound_email_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN inbound_auto_create   boolean NOT NULL DEFAULT false,  -- create a requester for an unknown sender
    ADD COLUMN inbound_require_auth  boolean NOT NULL DEFAULT true,   -- sender must pass DMARC/DKIM per Authentication-Results
    ADD COLUMN inbound_default_kind  text    NOT NULL DEFAULT 'request' CHECK (inbound_default_kind IN ('incident', 'request'));

-- One row per processed Message-ID so a redelivered message is a no-op.
CREATE TABLE inbound_messages (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    message_id   text NOT NULL,
    ticket_id    uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, message_id)
);
CREATE INDEX inbound_messages_created ON inbound_messages (created_at);
