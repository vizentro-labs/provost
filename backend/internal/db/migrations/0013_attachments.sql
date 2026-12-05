-- Ticket attachments, stored in Postgres so it remains the only required
-- service. The blob lives in its own table so listing metadata never drags file
-- contents through the buffer cache.
CREATE TABLE ticket_attachments (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    ticket_id    uuid NOT NULL,
    uploader_id  uuid NOT NULL,
    filename     text NOT NULL CHECK (length(filename) BETWEEN 1 AND 255),
    content_type text NOT NULL,                       -- sniffed by the server, never trusted from the client
    size_bytes   bigint NOT NULL CHECK (size_bytes >= 0),
    sha256       bytea NOT NULL,
    internal     boolean NOT NULL DEFAULT false,      -- agent-only
    created_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, ticket_id) REFERENCES tickets (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, uploader_id) REFERENCES users (workspace_id, id)
);
CREATE INDEX ticket_attachments_ticket ON ticket_attachments (ticket_id, id);

CREATE TABLE attachment_blobs (
    attachment_id uuid PRIMARY KEY REFERENCES ticket_attachments (id) ON DELETE CASCADE,
    data          bytea NOT NULL
);
