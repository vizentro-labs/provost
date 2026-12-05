-- SLA engine: business calendars, policies and per-ticket timers.

-- windows: [{"days":[1,2,3,4,5],"start":"09:00","end":"17:00"}]  (0 = Sunday)
CREATE TABLE sla_calendars (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL,
    timezone     text NOT NULL DEFAULT 'UTC',
    windows      jsonb NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

-- First active policy (lowest position) matching kind + priority wins.
-- A NULL calendar means 24x7.
CREATE TABLE sla_policies (
    id                 uuid PRIMARY KEY,
    workspace_id       uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name               text NOT NULL,
    kinds              text[] NOT NULL,
    priorities         smallint[] NOT NULL DEFAULT '{1,2,3,4}',
    response_minutes   integer CHECK (response_minutes > 0),
    resolution_minutes integer CHECK (resolution_minutes > 0),
    calendar_id        uuid,
    position           integer NOT NULL DEFAULT 100,
    active             boolean NOT NULL DEFAULT true,
    created_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, calendar_id) REFERENCES sla_calendars (workspace_id, id)
        ON DELETE SET NULL (calendar_id)
);
CREATE INDEX sla_policies_match ON sla_policies (workspace_id, position, id) WHERE active;

CREATE TABLE ticket_sla_timers (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    ticket_id    uuid NOT NULL,
    policy_id    uuid,
    metric       text NOT NULL CHECK (metric IN ('response', 'resolution')),
    started_at   timestamptz NOT NULL,
    due_at       timestamptz NOT NULL,
    paused_at    timestamptz,
    met_at       timestamptz,
    breached_at  timestamptz,
    UNIQUE (ticket_id, metric),
    FOREIGN KEY (workspace_id, ticket_id) REFERENCES tickets (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, policy_id) REFERENCES sla_policies (workspace_id, id)
        ON DELETE SET NULL (policy_id)
);
-- The breach scanner only ever reads this tiny partial index.
CREATE INDEX sla_timers_due ON ticket_sla_timers (due_at)
    WHERE met_at IS NULL AND breached_at IS NULL AND paused_at IS NULL;
