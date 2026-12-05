package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A priority change re-targets the SLA but must not throw away the time the ticket already
// spent paused in "pending".
func TestSLAPriorityChangeKeepsPauseCredit(t *testing.T) {
	tn := newTenant(t)
	ctx := context.Background()
	tn.must201("POST", "/api/v1/sla/policies", tn.token, map[string]any{
		"name": "same-for-all", "kinds": []string{"incident"}, "priorities": []int{1, 2, 3, 4},
		"response_minutes": 30, "resolution_minutes": 60}, nil)

	due := func(id uuid.UUID) (d, created time.Time) {
		must(t, pool.QueryRow(ctx, `SELECT due_at, started_at FROM ticket_sla_timers WHERE ticket_id=$1 AND metric='resolution'`, id).Scan(&d, &created))
		return
	}
	backdatePause := func(id uuid.UUID) {
		_, err := pool.Exec(ctx, `UPDATE ticket_sla_timers SET paused_at = paused_at - interval '30 minutes' WHERE ticket_id=$1 AND paused_at IS NOT NULL`, id)
		must(t, err)
	}
	near := func(a, b time.Time) bool { return a.Sub(b) < 2*time.Second && b.Sub(a) < 2*time.Second }

	// 1. paused, resumed, then the priority changes
	x := tn.ticket(map[string]any{"title": "a", "impact": 1, "urgency": 1})
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "pending"}), 200, "")
	backdatePause(x.ID)
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token, map[string]any{"to": "open"}), 200, "")
	before, created := due(x.ID)
	if got := before.Sub(created); got < 89*time.Minute {
		t.Fatalf("resume should push the due time out by the 30 paused minutes: target is %v", got)
	}
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"impact": 3, "urgency": 3}), 200, "")
	if after, _ := due(x.ID); !near(after, before) {
		t.Fatalf("priority change lost the pause credit: due %v, was %v", after, before)
	}

	// 2. the priority changes while the ticket is paused
	y := tn.ticket(map[string]any{"title": "b", "impact": 1, "urgency": 1})
	expect(t, do("POST", "/api/v1/tickets/"+y.Number+"/transitions", tn.token, map[string]any{"to": "pending"}), 200, "")
	backdatePause(y.ID)
	expect(t, do("PATCH", "/api/v1/tickets/"+y.Number, tn.token, map[string]any{"impact": 3, "urgency": 3}), 200, "")
	expect(t, do("POST", "/api/v1/tickets/"+y.Number+"/transitions", tn.token, map[string]any{"to": "open"}), 200, "")
	d2, c2 := due(y.ID)
	if got := d2.Sub(c2); got < 89*time.Minute {
		t.Fatalf("the 30 minutes paused before the priority change were lost: target is %v", got)
	}
}
