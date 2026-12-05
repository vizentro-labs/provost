package api

import (
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// Bulk actions: one closed list of things staff may do to many tickets at once. Each ticket goes through the
// same service call as a single edit (so the same visibility, workflow, field gates and audit trail apply),
// and the answer says, per ticket, whether it worked. One failure never stops the rest.

const maxBulk = 100

var bulkActions = []string{"assign", "unassign", "status", "priority", "team", "note"}

type bulkInput struct {
	Refs       []string   `json:"refs"`
	Action     string     `json:"action"`
	AssigneeID *uuid.UUID `json:"assignee_id"`
	To         string     `json:"to"`
	Resolution *string    `json:"resolution"`
	Priority   int        `json:"priority"` // 1 to 4, set through impact and urgency
	TeamID     *uuid.UUID `json:"team_id"`
	Body       string     `json:"body"`
	Internal   bool       `json:"internal"`
}

type bulkResult struct {
	Ref   string `json:"ref"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (s *Server) bulkTickets(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in bulkInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if p.IsRequester() {
		return httpx.Forbidden("bulk actions are for staff")
	}
	f := map[string]string{}
	if len(in.Refs) == 0 || len(in.Refs) > maxBulk {
		f["refs"] = "between 1 and 100 tickets"
	}
	if !slices.Contains(bulkActions, in.Action) {
		f["action"] = "must be one of assign, unassign, status, priority, team, note"
	}
	switch in.Action {
	case "assign":
		if in.AssigneeID == nil {
			f["assignee_id"] = "required"
		}
	case "status":
		if in.To == "" {
			f["to"] = "required"
		}
	case "priority":
		if in.Priority < 1 || in.Priority > 4 {
			f["priority"] = "1 to 4"
		}
	case "team":
		if in.TeamID == nil {
			f["team_id"] = "required"
		}
	case "note":
		if len([]rune(in.Body)) == 0 || len(in.Body) > 100000 {
			f["body"] = "required, at most 100000 characters"
		}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	seen := map[string]bool{}
	out := make([]bulkResult, 0, len(in.Refs))
	ok := 0
	for _, ref := range in.Refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		res := bulkResult{Ref: ref, OK: true}
		if err := s.bulkOne(r, p, ref, &in); err != nil {
			res.OK, res.Error = false, err.Error()
			if he, isHTTP := err.(*httpx.Error); isHTTP {
				res.Error = he.Detail
			}
		} else {
			ok++
		}
		out = append(out, res)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out, "succeeded": ok, "failed": len(out) - ok})
	return nil
}

func (s *Server) bulkOne(r *http.Request, p *auth.Principal, ref string, in *bulkInput) error {
	ctx := r.Context()
	switch in.Action {
	case "assign", "unassign":
		patch := ticket.PatchInput{}
		patch.AssigneeID.Set = true
		if in.Action == "assign" {
			patch.AssigneeID.Val = in.AssigneeID
		}
		_, err := s.tickets.Update(ctx, p, ref, patch, 0)
		return err
	case "team":
		patch := ticket.PatchInput{}
		patch.TeamID.Set, patch.TeamID.Val = true, in.TeamID
		_, err := s.tickets.Update(ctx, p, ref, patch, 0)
		return err
	case "priority":
		// P1..P4 as impact + urgency (priority = impact + urgency - 1, capped at 4).
		iu := map[int][2]int{1: {1, 1}, 2: {1, 2}, 3: {2, 2}, 4: {2, 3}}[in.Priority]
		im, ur := iu[0], iu[1]
		_, err := s.tickets.Update(ctx, p, ref, ticket.PatchInput{Impact: &im, Urgency: &ur}, 0)
		return err
	case "status":
		_, err := s.tickets.Transition(ctx, p, ref, ticket.TransitionInput{To: in.To, Resolution: in.Resolution}, 0)
		return err
	case "note":
		_, err := s.tickets.AddComment(ctx, p, ref, in.Body, in.Internal, nil)
		return err
	}
	return httpx.BadRequest("unknown action")
}
