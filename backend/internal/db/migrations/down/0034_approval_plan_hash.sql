ALTER TABLE ticket_approvals DROP COLUMN IF EXISTS plan_hash;
DROP FUNCTION IF EXISTS ticket_plan_hash(text, text, smallint, smallint, uuid, text, jsonb);
