-- Local accounts: people can sign in with email and password. NULL means no password (SSO or tokens only).
ALTER TABLE users ADD COLUMN password_hash text;
