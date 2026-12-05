package fields

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func defs() []Def {
	cls := "application"
	all := Kinds
	return []Def{
		{Key: "cost_center", Type: "text", Active: true, Kinds: all},
		{Key: "environment", Type: "select", Options: []string{"prod", "staging", "dev"}, Required: true, Active: true, Kinds: all},
		{Key: "seats", Type: "number", Active: true, Kinds: all},
		{Key: "go_live", Type: "date", Active: true, Kinds: all},
		{Key: "urgent", Type: "boolean", Active: true, Kinds: all},
		{Key: "regions", Type: "multiselect", Options: []string{"eu", "us", "apac"}, Active: true, Kinds: all},
		{Key: "app", Type: "ci", CIClass: &cls, Active: true, Kinds: all},
		{Key: "root_cause", Type: "text", RequiredToResolve: true, Active: true, Kinds: []string{"incident", "problem"}},
		{Key: "internal_note", Type: "text", AgentOnly: true, Active: true, Kinds: all},
		{Key: "legacy", Type: "text", Active: false, Kinds: all},
	}
}

func merge(t *testing.T, kind string, agent, creating bool, existing, patch string) *Result {
	t.Helper()
	r, err := Merge(defs(), kind, agent, creating, json.RawMessage(existing), json.RawMessage(patch))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTypeValidation(t *testing.T) {
	bad := map[string]string{
		`{"cost_center": 5}`:         "custom.cost_center",
		`{"environment": "qa"}`:      "custom.environment",
		`{"seats": "many"}`:          "custom.seats",
		`{"go_live": "2026-13-40"}`:  "custom.go_live",
		`{"go_live": "tomorrow"}`:    "custom.go_live",
		`{"urgent": "yes"}`:          "custom.urgent",
		`{"regions": ["eu","mars"]}`: "custom.regions",
		`{"regions": "eu"}`:          "custom.regions",
		`{"app": "not-a-uuid"}`:      "custom.app",
		`{"nope": 1}`:                "custom.nope",
		`{"legacy": "x"}`:            "custom.legacy", // inactive == unknown for writes
		`{"root_cause": "x"}`:        "",              // valid for incident (checked below for request)
	}
	for in, key := range bad {
		r := merge(t, "incident", true, false, `{}`, in)
		if key == "" {
			if len(r.Errors) != 0 {
				t.Errorf("%s: unexpected %v", in, r.Errors)
			}
			continue
		}
		if r.Errors[key] == "" {
			t.Errorf("%s: want error on %s, got %v", in, key, r.Errors)
		}
	}
}

func TestNormalisation(t *testing.T) {
	r := merge(t, "incident", true, false, `{}`, `{"regions":["us","eu","us"],"seats":5,"go_live":"2026-03-01"}`)
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	var m map[string]any
	_ = json.Unmarshal(r.Merged, &m)
	rs := m["regions"].([]any)
	if len(rs) != 2 || rs[0] != "eu" || rs[1] != "us" {
		t.Fatalf("multiselect should be de-duplicated and sorted: %v", rs)
	}
}

func TestKindScoping(t *testing.T) {
	if r := merge(t, "request", true, false, `{}`, `{"root_cause":"x"}`); r.Errors["custom.root_cause"] == "" {
		t.Fatal("root_cause is not available for requests")
	}
	if r := merge(t, "problem", true, false, `{}`, `{"root_cause":"x"}`); len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
}

func TestRequiredOnCreate(t *testing.T) {
	r := merge(t, "incident", true, true, `{}`, `{}`)
	if r.Errors["custom.environment"] == "" {
		t.Fatalf("environment is required: %v", r.Errors)
	}
	if r.Errors["custom.root_cause"] != "" {
		t.Fatal("required_to_resolve fields are not required at creation")
	}
	if r := merge(t, "incident", true, true, `{}`, `{"environment":"prod"}`); len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
}

func TestMergeSemantics(t *testing.T) {
	ex := `{"environment":"prod","cost_center":"A1","seats":3}`
	r := merge(t, "incident", true, false, ex, `{"cost_center":"B2"}`)
	var m map[string]any
	_ = json.Unmarshal(r.Merged, &m)
	if m["cost_center"] != "B2" || m["environment"] != "prod" || m["seats"] != float64(3) {
		t.Fatalf("patch must only touch provided keys: %v", m)
	}
	if len(r.Changes) != 1 || r.Changes["custom.cost_center"].To == nil {
		t.Fatalf("changes: %+v", r.Changes)
	}
	// Unchanged value => no change recorded.
	if r := merge(t, "incident", true, false, ex, `{"cost_center":"A1"}`); len(r.Changes) != 0 {
		t.Fatalf("no-op must not record a change: %+v", r.Changes)
	}
	// null removes optional, refuses required.
	r = merge(t, "incident", true, false, ex, `{"cost_center":null}`)
	m = map[string]any{}
	_ = json.Unmarshal(r.Merged, &m)
	if _, ok := m["cost_center"]; ok || len(r.Errors) != 0 {
		t.Fatalf("null should remove: %v %v", m, r.Errors)
	}
	if r := merge(t, "incident", true, false, ex, `{"environment":null}`); r.Errors["custom.environment"] == "" {
		t.Fatal("cannot clear a required field")
	}
}

func TestResolveGate(t *testing.T) {
	miss := MissingToResolve(defs(), "incident", json.RawMessage(`{"environment":"prod"}`))
	if miss["custom.root_cause"] == "" || len(miss) != 1 {
		t.Fatalf("%v", miss)
	}
	if miss := MissingToResolve(defs(), "incident", json.RawMessage(`{"environment":"prod","root_cause":"bad deploy"}`)); len(miss) != 0 {
		t.Fatal(miss)
	}
	// Not applicable to requests.
	if miss := MissingToResolve(defs(), "request", json.RawMessage(`{"environment":"prod"}`)); len(miss) != 0 {
		t.Fatal(miss)
	}
	// A legacy ticket missing a now-required field must supply it to resolve.
	if miss := MissingToResolve(defs(), "request", json.RawMessage(`{}`)); miss["custom.environment"] == "" {
		t.Fatal("required fields also gate resolution")
	}
}

func TestAgentOnly(t *testing.T) {
	if r := merge(t, "incident", false, false, `{}`, `{"internal_note":"x"}`); r.Errors["custom.internal_note"] == "" {
		t.Fatal("requesters must not write agent-only fields")
	}
	out := StripAgentOnly(defs(), json.RawMessage(`{"internal_note":"secret","cost_center":"A1"}`))
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	if _, ok := m["internal_note"]; ok || m["cost_center"] != "A1" {
		t.Fatalf("strip: %v", m)
	}
	// Required agent-only fields are not demanded from requesters.
	d := defs()
	d[8].Required = true
	r, _ := Merge(d, "incident", false, true, nil, json.RawMessage(`{"environment":"dev"}`))
	if len(r.Errors) != 0 {
		t.Fatalf("%v", r.Errors)
	}
}

func TestFilterObject(t *testing.T) {
	o, err := FilterObject(defs(), true, map[string]string{"environment": "prod", "seats": "5", "urgent": "true", "regions": "eu"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(o, &m)
	if m["seats"] != float64(5) || m["urgent"] != true || m["regions"].([]any)[0] != "eu" {
		t.Fatalf("%v", m)
	}
	if _, err := FilterObject(defs(), true, map[string]string{"nope": "1"}); err == nil {
		t.Fatal("unknown field")
	}
	if _, err := FilterObject(defs(), false, map[string]string{"internal_note": "x"}); err == nil {
		t.Fatal("requesters must not filter on agent-only fields (would leak values)")
	}
	if _, err := FilterObject(defs(), true, map[string]string{"seats": "x"}); err == nil {
		t.Fatal("bad number")
	}
}

func TestRefsAreCollected(t *testing.T) {
	id := uuid.NewString()
	r := merge(t, "incident", true, false, `{}`, `{"app":"`+id+`"}`)
	if len(r.Refs) != 1 || r.Refs[0].Class != "application" || r.Refs[0].ID.String() != id {
		t.Fatalf("%+v", r.Refs)
	}
}
