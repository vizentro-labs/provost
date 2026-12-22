package ticket

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// planHashSQL digests a ticket's plan-bearing fields (see migration 0034). An
// approval records it when decided, so a decision covers the content the approver
// reviewed, not whatever the ticket says later.
const planHashSQL = `ticket_plan_hash(t.title, t.description, t.impact, t.urgency, t.ci_id, t.category, t.custom)`

// checkApprovals is the gate on scheduling a change and on starting it: when the workspace requires
// approval, the change needs at least one approval and none may still be
// pending, rejected or stale. A rejected approval must be cancelled (or the
// change reworked and re-approved) before the change can move on. An approval is
// stale when the plan it was given for has changed since; custom is the custom
// fields the change will have once this transition is applied.
func checkApprovals(ctx context.Context, tx pgx.Tx, t *Ticket, custom json.RawMessage) error {
	var required bool
	if err := tx.QueryRow(ctx, `SELECT change_approval_required FROM workspaces WHERE id=$1`, t.workspaceID).Scan(&required); err != nil {
		return err
	}
	if !required {
		return nil
	}
	var approved, stale, pending, rejected int
	if err := tx.QueryRow(ctx, `
		WITH cur AS (
			SELECT ticket_plan_hash(t.title, t.description, t.impact, t.urgency, t.ci_id, t.category, $3::jsonb) AS h
			FROM tickets t WHERE t.workspace_id=$1 AND t.id=$2
		)
		SELECT count(*) FILTER (WHERE a.status='approved' AND a.plan_hash = cur.h),
		       count(*) FILTER (WHERE a.status='approved' AND a.plan_hash IS DISTINCT FROM cur.h),
		       count(*) FILTER (WHERE a.status='pending'), count(*) FILTER (WHERE a.status='rejected')
		FROM ticket_approvals a, cur WHERE a.workspace_id=$1 AND a.ticket_id=$2 AND a.status <> 'cancelled'`,
		t.workspaceID, t.ID, string(custom)).Scan(&approved, &stale, &pending, &rejected); err != nil {
		return err
	}
	switch {
	case rejected > 0:
		return httpx.Conflict("approval_rejected", "a rejected approval blocks this change; cancel it or rework the change and request approval again")
	case pending > 0:
		return httpx.Conflict("approval_pending", "waiting on approval from the requested approvers")
	case stale > 0:
		return httpx.Conflict("approval_stale", "the change was edited after it was approved; request approval again for the current plan")
	case approved == 0:
		return httpx.Conflict("approval_required", "a change needs at least one approval before it can be scheduled or started (POST /tickets/{ref}/approvals)")
	}
	return nil
}

// reopenApprovals runs after a change is edited: approvals given for an earlier
// version of the plan go back to pending, and each approver is asked again, so
// nobody's approval stands behind a plan they have not seen.
func (s *Service) reopenApprovals(ctx context.Context, tx pgx.Tx, p *auth.Principal, t *Ticket) error {
	if t.Kind != Change {
		return nil
	}
	rows, err := tx.Query(ctx, `
		UPDATE ticket_approvals a SET status='pending', decided_at=NULL, plan_hash=NULL
		FROM tickets t
		WHERE t.workspace_id = a.workspace_id AND t.id = a.ticket_id
		  AND a.workspace_id=$1 AND a.ticket_id=$2 AND a.status='approved'
		  AND a.plan_hash IS DISTINCT FROM `+planHashSQL+`
		RETURNING a.id, a.approver_id`, t.workspaceID, t.ID)
	if err != nil {
		return err
	}
	type reopened struct{ id, approver uuid.UUID }
	var rs []reopened
	for rows.Next() {
		var r reopened
		if err := rows.Scan(&r.id, &r.approver); err != nil {
			rows.Close()
			return err
		}
		rs = append(rs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range rs {
		if err := s.record(ctx, tx, p, t, "ticket.approval_requested", map[string]any{
			"approval_id": r.id, "approver_id": r.approver, "reason": "plan_changed",
			"comment": "The change was edited after you approved it. Please review it again.",
		}); err != nil {
			return err
		}
	}
	return nil
}
