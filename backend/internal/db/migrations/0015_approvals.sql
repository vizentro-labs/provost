-- Change approvals. A change cannot be scheduled until every non-cancelled
-- approval on it is approved (and at least one exists) when the workspace
-- requires approval, which is the default.
ALTER TABLE workspaces ADD COLUMN change_approval_required boolean NOT NULL DEFAULT true;

CREATE TABLE ticket_approvals (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    ticket_id    uuid NOT NULL,
    approver_id  uuid NOT NULL,
    requested_by uuid NOT NULL,
    status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    comment      text NOT NULL DEFAULT '' CHECK (length(comment) <= 5000),
    decided_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, ticket_id)    REFERENCES tickets (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, approver_id)  REFERENCES users (workspace_id, id),
    FOREIGN KEY (workspace_id, requested_by) REFERENCES users (workspace_id, id)
);
-- One live (non-cancelled) approval per approver per ticket.
CREATE UNIQUE INDEX ticket_approvals_live ON ticket_approvals (ticket_id, approver_id) WHERE status <> 'cancelled';
CREATE INDEX ticket_approvals_ticket ON ticket_approvals (ticket_id, id);
CREATE INDEX ticket_approvals_queue ON ticket_approvals (workspace_id, approver_id, id DESC) WHERE status = 'pending';
