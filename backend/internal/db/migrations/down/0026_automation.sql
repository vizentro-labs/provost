DROP INDEX sla_timers_unwarned;
ALTER TABLE ticket_sla_timers DROP COLUMN warned_at;
DROP TABLE automation_runs;
DROP TABLE automation_rules;
