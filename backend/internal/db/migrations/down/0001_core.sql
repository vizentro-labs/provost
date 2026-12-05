-- Removes the entire application schema (extensions are left in place).
DROP TABLE IF EXISTS ticket_links, ticket_events, ticket_comments, tickets, ticket_counters CASCADE;
DROP TABLE IF EXISTS ci_relationships, cis CASCADE;
DROP TABLE IF EXISTS team_members, teams CASCADE;
DROP TABLE IF EXISTS api_tokens, users, workspaces CASCADE;
DROP FUNCTION IF EXISTS provost_search_query(text, text);
