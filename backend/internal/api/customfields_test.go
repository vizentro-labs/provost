package api_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type errBody struct {
	Code   string            `json:"code"`
	Errors map[string]string `json:"errors"`
}

func (tn *tenant) field(body map[string]any) uuid.UUID {
	tn.t.Helper()
	var d struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/custom-fields", tn.token, body, &d)
	return d.ID
}

func expectFieldErr(t *testing.T, r resp, key string) {
	t.Helper()
	expect(t, r, 422, "validation_failed")
	var e errBody
	r.into(&e)
	if e.Errors[key] == "" {
		t.Fatalf("want error on %s, got %v", key, e.Errors)
	}
}

type ticketCF struct {
	tk
	Custom map[string]any `json:"custom"`
}

func TestCustomFieldsEndToEnd(t *testing.T) {
	tn := newTenant(t)
	// Application = a CMDB item of class "application"; environment = a required dropdown.
	tn.field(map[string]any{"key": "application", "label": "Application", "type": "ci", "ci_class": "application", "position": 1})
	tn.field(map[string]any{"key": "environment", "label": "Environment", "type": "select",
		"options": []string{"production", "staging", "development"}, "required": true, "position": 2})
	tn.field(map[string]any{"key": "cost_center", "label": "Cost center", "type": "text"})
	tn.field(map[string]any{"key": "seats", "label": "Seats", "type": "number"})
	tn.field(map[string]any{"key": "regions", "label": "Regions", "type": "multiselect", "options": []string{"eu", "us", "apac"}})
	tn.field(map[string]any{"key": "root_cause", "label": "Root cause", "type": "text", "required_to_resolve": true, "kinds": []string{"incident", "problem"}})
	tn.field(map[string]any{"key": "legal_hold", "label": "Legal hold", "type": "text", "agent_only": true})

	var app, notApp struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/cis", tn.token, map[string]any{"class": "application", "name": "checkout"}, &app)
	tn.must201("POST", "/api/v1/cis", tn.token, map[string]any{"class": "server", "name": "srv-1"}, &notApp)

	create := func(custom map[string]any) resp {
		return do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "custom": custom})
	}

	// ---- creation rules
	expectFieldErr(t, create(map[string]any{}), "custom.environment")                                                             // required
	expectFieldErr(t, create(map[string]any{"environment": "qa"}), "custom.environment")                                          // not an option
	expectFieldErr(t, create(map[string]any{"environment": "production", "typo": 1}), "custom.typo")                              // unknown key
	expectFieldErr(t, create(map[string]any{"environment": "production", "seats": "ten"}), "custom.seats")                        // wrong type
	expectFieldErr(t, create(map[string]any{"environment": "production", "application": uuid.NewString()}), "custom.application") // dangling ref
	expectFieldErr(t, create(map[string]any{"environment": "production", "application": notApp.ID}), "custom.application")        // wrong CI class
	expectFieldErr(t, create(map[string]any{"environment": "production", "regions": []string{"mars"}}), "custom.regions")
	// A rejected create must not burn a ticket number.
	ok := create(map[string]any{"environment": "production", "application": app.ID, "cost_center": "CC-7", "seats": 5, "regions": []string{"us", "eu"}})
	expect(t, ok, 201, "")
	var x ticketCF
	ok.into(&x)
	if x.Number != "INC-000001" {
		t.Fatalf("validation failures must not consume numbers, got %s", x.Number)
	}
	if x.Custom["environment"] != "production" || x.Custom["application"] != app.ID.String() {
		t.Fatalf("%v", x.Custom)
	}

	// ---- kind scoping: root_cause exists for incidents/problems only
	expectFieldErr(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "r", "kind": "request",
		"custom": map[string]any{"environment": "staging", "root_cause": "x"}}), "custom.root_cause")

	// ---- PATCH is a merge: only provided keys change, null clears optional, required can't be cleared
	r := do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"cost_center": "CC-9"}})
	expect(t, r, 200, "")
	r.into(&x)
	if x.Custom["cost_center"] != "CC-9" || x.Custom["seats"] != float64(5) || x.Custom["environment"] != "production" {
		t.Fatalf("merge must keep untouched keys: %v", x.Custom)
	}
	expectFieldErr(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"environment": nil}}), "custom.environment")
	r = do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"seats": nil}})
	expect(t, r, 200, "")
	x = ticketCF{}
	r.into(&x)
	if _, has := x.Custom["seats"]; has {
		t.Fatal("null should remove the key")
	}

	// ---- timeline records real before/after values (not "(changed)")
	var tl struct {
		Data []struct {
			Type string
			Data struct {
				Changes map[string]struct{ From, To any }
			}
		}
	}
	do("GET", "/api/v1/tickets/"+x.Number+"/timeline", tn.token, nil).into(&tl)
	var saw bool
	for _, e := range tl.Data {
		if c, ok := e.Data.Changes["custom.cost_center"]; ok && c.From == "CC-7" && c.To == "CC-9" {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("timeline lacks the cost_center change: %+v", tl)
	}
	var au struct {
		Data []struct {
			Action string
			Data   map[string]any
		}
	}
	do("GET", "/api/v1/audit?entity_id="+x.ID.String()+"&action=ticket.updated", tn.token, nil).into(&au)
	if !strings.Contains(fmt.Sprint(au.Data), "CC-7") {
		t.Fatalf("audit must carry custom values: %+v", au)
	}

	// ---- resolve gate: root_cause is required_to_resolve
	expectFieldErr(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token,
		map[string]any{"to": "resolved", "resolution": "restarted"}), "custom.root_cause")
	// supply it in the same call
	r = do("POST", "/api/v1/tickets/"+x.Number+"/transitions", tn.token,
		map[string]any{"to": "resolved", "resolution": "restarted", "custom": map[string]any{"root_cause": "bad deploy"}})
	expect(t, r, 200, "")
	r.into(&x)
	if x.Status != "resolved" || x.Custom["root_cause"] != "bad deploy" {
		t.Fatalf("%+v", x)
	}
	// a request has no root_cause field, so it resolves without one
	rq := tn.ticket(map[string]any{"kind": "request", "title": "q", "custom": map[string]any{"environment": "staging"}})
	expect(t, do("POST", "/api/v1/tickets/"+rq.Number+"/transitions", tn.token, map[string]any{"to": "resolved", "resolution": "done"}), 200, "")
}

func TestCustomFieldFiltering(t *testing.T) {
	tn := newTenant(t)
	tn.field(map[string]any{"key": "environment", "label": "Env", "type": "select", "options": []string{"production", "staging"}})
	tn.field(map[string]any{"key": "seats", "label": "Seats", "type": "number"})
	tn.field(map[string]any{"key": "regions", "label": "Regions", "type": "multiselect", "options": []string{"eu", "us"}})
	tn.field(map[string]any{"key": "secret", "label": "Secret", "type": "text", "agent_only": true})
	mk := func(env string, seats int, regions ...string) {
		tn.ticket(map[string]any{"title": "t", "custom": map[string]any{"environment": env, "seats": seats, "regions": regions}})
	}
	mk("production", 5, "eu")
	mk("production", 7, "eu", "us")
	mk("staging", 5, "us")
	count := func(q string) int {
		var l struct{ Data []tk }
		r := do("GET", "/api/v1/tickets?"+q, tn.token, nil)
		expect(t, r, 200, "")
		r.into(&l)
		return len(l.Data)
	}
	for q, want := range map[string]int{
		"cf.environment=production":               2,
		"cf.environment=staging":                  1,
		"cf.seats=5":                              2,
		"cf.environment=production&cf.seats=5":    1, // AND
		"cf.regions=us":                           2, // multiselect contains
		"cf.regions=eu&cf.environment=production": 2,
		"cf.environment=nowhere":                  0,
	} {
		if got := count(q); got != want {
			t.Errorf("%s: got %d want %d", q, got, want)
		}
	}
	expect(t, do("GET", "/api/v1/tickets?cf.nope=1", tn.token, nil), 400, "bad_request")
	expect(t, do("GET", "/api/v1/tickets?cf.seats=abc", tn.token, nil), 400, "bad_request")
}

func TestCustomFieldAgentOnlyAndRequesters(t *testing.T) {
	tn := newTenant(t)
	tn.field(map[string]any{"key": "cost_center", "label": "Cost center", "type": "text"})
	tn.field(map[string]any{"key": "legal_hold", "label": "Legal hold", "type": "text", "agent_only": true})
	tn.field(map[string]any{"key": "approver", "label": "Approver", "type": "text", "agent_only": true, "required": true})
	_, aliceTok := tn.newUser("requester", "alice")

	// Requesters never see agent-only definitions...
	var defs struct{ Data []struct{ Key string } }
	do("GET", "/api/v1/custom-fields", aliceTok, nil).into(&defs)
	if len(defs.Data) != 1 || defs.Data[0].Key != "cost_center" {
		t.Fatalf("requester sees: %+v", defs)
	}
	// ...cannot write them, and are not blocked by an agent-only *required* field.
	expectFieldErr(t, do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "x", "custom": map[string]any{"legal_hold": "y"}}), "custom.legal_hold")
	r := do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "laptop", "custom": map[string]any{"cost_center": "CC-1"}})
	expect(t, r, 201, "")
	var x ticketCF
	r.into(&x)

	// An agent sets the internal field; the requester must not see it anywhere.
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"legal_hold": "case 42", "approver": "bob"}}), 200, "")
	for _, path := range []string{"/api/v1/tickets/" + x.Number, "/api/v1/tickets"} {
		r := do("GET", path, aliceTok, nil)
		expect(t, r, 200, "")
		if strings.Contains(string(r.Body), "case 42") || strings.Contains(string(r.Body), "legal_hold") {
			t.Fatalf("agent-only value leaked on %s: %s", path, r.Body)
		}
	}
	// Agent still sees it, and filtering on it leaks nothing to requesters.
	r = do("GET", "/api/v1/tickets/"+x.Number, tn.token, nil)
	if !strings.Contains(string(r.Body), "case 42") {
		t.Fatal("agent should see the internal field")
	}
	expect(t, do("GET", "/api/v1/tickets?cf.legal_hold=case+42", aliceTok, nil), 400, "bad_request")
	// The requester cancelling their ticket must not wipe the hidden field.
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/transitions", aliceTok, map[string]any{"to": "cancelled"}), 200, "")
	r = do("GET", "/api/v1/tickets/"+x.Number, tn.token, nil)
	if !strings.Contains(string(r.Body), "case 42") {
		t.Fatalf("requester action destroyed agent-only data: %s", r.Body)
	}
}

func TestCustomFieldDefinitionManagement(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	body := map[string]any{"key": "cost_center", "label": "Cost center", "type": "text"}
	expect(t, do("POST", "/api/v1/custom-fields", agentTok, body), 403, "forbidden") // admin only
	id := tn.field(body)
	expect(t, do("POST", "/api/v1/custom-fields", tn.token, body), 409, "already_exists")

	bad := []map[string]any{
		{"key": "Bad-Key", "label": "x", "type": "text"},
		{"key": "a", "label": "x", "type": "blob"},
		{"key": "b", "label": "x", "type": "select"},                         // needs options
		{"key": "c", "label": "x", "type": "text", "options": []string{"a"}}, // options only for selects
		{"key": "d", "label": "x", "type": "select", "options": []string{"a", "a"}},
		{"key": "e", "label": "x", "type": "text", "kinds": []string{"bogus"}},
		{"key": "f", "label": "x", "type": "text", "ci_class": "app"},
		{"key": "g", "type": "text"}, // label required
	}
	for i, b := range bad {
		if r := do("POST", "/api/v1/custom-fields", tn.token, b); r.Status != 422 {
			t.Errorf("case %d: %d %s", i, r.Status, r.Body)
		}
	}
	// key/type are immutable; label etc. are editable.
	expect(t, do("PATCH", "/api/v1/custom-fields/"+id.String(), tn.token, map[string]any{"type": "number"}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/custom-fields/"+id.String(), tn.token, map[string]any{"label": "Cost centre"}), 200, "")

	// Retiring a field keeps stored data but blocks new writes.
	x := tn.ticket(map[string]any{"title": "t", "custom": map[string]any{"cost_center": "CC-1"}})
	expect(t, do("PATCH", "/api/v1/custom-fields/"+id.String(), tn.token, map[string]any{"active": false}), 200, "")
	expectFieldErr(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"custom": map[string]any{"cost_center": "CC-2"}}), "custom.cost_center")
	var got ticketCF
	do("GET", "/api/v1/tickets/"+x.Number, tn.token, nil).into(&got)
	if got.Custom["cost_center"] != "CC-1" {
		t.Fatalf("retired field's data must be preserved: %v", got.Custom)
	}
	// Deleting the definition is audited and also keeps the data.
	expect(t, do("DELETE", "/api/v1/custom-fields/"+id.String(), tn.token, nil), 204, "")
	do("GET", "/api/v1/tickets/"+x.Number, tn.token, nil).into(&got)
	if got.Custom["cost_center"] != "CC-1" {
		t.Fatal("delete must not destroy ticket data")
	}
	var au struct{ Data []struct{ Action string } }
	do("GET", "/api/v1/audit?entity_type=custom_field", tn.token, nil).into(&au)
	if len(au.Data) < 3 {
		t.Fatalf("definition changes must be audited: %+v", au)
	}
	// Strictness: with no definitions, free-form keys are rejected too.
	expectFieldErr(t, do("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "x", "custom": map[string]any{"anything": 1}}), "custom.anything")
}

func TestCustomFieldsAreTenantScoped(t *testing.T) {
	a, b := newTenant(t), newTenant(t)
	a.field(map[string]any{"key": "cost_center", "label": "CC", "type": "text"})
	expectFieldErr(t, do("POST", "/api/v1/tickets", b.token, map[string]any{"title": "x", "custom": map[string]any{"cost_center": "1"}}), "custom.cost_center")
	var d struct{ Data []any }
	do("GET", "/api/v1/custom-fields", b.token, nil).into(&d)
	if len(d.Data) != 0 {
		t.Fatal("B must not see A's definitions")
	}
	// A reference to another tenant's CMDB item is rejected.
	var ci struct{ ID uuid.UUID }
	a.must201("POST", "/api/v1/cis", a.token, map[string]any{"class": "application", "name": "a-app"}, &ci)
	b.field(map[string]any{"key": "app", "label": "App", "type": "ci"})
	expectFieldErr(t, do("POST", "/api/v1/tickets", b.token, map[string]any{"title": "x", "custom": map[string]any{"app": ci.ID}}), "custom.app")
}
