-- SCIM 2.0 provisioning support: richer user names, and teams as SCIM Groups.
ALTER TABLE users
    ADD COLUMN given_name  text NOT NULL DEFAULT '',
    ADD COLUMN family_name text NOT NULL DEFAULT '';

ALTER TABLE teams ADD COLUMN external_id text;
CREATE UNIQUE INDEX teams_external ON teams (workspace_id, external_id) WHERE external_id IS NOT NULL;
