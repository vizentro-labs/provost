package api_test

import (
	"slices"
	"testing"
)

func TestFormLayout(t *testing.T) {
	tn := newTenant(t)
	_, reqTok := tn.newUser("requester", "rita")
	for _, f := range []map[string]any{
		{"key": "device", "label": "Device", "type": "select", "options": []string{"Laptop", "Phone"}},
		{"key": "number", "label": "Phone number", "type": "phone"},
		{"key": "mail", "label": "Other email", "type": "email"},
		{"key": "site", "label": "Web page", "type": "url"},
		{"key": "when_", "label": "When", "type": "time"},
		{"key": "story", "label": "Story", "type": "long_text"},
	} {
		f["kinds"] = []string{"request"}
		tn.must201("POST", "/api/v1/custom-fields", tn.token, f, nil)
	}
	layout := []map[string]any{
		{"type": "heading", "text": "About you"},
		{"type": "field", "key": "device", "display": "radio", "half": true},
		{"type": "field", "key": "number", "label": "Which number?", "show_if": map[string]any{"key": "device", "equals": "Phone"}},
		{"type": "divider"},
		{"type": "summary", "label": "What do you need?"},
		{"type": "field", "key": "mail"}, {"type": "field", "key": "site"}, {"type": "field", "key": "when_"}, {"type": "field", "key": "story"},
		{"type": "files"},
	}
	bad := func(l []map[string]any) {
		t.Helper()
		expect(t, do("POST", "/api/v1/templates", tn.token, map[string]any{"name": "bad", "kind": "request", "layout": l}), 422, "validation_failed")
	}
	bad([]map[string]any{{"type": "summary"}, {"type": "summary"}})
	bad([]map[string]any{{"type": "summary"}, {"type": "mystery"}})
	bad([]map[string]any{{"type": "summary"}, {"type": "text"}})
	bad([]map[string]any{{"type": "summary"}, {"type": "field", "key": "number", "show_if": map[string]any{"key": "nope", "equals": "x"}}})
	bad([]map[string]any{{"type": "summary"}, {"type": "field", "key": "ghost"}})

	var form struct {
		ID             string   `json:"id"`
		FormFields     []string `json:"form_fields"`
		AskTitle       bool     `json:"ask_title"`
		AskDescription bool     `json:"ask_description"`
		Layout         []map[string]any
	}
	tn.must201("POST", "/api/v1/templates", tn.token, map[string]any{
		"name": "Gear", "kind": "request", "slug": "gear", "requester_visible": true, "layout": layout, "form_required": []string{"number"},
	}, &form)
	if !slices.Equal(form.FormFields, []string{"device", "number", "mail", "site", "when_", "story"}) || !form.AskTitle || form.AskDescription || len(form.Layout) != len(layout) {
		t.Fatalf("%+v", form)
	}
	var seen struct {
		Form struct{ Layout []map[string]any }
	}
	do("GET", "/api/v1/forms/gear", reqTok, nil).into(&seen)
	if len(seen.Form.Layout) != len(layout) || seen.Form.Layout[4]["label"] != "What do you need?" {
		t.Fatalf("%+v", seen)
	}

	send := func(custom map[string]any) resp {
		return do("POST", "/api/v1/tickets", reqTok, map[string]any{"template_id": form.ID, "title": "x", "custom": custom})
	}
	// A required question that is hidden is not demanded; once shown, it is.
	if r := send(map[string]any{"device": "Laptop"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	expect(t, send(map[string]any{"device": "Phone"}), 422, "validation_failed")
	if r := send(map[string]any{"device": "Phone", "number": "+1 (555) 010-0100", "mail": "a@b.co", "site": "https://x.test/p", "when_": "09:30", "story": "long\ntext"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for k, v := range map[string]string{"mail": "nope", "site": "javascript:alert(1)", "when_": "25:00", "number": "abc"} {
		expect(t, send(map[string]any{"device": "Laptop", k: v}), 422, "validation_failed")
	}

	// A client that only sends a field list goes back to the standard order.
	r := do("PATCH", "/api/v1/templates/"+form.ID, tn.token, map[string]any{"form_fields": []string{"device"}, "form_required": []string{}})
	r.into(&form)
	if r.Status != 200 || len(form.Layout) != 0 || len(form.FormFields) != 1 {
		t.Fatalf("%d %+v", r.Status, form)
	}
}
