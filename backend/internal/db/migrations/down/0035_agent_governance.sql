DROP TABLE IF EXISTS workspace_traces, agent_usage_daily, agent_activity, agent_action_requests, agent_policy_bindings, agent_policies;
ALTER TABLE workspaces DROP COLUMN IF EXISTS agents_paused_at, DROP COLUMN IF EXISTS agents_paused_by, DROP COLUMN IF EXISTS mcp_agents_only;
