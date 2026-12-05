DROP TABLE IF EXISTS notification_prefs;
DROP TABLE IF EXISTS notification_channels;
ALTER TABLE outbox_events DROP COLUMN detail, DROP COLUMN actor_id;
