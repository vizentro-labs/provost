-- Request forms and a default service desk.
--
-- A template with a slug becomes a form with its own URL (/ui/portal/f/<slug>). form_fields lists, in order, which
-- custom fields the form asks for; title and description are asked unless switched off (then the template's values
-- are used). The workspace's default team receives anything no template, CI owner or routing rule has placed.

ALTER TABLE ticket_templates
    ADD COLUMN slug             citext CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,59}$'),
    ADD COLUMN form_fields      text[] NOT NULL DEFAULT '{}',
    ADD COLUMN form_required    text[] NOT NULL DEFAULT '{}',
    ADD COLUMN ask_title        boolean NOT NULL DEFAULT true,
    ADD COLUMN ask_description  boolean NOT NULL DEFAULT true,
    ADD COLUMN success_message  text NOT NULL DEFAULT '' CHECK (length(success_message) <= 500);
CREATE UNIQUE INDEX ticket_templates_slug ON ticket_templates (workspace_id, slug) WHERE slug IS NOT NULL;

ALTER TABLE workspaces ADD COLUMN default_team_id uuid REFERENCES teams (id) ON DELETE SET NULL;

-- Existing workspaces get a "Service Desk" team (unless one exists) as their default.
INSERT INTO teams (id, workspace_id, name)
SELECT gen_random_uuid(), w.id, 'Service Desk' FROM workspaces w
ON CONFLICT (workspace_id, name) DO NOTHING;
UPDATE workspaces w SET default_team_id = t.id FROM teams t
 WHERE t.workspace_id = w.id AND t.name = 'Service Desk' AND w.default_team_id IS NULL;
