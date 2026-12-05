-- Custom roles: a named set of scopes on top of a built-in base role.
-- base_role keeps the ticket-visibility rules (requesters only ever see their
-- own tickets); scopes decide which API areas the role may use. A custom role can
-- never include admin, scim or inbound, so it cannot be used to escalate.
CREATE TABLE custom_roles (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description  text NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    base_role    text NOT NULL CHECK (base_role IN ('agent', 'requester')),
    scopes       text[] NOT NULL CHECK (cardinality(scopes) > 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

ALTER TABLE users ADD COLUMN custom_role_id uuid;
ALTER TABLE users ADD FOREIGN KEY (workspace_id, custom_role_id) REFERENCES custom_roles (workspace_id, id) ON DELETE RESTRICT;
