package api_test

import (
	"strings"
	"testing"
)

// The ticket's history must show SLA warnings/breaches and link changes, on both tickets of a link,
// and none of that may reach the requester.
func TestTicketHistoryRecordsSLAAndLinks(t *testing.T) {
	tn := newTenant(t)
	tn.must201("POST", "/api/v1/sla/policies", tn.token, map[string]any{
		"name": "p", "kinds": []string{"incident"}, "priorities": []int{1, 2, 3, 4}, "response_minutes": 1, "resolution_minutes": 2}, nil)
	_, rtok := tn.newUser("requester", "Rita")
	var a tk
	tn.must201("POST", "/api/v1/tickets", rtok, map[string]any{"title": "a", "impact": 1, "urgency": 1}, &a)
	b := tn.ticket(map[string]any{"title": "b", "impact": 3, "urgency": 3})

	types := func(ref string) string {
		var tl struct{ Data []struct{ Type string } }
		do("GET", "/api/v1/tickets/"+ref+"/timeline", tn.token, nil).into(&tl)
		var out []string
		for _, e := range tl.Data {
			out = append(out, e.Type)
		}
		return strings.Join(out, ",")
	}
	count := func(s, sub string) int { return strings.Count(","+s+",", ","+sub+",") }

	link := map[string]any{"ticket": b.Number, "type": "related"}
	expect(t, do("POST", "/api/v1/tickets/"+a.Number+"/links", tn.token, link), 204, "")
	expect(t, do("POST", "/api/v1/tickets/"+a.Number+"/links", tn.token, link), 204, "") // repeating adds nothing
	if h := types(a.Number); count(h, "ticket.linked") != 1 {
		t.Fatalf("link should be in history once: %s", h)
	}
	if h := types(b.Number); count(h, "ticket.linked") != 1 {
		t.Fatalf("the other ticket's history shows the link too: %s", h)
	}
	expect(t, do("DELETE", "/api/v1/tickets/"+a.Number+"/links", tn.token, link), 204, "")
	expect(t, do("DELETE", "/api/v1/tickets/"+a.Number+"/links", tn.token, link), 204, "") // already gone
	if h := types(a.Number); count(h, "ticket.unlinked") != 1 {
		t.Fatalf("unlink should be in history once: %s", h)
	}

	// SLA warning, then breach
	_, err := pool.Exec(t.Context(), `UPDATE ticket_sla_timers SET started_at = now() - interval '4 minutes', due_at = now() + interval '1 minute' WHERE ticket_id=$1 AND metric='resolution'`, a.ID)
	must(t, err)
	if _, err := slaWarn(); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `UPDATE ticket_sla_timers SET due_at = now() - interval '1 minute' WHERE ticket_id=$1 AND met_at IS NULL`, a.ID)
	must(t, err)
	if _, err := slaScan(); err != nil {
		t.Fatal(err)
	}
	h := types(a.Number)
	if count(h, "ticket.sla_warning") != 1 || count(h, "ticket.sla_breached") == 0 {
		t.Fatalf("SLA events missing from history: %s", h)
	}

	// requesters see milestones only
	var rt struct{ Data []struct{ Type string } }
	do("GET", "/api/v1/tickets/"+a.Number+"/timeline", rtok, nil).into(&rt)
	if len(rt.Data) == 0 {
		t.Fatal("the requester should see their own ticket's milestones")
	}
	for _, e := range rt.Data {
		if strings.Contains(e.Type, "sla") || strings.Contains(e.Type, "link") {
			t.Fatalf("requester must not see %s", e.Type)
		}
	}
}
