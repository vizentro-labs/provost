// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// A policyCondition gives an action a different effect on some tickets: closing a P4 password
// reset and closing a P1 outage are the same action with a different blast radius. What it
// matches is read from the ticket as stored, never from what the agent sends, so an agent
// cannot relabel a ticket in the same request to get past it. The one exception is "to", the
// status a transition moves to: that is the action itself, and an approved request runs exactly
// as it was held.
type policyCondition struct {
	Action   string   `json:"action"`
	Effect   string   `json:"effect"`
	Priority []int    `json:"priority,omitempty"` // the ticket's priority is one of these (1-4)
	Labels   []string `json:"labels,omitempty"`   // the ticket has any of these labels
	Kinds    []string `json:"kinds,omitempty"`    // incident, request, problem, change
	To       []string `json:"to,omitempty"`       // ticket.transition only: the status it moves to
}

// conditionable actions act on one ticket that already exists. Creating a ticket is not one:
// its priority would come from the agent.
var conditionable = map[string]bool{
	"ticket.update": true, "ticket.transition": true, "ticket.comment": true, "ticket.merge": true, "ticket.link": true,
}

const maxConditions = 50

var (
	ticketKinds    = []string{"incident", "request", "problem", "change"}
	ticketStatuses = []string{"new", "open", "pending", "resolved", "closed", "cancelled", "known_error", "scheduled", "implementing", "review"}
)

// ticketFacts is what conditions match: the ticket as stored, and where a transition goes.
type ticketFacts struct {
	Priority int
	Labels   []string
	Kind     string
	To       string
}

func (c policyCondition) matches(f *ticketFacts) bool {
	if f == nil {
		return false
	}
	if len(c.Priority) > 0 && !slices.Contains(c.Priority, f.Priority) {
		return false
	}
	if len(c.Labels) > 0 && !slices.ContainsFunc(c.Labels, func(l string) bool {
		return slices.ContainsFunc(f.Labels, func(have string) bool { return strings.EqualFold(have, l) })
	}) {
		return false
	}
	if len(c.Kinds) > 0 && !slices.Contains(c.Kinds, f.Kind) {
		return false
	}
	if len(c.To) > 0 && !slices.Contains(c.To, f.To) {
		return false
	}
	return true
}

func (a *agentPolicy) hasConditions(key string) bool {
	return slices.ContainsFunc(a.Conditions, func(c policyCondition) bool { return c.Action == key })
}

// deniedAlways is true when no ticket could make the action allowed, so a tool can be hidden.
func (a *agentPolicy) deniedAlways(act action) bool {
	if a.effect(act, nil) != effectDeny {
		return false
	}
	return !slices.ContainsFunc(a.Conditions, func(c policyCondition) bool { return c.Action == act.Key && c.Effect != effectDeny })
}

func checkConditions(list []policyCondition) string {
	if len(list) > maxConditions {
		return "at most 50"
	}
	effects := []string{effectAllow, effectApprove, effectDeny}
	for i := range list {
		c := &list[i]
		n := strings.TrimSpace(c.Action)
		switch {
		case !conditionable[n]:
			return "only these actions can depend on the ticket: change ticket status, edit, comment, merge and link tickets"
		case !slices.Contains(effects, c.Effect):
			return n + " must be allow, approve or deny"
		case len(c.Priority) == 0 && len(c.Labels) == 0 && len(c.Kinds) == 0 && len(c.To) == 0:
			return "each condition needs a priority, label, ticket type or status to match"
		case len(c.Priority) > 4 || len(c.Labels) > 20 || len(c.Kinds) > 4 || len(c.To) > len(ticketStatuses):
			return "too many values in one condition"
		case len(c.To) > 0 && n != "ticket.transition":
			return "only a status change can match the status it moves to"
		}
		for _, p := range c.Priority {
			if p < 1 || p > 4 {
				return "priority must be between 1 and 4"
			}
		}
		for j, l := range c.Labels {
			if c.Labels[j] = strings.TrimSpace(l); c.Labels[j] == "" || len(c.Labels[j]) > 100 {
				return "labels must be 1 to 100 characters"
			}
		}
		for _, k := range c.Kinds {
			if !slices.Contains(ticketKinds, k) {
				return "ticket types are incident, request, problem and change"
			}
		}
		for _, s := range c.To {
			if !slices.Contains(ticketStatuses, s) {
				return "unknown status: " + s
			}
		}
		c.Action = n
	}
	return ""
}

// ticketFactsFor reads what a request's conditions match, when its policy has some for it. It
// returns nil when the request is not about one ticket, or the agent cannot see the ticket (the
// route refuses it then, whatever the policy says).
func (s *Server) ticketFactsFor(r *http.Request, p *auth.Principal, pol *agentPolicy, act action) (*ticketFacts, error) {
	if !act.Write || !conditionable[act.Key] || !pol.hasConditions(act.Key) {
		return nil, nil
	}
	typ, ref := targetOf(r)
	if typ != "ticket" || ref == "" {
		return nil, nil
	}
	var body []byte
	if act.Key == "ticket.transition" && r.Body != nil {
		b, err := io.ReadAll(io.LimitReader(r.Body, maxHeldBody+1))
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(b)) // the route and the hold read it again
		body = b
	}
	return s.ticketFacts(r.Context(), p, ref, act.Key, body)
}

func (s *Server) ticketFacts(ctx context.Context, p *auth.Principal, ref, key string, body []byte) (*ticketFacts, error) {
	tk, err := s.tickets.Get(ctx, p, ref)
	if err != nil {
		if e := httpx.Translate(ctx, err); e.Status == http.StatusNotFound || e.Status == http.StatusForbidden {
			return nil, nil
		}
		return nil, err
	}
	f := &ticketFacts{Priority: tk.Priority, Labels: tk.Labels, Kind: string(tk.Kind)}
	if key == "ticket.transition" {
		var in struct {
			To string `json:"to"`
		}
		_ = json.Unmarshal(body, &in) // a bad body is the route's to refuse
		f.To = in.To
	}
	return f, nil
}
