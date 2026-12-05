-- Single sign-on via OpenID Connect (Microsoft Entra ID / Azure AD, Okta,
-- Google Workspace and any standards-compliant OIDC provider).

CREATE TABLE sso_providers (
    id                uuid PRIMARY KEY,
    workspace_id      uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    type              text NOT NULL CHECK (type IN ('azure', 'okta', 'google', 'oidc')),
    issuer            text NOT NULL,
    client_id         text NOT NULL,
    client_secret_enc bytea NOT NULL,                      -- AES-256-GCM, see internal/secrets
    scopes            text[] NOT NULL DEFAULT '{openid,profile,email}',
    allowed_domains   text[] NOT NULL DEFAULT '{}',        -- empty = any email domain
    auto_provision    boolean NOT NULL DEFAULT true,       -- create users on first login
    default_role      text NOT NULL DEFAULT 'requester' CHECK (default_role IN ('requester', 'agent')),
    group_claim       text NOT NULL DEFAULT '',            -- claim holding groups / roles
    role_mappings     jsonb NOT NULL DEFAULT '{}',         -- {"<group>": "admin|agent|requester"}
    sync_role         boolean NOT NULL DEFAULT false,      -- re-evaluate the role at every login
    active            boolean NOT NULL DEFAULT true,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

-- Identities are keyed by the IdP's immutable subject, never by email, so an
-- email change at the IdP cannot hand one person another's account.
CREATE TABLE user_identities (
    provider_id   uuid NOT NULL,
    subject       text NOT NULL,
    workspace_id  uuid NOT NULL,
    user_id       uuid NOT NULL,
    email         citext,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider_id, subject),
    FOREIGN KEY (workspace_id, provider_id) REFERENCES sso_providers (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX user_identities_user ON user_identities (user_id);

-- Login attempts in flight. Single use: consumed with DELETE ... RETURNING.
CREATE TABLE sso_states (
    state_hash   bytea PRIMARY KEY,
    provider_id  uuid NOT NULL REFERENCES sso_providers (id) ON DELETE CASCADE,
    nonce        text NOT NULL,
    verifier     text NOT NULL,           -- PKCE code_verifier
    return_to    text NOT NULL DEFAULT '',
    expires_at   timestamptz NOT NULL
);
CREATE INDEX sso_states_expires ON sso_states (expires_at);

-- One-time codes handed to the front end, exchanged for a session token.
CREATE TABLE sso_codes (
    code_hash    bytea PRIMARY KEY,
    workspace_id uuid NOT NULL,
    user_id      uuid NOT NULL,
    provider_id  uuid NOT NULL REFERENCES sso_providers (id) ON DELETE CASCADE,
    expires_at   timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX sso_codes_expires ON sso_codes (expires_at);
