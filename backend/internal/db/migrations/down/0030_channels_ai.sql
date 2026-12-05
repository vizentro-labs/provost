DROP TABLE workspace_ai;
DELETE FROM notification_channels WHERE type NOT IN ('slack', 'teams');
ALTER TABLE notification_channels DROP CONSTRAINT notification_channels_type_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_type_check CHECK (type IN ('slack', 'teams'));
