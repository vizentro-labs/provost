DROP TABLE IF EXISTS oauth_refresh_tokens;
DROP TABLE IF EXISTS oauth_codes;
DROP TABLE IF EXISTS oauth_clients;
DROP INDEX IF EXISTS api_tokens_family;
DELETE FROM api_tokens WHERE kind = 'oauth';
ALTER TABLE api_tokens DROP COLUMN IF EXISTS oauth_family, DROP COLUMN IF EXISTS oauth_client;
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_kind_check;
ALTER TABLE api_tokens ADD CONSTRAINT api_tokens_kind_check CHECK (kind IN ('pat', 'service', 'session', 'assertion'));
