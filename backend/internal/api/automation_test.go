package api_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/config"
)

// eventually polls until ok or fails: rules run in background workers.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAutomationRules(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		api.RunWorkers(ctx, &config.Config{WorkerConcurrency: 4}, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	defer func() { cancel(); <-done }()

	tn := newTenant(t)
	ann, annTok := tn.newUser("agent", "ann")
	bob, _ := tn.newUser("agent", "bob")
	var team struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/teams", tn.token, map[string]any{"name": "Network"}, &team)
	for _, u := range []uuid.UUID{ann, bob} {
		r := do("PUT", "/api/v1/teams/"+team.ID.String()+"/members/"+u.String(), tn.token, nil)
		if r.Status >= 300 {
			t.Fatalf("add member: %d %s", r.Status, r.Body)
		}
	}

	expect(t, do("GET", "/api/v1/automation/rules", annTok, nil), 403, "forbidden")
	expect(t, do("POST", "/api/v1/automation/rules", tn.token, map[string]any{"name": "x", "trigger": "ticket.created", "actions": []any{}}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/automation/rules", tn.token, map[string]any{"name": "x", "trigger": "nope", "actions": []any{map[string]any{"type": "add_label", "value": "a"}}}), 422, "validation_failed")

	var rule struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/automation/rules", tn.token, map[string]any{
		"name": "Route VPN problems", "trigger": "ticket.created",
		"conditions": []any{map[string]any{"field": "title", "op": "contains", "value": "vpn"}},
		"actions": []any{
			map[string]any{"type": "assign_least_busy", "value": team.ID},
			map[string]any{"type": "add_label", "value": "network"},
			map[string]any{"type": "set_urgency", "value": "1"},
			map[string]any{"type": "add_note", "value": "Routed automatically."},
		},
	}, &rule)
	// A rule that would loop if rule changes started rules again.
	tn.must201("POST", "/api/v1/automation/rules", tn.token, map[string]any{
		"name": "Label every edit", "trigger": "ticket.updated",
		"actions": []any{map[string]any{"type": "add_label", "value": "edited"}},
	}, nil)

	type got struct {
		TeamID     *uuid.UUID `json:"team_id"`
		AssigneeID *uuid.UUID `json:"assignee_id"`
		Urgency    int        `json:"urgency"`
		Labels     []string   `json:"labels"`
	}
	read := func(ref string) (g got) {
		do("GET", "/api/v1/tickets/"+ref, tn.token, nil).into(&g)
		return
	}
	first := tn.ticket(map[string]any{"kind": "incident", "title": "VPN is down"})
	eventually(t, "assignment", func() bool { return read(first.Number).AssigneeID != nil })
	a := read(first.Number)
	if a.TeamID == nil || *a.TeamID != team.ID || a.Urgency != 1 || len(a.Labels) != 1 || a.Labels[0] != "network" {
		t.Fatalf("%+v", a)
	}
	// The next one goes to the other, less busy, person.
	second := tn.ticket(map[string]any{"kind": "incident", "title": "vpn slow"})
	eventually(t, "second assignment", func() bool { return read(second.Number).AssigneeID != nil })
	if *read(second.Number).AssigneeID == *a.AssigneeID {
		t.Fatal("work should be shared")
	}
	other := tn.ticket(map[string]any{"kind": "incident", "title": "Printer jam"})

	var runs struct {
		Data []struct {
			Rule, Ticket, Detail string
			OK                   bool
		}
	}
	do("GET", "/api/v1/automation/runs", tn.token, nil).into(&runs)
	if len(runs.Data) != 2 || !runs.Data[0].OK {
		t.Fatalf("only the VPN rule should have run, twice: %+v", runs.Data)
	}
	if g := read(other.Number); g.AssigneeID != nil || len(g.Labels) != 0 {
		t.Fatalf("unmatched ticket changed: %+v", g)
	}

	// A rule that cannot apply is recorded as failed and changes nothing.
	var empty struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/teams", tn.token, map[string]any{"name": "Nobody"}, &empty)
	tn.must201("POST", "/api/v1/automation/rules", tn.token, map[string]any{
		"name": "Broken", "trigger": "ticket.created",
		"conditions": []any{map[string]any{"field": "title", "op": "contains", "value": "broken"}},
		"actions":    []any{map[string]any{"type": "add_label", "value": "half"}, map[string]any{"type": "assign_least_busy", "value": empty.ID}},
	}, nil)
	b := tn.ticket(map[string]any{"kind": "incident", "title": "broken thing"})
	eventually(t, "failed run", func() bool {
		do("GET", "/api/v1/automation/runs", tn.token, nil).into(&runs)
		return len(runs.Data) == 3
	})
	if runs.Data[0].OK || runs.Data[0].Detail == "" {
		t.Fatalf("%+v", runs.Data[0])
	}
	if g := read(b.Number); len(g.Labels) != 0 {
		t.Fatalf("a failed rule must not half-apply: %+v", g)
	}

	// SLA escalation: warn at three quarters, then act.
	tn.must201("POST", "/api/v1/sla/policies", tn.token, map[string]any{"name": "p", "kinds": []string{"request"}, "resolution_minutes": 60}, nil)
	tn.must201("POST", "/api/v1/automation/rules", tn.token, map[string]any{
		"name": "Escalate", "trigger": "ticket.sla_warning",
		"conditions": []any{map[string]any{"field": "sla_metric", "op": "is", "value": "resolution"}},
		"actions":    []any{map[string]any{"type": "add_label", "value": "at-risk"}, map[string]any{"type": "notify", "value": bob}},
	}, nil)
	rq := tn.ticket(map[string]any{"kind": "request", "title": "laptop"})
	_, err := pool.Exec(context.Background(), `UPDATE ticket_sla_timers SET started_at = now() - interval '50 minutes', due_at = now() + interval '10 minutes' WHERE ticket_id=$1`, rq.ID)
	must(t, err)
	eventually(t, "escalation", func() bool { g := read(rq.Number); return len(g.Labels) == 1 && g.Labels[0] == "at-risk" })

	expect(t, do("DELETE", "/api/v1/automation/rules/"+rule.ID.String(), tn.token, nil), 204, "")
}
