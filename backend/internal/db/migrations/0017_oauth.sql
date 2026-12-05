-- OAuth 2.1 authorization server for MCP clients: dynamic client registration (RFC 7591),
-- authorization code + PKCE (S256 only), rotating refresh tokens with reuse detection.
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_kind_check;
ALTER TABLE api_tokens ADD CONSTRAINT api_tokens_kind_check CHECK (kind IN ('pat', 'service', 'session', 'assertion', 'oauth'));
ALTER TABLE api_tokens ADD COLUMN oauth_family uuid, ADD COLUMN oauth_client text;
CREATE INDEX api_tokens_family ON api_tokens (oauth_family) WHERE oauth_family IS NOT NULL;

-- Clients register without authentication (that is what DCR is), so they are global and
-- carry no privileges: a grant only exists once a signed-in user consents.
CREATE TABLE oauth_clients (
    client_id     text PRIMARY KEY,
    client_name   text NOT NULL CHECK (length(client_name) BETWEEN 1 AND 100),
    redirect_uris text[] NOT NULL CHECK (cardinality(redirect_uris) BETWEEN 1 AND 10),
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE oauth_codes (
    code_hash      bytea PRIMARY KEY,
    client_id      text NOT NULL REFERENCES oauth_clients (client_id) ON DELETE CASCADE,
    workspace_id   uuid NOT NULL,
    user_id        uuid NOT NULL,
    redirect_uri   text NOT NULL,
    code_challenge text NOT NULL,
    scopes         text[] NOT NULL,
    expires_at     timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);

CREATE TABLE oauth_refresh_tokens (
    token_hash   bytea PRIMARY KEY,
    family_id    uuid NOT NULL,
    client_id    text NOT NULL REFERENCES oauth_clients (client_id) ON DELETE CASCADE,
    workspace_id uuid NOT NULL,
    user_id      uuid NOT NULL,
    scopes       text[] NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX oauth_refresh_family ON oauth_refresh_tokens (family_id);
