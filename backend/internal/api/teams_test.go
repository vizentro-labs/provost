package api_test

import (
	"testing"

	"github.com/google/uuid"
)

func TestRenameTeam(t *testing.T) {
	tn := newTenant(t)
	net, _ := tn.team("Network"), tn.team("Hardware")
	_, agentTok := tn.newUser("agent", "ana")
	path := "/api/v1/teams/" + net.String()

	expect(t, do("PATCH", path, agentTok, map[string]any{"name": "Networking"}), 403, "forbidden")
	expect(t, do("PATCH", path, tn.token, map[string]any{"name": "  "}), 422, "validation_failed")
	expect(t, do("PATCH", path, tn.token, map[string]any{"name": "Hardware"}), 409, "already_exists")
	expect(t, do("PATCH", "/api/v1/teams/"+uuid.NewString(), tn.token, map[string]any{"name": "Other"}), 404, "not_found")
	expect(t, do("PATCH", path, tn.token, map[string]any{"name": " Networking "}), 200, "")

	var teams struct {
		Data []struct {
			ID   uuid.UUID
			Name string
		}
	}
	do("GET", "/api/v1/teams", tn.token, nil).into(&teams)
	for _, x := range teams.Data {
		if x.ID == net && x.Name != "Networking" {
			t.Fatalf("name after rename = %q", x.Name)
		}
	}
}
