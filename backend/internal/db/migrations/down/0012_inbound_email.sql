DROP TABLE IF EXISTS inbound_messages;
ALTER TABLE workspaces DROP COLUMN inbound_default_kind, DROP COLUMN inbound_require_auth,
    DROP COLUMN inbound_auto_create, DROP COLUMN inbound_email_enabled;
