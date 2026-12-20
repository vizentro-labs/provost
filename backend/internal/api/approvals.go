package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type approvalDTO struct {
	ID          uuid.UUID  `json:"id"`
	TicketID    uuid.UUID  `json:"ticket_id"`
	Ticket      string     `json:"ticket"`
	Title       string     `json:"title"`
	ApproverID  uuid.UUID  `json:"approver_id"`
	RequestedBy uuid.UUID  `json:"requested_by"`
	Status      string     `json:"status"`
	Comment     string     `json:"comment"`
	DecidedAt   *time.Time `json:"decided_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

const approvalCols = `a.id, a.ticket_id, t.kind, t.number, t.title, a.approver_id, a.requested_by, a.status, a.comment, a.decided_at, a.created_at`
const approvalFrom = ` FROM ticket_approvals a JOIN tickets t ON t.workspace_id = a.workspace_id AND t.id = a.ticket_id `

func scanApproval(r pgx.Row) (*approvalDTO, error) {
	var a approvalDTO
	var kind string
	var num int64
	if err := r.Scan(&a.ID, &a.TicketID, &kind, &num, &a.Title, &a.ApproverID, &a.RequestedBy, &a.Status, &a.Comment, &a.DecidedAt, &a.CreatedAt); err != nil {
		return nil, err
	}
	a.Ticket = formatRef(kind, num)
	return &a, nil
}

// emitApproval records the timeline entry, audit row and outbox event, so
// approvers and requesters are notified through the normal channels.
func (s *Server) emitApproval(r *http.Request, tx pgx.Tx, p *auth.Principal, a *approvalDTO, typ string, detail map[string]any) error {
	b, _ := jsonMarshal(detail)
	if _, err := tx.Exec(r.Context(), `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data) VALUES ($1,$2,$3,$4,$5,$6)`,
		uuid.Must(uuid.NewV7()), p.WorkspaceID, a.TicketID, p.UserID, typ, b); err != nil {
		return err
	}
	if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: typ, EntityType: "ticket", EntityID: &a.TicketID,
		Data: map[string]any{"approval_id": a.ID, "number": a.Ticket, "detail": detail}}); err != nil {
		return err
	}
	t, err := s.tickets.Get(r.Context(), p, a.TicketID.String())
	if err != nil {
		return err
	}
	return events.EmitBy(r.Context(), tx, p.WorkspaceID, typ, "ticket", a.TicketID, t, &p.UserID, detail)
}

// requestApproval asks a person to approve a ticket (normally a change).
func (s *Server) requestApproval(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("only staff can request approvals")
	}
	var in struct {
		ApproverID uuid.UUID `json:"approver_id"`
		Comment    string    `json:"comment"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if len(in.Comment) > 5000 {
		return httpx.Invalid(map[string]string{"comment": "at most 5000 characters"})
	}
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	var out *approvalDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var role string
		var active bool
		var kind string
		err := tx.QueryRow(r.Context(), `SELECT role, active, kind FROM users WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, in.ApproverID).Scan(&role, &active, &kind)
		if err == pgx.ErrNoRows || (err == nil && (!active || kind != "human" || role == "requester")) {
			return httpx.Invalid(map[string]string{"approver_id": "must be an active staff member"})
		}
		if err != nil {
			return err
		}
		// Segregation of duties: nobody approves their own request or their own change.
		if in.ApproverID == t.RequesterID {
			return httpx.Invalid(map[string]string{"approver_id": "the requester of a ticket cannot approve it"})
		}
		if in.ApproverID == p.UserID {
			return httpx.Invalid(map[string]string{"approver_id": "you cannot ask yourself to approve; choose someone else"})
		}
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(r.Context(), `INSERT INTO ticket_approvals (id, workspace_id, ticket_id, approver_id, requested_by, comment) VALUES ($1,$2,$3,$4,$5,$6)`,
			id, p.WorkspaceID, t.ID, in.ApproverID, p.UserID, in.Comment); err != nil {
			if strings.Contains(err.Error(), "ticket_approvals_live") {
				return httpx.Conflict("already_requested", "this person already has a live approval on this ticket")
			}
			return err
		}
		if out, err = scanApproval(tx.QueryRow(r.Context(), `SELECT `+approvalCols+approvalFrom+`WHERE a.id=$1`, id)); err != nil {
			return err
		}
		return s.emitApproval(r, tx, p, out, "ticket.approval_requested", map[string]any{"approval_id": id, "approver_id": in.ApproverID, "comment": in.Comment})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, out)
	return nil
}

func (s *Server) listTicketApprovals(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("approvals are visible to staff only")
	}
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	return s.writeApprovals(w, r, `WHERE a.workspace_id=$1 AND a.ticket_id=$2 ORDER BY a.id`, p.WorkspaceID, t.ID)
}

// myApprovals is the approver's queue: ?status=pending (default) | approved | rejected | all.
func (s *Server) myApprovals(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	if status == "all" {
		return s.writeApprovals(w, r, `WHERE a.workspace_id=$1 AND a.approver_id=$2 AND a.status <> 'cancelled' ORDER BY a.id DESC LIMIT 200`, p.WorkspaceID, p.UserID)
	}
	if status != "pending" && status != "approved" && status != "rejected" {
		return httpx.BadRequest("status must be pending, approved, rejected or all")
	}
	return s.writeApprovals(w, r, `WHERE a.workspace_id=$1 AND a.approver_id=$2 AND a.status=$3 ORDER BY a.id DESC LIMIT 200`, p.WorkspaceID, p.UserID, status)
}

func (s *Server) writeApprovals(w http.ResponseWriter, r *http.Request, where string, args ...any) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+approvalCols+approvalFrom+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*approvalDTO{}
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return err
		}
		out = append(out, a)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

// decideApproval is the approver's answer. Only the named approver can decide:
// admins cannot approve on someone's behalf (that would defeat the control), and
// neither can an app the approver has connected over OAuth.
func (s *Server) decideApproval(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.ViaApp() {
		return httpx.Forbidden("a connected app cannot approve or reject; the approver must decide in Provost")
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Decision string `json:"decision"`
		Comment  string `json:"comment"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Decision != "approved" && in.Decision != "rejected" {
		return httpx.Invalid(map[string]string{"decision": "must be approved or rejected"})
	}
	if len(in.Comment) > 5000 {
		return httpx.Invalid(map[string]string{"comment": "at most 5000 characters"})
	}
	var out *approvalDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var approver uuid.UUID
		var status string
		err := tx.QueryRow(r.Context(), `SELECT approver_id, status FROM ticket_approvals WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).Scan(&approver, &status)
		if err == pgx.ErrNoRows || (err == nil && approver != p.UserID) {
			return httpx.NotFound("approval") // not yours: indistinguishable from missing
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return httpx.Conflict("already_decided", "this approval is already "+status)
		}
		if _, err := tx.Exec(r.Context(), `UPDATE ticket_approvals a SET status=$3, comment=CASE WHEN $4 <> '' THEN $4 ELSE a.comment END, decided_at=now(),
			       plan_hash = ticket_plan_hash(t.title, t.description, t.impact, t.urgency, t.ci_id, t.category, t.custom)
			FROM tickets t WHERE t.workspace_id = a.workspace_id AND t.id = a.ticket_id AND a.workspace_id=$1 AND a.id=$2`,
			p.WorkspaceID, id, in.Decision, in.Comment); err != nil {
			return err
		}
		if out, err = scanApproval(tx.QueryRow(r.Context(), `SELECT `+approvalCols+approvalFrom+`WHERE a.id=$1`, id)); err != nil {
			return err
		}
		return s.emitApproval(r, tx, p, out, "ticket.approval_decided", map[string]any{"approval_id": id, "decision": in.Decision, "comment": in.Comment})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

// cancelApproval withdraws a request (the requester of the approval, or an admin).
func (s *Server) cancelApproval(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var out *approvalDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var by uuid.UUID
		var status string
		err := tx.QueryRow(r.Context(), `SELECT requested_by, status FROM ticket_approvals WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).Scan(&by, &status)
		if err == pgx.ErrNoRows || p.IsRequester() {
			return httpx.NotFound("approval")
		}
		if err != nil {
			return err
		}
		if by != p.UserID && !p.IsAdmin() {
			return httpx.Forbidden("only the person who requested it, or an admin, can cancel an approval")
		}
		if status == "cancelled" {
			return httpx.Conflict("already_cancelled", "this approval is already cancelled")
		}
		if _, err := tx.Exec(r.Context(), `UPDATE ticket_approvals SET status='cancelled' WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id); err != nil {
			return err
		}
		if out, err = scanApproval(tx.QueryRow(r.Context(), `SELECT `+approvalCols+approvalFrom+`WHERE a.id=$1`, id)); err != nil {
			return err
		}
		b, _ := jsonMarshal(map[string]any{"approval_id": id, "was": status})
		if _, err := tx.Exec(r.Context(), `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data) VALUES ($1,$2,$3,$4,'ticket.approval_cancelled',$5)`,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, out.TicketID, p.UserID, b); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "ticket.approval_cancelled", EntityType: "ticket", EntityID: &out.TicketID,
			Data: map[string]any{"approval_id": id, "was": status}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}
