DROP TABLE IF EXISTS assertion_jtis;
DROP TABLE IF EXISTS user_keys;
-- Service accounts' tokens and the accounts themselves keep working as plain
-- 'service'/'agent' users; only the extra columns go.
ALTER TABLE api_tokens DROP COLUMN created_by, DROP COLUMN allowed_cidrs, DROP COLUMN kind;
DROP INDEX IF EXISTS users_external;
ALTER TABLE users DROP COLUMN external_id, DROP COLUMN owner_id, DROP COLUMN description;
