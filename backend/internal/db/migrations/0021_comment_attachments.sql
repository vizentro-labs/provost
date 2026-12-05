-- A file can belong to a specific comment (shown inline in the conversation) as well as to the
-- ticket (shown in the ticket's file list). NULL means "attached to the ticket itself".
ALTER TABLE ticket_attachments ADD COLUMN comment_id uuid REFERENCES ticket_comments (id) ON DELETE CASCADE;
CREATE INDEX ticket_attachments_comment ON ticket_attachments (comment_id) WHERE comment_id IS NOT NULL;
