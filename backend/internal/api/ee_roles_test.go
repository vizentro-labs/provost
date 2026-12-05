// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api_test

import (
	"testing"

	"github.com/google/uuid"
)

func TestCustomRoles(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	expect(t, do("POST", "/api/v1/roles", agentTok, map[string]any{"name": "x", "scopes": []string{"tickets:read"}}), 403, "forbidden")

	// ---- validation: custom roles can never carry admin-level scopes
	for _, bad := range [][]string{{"admin"}, {"scim"}, {"inbound"}, {}, {"nope"}} {
		expect(t, do("POST", "/api/v1/roles", tn.token, map[string]any{"name": "bad", "scopes": bad}), 422, "validation_failed")
	}
	expect(t, do("POST", "/api/v1/roles", tn.token, map[string]any{"name": "req", "base_role": "requester", "scopes": []string{"cmdb:read"}}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/roles", tn.token, map[string]any{"name": "x", "base_role": "admin", "scopes": []string{"tickets:read"}}), 422, "validation_failed")

	// ---- a read-only auditor: tickets and CMDB read, nothing else
	var role struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/roles", tn.token, map[string]any{"name": "Auditor", "description": "read only", "scopes": []string{"tickets:read", "cmdb:read"}}, &role)
	expect(t, do("POST", "/api/v1/roles", tn.token, map[string]any{"name": "Auditor", "scopes": []string{"tickets:read"}}), 409, "already_exists")

	audID, audTok := tn.newUser("agent", "audrey")
	expect(t, do("GET", "/api/v1/tickets", audTok, nil), 200, "") // full agent before the role is assigned
	expect(t, do("POST", "/api/v1/tickets", audTok, map[string]any{"title": "before"}), 201, "")

	expect(t, do("PATCH", "/api/v1/users/"+audID.String(), tn.token, map[string]any{"custom_role_id": role.ID, "role": "agent"}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/users/"+audID.String(), tn.token, map[string]any{"custom_role_id": uuid.NewString()}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/users/"+tn.admin.String(), tn.token, map[string]any{"custom_role_id": role.ID}), 409, "self_lockout")
	var u struct {
		Role         string
		CustomRoleID *uuid.UUID `json:"custom_role_id"`
	}
	r := do("PATCH", "/api/v1/users/"+audID.String(), tn.token, map[string]any{"custom_role_id": role.ID})
	expect(t, r, 200, "")
	r.into(&u)
	if u.Role != "agent" || u.CustomRoleID == nil || *u.CustomRoleID != role.ID {
		t.Fatalf("%+v", u)
	}
	// Takes effect immediately, including for tokens already issued.
	expect(t, do("GET", "/api/v1/tickets", audTok, nil), 200, "")
	expect(t, do("POST", "/api/v1/tickets", audTok, map[string]any{"title": "after"}), 403, "forbidden")
	expect(t, do("GET", "/api/v1/users", audTok, nil), 403, "forbidden")
	var me struct{ Scopes []string }
	do("GET", "/api/v1/me", audTok, nil).into(&me)
	if len(me.Scopes) != 2 {
		t.Fatalf("scopes %v", me.Scopes)
	}
	// New tokens for the user are bounded by the role as well.
	var nt struct{ Meta struct{ Scopes []string } }
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "t", "user_id": audID}, &nt)
	if len(nt.Meta.Scopes) != 2 {
		t.Fatalf("token scopes %v", nt.Meta.Scopes)
	}
	expect(t, do("POST", "/api/v1/tokens", audTok, map[string]any{"name": "greedy", "scopes": []string{"tickets:write"}}), 422, "validation_failed")

	// ---- editing the role applies to holders at once
	expect(t, do("PATCH", "/api/v1/roles/"+role.ID.String(), tn.token, map[string]any{"scopes": []string{"tickets:read", "tickets:write"}}), 200, "")
	expect(t, do("POST", "/api/v1/tickets", audTok, map[string]any{"title": "now allowed"}), 201, "")
	expect(t, do("PATCH", "/api/v1/roles/"+role.ID.String(), tn.token, map[string]any{"scopes": []string{"admin"}}), 422, "validation_failed")

	// ---- listing, in-use deletion, and going back to a built-in role
	var l struct {
		Data []struct {
			UserCount int `json:"user_count"`
		}
		BuiltIn []struct{ Name string } `json:"built_in"`
	}
	do("GET", "/api/v1/roles", tn.token, nil).into(&l)
	if len(l.Data) != 1 || l.Data[0].UserCount != 1 || len(l.BuiltIn) != 3 {
		t.Fatalf("%+v", l)
	}
	expect(t, do("DELETE", "/api/v1/roles/"+role.ID.String(), tn.token, nil), 409, "role_in_use")
	expect(t, do("PATCH", "/api/v1/users/"+audID.String(), tn.token, map[string]any{"role": "agent"}), 200, "")
	expect(t, do("GET", "/api/v1/users", audTok, nil), 200, "") // back to full agent
	expect(t, do("DELETE", "/api/v1/roles/"+role.ID.String(), tn.token, nil), 204, "")
	expect(t, do("GET", "/api/v1/roles/"+role.ID.String(), tn.token, nil), 404, "not_found")

	// ---- a requester-based custom role keeps requester visibility rules
	var rr struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/roles", tn.token, map[string]any{"name": "Portal user", "base_role": "requester", "scopes": []string{"tickets:read", "tickets:write", "kb:read"}}, &rr)
	pid, pTok := tn.newUser("agent", "pat")
	expect(t, do("PATCH", "/api/v1/users/"+pid.String(), tn.token, map[string]any{"custom_role_id": rr.ID}), 200, "")
	var pu struct{ Role string }
	do("GET", "/api/v1/users/"+pid.String(), tn.token, nil).into(&pu)
	if pu.Role != "requester" {
		t.Fatalf("base role not applied: %+v", pu)
	}
	var seen struct{ Data []struct{ ID uuid.UUID } }
	do("GET", "/api/v1/tickets", pTok, nil).into(&seen)
	if len(seen.Data) != 0 {
		t.Fatal("requester-based role must only see own tickets")
	}
}
