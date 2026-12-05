-- Automation rules: "when this happens to a ticket, if it looks like this, do that".
CREATE TABLE automation_rules (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    trigger      text NOT NULL,
    conditions   jsonb NOT NULL DEFAULT '[]',
    actions      jsonb NOT NULL,
    position     integer NOT NULL DEFAULT 100,
    stop         boolean NOT NULL DEFAULT false,
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);
CREATE INDEX automation_rules_match ON automation_rules (workspace_id, trigger, position, id) WHERE active;

-- One row per rule that matched an event, so admins can see what a rule did
-- and a retried job never applies it twice.
CREATE TABLE automation_runs (
    rule_id      uuid NOT NULL,
    event_id     bigint NOT NULL,
    workspace_id uuid NOT NULL,
    ticket_id    uuid NOT NULL,
    ok           boolean NOT NULL,
    detail       text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (rule_id, event_id),
    FOREIGN KEY (workspace_id, rule_id) REFERENCES automation_rules (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, ticket_id) REFERENCES tickets (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX automation_runs_recent ON automation_runs (workspace_id, created_at DESC);

-- An early warning once three quarters of an SLA target has passed.
ALTER TABLE ticket_sla_timers ADD COLUMN warned_at timestamptz;
-- Timers already that far along stay quiet, so upgrading does not flood anyone.
UPDATE ticket_sla_timers SET warned_at = now()
WHERE met_at IS NULL AND now() >= started_at + (due_at - started_at) * 0.75;
CREATE INDEX sla_timers_unwarned ON ticket_sla_timers (due_at)
    WHERE warned_at IS NULL AND met_at IS NULL AND breached_at IS NULL AND paused_at IS NULL;
