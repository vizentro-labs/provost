ALTER TABLE workspaces DROP COLUMN default_team_id;
DROP INDEX ticket_templates_slug;
ALTER TABLE ticket_templates DROP COLUMN slug, DROP COLUMN form_fields, DROP COLUMN form_required, DROP COLUMN ask_title, DROP COLUMN ask_description, DROP COLUMN success_message;
