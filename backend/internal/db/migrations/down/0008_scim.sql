DROP INDEX IF EXISTS teams_external;
ALTER TABLE teams DROP COLUMN external_id;
ALTER TABLE users DROP COLUMN family_name, DROP COLUMN given_name;
