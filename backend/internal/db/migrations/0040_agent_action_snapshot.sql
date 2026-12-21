-- What a held action's target looked like when the agent asked, so that an approval that can no
-- longer run can say which fields changed since. Cleared with the body, 30 days after it closes.
ALTER TABLE agent_action_requests ADD COLUMN target_snapshot jsonb;
