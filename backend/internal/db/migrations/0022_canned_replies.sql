-- Saved replies staff can drop into a comment. Shared like saved views: only me, a team, or everyone on staff.
CREATE TABLE canned_replies (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    body         text NOT NULL CHECK (length(body) BETWEEN 1 AND 5000),
    visibility   text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team', 'workspace')),
    team_id      uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, team_id)  REFERENCES teams (workspace_id, id) ON DELETE CASCADE,
    CHECK ((visibility = 'team') = (team_id IS NOT NULL))
);
CREATE INDEX canned_replies_owner ON canned_replies (workspace_id, owner_id);
