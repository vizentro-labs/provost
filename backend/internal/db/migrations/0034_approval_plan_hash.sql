-- Bind each change approval to the content the approver reviewed. ticket_plan_hash
-- digests the plan-bearing fields of a ticket (title, description, impact, urgency,
-- CI, category and custom fields; not labels, assignee or team). An approval stores
-- the digest when it is decided, and only counts towards scheduling while the
-- ticket still has that digest.
CREATE FUNCTION ticket_plan_hash(title text, description text, impact smallint, urgency smallint,
                                 ci_id uuid, category text, custom jsonb) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT encode(sha256(convert_to(jsonb_build_array(title, description, impact, urgency, ci_id, category, custom)::text, 'UTF8')), 'hex')
$$;

ALTER TABLE ticket_approvals ADD COLUMN plan_hash text;

-- Decisions made before this migration are bound to the ticket as it stands now.
UPDATE ticket_approvals a
   SET plan_hash = ticket_plan_hash(t.title, t.description, t.impact, t.urgency, t.ci_id, t.category, t.custom)
  FROM tickets t
 WHERE t.workspace_id = a.workspace_id AND t.id = a.ticket_id AND a.status IN ('approved', 'rejected');
