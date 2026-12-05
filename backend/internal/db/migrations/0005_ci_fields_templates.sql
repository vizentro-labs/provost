-- Custom fields on configuration items, team routing flag, and ticket templates.

ALTER TABLE custom_field_defs
    ADD COLUMN entity      text    NOT NULL DEFAULT 'ticket' CHECK (entity IN ('ticket', 'ci')),
    ADD COLUMN classes     text[]  NOT NULL DEFAULT '{}',   -- entity 'ci': limit to these CI classes (empty = all)
    ADD COLUMN routes_team boolean NOT NULL DEFAULT false;  -- type 'ci' on tickets: the CI's owner team becomes the ticket team
ALTER TABLE custom_field_defs DROP CONSTRAINT custom_field_defs_workspace_id_key_key;
ALTER TABLE custom_field_defs ADD CONSTRAINT custom_field_defs_key UNIQUE (workspace_id, entity, key);

ALTER TABLE cis ADD COLUMN custom jsonb NOT NULL DEFAULT '{}';
CREATE INDEX cis_custom ON cis USING gin (custom jsonb_path_ops);

-- Templates pre-fill a new ticket (a catalogue item, an "outage" form, ...).
-- Values supplied at creation always win over the template's.
CREATE TABLE ticket_templates (
    id                uuid PRIMARY KEY,
    workspace_id      uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description       text NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    kind              text NOT NULL CHECK (kind IN ('incident', 'request', 'problem', 'change')),
    title             text NOT NULL DEFAULT '' CHECK (length(title) <= 300),
    body              text NOT NULL DEFAULT '',
    impact            smallint CHECK (impact BETWEEN 1 AND 3),
    urgency           smallint CHECK (urgency BETWEEN 1 AND 3),
    team_id           uuid,
    assignee_id       uuid,
    ci_id             uuid,
    category          text,
    labels            text[] NOT NULL DEFAULT '{}',
    custom            jsonb  NOT NULL DEFAULT '{}',
    requester_visible boolean NOT NULL DEFAULT false,
    active            boolean NOT NULL DEFAULT true,
    position          integer NOT NULL DEFAULT 100,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, team_id)     REFERENCES teams (workspace_id, id) ON DELETE SET NULL (team_id),
    FOREIGN KEY (workspace_id, assignee_id) REFERENCES users (workspace_id, id) ON DELETE SET NULL (assignee_id),
    FOREIGN KEY (workspace_id, ci_id)       REFERENCES cis (workspace_id, id)   ON DELETE SET NULL (ci_id)
);
CREATE INDEX ticket_templates_ws ON ticket_templates (workspace_id, position, name);
