// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api_test

import (
	"testing"
)

type cond = map[string]any

// Closing a P4 password reset and closing a P1 outage are the same action with a different
// blast radius: conditions on the ticket tell them apart.
func TestPolicyConditionsMatchTheTicketAsStored(t *testing.T) {
	tn := newTenant(t)
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "allow", "conditions": []cond{
		{"action": "ticket.transition", "effect": "deny", "labels": []string{"Frozen"}},
		{"action": "ticket.transition", "effect": "approve", "priority": []int{1, 2}, "to": []string{"resolved", "closed", "cancelled"}},
		{"action": "ticket.update", "effect": "approve", "priority": []int{1, 2}},
	}}))
	resolve := func(x tk) resp {
		return do("POST", "/api/v1/tickets/"+x.Number+"/transitions", bot, map[string]any{"to": "resolved", "resolution": "Fixed"})
	}

	low := tn.ticket(map[string]any{"title": "Password reset", "impact": 3, "urgency": 2})
	if low.Priority != 4 {
		t.Fatalf("want a P4: %+v", low)
	}
	expect(t, resolve(low), 200, "") // no condition matches: the default allows it

	outage := tn.ticket(map[string]any{"title": "Scanners down", "impact": 1, "urgency": 1})
	hold(t, resolve(outage)) // a P1 close waits for a person
	if g := tn.ticketNow(outage); g.Status == "resolved" {
		t.Fatal("it was resolved before anyone approved")
	}
	// Moving the same P1 along without closing it does not match "to".
	expect(t, do("POST", "/api/v1/tickets/"+outage.Number+"/transitions", bot, map[string]any{"to": "open"}), 200, "")

	// The agent cannot lower the priority to get past the rule: editing a P1 waits too.
	hold(t, do("PATCH", "/api/v1/tickets/"+outage.Number, bot, map[string]any{"impact": 3, "urgency": 3}))
	if g := tn.ticketNow(outage); g.Priority != 1 {
		t.Fatalf("the priority changed without approval: %+v", g)
	}

	// The first match wins, and labels match whatever their case.
	frozen := tn.ticket(map[string]any{"title": "Change freeze", "impact": 1, "urgency": 1})
	expect(t, do("PATCH", "/api/v1/tickets/"+frozen.Number, tn.token, map[string]any{"labels": []string{"frozen"}}), 200, "")
	expect(t, resolve(frozen), 403, "agent_policy_denied")
}

// A held request is checked again when it is approved, against the ticket then.
func TestPolicyConditionsAreCheckedAgainWhenApproved(t *testing.T) {
	tn := newTenant(t)
	owner := tn.mintKind(tn.admin, "session")
	botID, bot := tn.robot()
	body := policyBody{"default_effect": "allow", "conditions": []cond{
		{"action": "ticket.comment", "effect": "approve", "priority": []int{1}},
	}}
	pol := tn.policy(body)
	tn.bind("agent", botID.String(), pol)

	x := tn.ticket(map[string]any{"title": "Outage", "impact": 1, "urgency": 1})
	id := hold(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", bot, map[string]any{"body": "Closing this out", "internal": true}))

	// Before anyone decides, the ticket is frozen and the policy now refuses comments on it.
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"labels": []string{"frozen"}}), 200, "")
	body["conditions"] = []cond{
		{"action": "ticket.comment", "effect": "deny", "labels": []string{"frozen"}},
		{"action": "ticket.comment", "effect": "approve", "priority": []int{1}},
	}
	expect(t, do("PUT", "/api/v1/agents/policies/"+pol.String(), tn.token, body), 200, "")

	expect(t, decide(id, owner, "approved"), 200, "")
	if a := getReq(t, id, owner); a.Status != "failed" {
		t.Fatalf("it should not have run: %+v", a)
	}
}

func TestPolicyConditionValidation(t *testing.T) {
	tn := newTenant(t)
	for name, c := range map[string]cond{
		"creating a ticket": {"action": "ticket.create", "effect": "approve", "priority": []int{1}},
		"nothing to match":  {"action": "ticket.transition", "effect": "approve"},
		"bad effect":        {"action": "ticket.transition", "effect": "maybe", "priority": []int{1}},
		"priority 5":        {"action": "ticket.transition", "effect": "approve", "priority": []int{5}},
		"unknown type":      {"action": "ticket.update", "effect": "approve", "kinds": []string{"outage"}},
		"unknown status":    {"action": "ticket.transition", "effect": "approve", "to": []string{"done"}},
		"to on an edit":     {"action": "ticket.update", "effect": "approve", "to": []string{"resolved"}},
		"empty label":       {"action": "ticket.update", "effect": "approve", "labels": []string{" "}},
	} {
		r := do("POST", "/api/v1/agents/policies", tn.token, policyBody{"name": "x", "default_effect": "allow", "conditions": []cond{c}})
		if r.Status != 422 {
			t.Errorf("%s: got %d %s", name, r.Status, r.Body)
		}
	}
	var got struct {
		Conditions []struct {
			Action string
			Labels []string
		}
	}
	tn.must201("POST", "/api/v1/agents/policies", tn.token, policyBody{"name": "ok", "default_effect": "allow", "conditions": []cond{
		{"action": " ticket.update ", "effect": "approve", "labels": []string{" outage "}, "kinds": []string{"incident"}},
	}}, &got)
	if len(got.Conditions) != 1 || got.Conditions[0].Action != "ticket.update" || got.Conditions[0].Labels[0] != "outage" {
		t.Fatalf("not tidied: %+v", got)
	}
}
