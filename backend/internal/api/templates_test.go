package api_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (tn *tenant) team(name string) uuid.UUID {
	var x struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/teams", tn.token, map[string]any{"name": name}, &x)
	return x.ID
}

type richTicket struct {
	tk
	TeamID   *uuid.UUID     `json:"team_id"`
	Title    string         `json:"title"`
	Category *string        `json:"category"`
	Custom   map[string]any `json:"custom"`
}

func TestCIFields(t *testing.T) {
	tn := newTenant(t)
	tn.field(map[string]any{"key": "criticality", "label": "Criticality", "type": "select", "entity": "ci",
		"options": []string{"tier1", "tier2"}, "required": true})
	tn.field(map[string]any{"key": "repo", "label": "Repo", "type": "text", "entity": "ci", "classes": []string{"application"}})
	// Ticket and CI keys live in separate namespaces.
	tn.field(map[string]any{"key": "criticality", "label": "Ticket criticality", "type": "text"})

	for _, bad := range []map[string]any{
		{"key": "x1", "label": "x", "type": "text", "entity": "ci", "routes_team": true},
		{"key": "x2", "label": "x", "type": "text", "entity": "ci", "required_to_resolve": true},
		{"key": "x3", "label": "x", "type": "text", "classes": []string{"app"}}, // classes need entity ci
		{"key": "x4", "label": "x", "type": "text", "routes_team": true},        // routes_team needs type ci
		{"key": "x5", "label": "x", "type": "text", "entity": "nope"},
	} {
		if r := do("POST", "/api/v1/custom-fields", tn.token, bad); r.Status != 422 {
			t.Errorf("%v -> %d %s", bad, r.Status, r.Body)
		}
	}
	// Definitions are listed per entity.
	var l struct {
		Data []struct{ Key, Entity string }
	}
	do("GET", "/api/v1/custom-fields?entity=ci", tn.token, nil).into(&l)
	if len(l.Data) != 2 || l.Data[0].Entity != "ci" {
		t.Fatalf("%+v", l)
	}

	mk := func(class, name string, custom map[string]any) resp {
		return do("POST", "/api/v1/cis", tn.token, map[string]any{"class": class, "name": name, "custom": custom})
	}
	expectFieldErr(t, mk("application", "a1", map[string]any{}), "custom.criticality")
	expectFieldErr(t, mk("application", "a1", map[string]any{"criticality": "tier9"}), "custom.criticality")
	expectFieldErr(t, mk("server", "s1", map[string]any{"criticality": "tier1", "repo": "x"}), "custom.repo") // class scoped
	r := mk("application", "a1", map[string]any{"criticality": "tier1", "repo": "git/a1"})
	expect(t, r, 201, "")
	var ci struct {
		ID      uuid.UUID
		Version int
		Custom  map[string]any
	}
	r.into(&ci)
	if ci.Custom["criticality"] != "tier1" {
		t.Fatalf("%v", ci.Custom)
	}
	mk("application", "a2", map[string]any{"criticality": "tier2"})

	// merge patch + filtering
	expect(t, do("PATCH", "/api/v1/cis/"+ci.ID.String(), tn.token, map[string]any{"custom": map[string]any{"repo": nil}}), 200, "")
	var got struct{ Custom map[string]any }
	do("GET", "/api/v1/cis/"+ci.ID.String(), tn.token, nil).into(&got)
	if _, has := got.Custom["repo"]; has || got.Custom["criticality"] != "tier1" {
		t.Fatalf("%v", got.Custom)
	}
	var cl struct{ Data []struct{ Name string } }
	do("GET", "/api/v1/cis?cf.criticality=tier2", tn.token, nil).into(&cl)
	if len(cl.Data) != 1 || cl.Data[0].Name != "a2" {
		t.Fatalf("%+v", cl)
	}
	expect(t, do("GET", "/api/v1/cis?cf.nope=1", tn.token, nil), 400, "bad_request")
	// CI attr filter (jsonb containment) still works.
	expect(t, do("PATCH", "/api/v1/cis/"+ci.ID.String(), tn.token, map[string]any{"attributes": map[string]any{"env": "prod"}}), 200, "")
	do("GET", `/api/v1/cis?attr={"env":"prod"}`, tn.token, nil).into(&cl)
	if len(cl.Data) != 1 {
		t.Fatalf("attr filter: %+v", cl)
	}
}

func TestTeamRoutingFromApplicationOwner(t *testing.T) {
	tn := newTenant(t)
	payments, platform := tn.team("payments"), tn.team("platform")
	tn.field(map[string]any{"key": "application", "label": "Application", "type": "ci", "ci_class": "application", "routes_team": true})
	var app, orphan struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/cis", tn.token, map[string]any{"class": "application", "name": "checkout", "owner_team_id": payments}, &app)
	tn.must201("POST", "/api/v1/cis", tn.token, map[string]any{"class": "application", "name": "legacy"}, &orphan)
	_, aliceTok := tn.newUser("requester", "alice")

	team := func(r resp) *uuid.UUID {
		expect(t, r, 201, "")
		var x richTicket
		r.into(&x)
		return x.TeamID
	}
	// Routed via the application field...
	if got := team(do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "a", "custom": map[string]any{"application": app.ID}})); got == nil || *got != payments {
		t.Fatalf("custom-field routing: %v", got)
	}
	// ...or via ci_id; and requesters get routed too, even though they cannot choose a team.
	if got := team(do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "b", "ci_id": app.ID, "team_id": platform})); got == nil || *got != payments {
		t.Fatalf("requester routing: %v", got)
	}
	// An explicit team (agent) beats routing; an ownerless CI leaves the ticket unrouted.
	if got := team(do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "c", "team_id": platform, "custom": map[string]any{"application": app.ID}})); got == nil || *got != platform {
		t.Fatalf("explicit team: %v", got)
	}
	if got := team(do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "d", "custom": map[string]any{"application": orphan.ID}})); got != nil {
		t.Fatalf("ownerless: %v", got)
	}
	// Unrouted ticket gets routed when an application is set later; the timeline says why.
	x := tn.ticket(map[string]any{"title": "e"})
	r := do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"application": app.ID}})
	expect(t, r, 200, "")
	var u richTicket
	r.into(&u)
	if u.TeamID == nil || *u.TeamID != payments {
		t.Fatalf("patch routing: %+v", u)
	}
	// Once a team is set, changing the application does not steal the ticket back.
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"team_id": platform}), 200, "")
	r = do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"application": orphan.ID}})
	r.into(&u)
	if u.TeamID == nil || *u.TeamID != platform {
		t.Fatalf("must not re-route: %+v", u)
	}
}

func TestTemplates(t *testing.T) {
	tn := newTenant(t)
	team := tn.team("netops")
	tn.field(map[string]any{"key": "environment", "label": "Env", "type": "select", "options": []string{"production", "staging"}, "required": true})
	tn.field(map[string]any{"key": "notes", "label": "Notes", "type": "text"})
	_, aliceTok := tn.newUser("requester", "alice")
	_, agentTok := tn.newUser("agent", "ann")

	body := map[string]any{"name": "VPN access", "kind": "request", "title": "VPN access request",
		"body": "Please grant VPN.", "impact": 3, "urgency": 3, "team_id": team, "category": "access",
		"labels": []string{"vpn"}, "requester_visible": true,
		"custom": map[string]any{"environment": "production", "notes": "template note"}}
	expect(t, do("POST", "/api/v1/templates", agentTok, body), 403, "forbidden")
	// Templates are validated when saved.
	bad := map[string]any{}
	for k, v := range body {
		bad[k] = v
	}
	bad["name"], bad["custom"] = "bad", map[string]any{"environment": "moon"}
	expectFieldErr(t, do("POST", "/api/v1/templates", tn.token, bad), "custom.environment")
	bad["custom"], bad["kind"] = map[string]any{}, "nope"
	expect(t, do("POST", "/api/v1/templates", tn.token, bad), 422, "validation_failed")
	var tpl struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/templates", tn.token, body, &tpl)
	expect(t, do("POST", "/api/v1/templates", tn.token, body), 409, "already_exists")
	hidden := map[string]any{"name": "Internal", "kind": "incident", "custom": map[string]any{"environment": "staging"}}
	var hid struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/templates", tn.token, hidden, &hid)

	// Requesters see only visible templates, without routing details.
	var l struct {
		Data []struct {
			Name   string
			TeamID *uuid.UUID `json:"team_id"`
		}
	}
	do("GET", "/api/v1/templates", aliceTok, nil).into(&l)
	if len(l.Data) != 1 || l.Data[0].Name != "VPN access" || l.Data[0].TeamID != nil {
		t.Fatalf("%+v", l)
	}
	expect(t, do("GET", "/api/v1/templates/"+hid.ID.String(), aliceTok, nil), 404, "not_found")
	expectFieldErr(t, do("POST", "/api/v1/tickets", aliceTok, map[string]any{"template_id": hid.ID}), "template_id")

	// Using a template as a requester: defaults + trusted routing apply.
	r := do("POST", "/api/v1/tickets", aliceTok, map[string]any{"template_id": tpl.ID, "custom": map[string]any{"notes": "mine"}})
	expect(t, r, 201, "")
	var x richTicket
	r.into(&x)
	if x.Title != "VPN access request" || x.Number != "REQ-000001" || x.Priority == 0 || x.TeamID == nil || *x.TeamID != team ||
		x.Category == nil || *x.Category != "access" || x.Custom["environment"] != "production" || x.Custom["notes"] != "mine" {
		t.Fatalf("template not applied correctly: %+v", x)
	}
	// Caller's values win; mismatched kind is rejected.
	r = do("POST", "/api/v1/tickets", tn.token, map[string]any{"template_id": tpl.ID, "title": "mine", "impact": 1})
	expect(t, r, 201, "")
	r.into(&x)
	if x.Title != "mine" || x.Category == nil {
		t.Fatalf("%+v", x)
	}
	expectFieldErr(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"template_id": tpl.ID, "kind": "incident"}), "kind")

	// Deactivating hides it; a definition change that breaks the template fails at use time, not silently.
	expect(t, do("PATCH", "/api/v1/templates/"+tpl.ID.String(), tn.token, map[string]any{"active": false}), 200, "")
	expectFieldErr(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"template_id": tpl.ID}), "template_id")
	expect(t, do("PATCH", "/api/v1/templates/"+tpl.ID.String(), tn.token, map[string]any{"active": true, "title": nil}), 200, "")
	expect(t, do("DELETE", "/api/v1/templates/"+tpl.ID.String(), tn.token, nil), 204, "")
	if r := do("GET", "/api/v1/templates/"+tpl.ID.String(), tn.token, nil); !strings.Contains(string(r.Body), "not_found") {
		t.Fatalf("%s", r.Body)
	}
}
