package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func csvDo(path, token, body string) resp {
	req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "text/csv")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}

func TestBulkImportAndImpact(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	_, reqTok := tn.newUser("requester", "rita")
	expect(t, do("POST", "/api/v1/tickets/import", reqTok, map[string]any{"items": []any{}}), 403, "forbidden")

	var team struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/teams", tn.token, map[string]any{"name": "Platform"}, &team)

	// ---- CIs: dry run writes nothing
	items := map[string]any{"items": []any{
		map[string]any{"class": "server", "name": "web-1", "owner_team": "Platform", "attributes": map[string]any{"os": "linux"}},
		map[string]any{"class": "server", "name": "db-1", "status": "bogus"},
		map[string]any{"class": "app", "name": "shop", "owner_team": "Nope"},
		map[string]any{"class": "app", "name": "api", "surprise": 1},
	}}
	var rep struct {
		DryRun                   bool `json:"dry_run"`
		Created, Updated, Failed int
		Rows                     []struct {
			Row           int
			Result, Error string
		}
	}
	r := do("POST", "/api/v1/cis/import?dry_run=true", agentTok, items)
	expect(t, r, 200, "")
	r.into(&rep)
	if !rep.DryRun || rep.Created != 1 || rep.Failed != 3 || rep.Rows[0].Result != "would_create" {
		t.Fatalf("%+v", rep)
	}
	var list struct{ Data []struct{ Name string } }
	do("GET", "/api/v1/cis", agentTok, nil).into(&list)
	if len(list.Data) != 0 {
		t.Fatal("dry run wrote data")
	}
	// real run, then rerun is an update (upsert)
	rep = struct {
		DryRun                   bool `json:"dry_run"`
		Created, Updated, Failed int
		Rows                     []struct {
			Row           int
			Result, Error string
		}
	}{}
	do("POST", "/api/v1/cis/import", agentTok, items).into(&rep)
	if rep.Created != 1 || rep.Failed != 3 {
		t.Fatalf("%+v", rep)
	}
	rep.Created, rep.Failed = 0, 0
	do("POST", "/api/v1/cis/import", agentTok, items).into(&rep)
	if rep.Created != 0 || rep.Updated != 1 {
		t.Fatalf("rerun %+v", rep)
	}
	// CSV
	r = csvDo("/api/v1/cis/import", agentTok, "class,name,status,attributes.rack\nserver,web-2,planned,r7\nserver,web-3,active,r8\n")
	expect(t, r, 200, "")
	rep.Created = 0
	r.into(&rep)
	if rep.Created != 2 {
		t.Fatalf("csv %+v", rep)
	}

	// ---- tickets
	tkr := csvDo("/api/v1/tickets/import?dry_run=1", agentTok, "title,kind,impact,urgency,team,labels\nPrinter down,incident,2,2,Platform,a;b\n,incident,1,1,,\n")
	expect(t, tkr, 200, "")
	tkr.into(&rep)
	if rep.Created != 1 || rep.Failed != 1 {
		t.Fatalf("tickets dry %+v", rep)
	}
	var tl struct{ Data []struct{ ID uuid.UUID } }
	do("GET", "/api/v1/tickets", agentTok, nil).into(&tl)
	if len(tl.Data) != 0 {
		t.Fatal("ticket dry run wrote")
	}
	rep.Created, rep.Failed = 0, 0
	do("POST", "/api/v1/tickets/import", agentTok, map[string]any{"items": []any{
		map[string]any{"title": "Imported", "requester_email": "nobody@example.com"},
		map[string]any{"title": "Imported ok", "team": "Platform"},
	}}).into(&rep)
	if rep.Created != 1 || rep.Failed != 1 {
		t.Fatalf("tickets %+v", rep)
	}
	// too many rows
	many := make([]any, 501)
	for i := range many {
		many[i] = map[string]any{"title": "x"}
	}
	expect(t, do("POST", "/api/v1/tickets/import", agentTok, map[string]any{"items": many}), 400, "")

	// ---- impact: web-1 <- shop depends on it
	var web, shop struct{ ID uuid.UUID }
	do("GET", "/api/v1/cis?class=server&q=web-1", agentTok, nil).into(&list)
	var cl struct {
		Data []struct {
			ID   uuid.UUID
			Name string
		}
	}
	do("GET", "/api/v1/cis?q=web-1", agentTok, nil).into(&cl)
	web.ID = cl.Data[0].ID
	tn.must201("POST", "/api/v1/cis", agentTok, map[string]any{"class": "app", "name": "shop2", "owner_team_id": team.ID}, &shop)
	expect(t, do("POST", "/api/v1/cis/"+shop.ID.String()+"/relationships", agentTok, map[string]any{"to_ci": web.ID, "type": "depends_on"}), 201, "")
	tn.ticket(map[string]any{"title": "shop slow", "ci_id": shop.ID})
	var imp struct {
		Affected    int `json:"affected_count"`
		OpenTickets int `json:"open_tickets"`
		Teams       []struct{ Name string }
	}
	do("GET", "/api/v1/cis/"+web.ID.String()+"/impact", agentTok, nil).into(&imp)
	if imp.Affected != 1 || imp.OpenTickets != 1 || len(imp.Teams) != 1 || imp.Teams[0].Name != "Platform" {
		t.Fatalf("impact %+v", imp)
	}
	tk := tn.ticket(map[string]any{"title": "web-1 down", "ci_id": web.ID})
	imp.Affected = 0
	do("GET", "/api/v1/tickets/"+tk.Number+"/impact", agentTok, nil).into(&imp)
	if imp.Affected != 1 {
		t.Fatalf("ticket impact %+v", imp)
	}
	plain := tn.ticket(map[string]any{"title": "no ci"})
	expect(t, do("GET", "/api/v1/tickets/"+plain.Number+"/impact", agentTok, nil), 409, "no_ci")
}
