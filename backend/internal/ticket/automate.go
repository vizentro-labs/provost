package ticket

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/sla"
)

var errNotStaff = errors.New("the person to notify is not an active member of staff")

// Edit is a system-made edit to a ticket (see the automation package). Nil
// fields are left alone.
type Edit struct {
	TeamID     *uuid.UUID
	AssigneeID *uuid.UUID
	Impact     *int
	Urgency    *int
	AddLabel   string
	Note       string     // internal note
	Notify     *uuid.UUID // tell this person about the ticket
}

// Locked reads a ticket and holds it for the rest of the transaction.
func (s *Service) Locked(ctx context.Context, tx pgx.Tx, actor *auth.Principal, id uuid.UUID) (*Ticket, error) {
	return s.get(ctx, tx, actor, id.String(), true)
}

// Apply makes an Edit inside tx, with the same history, audit, events and SLA
// handling as an edit made by a person. why names the rule or process.
func (s *Service) Apply(ctx context.Context, tx pgx.Tx, actor *auth.Principal, cur *Ticket, c Edit, why string) (*Ticket, error) {
	n := *cur
	changes := map[string]change{}
	if c.TeamID != nil && !sameUUID(c.TeamID, n.TeamID) {
		changes["team_id"] = change{n.TeamID, c.TeamID}
		n.TeamID = c.TeamID
	}
	if c.AssigneeID != nil && !sameUUID(c.AssigneeID, n.AssigneeID) {
		changes["assignee_id"] = change{n.AssigneeID, c.AssigneeID}
		n.AssigneeID = c.AssigneeID
	}
	if c.Impact != nil && *c.Impact != n.Impact {
		changes["impact"] = change{n.Impact, *c.Impact}
		n.Impact = *c.Impact
	}
	if c.Urgency != nil && *c.Urgency != n.Urgency {
		changes["urgency"] = change{n.Urgency, *c.Urgency}
		n.Urgency = *c.Urgency
	}
	if c.AddLabel != "" && !slices.Contains(n.Labels, c.AddLabel) && len(n.Labels) < 50 {
		labels := append(slices.Clone(n.Labels), c.AddLabel)
		changes["labels"] = change{n.Labels, labels}
		n.Labels = labels
	}
	out := cur
	if len(changes) > 0 {
		upd, err := scan(tx.QueryRow(ctx, `
			UPDATE tickets t SET team_id=$3, assignee_id=$4, impact=$5, urgency=$6, labels=$7,
			       version = version + 1, updated_at = now()
			WHERE t.workspace_id = $1 AND t.id = $2
			RETURNING `+cols, cur.workspaceID, cur.ID, n.TeamID, n.AssigneeID, n.Impact, n.Urgency, n.Labels))
		if err != nil {
			return nil, err
		}
		if err := s.record(ctx, tx, actor, upd, "ticket.updated", map[string]any{"changes": changes, "by_rule": why}); err != nil {
			return nil, err
		}
		if upd.Priority != cur.Priority {
			if err := sla.Apply(ctx, tx, upd.slaRef()); err != nil {
				return nil, err
			}
		}
		out = upd
	}
	if c.Note != "" {
		if err := insertComment(ctx, tx, actor, out, c.Note, true); err != nil {
			return nil, err
		}
	}
	if c.Notify != nil {
		// Only staff may be told: the ticket may hold details its audience should not see.
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$2 AND active AND role <> 'requester')`,
			out.workspaceID, *c.Notify).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, errNotStaff
		}
		if err := events.EmitBy(ctx, tx, out.workspaceID, "ticket.escalated", "ticket", out.ID, out, &actor.UserID,
			map[string]any{"user_id": c.Notify, "rule": why}); err != nil {
			return nil, err
		}
	}
	return out, nil
}
