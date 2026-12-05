package ticket

import "testing"

func TestParseNumber(t *testing.T) {
	k, n, ok := ParseNumber("inc-000123")
	if !ok || k != Incident || n != 123 {
		t.Fatalf("got %v %v %v", k, n, ok)
	}
	for _, bad := range []string{"", "INC-", "XYZ-1", "INC-1x", "INC--1", "INC-1234567890123"} {
		if _, _, ok := ParseNumber(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
	if got := FormatNumber(Change, 42); got != "CHG-000042" {
		t.Fatal(got)
	}
}

func TestWorkflows(t *testing.T) {
	cases := []struct {
		kind     Kind
		from, to string
		ok       bool
	}{
		{Incident, New, Resolved, true},
		{Incident, Resolved, Closed, true},
		{Incident, Resolved, Open, true}, // reopen
		{Incident, Closed, Open, false},  // terminal
		{Incident, Cancelled, Open, false},
		{Incident, New, Closed, false},
		{Problem, Open, KnownError, true},
		{Incident, Open, KnownError, false}, // problem-only status
		{Change, New, Implementing, false},  // must be scheduled first
		{Change, Scheduled, Implementing, true},
		{Change, Implementing, Review, true},
		{Change, Review, Resolved, true},
	}
	for _, c := range cases {
		if got := CanTransition(c.kind, c.from, c.to); got != c.ok {
			t.Errorf("%s %s->%s = %v, want %v", c.kind, c.from, c.to, got, c.ok)
		}
	}
}

// Every status referenced by a workflow must be allowed by the DB CHECK constraint.
func TestWorkflowStatusesAreKnown(t *testing.T) {
	known := map[string]bool{New: true, Open: true, Pending: true, Resolved: true, Closed: true, Cancelled: true,
		KnownError: true, Scheduled: true, Implementing: true, Review: true}
	for kind, g := range workflows {
		for from, tos := range g {
			if !known[from] {
				t.Errorf("%s: unknown status %s", kind, from)
			}
			for _, to := range tos {
				if !known[to] {
					t.Errorf("%s: unknown status %s", kind, to)
				}
			}
		}
		// Terminal statuses have no exits.
		if len(g[Closed]) != 0 || len(g[Cancelled]) != 0 {
			t.Errorf("%s: terminal statuses must not transition", kind)
		}
	}
}

func TestRequesterTransitions(t *testing.T) {
	if !RequesterMayTransition(New, Cancelled) || !RequesterMayTransition(Resolved, Closed) || !RequesterMayTransition(Resolved, Open) {
		t.Fatal("requester should cancel/accept/reopen")
	}
	if RequesterMayTransition(Open, Resolved) || RequesterMayTransition(New, Open) {
		t.Fatal("requester must not do agent transitions")
	}
}
