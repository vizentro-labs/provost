DROP INDEX IF EXISTS ticket_attachments_comment;
ALTER TABLE ticket_attachments DROP COLUMN IF EXISTS comment_id;
