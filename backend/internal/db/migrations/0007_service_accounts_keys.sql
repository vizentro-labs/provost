-- Service accounts / agents, token kinds and policy, key-pair authentication,
-- and the SCIM-facing external id on users.

ALTER TABLE users
    ADD COLUMN description text NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    ADD COLUMN owner_id    uuid,          -- the accountable human for a service account / agent
    ADD COLUMN external_id text;          -- IdP / SCIM identifier
ALTER TABLE users ADD FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE SET NULL (owner_id);
CREATE UNIQUE INDEX users_external ON users (workspace_id, external_id) WHERE external_id IS NOT NULL;

ALTER TABLE api_tokens
    ADD COLUMN kind          text   NOT NULL DEFAULT 'pat' CHECK (kind IN ('pat', 'service', 'session', 'assertion')),
    ADD COLUMN allowed_cidrs cidr[] NOT NULL DEFAULT '{}',   -- empty = any source address
    ADD COLUMN created_by    uuid;
UPDATE api_tokens SET kind = 'session' WHERE name LIKE 'SSO session%';

-- Public keys for private-key JWT authentication (RFC 7523). Only the public
-- half is ever stored.
CREATE TABLE user_keys (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    user_id      uuid NOT NULL,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    algorithm    text NOT NULL CHECK (algorithm IN ('EdDSA', 'ES256', 'ES384', 'RS256', 'PS256')),
    public_jwk   jsonb NOT NULL,
    fingerprint  text NOT NULL,                              -- SHA-256 of the public key (DER), base64url
    expires_at   timestamptz,
    revoked_at   timestamptz,
    last_used_at timestamptz,
    created_by   uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, fingerprint),
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX user_keys_user ON user_keys (user_id);

-- Replay protection: every assertion's jti is accepted once.
CREATE TABLE assertion_jtis (
    key_id     uuid NOT NULL,
    jti        text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (key_id, jti)
);
CREATE INDEX assertion_jtis_expires ON assertion_jtis (expires_at);
