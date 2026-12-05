-- Reports: saved views (filters) and dashboards (widgets), plus a visibility
-- scope. "tickets:all" lets a role see every ticket in the workspace; without
-- it a non-admin sees only tickets of the teams they belong to, plus their own.
-- Existing roles and tokens keep today's behaviour.
UPDATE custom_roles SET scopes = array_append(scopes, 'tickets:all')
 WHERE base_role <> 'requester' AND 'tickets:read' = ANY(scopes) AND NOT 'tickets:all' = ANY(scopes);
UPDATE custom_roles SET scopes = array_append(scopes, 'reports:read')
 WHERE base_role <> 'requester' AND 'tickets:read' = ANY(scopes) AND NOT 'reports:read' = ANY(scopes);
UPDATE api_tokens SET scopes = array_append(scopes, 'tickets:all')
 WHERE 'tickets:read' = ANY(scopes) AND NOT 'tickets:all' = ANY(scopes);

CREATE TABLE saved_views (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    query        jsonb NOT NULL,
    visibility   text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team', 'workspace')),
    team_id      uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, team_id)  REFERENCES teams (workspace_id, id) ON DELETE CASCADE,
    CHECK ((visibility = 'team') = (team_id IS NOT NULL))
);
CREATE INDEX saved_views_owner ON saved_views (workspace_id, owner_id);

CREATE TABLE dashboards (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    widgets      jsonb NOT NULL DEFAULT '[]',
    visibility   text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team', 'workspace')),
    team_id      uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    version      integer NOT NULL DEFAULT 1,
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, team_id)  REFERENCES teams (workspace_id, id) ON DELETE CASCADE,
    CHECK ((visibility = 'team') = (team_id IS NOT NULL))
);
CREATE INDEX dashboards_owner ON dashboards (workspace_id, owner_id);

-- The dashboard a user lands on after sign-in.
ALTER TABLE users ADD COLUMN home_dashboard_id uuid;
