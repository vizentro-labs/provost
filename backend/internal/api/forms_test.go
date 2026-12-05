package api_test

import (
	"testing"

	"github.com/google/uuid"
)

func TestFormsAndDefaultServiceDesk(t *testing.T) {
	tn := newTenant(t)
	_, aliceTok := tn.newUser("requester", "alice")
	desk, network := tn.team("Service Desk"), tn.team("Network")
	tn.field(map[string]any{"key": "location", "label": "Office", "type": "select", "options": []string{"Oslo", "Lima"}, "kinds": []string{"incident"}})
	tn.field(map[string]any{"key": "runbook", "label": "Runbook", "type": "text", "agent_only": true, "kinds": []string{"incident"}})

	// A form cannot ask end users for an agent-only or unknown field, or for a field of another kind.
	for _, bad := range []map[string]any{
		{"name": "bad1", "kind": "incident", "slug": "bad1", "form_fields": []string{"runbook"}},
		{"name": "bad2", "kind": "incident", "slug": "bad2", "form_fields": []string{"nope"}},
		{"name": "bad3", "kind": "request", "slug": "bad3", "form_fields": []string{"location"}},
		{"name": "bad4", "kind": "incident", "slug": "Bad Slug"},
		{"name": "bad5", "kind": "incident", "slug": "bad5", "ask_title": false}, // no title anywhere
	} {
		if r := do("POST", "/api/v1/templates", tn.token, bad); r.Status != 422 {
			t.Errorf("%v -> %d %s", bad, r.Status, r.Body)
		}
	}

	var tpl struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/templates", tn.token, map[string]any{
		"name": "Wi-Fi is down", "kind": "incident", "slug": "wifi", "title": "Wi-Fi is down", "ask_title": false,
		"form_fields": []string{"location"}, "form_required": []string{"location"}, "team_id": network, "requester_visible": true, "impact": 2, "urgency": 2,
		"success_message": "The network team has it."}, &tpl)
	expect(t, do("POST", "/api/v1/templates", tn.token, map[string]any{"name": "dup", "kind": "incident", "slug": "wifi"}), 409, "")

	// Requesters can open the form by its slug and get the field definitions, without routing details.
	var f struct {
		Form struct {
			Slug   string
			TeamID *uuid.UUID `json:"team_id"`
		}
		Fields []struct{ Key string }
	}
	do("GET", "/api/v1/forms/wifi", aliceTok, nil).into(&f)
	if f.Form.Slug != "wifi" || f.Form.TeamID != nil || len(f.Fields) != 1 || f.Fields[0].Key != "location" {
		t.Fatalf("%+v", f)
	}
	expect(t, do("GET", "/api/v1/forms/nope", aliceTok, nil), 404, "")

	expect(t, do("POST", "/api/v1/tickets", aliceTok, map[string]any{"template_id": tpl.ID}), 422, "validation_failed") // location is required on this form
	// Submitting it routes to the form's team.
	var x richTicket
	do("POST", "/api/v1/tickets", aliceTok, map[string]any{"template_id": tpl.ID, "custom": map[string]any{"location": "Oslo"}}).into(&x)
	if x.Title != "Wi-Fi is down" || x.TeamID == nil || *x.TeamID != network {
		t.Fatalf("form routing: %+v", x)
	}

	// Nothing routes a plain ticket until a default desk is set; then it lands there.
	var y richTicket
	expect(t, do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "Printer jam"}), 201, "")
	do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "Printer jam"}).into(&y)
	if y.TeamID != nil {
		t.Fatalf("no default desk yet: %+v", y)
	}
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"default_team_id": uuid.New()}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"default_team_id": desk}), 200, "")
	do("POST", "/api/v1/tickets", aliceTok, map[string]any{"title": "Printer jam again"}).into(&y)
	if y.TeamID == nil || *y.TeamID != desk {
		t.Fatalf("default desk: %+v", y)
	}
	// An explicit route still wins over the default.
	do("POST", "/api/v1/tickets", aliceTok, map[string]any{"template_id": tpl.ID, "custom": map[string]any{"location": "Lima"}}).into(&x)
	if x.TeamID == nil || *x.TeamID != network {
		t.Fatalf("template beats default: %+v", x)
	}
}
