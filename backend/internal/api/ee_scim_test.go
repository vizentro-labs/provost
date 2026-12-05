// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type scimU struct {
	ID          string `json:"id"`
	UserName    string `json:"userName"`
	DisplayName string `json:"displayName"`
	Active      bool   `json:"active"`
	ExternalID  string `json:"externalId"`
	Name        struct{ Formatted, GivenName, FamilyName string }
	Groups      []struct{ Value, Display string }
	Roles       []struct{ Value string }
	Status      string `json:"status"`
	ScimType    string `json:"scimType"`
}

type scimList struct {
	TotalResults int `json:"totalResults"`
	StartIndex   int `json:"startIndex"`
	Resources    []scimU
}

func (tn *tenant) scimToken() string {
	sa := tn.serviceAccount("service")
	pool.Exec(context.Background(), `UPDATE users SET role='admin' WHERE id=$1`, sa)
	var t struct{ Token string }
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "scim", "user_id": sa, "scopes": []string{"scim"}}, &t)
	return t.Token
}

func TestSCIM(t *testing.T) {
	tn := newTenant(t)
	sc := tn.scimToken()
	api := func(method, path string, body any) resp { return do(method, "/scim/v2"+path, sc, body) }

	// ---- who may call SCIM
	_, agentTok := tn.newUser("agent", "ann")
	expect(t, do("GET", "/scim/v2/Users", agentTok, nil), 403, "forbidden")
	expect(t, do("GET", "/scim/v2/Users", "", nil), 401, "unauthorized")
	expect(t, do("GET", "/api/v1/tickets", sc, nil), 403, "forbidden") // the SCIM token can do nothing else
	r := api("GET", "/ServiceProviderConfig", nil)
	expect(t, r, 200, "")
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/scim+json") || !strings.Contains(string(r.Body), `"patch":{"supported":true}`) {
		t.Fatalf("%s %s", ct, r.Body)
	}

	// ---- create (Okta-shaped)
	create := func(email, ext string) resp {
		return api("POST", "/Users", map[string]any{
			"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}, "userName": email, "externalId": ext,
			"name": map[string]any{"givenName": "Ada", "familyName": "Lovelace"}, "emails": []map[string]any{{"value": email, "primary": true, "type": "work"}},
			"active": true, "unknownVendorAttr": 1})
	}
	r = create("Ada@Corp.Test", "okta-1")
	expect(t, r, 201, "")
	var ada scimU
	r.into(&ada)
	if ada.UserName != "ada@corp.test" || ada.DisplayName != "Ada Lovelace" || !ada.Active || ada.ExternalID != "okta-1" || ada.Roles[0].Value != "requester" {
		t.Fatalf("%+v", ada)
	}
	var dup scimU
	r = create("ada@corp.test", "okta-1")
	expect(t, r, 409, "")
	r.into(&dup)
	if dup.ScimType != "uniqueness" || dup.Status != "409" {
		t.Fatalf("scim error shape: %+v", dup)
	}
	if r := api("POST", "/Users", map[string]any{"userName": "not-an-email"}); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A manually created user (no external id) is not silently adopted.
	tn.newUser("requester", "manual")
	if r := create("manual@x.test", "okta-m"); r.Status != 409 {
		t.Fatalf("%d", r.Status)
	}
	create("bob@corp.test", "okta-2")
	create("cy@corp.test", "okta-3")

	// ---- list / filter / paging; service accounts are invisible
	var l scimList
	api("GET", `/Users?filter=userName%20eq%20%22ADA@corp.test%22`, nil).into(&l)
	if l.TotalResults != 1 || l.Resources[0].ID != ada.ID {
		t.Fatalf("%+v", l)
	}
	api("GET", `/Users?filter=externalId%20eq%20%22okta-2%22`, nil).into(&l)
	if l.TotalResults != 1 || l.Resources[0].UserName != "bob@corp.test" {
		t.Fatalf("%+v", l)
	}
	if r := api("GET", `/Users?filter=userName%20co%20%22a%22`, nil); r.Status != 400 || !strings.Contains(string(r.Body), "invalidFilter") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	api("GET", "/Users?count=2&startIndex=2", nil).into(&l)
	if l.StartIndex != 2 || len(l.Resources) != 2 || l.TotalResults < 4 {
		t.Fatalf("paging: %+v", l)
	}
	saID := tn.serviceAccount("agent")
	expect(t, api("GET", "/Users/"+saID.String(), nil), 404, "")
	api("GET", `/Users?filter=id%20eq%20%22`+saID.String()+`%22`, nil).into(&l)
	if l.TotalResults != 0 {
		t.Fatal("service accounts must not be exposed through SCIM")
	}

	// ---- PATCH: Okta (pathless object) and Entra (path + string booleans) styles
	var tok struct{ Token string }
	adaUID := uuid.MustParse(ada.ID)
	tok.Token = tn.mintToken(adaUID, nil)
	expect(t, do("GET", "/api/v1/me", tok.Token, nil), 200, "")
	r = api("PATCH", "/Users/"+ada.ID, map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{{"op": "replace", "value": map[string]any{"active": false}}}})
	expect(t, r, 200, "")
	var u scimU
	r.into(&u)
	if u.Active {
		t.Fatal("not deactivated")
	}
	// Deprovisioning kills live tokens immediately: the access-after-removal gap SSO alone leaves.
	expect(t, do("GET", "/api/v1/me", tok.Token, nil), 401, "unauthorized")
	r = api("PATCH", "/Users/"+ada.ID, map[string]any{"Operations": []map[string]any{
		{"op": "Replace", "path": "active", "value": "True"},
		{"op": "Replace", "path": "name.givenName", "value": "Augusta"},
		{"op": "Add", "path": "roles", "value": []map[string]any{{"value": "agent"}}},
	}})
	expect(t, r, 200, "")
	u = scimU{}
	r.into(&u)
	if !u.Active || u.DisplayName != "Augusta Lovelace" || u.Roles[0].Value != "agent" {
		t.Fatalf("%+v", u)
	}
	if r := api("PATCH", "/Users/"+ada.ID, map[string]any{"Operations": []map[string]any{{"op": "move", "path": "x"}}}); r.Status != 400 {
		t.Fatalf("%d", r.Status)
	}
	// PUT replaces; unknown id is a SCIM 404.
	r = api("PUT", "/Users/"+ada.ID, map[string]any{"userName": "ada@corp.test", "displayName": "Ada L.", "active": true})
	expect(t, r, 200, "")
	r.into(&u)
	if u.DisplayName != "Ada L." || u.Roles[0].Value != "agent" { // roles untouched when not supplied
		t.Fatalf("%+v", u)
	}
	expect(t, api("GET", "/Users/"+uuid.NewString(), nil), 404, "")
	expect(t, api("PUT", "/Users/"+uuid.NewString(), map[string]any{"userName": "z@z.test"}), 404, "")

	// ---- DELETE deactivates (never destroys) and is reversible by re-provisioning
	bobTok := func() string {
		var b scimU
		api("GET", `/Users?filter=userName%20eq%20%22bob@corp.test%22`, nil).into(&l)
		b = l.Resources[0]
		return b.ID
	}()
	bt := tn.mintToken(uuid.MustParse(bobTok), nil)
	expect(t, api("DELETE", "/Users/"+bobTok, nil), 204, "")
	expect(t, do("GET", "/api/v1/me", bt, nil), 401, "unauthorized")
	r = api("GET", "/Users/"+bobTok, nil)
	expect(t, r, 200, "")
	r.into(&u)
	if u.Active {
		t.Fatal("delete must deactivate, not remove")
	}
	r = create("bob@corp.test", "okta-2")
	expect(t, r, 201, "")
	r.into(&u)
	if !u.Active || u.ID != bobTok {
		t.Fatalf("re-provisioning should reactivate the same account: %+v", u)
	}

	// ---- groups <-> teams
	type grp struct {
		ID          string
		DisplayName string `json:"displayName"`
		Members     []struct{ Value string }
	}
	r = api("POST", "/Groups", map[string]any{"displayName": "Network Ops", "externalId": "g-1", "members": []map[string]any{{"value": ada.ID}}})
	expect(t, r, 201, "")
	var g grp
	r.into(&g)
	if len(g.Members) != 1 {
		t.Fatalf("%+v", g)
	}
	expect(t, api("POST", "/Groups", map[string]any{"displayName": "Network Ops"}), 409, "")
	expect(t, api("POST", "/Groups", map[string]any{"displayName": "Bad", "members": []map[string]any{{"value": uuid.NewString()}}}), 400, "")
	// Okta: add members by path; Entra: remove by filter path; replace displayName.
	r = api("PATCH", "/Groups/"+g.ID, map[string]any{"Operations": []map[string]any{{"op": "add", "path": "members", "value": []map[string]any{{"value": bobTok}}}}})
	expect(t, r, 200, "")
	r.into(&g)
	if len(g.Members) != 2 {
		t.Fatalf("%+v", g)
	}
	r = api("PATCH", "/Groups/"+g.ID, map[string]any{"Operations": []map[string]any{
		{"op": "remove", "path": `members[value eq "` + ada.ID + `"]`},
		{"op": "replace", "path": "displayName", "value": "NOC"},
	}})
	expect(t, r, 200, "")
	g = grp{}
	r.into(&g)
	if len(g.Members) != 1 || g.Members[0].Value != bobTok || g.DisplayName != "NOC" {
		t.Fatalf("%+v", g)
	}
	r = api("PUT", "/Groups/"+g.ID, map[string]any{"displayName": "NOC", "members": []map[string]any{{"value": ada.ID}, {"value": bobTok}}})
	expect(t, r, 200, "")
	api("GET", `/Groups?filter=displayName%20eq%20%22NOC%22`, nil).into(&struct{ Resources []grp }{})
	api("GET", "/Users/"+ada.ID, nil).into(&u)
	if len(u.Groups) != 1 || u.Groups[0].Display != "NOC" {
		t.Fatalf("user.groups: %+v", u.Groups)
	}
	// The team is a normal team: usable for ticket routing and listings.
	var teams struct {
		Data []struct {
			Name        string
			MemberCount int `json:"member_count"`
		}
	}
	do("GET", "/api/v1/teams", tn.token, nil).into(&teams)
	if len(teams.Data) != 1 || teams.Data[0].Name != "NOC" || teams.Data[0].MemberCount != 2 {
		t.Fatalf("%+v", teams)
	}
	expect(t, api("DELETE", "/Groups/"+g.ID, nil), 204, "")
	expect(t, api("GET", "/Groups/"+g.ID, nil), 404, "")

	// ---- isolation & audit
	other := newTenant(t)
	osc := other.scimToken()
	var ol scimList
	do("GET", "/scim/v2/Users", osc, nil).into(&ol)
	for _, x := range ol.Resources {
		if strings.HasSuffix(x.UserName, "corp.test") {
			t.Fatalf("other workspace sees %s", x.UserName)
		}
	}
	expect(t, do("GET", "/scim/v2/Users/"+ada.ID, osc, nil), 404, "")
	var au struct{ Data []struct{ Action string } }
	do("GET", "/api/v1/audit?limit=200", tn.token, nil).into(&au)
	seen := map[string]bool{}
	for _, e := range au.Data {
		seen[e.Action] = true
	}
	for _, a := range []string{"scim.user.created", "scim.user.deactivated", "scim.user.reactivated", "scim.group.created", "scim.group.deleted"} {
		if !seen[a] {
			t.Errorf("audit missing %s", a)
		}
	}
	_ = http.StatusOK
}
