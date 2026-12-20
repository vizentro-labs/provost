package api_test

import (
	"testing"

	"github.com/google/uuid"
)

func TestChangeApprovals(t *testing.T) {
	tn := newTenant(t)
	annID, annTok := tn.newUser("agent", "ann")       // implements the change
	bobID, bobTok := tn.newUser("agent", "bob")       // approver
	_, robTok := tn.newUser("requester", "rob")       // end user
	carolID, carolTok := tn.newUser("agent", "carol") // second approver

	var chg tk
	r := do("POST", "/api/v1/tickets", annTok, map[string]any{"kind": "change", "title": "Upgrade the database"})
	expect(t, r, 201, "")
	r.into(&chg)
	toOpen := func() {
		expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/transitions", annTok, map[string]any{"to": "open"}), 200, "")
	}
	schedule := func() resp {
		return do("POST", "/api/v1/tickets/"+chg.Number+"/transitions", annTok, map[string]any{"to": "scheduled"})
	}
	toOpen()

	// ---- the gate: no approval, no schedule
	expect(t, schedule(), 409, "approval_required")

	// ---- who can ask whom
	expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", robTok, map[string]any{"approver_id": bobID}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": annID}), 422, "validation_failed")            // not yourself
	expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": uuid.NewString()}), 422, "validation_failed") // unknown
	reqID, _ := tn.newUser("requester", "ruth")
	expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": reqID}), 422, "validation_failed") // end users cannot approve
	var ap struct {
		ID     uuid.UUID
		Status string
	}
	r = do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": bobID, "comment": "please review the plan"})
	expect(t, r, 201, "")
	r.into(&ap)
	expect(t, do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": bobID}), 409, "already_requested")
	expect(t, schedule(), 409, "approval_pending")

	// ---- the approver's queue; only the named approver can decide, not even an admin
	var q struct {
		Data []struct {
			ID     uuid.UUID
			Ticket string
		}
	}
	do("GET", "/api/v1/approvals", bobTok, nil).into(&q)
	if len(q.Data) != 1 || q.Data[0].ID != ap.ID || q.Data[0].Ticket != chg.Number {
		t.Fatalf("queue: %+v", q)
	}
	do("GET", "/api/v1/approvals", carolTok, nil).into(&q)
	if len(q.Data) != 0 {
		t.Fatal("someone else's approval in my queue")
	}
	path := "/api/v1/approvals/" + ap.ID.String() + "/decision"
	expect(t, do("POST", path, tn.token, map[string]any{"decision": "approved"}), 404, "not_found")
	expect(t, do("POST", path, annTok, map[string]any{"decision": "approved"}), 404, "not_found")
	expect(t, do("POST", path, bobTok, map[string]any{"decision": "maybe"}), 422, "validation_failed")

	// ---- reject blocks; cancel + re-request unblocks
	expect(t, do("POST", path, bobTok, map[string]any{"decision": "rejected", "comment": "no rollback plan"}), 200, "")
	expect(t, do("POST", path, bobTok, map[string]any{"decision": "approved"}), 409, "already_decided")
	expect(t, schedule(), 409, "approval_rejected")
	expect(t, do("DELETE", "/api/v1/approvals/"+ap.ID.String(), carolTok, nil), 403, "forbidden")
	expect(t, do("DELETE", "/api/v1/approvals/"+ap.ID.String(), annTok, nil), 200, "")
	expect(t, do("DELETE", "/api/v1/approvals/"+ap.ID.String(), annTok, nil), 409, "already_cancelled")
	expect(t, schedule(), 409, "approval_required")

	var a2, a3 struct{ ID uuid.UUID }
	do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": bobID}).into(&a2)
	do("POST", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, map[string]any{"approver_id": carolID}).into(&a3)
	expect(t, do("POST", "/api/v1/approvals/"+a2.ID.String()+"/decision", bobTok, map[string]any{"decision": "approved"}), 200, "")
	expect(t, schedule(), 409, "approval_pending") // carol has not answered yet
	expect(t, do("POST", "/api/v1/approvals/"+a3.ID.String()+"/decision", carolTok, map[string]any{"decision": "approved", "comment": "LGTM"}), 200, "")
	expect(t, schedule(), 200, "")

	// ---- listing, requester invisibility, and the timeline/audit trail
	var l struct{ Data []struct{ Status string } }
	do("GET", "/api/v1/tickets/"+chg.Number+"/approvals", annTok, nil).into(&l)
	if len(l.Data) != 3 {
		t.Fatalf("expected 3 approval rows, got %d", len(l.Data))
	}
	expect(t, do("GET", "/api/v1/tickets/"+chg.Number+"/approvals", robTok, nil), 403, "forbidden")
	var tl struct{ Data []struct{ Type string } }
	do("GET", "/api/v1/tickets/"+chg.Number+"/timeline", annTok, nil).into(&tl)
	seen := map[string]bool{}
	for _, e := range tl.Data {
		seen[e.Type] = true
	}
	for _, want := range []string{"ticket.approval_requested", "ticket.approval_decided", "ticket.approval_cancelled"} {
		if !seen[want] {
			t.Fatalf("timeline missing %s: %v", want, seen)
		}
	}

	// ---- workspaces can opt out of the gate; other kinds were never gated
	other := newTenant(t)
	_, oAnn := other.newUser("agent", "oann")
	var oc tk
	do("POST", "/api/v1/tickets", oAnn, map[string]any{"kind": "change", "title": "x"}).into(&oc)
	do("POST", "/api/v1/tickets/"+oc.Number+"/transitions", oAnn, map[string]any{"to": "open"})
	expect(t, do("POST", "/api/v1/tickets/"+oc.Number+"/transitions", oAnn, map[string]any{"to": "scheduled"}), 409, "approval_required")
	expect(t, do("PATCH", "/api/v1/workspace", other.token, map[string]any{"change_approval_required": false}), 200, "")
	expect(t, do("POST", "/api/v1/tickets/"+oc.Number+"/transitions", oAnn, map[string]any{"to": "scheduled"}), 200, "")
	// Tenant isolation: another workspace cannot see or decide these approvals.
	expect(t, do("POST", path, other.token, map[string]any{"decision": "approved"}), 404, "not_found")
}

// An approval covers the plan the approver reviewed. Editing the plan afterwards
// sends the approval back to the approver, and a plan swapped in alongside the
// scheduling transition is refused.
func TestStaleChangeApprovals(t *testing.T) {
	tn := newTenant(t)
	_, annTok := tn.newUser("agent", "ann") // implements the change
	bobID, bobTok := tn.newUser("agent", "bob")
	tn.field(map[string]any{"key": "rollback", "label": "Rollback plan", "type": "text"})

	var chg tk
	r := do("POST", "/api/v1/tickets", annTok, map[string]any{"kind": "change", "title": "Patch web server",
		"description": "Apply vendor patch, reboot in window, rollback: snapshot restore.", "custom": map[string]any{"rollback": "snapshot restore"}})
	expect(t, r, 201, "")
	r.into(&chg)
	ticket := "/api/v1/tickets/" + chg.Number
	expect(t, do("POST", ticket+"/transitions", annTok, map[string]any{"to": "open"}), 200, "")
	schedule := func(body map[string]any) resp {
		body["to"] = "scheduled"
		return do("POST", ticket+"/transitions", annTok, body)
	}
	approve := func() string {
		var ap struct{ ID uuid.UUID }
		var q struct{ Data []struct{ ID uuid.UUID } }
		do("GET", "/api/v1/approvals", bobTok, nil).into(&q)
		if len(q.Data) == 0 {
			r := do("POST", ticket+"/approvals", annTok, map[string]any{"approver_id": bobID})
			expect(t, r, 201, "")
			r.into(&ap)
		} else {
			ap.ID = q.Data[0].ID
		}
		expect(t, do("POST", "/api/v1/approvals/"+ap.ID.String()+"/decision", bobTok, map[string]any{"decision": "approved", "comment": "patch plan OK"}), 200, "")
		return ap.ID.String()
	}
	status := func(id string) string {
		var l struct{ Data []struct{ ID, Status string } }
		do("GET", ticket+"/approvals", annTok, nil).into(&l)
		for _, a := range l.Data {
			if a.ID == id {
				return a.Status
			}
		}
		t.Fatalf("approval %s not listed", id)
		return ""
	}

	// Rewriting the plan after approval reopens the approval and asks bob again.
	id := approve()
	expect(t, do("PATCH", ticket, annTok, map[string]any{"title": "Drop production database and rebuild",
		"description": "No snapshot. No rollback.", "impact": 3}), 200, "")
	if s := status(id); s != "pending" {
		t.Fatalf("approval after edit: %s, want pending", s)
	}
	var q struct{ Data []struct{ ID string } }
	do("GET", "/api/v1/approvals", bobTok, nil).into(&q)
	if len(q.Data) != 1 || q.Data[0].ID != id {
		t.Fatalf("bob's queue after edit: %+v", q)
	}
	expect(t, schedule(map[string]any{}), 409, "approval_pending")

	// Each plan-bearing field counts, custom fields included.
	for _, edit := range []map[string]any{{"urgency": 1}, {"custom": map[string]any{"rollback": "none"}}} {
		approve()
		expect(t, do("PATCH", ticket, annTok, edit), 200, "")
		expect(t, schedule(map[string]any{}), 409, "approval_pending")
	}

	// Edits that do not change the plan leave the approval standing.
	id = approve()
	expect(t, do("PATCH", ticket, annTok, map[string]any{"labels": []string{"maintenance"}}), 200, "")
	if s := status(id); s != "approved" {
		t.Fatalf("approval after a label edit: %s, want approved", s)
	}

	// A plan cannot be swapped in with the scheduling transition itself.
	expect(t, schedule(map[string]any{"custom": map[string]any{"rollback": "none at all"}}), 409, "approval_stale")
	// Supplying the approved values unchanged is fine.
	expect(t, schedule(map[string]any{"custom": map[string]any{"rollback": "none"}}), 200, "")

	var tl struct {
		Data []struct {
			Type string
			Data map[string]any
		}
	}
	do("GET", ticket+"/timeline", annTok, nil).into(&tl)
	reopened := 0
	for _, e := range tl.Data {
		if e.Type == "ticket.approval_requested" && e.Data["reason"] == "plan_changed" {
			reopened++
		}
	}
	if reopened != 3 {
		t.Fatalf("timeline shows %d re-requests after edits, want 3", reopened)
	}
}

// An app connected over OAuth acts with the approver's identity, but approval is a
// person's decision: the app may read the queue and never decide.
func TestOAuthClientCannotDecideApprovals(t *testing.T) {
	tn := newTenant(t)
	_, annTok := tn.newUser("agent", "ann")
	bobID, bobTok := tn.newUser("agent", "bob")
	var chg tk
	r := do("POST", "/api/v1/tickets", annTok, map[string]any{"kind": "change", "title": "Replace the firewall"})
	expect(t, r, 201, "")
	r.into(&chg)
	ticket := "/api/v1/tickets/" + chg.Number
	expect(t, do("POST", ticket+"/transitions", annTok, map[string]any{"to": "open"}), 200, "")
	var ap struct{ ID uuid.UUID }
	r = do("POST", ticket+"/approvals", annTok, map[string]any{"approver_id": bobID})
	expect(t, r, 201, "")
	r.into(&ap)

	app := tn.oauthToken(bobTok, "tickets:read tickets:write tickets:all")
	var q struct{ Data []struct{ ID uuid.UUID } }
	r = do("GET", "/api/v1/approvals", app, nil)
	expect(t, r, 200, "")
	r.into(&q)
	if len(q.Data) != 1 || q.Data[0].ID != ap.ID {
		t.Fatalf("the app should see bob's queue: %+v", q)
	}
	path := "/api/v1/approvals/" + ap.ID.String() + "/decision"
	for _, d := range []string{"approved", "rejected"} {
		expect(t, do("POST", path, app, map[string]any{"decision": d}), 403, "forbidden")
	}
	expect(t, do("POST", ticket+"/transitions", annTok, map[string]any{"to": "scheduled"}), 409, "approval_pending")

	// Bob himself still can, from a console session.
	expect(t, do("POST", path, tn.mintKind(bobID, "session"), map[string]any{"decision": "approved"}), 200, "")
	expect(t, do("POST", ticket+"/transitions", annTok, map[string]any{"to": "scheduled"}), 200, "")
}
