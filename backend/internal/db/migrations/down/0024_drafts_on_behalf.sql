ALTER TABLE workspaces DROP COLUMN requesters_submit_for_others;
DROP INDEX tickets_submitted_by;
ALTER TABLE tickets DROP COLUMN submitted_by;
DROP TABLE ticket_drafts;
