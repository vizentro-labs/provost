// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/licence"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func licensedServer(t *testing.T, expires time.Time, features ...string) (*httptest.Server, *api.Server) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := *cfg
	c.LicenceVendorKey = base64.StdEncoding.EncodeToString(pub)
	if len(features) > 0 {
		c.Licence = licence.Sign(priv, licence.Payload{Customer: "Acme", Features: features, IssuedAt: expires.Add(-time.Hour), ExpiresAt: expires})
	}
	s := api.NewServer(&c, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })
	return h, s
}

// robot creates an AI agent owned by tn.admin and returns its id and a token.
func (tn *tenant) robot(scopes ...string) (uuid.UUID, string) {
	id := tn.serviceAccount("agent")
	return id, tn.mintToken(id, append([]string{"tickets:read", "tickets:write", "tickets:all", "cmdb:read", "cmdb:write", "kb:read", "kb:write"}, scopes...))
}

// adminApp is an app acting for the admin, with everything an admin can do: more than consent grants.
func (tn *tenant) adminApp() string {
	tok := tn.mintKind(tn.admin, "oauth")
	_, err := pool.Exec(context.Background(), `INSERT INTO oauth_clients (client_id, client_name, redirect_uris) VALUES ($1, 'Admin app', '{http://127.0.0.1/cb}')`, tn.ws.String())
	must(tn.t, err)
	_, err = pool.Exec(context.Background(), `UPDATE api_tokens SET oauth_client=$1 WHERE workspace_id=$2 AND kind='oauth' AND oauth_client IS NULL`, tn.ws.String(), tn.ws)
	must(tn.t, err)
	return tok
}

type policyBody = map[string]any

func (tn *tenant) policy(body policyBody) uuid.UUID {
	tn.t.Helper()
	if body["name"] == nil {
		body["name"] = "p-" + uuid.NewString()[:6]
	}
	var out struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/agents/policies", tn.token, body, &out)
	return out.ID
}

func (tn *tenant) bind(kind, id string, policy any) {
	tn.t.Helper()
	expect(tn.t, do("PUT", "/api/v1/agents/"+kind+"/"+id+"/policy", tn.token, map[string]any{"policy_id": policy}), 204, "")
}

type held struct {
	Status string
	ID     uuid.UUID `json:"action_request_id"`
}

func hold(t *testing.T, r resp) uuid.UUID {
	t.Helper()
	expect(t, r, 202, "")
	var h held
	r.into(&h)
	if h.Status != "pending_approval" || h.ID == uuid.Nil {
		t.Fatalf("not held: %s", r.Body)
	}
	return h.ID
}

type actionReq struct {
	ID           uuid.UUID
	Status       string
	Result       string
	ResultStatus *int `json:"result_status"`
	CanDecide    bool `json:"can_decide"`
	Names        map[string]string
	TargetLabel  string `json:"target_label"`
	Approvers    []string
}

func getReq(t *testing.T, id uuid.UUID, tok string) actionReq {
	t.Helper()
	r := do("GET", "/api/v1/action-requests/"+id.String(), tok, nil)
	expect(t, r, 200, "")
	var a actionReq
	r.into(&a)
	return a
}

func decide(id uuid.UUID, tok, decision string) resp {
	return do("POST", "/api/v1/action-requests/"+id.String()+"/decision", tok, map[string]any{"decision": decision})
}

func (tn *tenant) ticketNow(x tk) tk {
	var g tk
	do("GET", "/api/v1/tickets/"+x.Number, tn.token, nil).into(&g)
	return g
}

// --------------------------------------------------------------------- pause

func TestPausingAgentsIsFreeAndStopsThemAll(t *testing.T) {
	tn := newTenant(t)
	_, bot := tn.robot()
	_, annTok := tn.newUser("agent", "ann")
	app := tn.oauthToken(annTok, "tickets:read")
	free, _ := licensedServer(t, time.Now()) // an official build with no licence

	expect(t, gatedDo(free.URL, "GET", "/api/v1/tickets", bot, nil), 200, "")
	expect(t, gatedDo(free.URL, "PATCH", "/api/v1/agents/settings", annTok, map[string]any{"paused": true}), 403, "forbidden")
	expect(t, gatedDo(free.URL, "PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"paused": true}), 200, "")
	for _, tok := range []string{bot, app} {
		expect(t, gatedDo(free.URL, "GET", "/api/v1/tickets", tok, nil), 403, "agents_paused")
		if r := gatedDo(free.URL, "POST", "/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); r.Status != 403 {
			t.Fatalf("mcp while paused: %d", r.Status)
		}
	}
	expect(t, gatedDo(free.URL, "GET", "/api/v1/tickets", annTok, nil), 200, "") // people carry on
	expect(t, gatedDo(free.URL, "PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"paused": false}), 200, "")
	expect(t, gatedDo(free.URL, "GET", "/api/v1/tickets", bot, nil), 200, "")
	for _, a := range []string{"agents.paused", "agents.resumed"} {
		if r := do("GET", "/api/v1/audit?action="+a, tn.token, nil); !strings.Contains(string(r.Body), a) {
			t.Fatalf("%s is not audited: %s", a, r.Body)
		}
	}
	// The rest needs the licence.
	expect(t, gatedDo(free.URL, "POST", "/api/v1/agents/policies", tn.token, policyBody{"name": "x", "default_effect": "deny"}), 402, "licence_required")
	expect(t, gatedDo(free.URL, "PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"mcp_agents_only": true}), 402, "licence_required")
	expect(t, gatedDo(free.URL, "GET", "/api/v1/agents/report", tn.token, nil), 402, "licence_required")
}

func TestAnAgentCannotLoosenItsOwnControls(t *testing.T) {
	tn := newTenant(t)
	app := tn.adminApp()
	id := tn.policy(policyBody{"default_effect": "allow"})
	for _, r := range []resp{
		do("PATCH", "/api/v1/agents/settings", app, map[string]any{"paused": false}),
		do("POST", "/api/v1/agents/policies", app, policyBody{"name": "x", "default_effect": "allow"}),
		do("PUT", "/api/v1/agents/policies/"+id.String(), app, policyBody{"name": "x", "default_effect": "allow"}),
		do("DELETE", "/api/v1/agents/policies/"+id.String(), app, nil),
		do("PUT", "/api/v1/agents/agent/"+uuid.NewString()+"/policy", app, map[string]any{"policy_id": nil}),
	} {
		expect(t, r, 403, "forbidden")
	}
}

// ------------------------------------------------------------------ policies

func TestPolicyDeniesThroughEveryDoor(t *testing.T) {
	tn := newTenant(t)
	x := tn.ticket(map[string]any{"title": "A", "impact": 2, "urgency": 2})
	botID, bot := tn.robot()
	other, otherTok := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "deny", "rules": map[string]string{"ticket.comment": "allow", "read.assets": "deny"}}))

	expect(t, do("GET", "/api/v1/tickets/"+x.Number, bot, nil), 200, "") // the default covers writes only
	expect(t, do("GET", "/api/v1/cis", bot, nil), 403, "agent_policy_denied")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, map[string]any{"title": "B"}), 403, "agent_policy_denied")
	expect(t, do("POST", "/api/v1/tickets/bulk", bot, map[string]any{"refs": []string{x.Number}, "title": "B"}), 403, "agent_policy_denied")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", bot, map[string]any{"body": "hello"}), 201, "")
	if r := toolCall(t, bot, "update_ticket", map[string]any{"ref": x.Number, "title": "B"}); !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, "policy") {
		t.Fatalf("mcp let it through: %+v", r)
	}
	names := map[string]bool{}
	for _, tool := range mcpCall(t, bot, "tools/list", nil).Result.Tools {
		names[tool.Name] = true
	}
	if names["update_ticket"] || !names["get_ticket"] {
		t.Fatalf("tools shown: %v", names)
	}
	if g := tn.ticketNow(x); g.Version != x.Version {
		t.Fatalf("the ticket changed: %+v", g)
	}
	// Another agent has no policy, so nothing changes for it, until there is a default.
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, otherTok, map[string]any{"title": "C"}), 200, "")
	def := tn.policy(policyBody{"default_effect": "deny", "is_default": true})
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, otherTok, map[string]any{"title": "D"}), 403, "agent_policy_denied")
	tn.bind("agent", other.String(), tn.policy(policyBody{"default_effect": "allow"}))
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, otherTok, map[string]any{"title": "D"}), 200, "")
	expect(t, do("DELETE", "/api/v1/agents/policies/"+def.String(), tn.token, nil), 204, "")
	if r := do("GET", "/api/v1/audit?action=agent.denied", tn.token, nil); !strings.Contains(string(r.Body), "ticket.update") {
		t.Fatalf("a refusal is not audited: %s", r.Body)
	}
	// A person is never governed, and a workspace's policies end at its border.
	far := newTenant(t)
	farID, farBot := far.robot()
	expect(t, do("POST", "/api/v1/tickets", farBot, map[string]any{"title": "ok", "impact": 3, "urgency": 3}), 201, "")
	expect(t, do("PUT", "/api/v1/agents/agent/"+farID.String()+"/policy", tn.token, map[string]any{"policy_id": def}), 404, "not_found")
}

func TestPolicyValidation(t *testing.T) {
	tn := newTenant(t)
	req, _ := tn.newUser("requester", "req")
	for _, b := range []policyBody{
		{"name": "", "default_effect": "deny"},
		{"name": "x", "default_effect": "maybe"},
		{"name": "x", "default_effect": "deny", "rules": map[string]string{"nope": "allow"}},
		{"name": "x", "default_effect": "deny", "rules": map[string]string{"ticket.import": "approve"}},
		{"name": "x", "default_effect": "deny", "approver_ids": []uuid.UUID{req}},
		{"name": "x", "default_effect": "deny", "per_minute": 0},
	} {
		expect(t, do("POST", "/api/v1/agents/policies", tn.token, b), 422, "validation_failed")
	}
}

func TestALapsedLicenceKeepsPoliciesWorking(t *testing.T) {
	tn := newTenant(t)
	botID, bot := tn.robot()
	p := tn.policy(policyBody{"default_effect": "deny"})
	tn.bind("agent", botID.String(), p)
	lapsed, _ := licensedServer(t, time.Now().Add(-60*24*time.Hour), licence.AllFeatures...)
	body := map[string]any{"title": "x", "impact": 3, "urgency": 3}
	expect(t, gatedDo(lapsed.URL, "POST", "/api/v1/tickets", bot, body), 403, "agent_policy_denied")
	expect(t, gatedDo(lapsed.URL, "PUT", "/api/v1/agents/policies/"+p.String(), tn.token, policyBody{"name": "x", "default_effect": "allow"}), 402, "licence_required")
	expect(t, gatedDo(lapsed.URL, "PUT", "/api/v1/agents/agent/"+botID.String()+"/policy", tn.token, map[string]any{"policy_id": nil}), 204, "")
	expect(t, gatedDo(lapsed.URL, "POST", "/api/v1/tickets", bot, body), 201, "")
}

func TestAgentLimits(t *testing.T) {
	tn := newTenant(t)
	botID, bot := tn.robot()
	second := tn.mintToken(botID, []string{"tickets:read", "tickets:write", "tickets:all"})
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "allow", "writes_per_day": 3}))
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[int]int{}
	for i := range 10 { // counted per agent, over both tokens and at the same time
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := do("POST", "/api/v1/tickets", []string{bot, second}[i%2], map[string]any{"title": fmt.Sprint(i), "impact": 3, "urgency": 3})
			mu.Lock()
			got[r.Status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if got[201] != 3 || got[429] != 7 {
		t.Fatalf("%v", got)
	}
	r := do("POST", "/api/v1/tickets", bot, map[string]any{"title": "z", "impact": 3, "urgency": 3})
	expect(t, r, 429, "agent_limit_reached")
	if ra := r.Header.Get("Retry-After"); ra == "" || ra == "1" {
		t.Fatalf("Retry-After %q", ra)
	}
	expect(t, do("GET", "/api/v1/tickets", bot, nil), 200, "") // reads are not writes

	id2, bot2 := tn.robot()
	tn.bind("agent", id2.String(), tn.policy(policyBody{"default_effect": "allow", "per_minute": 2}))
	limited := 0
	for range 5 { // at most two a minute, so at most four if the minute turns meanwhile
		if do("GET", "/api/v1/tickets", bot2, nil).Status == 429 {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("per_minute is not applied")
	}
}

func TestMCPForAgentsOnly(t *testing.T) {
	tn := newTenant(t)
	_, bot := tn.robot()
	ping := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}
	expect(t, do("POST", "/mcp", tn.token, ping), 200, "")
	expect(t, do("PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"mcp_agents_only": true}), 200, "")
	expect(t, do("POST", "/mcp", tn.token, ping), 403, "")
	expect(t, do("POST", "/mcp", bot, ping), 200, "")
}

// ----------------------------------------------------------------- approvals

func TestHeldActionRunsOnceWhenItsOwnerApproves(t *testing.T) {
	tn := newTenant(t)
	x := tn.ticket(map[string]any{"title": "Before", "impact": 2, "urgency": 2})
	botID, bot := tn.robot("admin")
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve"}))
	annID, annTok := tn.newUser("agent", "ann")
	owner := tn.mintKind(tn.admin, "session")
	annSession := tn.mintKind(annID, "session")

	change := map[string]any{"title": "After", "assignee_id": annID}
	id := hold(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, change))
	if again := hold(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, change)); again != id {
		t.Fatal("the same request was held twice")
	}
	if g := tn.ticketNow(x); g.Version != x.Version {
		t.Fatal("it changed before anyone approved")
	}
	a := getReq(t, id, owner)
	if !a.CanDecide || len(a.Approvers) != 1 || a.Approvers[0] != "Admin" || a.Names[annID.String()] != "ann" || !strings.Contains(a.TargetLabel, "Before") {
		t.Fatalf("the owner should decide and see names: %+v", a)
	}
	// Nobody else: not the agent, not a token of the owner, not an app of the owner, not a colleague.
	app := tn.adminApp()
	for who, tok := range map[string]string{"agent": bot, "personal token": tn.token, "app": app, "colleague's token": annTok} {
		if r := decide(id, tok, "approved"); r.Status != 403 {
			t.Fatalf("%s got %d %s", who, r.Status, r.Body)
		}
	}
	expect(t, decide(id, annSession, "approved"), 404, "not_found")
	expect(t, do("GET", "/api/v1/action-requests/"+id.String(), annSession, nil), 404, "not_found")
	far := newTenant(t)
	expect(t, decide(id, far.mintKind(far.admin, "session"), "approved"), 404, "not_found")

	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[int]int{}
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := decide(id, owner, "approved")
			mu.Lock()
			got[r.Status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if got[200] != 1 || got[409] != 5 {
		t.Fatalf("approved more than once: %v", got)
	}
	if g := tn.ticketNow(x); g.Version != x.Version+1 {
		t.Fatalf("it should have run exactly once: %+v", g)
	}
	if a = getReq(t, id, bot); a.Status != "done" || !strings.Contains(a.Result, "After") {
		t.Fatalf("the agent cannot read its result: %+v", a)
	}
	if a = getReq(t, id, owner); a.Result != "" {
		t.Fatal("the approver was shown the agent's response")
	}
	// It is attributed to the agent.
	var events struct {
		Data []struct {
			ActorID   *uuid.UUID `json:"actor_id"`
			RequestID string     `json:"request_id"`
		}
	}
	do("GET", "/api/v1/audit?entity_type=ticket&entity_id="+x.ID.String(), tn.token, nil).into(&events)
	if len(events.Data) == 0 || events.Data[0].ActorID == nil || *events.Data[0].ActorID != botID || events.Data[0].RequestID != id.String() {
		t.Fatalf("audit does not show the agent: %+v", events)
	}
}

func TestHeldActionIsNotRunWhenThingsChanged(t *testing.T) {
	tn := newTenant(t)
	owner := tn.mintKind(tn.admin, "session")
	ctx := context.Background()
	setup := func() (uuid.UUID, string, tk, uuid.UUID) {
		x := tn.ticket(map[string]any{"title": "T", "impact": 2, "urgency": 2})
		botID, bot := tn.robot()
		tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve"}))
		return botID, bot, x, hold(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, map[string]any{"title": "Changed"}))
	}
	check := func(x tk, id uuid.UUID, version int, want string) actionReq {
		t.Helper()
		r := decide(id, owner, "approved")
		expect(t, r, 200, "")
		a := getReq(t, id, owner)
		if a.Status != want {
			t.Fatalf("want %s: %+v", want, a)
		}
		if g := tn.ticketNow(x); g.Version != version {
			t.Fatalf("it ran: %+v", g)
		}
		return a
	}

	_, _, x, id := setup() // someone edits the ticket first: the approver is told what changed
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"title": "Mine"}), 200, "")
	if a := check(x, id, x.Version+1, "stale"); a.Result != `title changed from "T" to "Mine" after the agent asked, so nothing was done` {
		t.Fatalf("the result should name the field: %q", a.Result)
	}

	// A close held on a P3, then the outage grows: the approval does not close a P1.
	x = tn.ticket(map[string]any{"title": "Wifi", "impact": 2, "urgency": 2})
	closer, closerTok := tn.robot()
	tn.bind("agent", closer.String(), tn.policy(policyBody{"default_effect": "approve"}))
	id = hold(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", closerTok, map[string]any{"to": "resolved", "resolution": "Fixed"}))
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"impact": 1, "urgency": 1}), 200, "")
	now := tn.ticketNow(x)
	a := check(x, id, x.Version+1, "stale")
	want := fmt.Sprintf("priority changed from P%d to P%d", x.Priority, now.Priority)
	if !strings.HasPrefix(a.Result, want) || !strings.Contains(a.Result, "impact changed from 2 to 1") || !strings.Contains(a.Result, "urgency changed from 2 to 1") {
		t.Fatalf("want %q first, then impact and urgency: %q", want, a.Result)
	}

	botID, _, x, id := setup() // the token is revoked
	_, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at=now() WHERE user_id=$1`, botID)
	must(t, err)
	check(x, id, x.Version, "failed")

	botID, _, x, id = setup() // the policy now refuses it
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "deny"}))
	check(x, id, x.Version, "failed")

	_, _, x, id = setup() // agents are paused: it waits
	expect(t, do("PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"paused": true}), 200, "")
	expect(t, decide(id, owner, "approved"), 409, "agents_paused")
	expect(t, do("PATCH", "/api/v1/agents/settings", tn.token, map[string]any{"paused": false}), 200, "")
	check(x, id, x.Version+1, "done")

	_, _, x, id = setup() // it ran out
	_, err = pool.Exec(ctx, `UPDATE agent_action_requests SET expires_at=now() - interval '1 second' WHERE id=$1`, id)
	must(t, err)
	expect(t, decide(id, owner, "approved"), 409, "already_decided")

	_, bot, x, id := setup() // rejected
	expect(t, decide(id, owner, "rejected"), 200, "")
	if a := getReq(t, id, bot); a.Status != "rejected" || tn.ticketNow(x).Version != x.Version {
		t.Fatalf("%+v", a)
	}
}

func TestWhoApproves(t *testing.T) {
	tn := newTenant(t)
	annID, annTok := tn.newUser("agent", "ann")
	ann := tn.mintKind(annID, "session")
	admin := tn.mintKind(tn.admin, "session")
	x := tn.ticket(map[string]any{"title": "T", "impact": 2, "urgency": 2})

	// The policy names someone: the owner no longer decides.
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve", "approver_ids": []uuid.UUID{annID}}))
	id := hold(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", bot, map[string]any{"body": "hi"}))
	expect(t, decide(id, admin, "approved"), 404, "not_found")
	expect(t, do("GET", "/api/v1/action-requests?status=pending", ann, nil), 200, "")
	expect(t, decide(id, ann, "approved"), 200, "")

	// When the named approver leaves, admins can still clear what waits.
	id = hold(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", bot, map[string]any{"body": "again"}))
	_, err := pool.Exec(context.Background(), `UPDATE users SET active=false WHERE id=$1`, annID)
	must(t, err)
	expect(t, decide(id, admin, "approved"), 200, "")
	_, err = pool.Exec(context.Background(), `UPDATE users SET active=true WHERE id=$1`, annID)
	must(t, err)

	// An app: admins decide, never the person it acts for.
	app := tn.oauthToken(annTok, "tickets:read tickets:write")
	tn.policy(policyBody{"default_effect": "approve", "is_default": true, "approver_ids": []uuid.UUID{annID}})
	id = hold(t, do("POST", "/api/v1/tickets", app, map[string]any{"title": "via app", "impact": 3, "urgency": 3}))
	expect(t, decide(id, ann, "approved"), 404, "not_found")
	expect(t, decide(id, admin, "approved"), 200, "")
	if a := getReq(t, id, app); a.Status != "done" {
		t.Fatalf("%+v", a)
	}
	// The only admin's own app has nobody to ask.
	mine := tn.adminApp()
	var list struct{ Data []map[string]any }
	do("GET", "/api/v1/agents", tn.token, nil).into(&list)
	if len(list.Data) < 2 {
		t.Fatalf("apps are not listed: %+v", list)
	}
	tn.policy(policyBody{"default_effect": "approve", "is_default": true})
	expect(t, do("POST", "/api/v1/tickets", mine, map[string]any{"title": "x", "impact": 3, "urgency": 3}), 403, "no_approver")
}

func TestHoldingChecksTheRequestFirst(t *testing.T) {
	tn := newTenant(t)
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve"}))
	x := tn.ticket(map[string]any{"title": "T", "impact": 2, "urgency": 2})
	expect(t, do("PATCH", "/api/v1/tickets/INC-999999", bot, map[string]any{"title": "x"}), 404, "not_found")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, map[string]any{"title": "x"}, "If-Match", `"99"`), 412, "version_mismatch")
	// What cannot be held is refused, not let through.
	expect(t, do("POST", "/api/v1/tickets/bulk", bot, map[string]any{"refs": []string{x.Number}}), 403, "agent_policy_denied")
	// A request that is wrong in itself fails when approved, and says why.
	id := hold(t, do("POST", "/api/v1/tickets", bot, map[string]any{"title": ""}))
	expect(t, decide(id, tn.mintKind(tn.admin, "session"), "approved"), 200, "")
	if a := getReq(t, id, bot); a.Status != "failed" || a.ResultStatus == nil || *a.ResultStatus != 422 || !strings.Contains(a.Result, "title") {
		t.Fatalf("%+v", a)
	}
	// The same through MCP: the agent is told to wait, and can look the request up.
	r := toolCall(t, bot, "add_comment", map[string]any{"ref": x.Number, "body": "hello"})
	rid, _ := r.Result.StructuredContent["action_request_id"].(string)
	if r.Result.IsError || rid == "" {
		t.Fatalf("%+v", r)
	}
	if g := toolCall(t, bot, "get_action_request", map[string]any{"id": rid}); g.Result.StructuredContent["status"] != "pending" {
		t.Fatalf("%+v", g)
	}
}

func TestApproverSeesTheRequestItself(t *testing.T) {
	tn := newTenant(t)
	x, y := tn.ticket(map[string]any{"title": "One"}), tn.ticket(map[string]any{"title": "Two"})
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve"}))
	owner := tn.mintKind(tn.admin, "session")
	see := func(id uuid.UUID) (d struct {
		Label  string `json:"action_label"`
		Raw    string `json:"raw_body"`
		Method string
		Path   string
	}) {
		do("GET", "/api/v1/action-requests/"+id.String(), owner, nil).into(&d)
		return d
	}
	links := "/api/v1/tickets/" + x.Number + "/links"
	raw := `{ "ticket":"nobody", "ticket":"` + y.Number + `" }` // parsing would hide the first
	if d := see(hold(t, do("POST", links, bot, json.RawMessage(raw)))); d.Label != "Link tickets" || !strings.Contains(d.Raw, `"nobody"`) || d.Method != "POST" || d.Path != links {
		t.Fatalf("link: %+v", d)
	}
	if d := see(hold(t, do("DELETE", links, bot, map[string]any{"ticket": y.Number}))); d.Label != "Remove a link between tickets" || d.Method != "DELETE" {
		t.Fatalf("unlink: %+v", d)
	}
	if d := see(hold(t, do("DELETE", "/api/v1/tickets/"+x.Number+"/kb/"+uuid.NewString(), bot, nil))); d.Label != "Unlink a help article from a ticket" || d.Raw != "" {
		t.Fatalf("unlink article: %+v", d)
	}
}

func TestApproversAreEmailed(t *testing.T) {
	tn := newTenant(t)
	f := newFakeSMTP(t)
	c := *cfg
	host, port, _ := strings.Cut(f.ln.Addr().String(), ":")
	c.SMTPHost, c.SMTPFrom, c.SMTPSecurity = host, "Desk <desk@example.com>", "none"
	_, err := fmt.Sscan(port, &c.SMTPPort)
	must(t, err)
	s := api.NewServer(&c, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })
	_, err = pool.Exec(context.Background(), `UPDATE users SET email='owner@example.com' WHERE id=$1`, tn.admin)
	must(t, err)
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "approve"}))
	hold(t, gatedDo(h.URL, "POST", "/api/v1/tickets", bot, map[string]any{"title": "secret words", "impact": 3, "urgency": 3}))
	startNotifyWorkers(t, f.ln.Addr().String())
	f.waitFor(t, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if m := f.msgs[0]; !strings.Contains(m, "needs your approval") || !strings.Contains(m, "/approvals") || strings.Contains(m, "secret words") || strings.Contains(m, "X-Provost-Ticket") {
		t.Fatalf("unexpected email:\n%s", m)
	}
}

// ------------------------------------------------------------------ activity

func TestAgentReportAndTraces(t *testing.T) {
	tn := newTenant(t)
	var mu sync.Mutex
	var got []*collector.ExportTraceServiceRequest
	var auth string
	otlp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m := &collector.ExportTraceServiceRequest{}
		if r.URL.Path != "/v1/traces" || proto.Unmarshal(b, m) != nil {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		got, auth = append(got, m), r.Header.Get("Authorization")
		mu.Unlock()
	}))
	defer otlp.Close()
	h, s := licensedServer(t, time.Now().Add(time.Hour), licence.AllFeatures...)

	put := map[string]any{"endpoint": otlp.URL, "headers": map[string]string{"Authorization": "Bearer trace-secret"}}
	r := gatedDo(h.URL, "PUT", "/api/v1/agents/traces", tn.token, put)
	expect(t, r, 200, "")
	if strings.Contains(string(r.Body), "trace-secret") {
		t.Fatal("the header value was returned")
	}
	expect(t, gatedDo(h.URL, "PUT", "/api/v1/agents/traces", tn.token, map[string]any{"endpoint": "http://other.example"}), 422, "validation_failed") // stored secrets stay with their host
	if r := gatedDo(h.URL, "POST", "/api/v1/agents/traces/test", tn.token, nil); !strings.Contains(string(r.Body), `"ok":true`) {
		t.Fatalf("%s", r.Body)
	}

	x := tn.ticket(map[string]any{"title": "private title", "impact": 2, "urgency": 2})
	botID, bot := tn.robot()
	tn.bind("agent", botID.String(), tn.policy(policyBody{"default_effect": "allow", "rules": map[string]string{"ticket.merge": "deny"}}))
	old := srv.URL
	srv.URL = h.URL
	toolCall(t, bot, "get_ticket", map[string]any{"ref": x.Number})
	const parent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, bot, map[string]any{"title": "private two"}, "traceparent", parent), 200, "")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.ID.String(), bot, map[string]any{"title": "private three"}), 200, "")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/merge", bot, map[string]any{"into": "INC-1"}), 403, "agent_policy_denied")
	srv.URL = old
	h.Close()
	s.Close() // writes what is in memory

	var rep struct{ Data []map[string]any }
	do("GET", "/api/v1/agents/report", tn.token, nil).into(&rep)
	if len(rep.Data) != 1 || rep.Data[0]["requests"] != 4.0 || rep.Data[0]["writes"] != 2.0 || rep.Data[0]["denied"] != 1.0 || rep.Data[0]["tickets_touched"] != 1.0 {
		t.Fatalf("report: %+v", rep.Data)
	}
	if r := do("GET", "/api/v1/agents/activity?decision=denied&subject="+botID.String(), tn.token, nil); strings.Count(string(r.Body), "request_id") != 1 {
		t.Fatalf("activity: %s", r.Body)
	}
	far := newTenant(t)
	if r := do("GET", "/api/v1/agents/activity", far.token, nil); strings.Contains(string(r.Body), "request_id") {
		t.Fatalf("activity crossed workspaces: %s", r.Body)
	}

	mu.Lock()
	defer mu.Unlock()
	if auth != "Bearer trace-secret" {
		t.Fatalf("header %q", auth)
	}
	spans, joined := map[string]bool{}, false
	for _, m := range got {
		if strings.Contains(m.String(), "private") {
			t.Fatal("ticket text was exported")
		}
		for _, sp := range m.ResourceSpans[0].ScopeSpans[0].Spans {
			spans[sp.Name] = true
			joined = joined || fmt.Sprintf("%x/%x", sp.TraceId, sp.ParentSpanId) == "0af7651916cd43dd8448eb211c80319c/b7ad6b7169203331"
		}
	}
	if !spans["execute_tool get_ticket"] || !spans["PATCH /api/v1/tickets/{ref}"] || !joined {
		b, _ := json.Marshal(spans)
		t.Fatalf("spans %s joined=%v", b, joined)
	}
}
