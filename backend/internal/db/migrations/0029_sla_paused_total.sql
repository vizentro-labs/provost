-- Business seconds a timer has spent paused (ticket in "pending"), so that re-targeting a timer
-- (priority change) keeps the pause credit instead of restarting from the ticket's creation time.
ALTER TABLE ticket_sla_timers ADD COLUMN paused_total_s bigint NOT NULL DEFAULT 0;
