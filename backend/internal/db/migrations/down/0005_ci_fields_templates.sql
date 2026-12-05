DROP TABLE IF EXISTS ticket_templates;
DROP INDEX IF EXISTS cis_custom;
ALTER TABLE cis DROP COLUMN custom;
-- CI-entity field definitions have no place in the old schema.
DELETE FROM custom_field_defs WHERE entity = 'ci';
ALTER TABLE custom_field_defs DROP CONSTRAINT custom_field_defs_key;
ALTER TABLE custom_field_defs ADD CONSTRAINT custom_field_defs_workspace_id_key_key UNIQUE (workspace_id, key);
ALTER TABLE custom_field_defs DROP COLUMN routes_team, DROP COLUMN classes, DROP COLUMN entity;
