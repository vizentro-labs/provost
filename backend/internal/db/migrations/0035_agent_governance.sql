-- Agent governance: pause every AI agent, decide what each may do, hold chosen actions for a
-- person's approval, and record what agents did. "Agents" are users of kind 'agent' and apps
-- (AI clients) people connected over OAuth.
ALTER TABLE workspaces
    ADD COLUMN agents_paused_at timestamptz,
    ADD COLUMN agents_paused_by uuid,
    ADD COLUMN mcp_agents_only  boolean NOT NULL DEFAULT false;  -- refuse people's own tokens on /mcp

CREATE TABLE agent_policies (
    id             uuid PRIMARY KEY,
    workspace_id   uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    default_effect text NOT NULL CHECK (default_effect IN ('allow', 'approve', 'deny')),  -- writes no rule names
    rules          jsonb NOT NULL DEFAULT '{}',          -- action key -> allow | approve | deny
    approver_ids   uuid[] NOT NULL DEFAULT '{}',         -- empty: the agent's owner, else admins
    per_minute     integer CHECK (per_minute BETWEEN 1 AND 100000),
    writes_per_day integer CHECK (writes_per_day BETWEEN 1 AND 10000000),
    is_default     boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);
CREATE UNIQUE INDEX agent_policies_default ON agent_policies (workspace_id) WHERE is_default;

CREATE TABLE agent_policy_bindings (
    workspace_id uuid NOT NULL,
    subject_kind text NOT NULL CHECK (subject_kind IN ('agent', 'app')),
    subject      text NOT NULL,                          -- user id, or OAuth client id
    policy_id    uuid NOT NULL,
    PRIMARY KEY (workspace_id, subject_kind, subject),
    FOREIGN KEY (workspace_id, policy_id) REFERENCES agent_policies (workspace_id, id) ON DELETE CASCADE
);

-- A request an agent made that waits for a person. Nothing happens until it is approved; it then
-- runs once, as the agent.
CREATE TABLE agent_action_requests (
    id             uuid PRIMARY KEY,
    workspace_id   uuid NOT NULL,
    user_id        uuid NOT NULL,
    token_id       uuid NOT NULL,
    oauth_client   text NOT NULL DEFAULT '',
    action         text NOT NULL,
    method         text NOT NULL,
    path           text NOT NULL,
    body           bytea,                                -- cleared 30 days after the request closes
    request_hash   bytea NOT NULL,
    target_type    text NOT NULL DEFAULT '',
    target_ref     text NOT NULL DEFAULT '',
    target_label   text NOT NULL DEFAULT '',
    target_version integer NOT NULL DEFAULT 0,
    approver_ids   uuid[] NOT NULL DEFAULT '{}',         -- empty: any admin
    status         text NOT NULL DEFAULT 'pending' CHECK (status IN
                   ('pending', 'running', 'done', 'failed', 'stale', 'rejected', 'expired', 'unknown')),
    decided_by     uuid,
    decided_at     timestamptz,
    comment        text NOT NULL DEFAULT '' CHECK (length(comment) <= 5000),
    result_status  integer,
    result         text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX agent_action_requests_ws ON agent_action_requests (workspace_id, id DESC);
CREATE UNIQUE INDEX agent_action_requests_live ON agent_action_requests (workspace_id, user_id, oauth_client, request_hash) WHERE status = 'pending';

CREATE TABLE agent_activity (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL,
    oauth_client text NOT NULL DEFAULT '',
    action       text NOT NULL,
    route        text NOT NULL,
    tool         text NOT NULL DEFAULT '',               -- MCP tool, when it came through MCP
    target       text NOT NULL DEFAULT '',
    is_write     boolean NOT NULL,
    decision     text NOT NULL,                          -- allowed | held | denied | limited | paused
    status       integer NOT NULL,
    duration_ms  integer NOT NULL,
    request_id   text NOT NULL DEFAULT '',
    trace_id     text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_activity_ws ON agent_activity (workspace_id, created_at DESC);
CREATE INDEX agent_activity_age ON agent_activity (created_at);

CREATE TABLE agent_usage_daily (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject      text NOT NULL,
    day          date NOT NULL,
    writes       integer NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, subject_kind, subject, day)
);

CREATE TABLE workspace_traces (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    endpoint     text NOT NULL CHECK (length(endpoint) <= 500),
    headers_enc  bytea,                                  -- JSON object, AES-256-GCM (aad = workspace id)
    header_names text[] NOT NULL DEFAULT '{}',
    last_ok_at   timestamptz,
    last_error   text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now()
);
