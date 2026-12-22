package api

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vizentro-labs/provost/internal/config"
)

// A route that changes something must have an action name, or an admin could not write a rule for
// it and every agent under a policy would be refused it.
func TestEveryWriteRouteHasAnAction(t *testing.T) {
	s := NewServer(&config.Config{RequestTimeout: time.Second}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer s.Close()
	used := map[string]bool{}
	for pattern, scope := range s.agents.known {
		if scope == "-" {
			continue
		}
		act := agentAction(pattern, scope)
		used[act.Key] = true
		if act.Key == "unknown" {
			t.Errorf("%s (scope %q) has no action: add it to writeActions", pattern, scope)
		}
		method, _, _ := strings.Cut(pattern, " ")
		if act.Write != (method != "GET") && !strings.HasSuffix(pattern, "/reports/run") {
			t.Errorf("%s: write=%v", pattern, act.Write)
		}
		internal := act.Key == "read.own" || act.Key == "agent.decide" || act.Key == "ticket.decide_approval"
		if !internal && !slices.ContainsFunc(agentLabels, func(l actionLabel) bool { return l.Key == act.Key }) {
			t.Errorf("%s: action %s is not in the catalogue admins see", pattern, act.Key)
		}
	}
	for _, l := range agentLabels {
		if !used[l.Key] {
			t.Errorf("%s is offered to admins but no route uses it", l.Key)
		}
	}
	for p := range writeActions {
		if _, ok := s.agents.known[strings.Replace(p, " ", " /api/v1", 1)]; !ok {
			t.Errorf("writeActions names a route that does not exist: %s", p)
		}
	}
}

// An action can cover several routes. An approver must be able to tell them apart by name.
func TestRequestsOfOneActionReadDifferently(t *testing.T) {
	byAction := map[string][]string{}
	for route, key := range writeActions {
		if holdable[key] {
			byAction[key] = append(byAction[key], route)
		}
	}
	for key, routes := range byAction {
		seen := map[string]string{}
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			label := requestLabel(key, method, "/api/v1"+path+"?x=1")
			if other := seen[label]; other != "" {
				t.Errorf("%q names both %s and %s: add them to requestLabels", label, other, route)
			}
			seen[label] = route
		}
	}
	for route := range requestLabels {
		if writeActions[route] == "" {
			t.Errorf("requestLabels names %s, which is not a route", route)
		}
	}
}
