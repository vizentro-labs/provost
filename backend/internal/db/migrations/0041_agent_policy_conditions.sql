-- Rules that depend on the ticket: for an action on one existing ticket, an ordered list of
-- {action, effect, priority?, labels?, kinds?, to?}; the first that matches the ticket as stored
-- gives the effect, before the policy's per-action rules and its default.
ALTER TABLE agent_policies ADD COLUMN conditions jsonb NOT NULL DEFAULT '[]';
