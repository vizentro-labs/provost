-- Draft tickets: private, per user, outside the ticket tables so they take no number,
-- trigger no routing or SLA, and appear in no queue until they are sent.
CREATE TABLE ticket_drafts (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL,
    form         text NOT NULL CHECK (length(form) BETWEEN 1 AND 120),  -- 'incident', 'request', 'f:<slug>' or 'staff'
    title        text NOT NULL DEFAULT '' CHECK (length(title) <= 300),
    data         jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(data) = 'object' AND pg_column_size(data) <= 65536),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX ticket_drafts_owner ON ticket_drafts (workspace_id, owner_id, updated_at DESC);

-- A ticket can be filed by someone other than the person it is for. The requester stays the
-- person affected (they get the updates); submitted_by is who typed it in, and can follow it too.
ALTER TABLE tickets ADD COLUMN submitted_by uuid;
CREATE INDEX tickets_submitted_by ON tickets (workspace_id, submitted_by) WHERE submitted_by IS NOT NULL;

-- Admin switch: may end users raise incidents and requests for colleagues?
ALTER TABLE workspaces ADD COLUMN requesters_submit_for_others boolean NOT NULL DEFAULT true;
