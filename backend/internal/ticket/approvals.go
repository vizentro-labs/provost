package ticket

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// checkApprovals is the gate on scheduling a change: when the workspace requires
// approval, the change needs at least one approval and none may still be
// pending or rejected. A rejected approval must be cancelled (or the change
// reworked and re-approved) before the change can move on.
func checkApprovals(ctx context.Context, tx pgx.Tx, t *Ticket) error {
	var required bool
	if err := tx.QueryRow(ctx, `SELECT change_approval_required FROM workspaces WHERE id=$1`, t.workspaceID).Scan(&required); err != nil {
		return err
	}
	if !required {
		return nil
	}
	var approved, pending, rejected int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status='approved'), count(*) FILTER (WHERE status='pending'), count(*) FILTER (WHERE status='rejected')
		FROM ticket_approvals WHERE workspace_id=$1 AND ticket_id=$2 AND status <> 'cancelled'`, t.workspaceID, t.ID).Scan(&approved, &pending, &rejected); err != nil {
		return err
	}
	switch {
	case rejected > 0:
		return httpx.Conflict("approval_rejected", "a rejected approval blocks scheduling; cancel it or rework the change and request approval again")
	case pending > 0:
		return httpx.Conflict("approval_pending", "waiting on approval from the requested approvers")
	case approved == 0:
		return httpx.Conflict("approval_required", "a change needs at least one approval before it can be scheduled (POST /tickets/{ref}/approvals)")
	}
	return nil
}
