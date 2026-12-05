package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type points struct {
	Points []struct {
		Key   string
		Label string
		Value float64
	}
	Rows []struct{ Number, Title string }
}

func TestReportsFollowVisibility(t *testing.T) {
	tn := newTenant(t)
	net, hw := tn.team("Network"), tn.team("Hardware")
	ada, _ := tn.newUser("agent", "ada")
	// A support agent with no "tickets:all": sees only their teams' tickets.
	scoped := tn.mintToken(ada, []string{"tickets:read", "tickets:write", "reports:read", "reports:write", "teams:read"})
	expect(t, do("PUT", "/api/v1/teams/"+net.String()+"/members/"+ada.String(), tn.token, nil), 204, "")

	var mem struct{ Data []struct{ Email string } }
	do("GET", "/api/v1/teams/"+net.String()+"/members", tn.token, nil).into(&mem)
	if len(mem.Data) != 1 || mem.Data[0].Email != "ada@x.test" {
		t.Fatalf("members: %+v", mem)
	}
	tn.ticket(map[string]any{"title": "VPN down", "kind": "incident", "team_id": net})
	tn.ticket(map[string]any{"title": "VPN slow", "kind": "incident", "team_id": net})
	tn.ticket(map[string]any{"title": "Laptop dead", "kind": "incident", "team_id": hw})
	tn.ticket(map[string]any{"title": "Orphan"})

	run := func(tok string, q map[string]any) points {
		t.Helper()
		var p points
		r := do("POST", "/api/v1/reports/run", tok, q)
		expect(t, r, 200, "")
		r.into(&p)
		return p
	}
	total := func(p points) float64 {
		var n float64
		for _, x := range p.Points {
			n += x.Value
		}
		return n
	}
	if n := total(run(tn.token, map[string]any{})); n != 4 {
		t.Fatalf("admin sees all: %v", n)
	}
	if n := total(run(scoped, map[string]any{})); n != 2 {
		t.Fatalf("scoped agent sees own team only: %v", n)
	}
	// The same scope applies to the ticket list and to a direct fetch.
	var list struct{ Data []struct{ Title string } }
	do("GET", "/api/v1/tickets", scoped, nil).into(&list)
	if len(list.Data) != 2 {
		t.Fatalf("list: %+v", list)
	}
	var hwt tk
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "Hidden", "team_id": hw}, &hwt)
	expect(t, do("GET", "/api/v1/tickets/"+hwt.Number, scoped, nil), 404, "")
	// Grouping by team labels the groups; filtering applies.
	g := run(tn.token, map[string]any{"group_by": "team", "filters": []map[string]any{{"field": "kind", "op": "eq", "value": "incident"}}})
	if len(g.Points) != 3 || g.Points[2].Label != "No team" || g.Points[0].Value != 2 {
		t.Fatalf("group: %+v", g)
	}
	// not_in keeps tickets with no value (no team), and in matches only the listed ones.
	if n := total(run(tn.token, map[string]any{"filters": []map[string]any{{"field": "team_id", "op": "not_in", "value": []string{net.String()}}}})); n != 3 {
		t.Fatalf("not_in: %v", n)
	}
	if n := total(run(tn.token, map[string]any{"filters": []map[string]any{{"field": "priority", "op": "in", "value": []int{1, 2, 3, 4}}}})); n != 5 {
		t.Fatalf("in: %v", n)
	}
	rows := run(scoped, map[string]any{"mode": "rows", "sort": "oldest", "limit": 1})
	if len(rows.Rows) != 1 || rows.Rows[0].Title != "VPN down" {
		t.Fatalf("rows: %+v", rows)
	}

	// Nothing outside the whitelist gets through.
	for _, bad := range []map[string]any{
		{"filters": []map[string]any{{"field": "title; drop table tickets", "op": "eq", "value": "x"}}},
		{"filters": []map[string]any{{"field": "status", "op": "eq", "value": "bogus"}}},
		{"filters": []map[string]any{{"field": "kind", "op": "contains", "value": "x"}}},
		{"group_by": "id"},
		{"metric": "sum"},
		{"limit": 9999},
	} {
		if r := do("POST", "/api/v1/reports/run", tn.token, bad); r.Status != 422 && r.Status != 400 {
			t.Errorf("%v -> %d %s", bad, r.Status, r.Body)
		}
	}
	// Requesters have no reports at all.
	_, reqTok := tn.newUser("requester", "rita")
	expect(t, do("POST", "/api/v1/reports/run", reqTok, map[string]any{}), 403, "")
}

func TestSavedViewsAndDashboards(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	ada, adaTok := tn.newUser("agent", "ada")
	bob, bobTok := tn.newUser("agent", "bob")
	expect(t, do("PUT", "/api/v1/teams/"+net.String()+"/members/"+ada.String(), tn.token, nil), 204, "")

	q := map[string]any{"filters": []map[string]any{{"field": "status", "op": "in", "value": []string{"new", "open"}}, {"field": "assignee_id", "op": "eq", "value": "me"}}}
	var v struct {
		ID    uuid.UUID
		Mine  bool
		Query json.RawMessage
	}
	tn.must201("POST", "/api/v1/views", adaTok, map[string]any{"name": "My open work", "query": q}, &v)
	if !v.Mine {
		t.Fatal("owner flag")
	}
	var list struct{ Data []struct{ Name string } }
	do("GET", "/api/v1/views", bobTok, nil).into(&list)
	if len(list.Data) != 0 {
		t.Fatalf("private view leaked: %+v", list)
	}
	expect(t, do("GET", "/api/v1/views/"+v.ID.String(), bobTok, nil), 404, "")
	// Sharing: bob is not in Network; workspace-wide sharing is admin-only.
	expect(t, do("PATCH", "/api/v1/views/"+v.ID.String(), adaTok, map[string]any{"visibility": "workspace"}), 403, "")
	expect(t, do("PATCH", "/api/v1/views/"+v.ID.String(), adaTok, map[string]any{"visibility": "team", "team_id": net}), 200, "")
	expect(t, do("GET", "/api/v1/views/"+v.ID.String(), bobTok, nil), 404, "") // still not on the team
	expect(t, do("PUT", "/api/v1/teams/"+net.String()+"/members/"+bob.String(), tn.token, nil), 204, "")
	expect(t, do("GET", "/api/v1/views/"+v.ID.String(), bobTok, nil), 200, "")
	expect(t, do("PATCH", "/api/v1/views/"+v.ID.String(), bobTok, map[string]any{"name": "mine now"}), 403, "")
	expect(t, do("POST", "/api/v1/views", adaTok, map[string]any{"name": "bad", "query": map[string]any{"group_by": "nope"}}), 422, "")

	// Dashboards validate their widgets and can be a landing page.
	widgets := []map[string]any{
		{"id": "a", "type": "stat", "title": "Open", "span": 1, "query": map[string]any{"filters": []map[string]any{{"field": "status", "op": "not_in", "value": []string{"closed", "cancelled"}}}}},
		{"id": "b", "type": "line", "title": "Created per day", "span": 2, "query": map[string]any{"group_by": "created_day", "days": 30}},
	}
	var d struct {
		ID      uuid.UUID
		Version int
	}
	tn.must201("POST", "/api/v1/dashboards", adaTok, map[string]any{"name": "Network desk", "widgets": widgets}, &d)
	bad := []map[string]any{{"id": "a", "type": "line", "title": "x", "query": map[string]any{"group_by": "status"}}}
	expect(t, do("PATCH", "/api/v1/dashboards/"+d.ID.String(), adaTok, map[string]any{"widgets": bad}), 422, "")
	expect(t, do("PUT", "/api/v1/me/home-dashboard", adaTok, map[string]any{"dashboard_id": d.ID}), 200, "")
	var dl struct {
		HomeID *uuid.UUID `json:"home_id"`
	}
	do("GET", "/api/v1/dashboards", adaTok, nil).into(&dl)
	if dl.HomeID == nil || *dl.HomeID != d.ID {
		t.Fatalf("home: %+v", dl)
	}
	expect(t, do("PUT", "/api/v1/me/home-dashboard", bobTok, map[string]any{"dashboard_id": uuid.New()}), 404, "")
	expect(t, do("DELETE", "/api/v1/dashboards/"+d.ID.String(), bobTok, nil), 404, "") // private to ada
	expect(t, do("DELETE", "/api/v1/dashboards/"+d.ID.String(), adaTok, nil), 204, "")
}

func TestAdminOverview(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	_, agentTok := tn.newUser("agent", "ada")
	tn.ticket(map[string]any{"title": "VPN down", "team_id": net})
	tn.ticket(map[string]any{"title": "Orphan"})
	expect(t, do("GET", "/api/v1/admin/overview", agentTok, nil), 403, "")
	var o struct {
		Server struct {
			UptimeSeconds int64 `json:"uptime_seconds"`
		}
		Tickets struct {
			Open        int64
			WithoutTeam int64 `json:"without_team"`
		}
		People struct{ Humans int64 }
		Teams  []struct {
			Name        string
			OpenTickets int64 `json:"open_tickets"`
		}
	}
	r := do("GET", "/api/v1/admin/overview", tn.token, nil)
	expect(t, r, 200, "")
	r.into(&o)
	if o.Tickets.Open != 2 || o.Tickets.WithoutTeam != 1 || o.People.Humans < 2 || len(o.Teams) != 1 || o.Teams[0].OpenTickets != 1 {
		t.Fatalf("%+v", o)
	}
}

func TestRequesterTimelineIsLimited(t *testing.T) {
	tn := newTenant(t)
	_, rita := tn.newUser("requester", "rita")
	var x tk
	tn.must201("POST", "/api/v1/tickets", rita, map[string]any{"title": "Laptop slow"}, &x)
	team := tn.team("Hardware")
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"team_id": team}, "If-Match", `"1"`), 200, "")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "Looking now"}), 201, "")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "secret note", "internal": true}), 201, "")
	var tl struct {
		Data []struct {
			Type    string
			ActorID *uuid.UUID `json:"actor_id"`
			Data    map[string]any
		}
	}
	r := do("GET", "/api/v1/tickets/"+x.Number+"/timeline", rita, nil)
	expect(t, r, 200, "")
	r.into(&tl)
	var types []string
	for _, e := range tl.Data {
		types = append(types, e.Type)
		if e.Type == "ticket.created" && len(e.Data) != 0 {
			t.Fatalf("created leaks data: %v", e.Data)
		}
		if e.Type == "ticket.commented" && (e.ActorID != nil || e.Data["body"] != "Looking now") {
			t.Fatalf("comment: %+v", e)
		}
	}
	if len(types) != 2 || types[0] != "ticket.created" || types[1] != "ticket.commented" {
		t.Fatalf("requester sees only milestones: %v", types)
	}
}

func TestPresence(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	ada, adaTok := tn.newUser("agent", "ada")
	_, bobTok := tn.newUser("agent", "bob")
	// Cam sees only tickets of their own teams, and is not in Network.
	cam, _ := tn.newUser("agent", "cam")
	camTok := tn.mintToken(cam, []string{"tickets:read", "tickets:write", "teams:read"})
	_, rita := tn.newUser("requester", "rita")
	_ = ada
	var x tk
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "VPN down", "team_id": net}, &x)
	path := "/api/v1/tickets/" + x.Number + "/presence"
	var out struct {
		Data   []struct{ Name string }
		Marker string
	}
	beat := func(tok string) {
		out.Data, out.Marker = nil, ""
		r := do("POST", path, tok, nil)
		expect(t, r, 200, "")
		r.into(&out)
	}
	beat(adaTok)
	if len(out.Data) != 0 || out.Marker == "" {
		t.Fatalf("alone: %+v", out)
	}
	beat(bobTok)
	if len(out.Data) != 1 || out.Data[0].Name != "ada" {
		t.Fatalf("bob sees ada: %+v", out)
	}
	m := out.Marker
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", adaTok, map[string]any{"body": "on it"}), 201, "")
	beat(bobTok)
	if out.Marker == m {
		t.Fatal("marker should change when the conversation does")
	}
	// Requesters take no part; staff outside the ticket's visibility get a 404.
	rr := do("POST", "/api/v1/tickets/"+x.Number+"/presence", rita, nil)
	expect(t, rr, 200, "")
	expect(t, do("POST", path, camTok, nil), 404, "")
	expect(t, do("DELETE", path, adaTok, nil), 204, "")
	beat(bobTok)
	if len(out.Data) != 0 {
		t.Fatalf("ada left: %+v", out)
	}
	// A stale heartbeat no longer counts.
	beat(adaTok)
	pool.Exec(context.Background(), `UPDATE ticket_viewers SET last_seen = now() - interval '2 minutes' WHERE user_id = $1`, ada)
	beat(bobTok)
	if len(out.Data) != 0 {
		t.Fatalf("stale: %+v", out)
	}
}

func TestQueueViews(t *testing.T) {
	tn := newTenant(t)
	mk := func(title string, prio int) tk {
		var x tk
		tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": title, "impact": prio, "urgency": prio}, &x)
		return x
	}
	hot, warm, cold := mk("hot", 1), mk("warm", 2), mk("cold", 3)
	timer := func(x tk, due string, extra string) {
		var id string
		if err := pool.QueryRow(context.Background(), `SELECT id::text FROM tickets WHERE id = $1 AND workspace_id = $2`, x.ID, tn.ws).Scan(&id); err != nil {
			t.Fatal(err)
		}
		_, err := pool.Exec(context.Background(), `INSERT INTO ticket_sla_timers (id, workspace_id, ticket_id, metric, started_at, due_at`+extra+`)
			VALUES (gen_random_uuid(), $1, $2::uuid, 'resolution', now(), now() + interval '`+due+`'`+map[bool]string{true: ", now()", false: ""}[extra != ""]+`)`, tn.ws, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	timer(warm, "30 minutes", "")
	timer(cold, "3 hours", "")
	timer(hot, "-1 hour", ", breached_at") // already breached
	type rowsOut struct {
		Rows []struct {
			Title    string
			SLAState string `json:"sla_state"`
		}
	}
	run := func(q map[string]any) rowsOut {
		t.Helper()
		q["mode"] = "rows"
		var o rowsOut
		r := do("POST", "/api/v1/reports/run", tn.token, q)
		expect(t, r, 200, "")
		r.into(&o)
		return o
	}
	titles := func(o rowsOut) string {
		s := ""
		for _, r := range o.Rows {
			s += r.Title + ","
		}
		return s
	}
	if got := titles(run(map[string]any{"sort": "urgent"})); got != "hot,warm,cold," {
		t.Fatalf("urgent: %s", got)
	}
	if got := titles(run(map[string]any{"sort": "sla"})); got != "hot,warm,cold," {
		t.Fatalf("sla order (most overdue first): %s", got)
	}
	if got := titles(run(map[string]any{"filters": []map[string]any{{"field": "sla", "op": "in", "value": []string{"breached"}}}})); got != "hot," {
		t.Fatalf("breached: %s", got)
	}
	if got := titles(run(map[string]any{"filters": []map[string]any{{"field": "sla", "op": "in", "value": []string{"due_1h"}}}})); got != "warm," {
		t.Fatalf("due in 1h: %s", got)
	}
	if got := titles(run(map[string]any{"filters": []map[string]any{{"field": "sla", "op": "in", "value": []string{"due_4h"}}}})); got != "cold,warm," && got != "warm,cold," {
		t.Fatalf("due in 4h: %s", got)
	}
	o := run(map[string]any{"sort": "urgent", "limit": 1, "offset": 1})
	if len(o.Rows) != 1 || o.Rows[0].Title != "warm" || o.Rows[0].SLAState != "running" {
		t.Fatalf("paging: %+v", o)
	}
	// Closed lists: unknown columns, sorts, SLA conditions and over-long column lists are refused.
	bad := func(q map[string]any) {
		t.Helper()
		q["mode"] = "rows"
		expect(t, do("POST", "/api/v1/reports/run", tn.token, q), 422, "validation_failed")
	}
	bad(map[string]any{"columns": []string{"title", "password_hash"}})
	bad(map[string]any{"columns": []string{"number", "title", "kind", "priority", "status", "team", "assignee", "sla", "category"}})
	bad(map[string]any{"sort": "random()"})
	bad(map[string]any{"filters": []map[string]any{{"field": "sla", "op": "in", "value": []string{"1=1) OR (1=1"}}}})
	bad(map[string]any{"filters": []map[string]any{{"field": "sla", "op": "gte", "value": "2020-01-01"}}})
	// Views keep their columns and are capped per person.
	var v struct{ ID string }
	r := do("POST", "/api/v1/views", tn.token, map[string]any{"name": "Mine", "query": map[string]any{"sort": "urgent", "columns": []string{"number", "title", "sla"}}})
	expect(t, r, 201, "")
	r.into(&v)
	for i := 1; i < 50; i++ {
		expect(t, do("POST", "/api/v1/views", tn.token, map[string]any{"name": fmt.Sprint("v", i), "query": map[string]any{}}), 201, "")
	}
	expect(t, do("POST", "/api/v1/views", tn.token, map[string]any{"name": "one too many", "query": map[string]any{}}), 422, "limit_reached")
}

func TestBulkActions(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	ada, _ := tn.newUser("agent", "ada")
	// Cam sees only tickets of their teams (none here), so bulk must not touch anything else.
	cam, _ := tn.newUser("agent", "cam")
	camTok := tn.mintToken(cam, []string{"tickets:read", "tickets:write", "teams:read"})
	_, rita := tn.newUser("requester", "rita")
	var a, b, c tk
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "one", "team_id": net}, &a)
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "two", "team_id": net}, &b)
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "three"}, &c)
	type out struct {
		Data []struct {
			Ref   string
			OK    bool
			Error string
		}
		Succeeded, Failed int
	}
	post := func(tok string, body map[string]any, status int) out {
		t.Helper()
		var o out
		r := do("POST", "/api/v1/tickets/bulk", tok, body)
		expect(t, r, status, "")
		r.into(&o)
		return o
	}
	// Assign two tickets at once; an unknown one fails alone.
	o := post(tn.token, map[string]any{"refs": []string{a.Number, b.Number, "INC-999999"}, "action": "assign", "assignee_id": ada}, 200)
	if o.Succeeded != 2 || o.Failed != 1 || o.Data[2].OK {
		t.Fatalf("assign: %+v", o)
	}
	var got struct {
		AssigneeID string `json:"assignee_id"`
	}
	do("GET", "/api/v1/tickets/"+a.Number, tn.token, nil).into(&got)
	if got.AssigneeID != ada.String() {
		t.Fatalf("not assigned: %+v", got)
	}
	// Priority, status, team and notes go through the normal rules.
	post(tn.token, map[string]any{"refs": []string{a.Number, b.Number}, "action": "priority", "priority": 1}, 200)
	var pr struct{ Priority int }
	do("GET", "/api/v1/tickets/"+b.Number, tn.token, nil).into(&pr)
	if pr.Priority != 1 {
		t.Fatalf("priority: %+v", pr)
	}
	o = post(tn.token, map[string]any{"refs": []string{a.Number}, "action": "status", "to": "closed"}, 200) // new -> closed is not allowed
	if o.Failed != 1 {
		t.Fatalf("an illegal move must fail on its own: %+v", o)
	}
	o = post(tn.token, map[string]any{"refs": []string{a.Number, b.Number}, "action": "status", "to": "open"}, 200)
	if o.Succeeded != 2 {
		t.Fatalf("status: %+v", o)
	}
	o = post(tn.token, map[string]any{"refs": []string{a.Number, b.Number}, "action": "note", "body": "looking", "internal": true}, 200)
	if o.Succeeded != 2 {
		t.Fatalf("note: %+v", o)
	}
	post(tn.token, map[string]any{"refs": []string{a.Number}, "action": "unassign"}, 200)
	// Not your tickets: nothing happens, and requesters cannot use it at all.
	o = post(camTok, map[string]any{"refs": []string{a.Number, c.Number}, "action": "note", "body": "hi"}, 200)
	if o.Succeeded != 0 {
		t.Fatalf("out-of-scope tickets must not change: %+v", o)
	}
	expect(t, do("POST", "/api/v1/tickets/bulk", rita, map[string]any{"refs": []string{a.Number}, "action": "note", "body": "x"}), 403, "")
	// Closed lists and limits.
	expect(t, do("POST", "/api/v1/tickets/bulk", tn.token, map[string]any{"refs": []string{a.Number}, "action": "delete"}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/tickets/bulk", tn.token, map[string]any{"refs": []string{}, "action": "note", "body": "x"}), 422, "validation_failed")
	many := make([]string, 101)
	for i := range many {
		many[i] = a.Number
	}
	expect(t, do("POST", "/api/v1/tickets/bulk", tn.token, map[string]any{"refs": many, "action": "note", "body": "x"}), 422, "validation_failed")
}

func TestMergeAndLinks(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	_, rob := tn.newUser("requester", "rob")
	cam, _ := tn.newUser("agent", "cam")
	camTok := tn.mintToken(cam, []string{"tickets:read", "tickets:write", "teams:read"}) // sees only their teams' tickets (none)
	expect(t, do("PUT", "/api/v1/teams/"+net.String()+"/members/"+cam.String(), tn.token, nil), 204, "")
	var keep, dup, other tk
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "VPN down", "description": "cannot connect", "team_id": net}, &keep)
	do("POST", "/api/v1/tickets", rob, map[string]any{"title": "VPN broken for me too", "description": "same here"}).into(&dup)
	tn.must201("POST", "/api/v1/tickets", tn.token, map[string]any{"title": "Printer"}, &other)

	// Links show on both tickets, with titles and which way they point.
	expect(t, do("POST", "/api/v1/tickets/"+keep.Number+"/links", tn.token, map[string]any{"ticket": other.Number, "type": "related"}), 204, "")
	var ls struct {
		Data []struct {
			Number, Title, Type, Direction string
		}
	}
	do("GET", "/api/v1/tickets/"+other.Number+"/links", tn.token, nil).into(&ls)
	if len(ls.Data) != 1 || ls.Data[0].Number != keep.Number || ls.Data[0].Direction != "in" || ls.Data[0].Title != "VPN down" {
		t.Fatalf("incoming link: %+v", ls)
	}
	// Cam only sees the Network ticket, so the unrelated one is left out of their list.
	ls.Data = nil
	do("GET", "/api/v1/tickets/"+keep.Number+"/links", camTok, nil).into(&ls)
	if len(ls.Data) != 0 {
		t.Fatalf("a ticket cam cannot see leaked through links: %+v", ls)
	}

	// Merge: the duplicate is linked, cancelled and tells its requester where to look; the survivor gets a note.
	expect(t, do("POST", "/api/v1/tickets/"+dup.Number+"/merge", rob, map[string]any{"into": keep.Number}), 403, "")
	expect(t, do("POST", "/api/v1/tickets/"+dup.Number+"/merge", tn.token, map[string]any{"into": dup.Number}), 422, "validation_failed")
	r := do("POST", "/api/v1/tickets/"+dup.Number+"/merge", tn.token, map[string]any{"into": keep.Number})
	expect(t, r, 200, "")
	var got struct{ Status string }
	do("GET", "/api/v1/tickets/"+dup.Number, tn.token, nil).into(&got)
	if got.Status != "cancelled" {
		t.Fatalf("duplicate should be cancelled: %+v", got)
	}
	var cs struct {
		Data []struct {
			Body     string
			Internal bool
		}
	}
	do("GET", "/api/v1/tickets/"+dup.Number+"/comments", rob, nil).into(&cs)
	if len(cs.Data) != 1 || !strings.Contains(cs.Data[0].Body, keep.Number) {
		t.Fatalf("requester should be told where it went: %+v", cs)
	}
	cs.Data = nil
	do("GET", "/api/v1/tickets/"+keep.Number+"/comments", tn.token, nil).into(&cs)
	if len(cs.Data) != 1 || !cs.Data[0].Internal || !strings.Contains(cs.Data[0].Body, "same here") {
		t.Fatalf("survivor should carry an internal note: %+v", cs)
	}
	// It cannot be merged twice, nor into a closed ticket.
	expect(t, do("POST", "/api/v1/tickets/"+dup.Number+"/merge", tn.token, map[string]any{"into": keep.Number}), 409, "")
	expect(t, do("POST", "/api/v1/tickets/"+other.Number+"/merge", tn.token, map[string]any{"into": dup.Number}), 409, "ticket_closed")
}

func TestCannedReplies(t *testing.T) {
	tn := newTenant(t)
	net := tn.team("Network")
	ada, adaTok := tn.newUser("agent", "ada")
	_, bobTok := tn.newUser("agent", "bob")
	_, rob := tn.newUser("requester", "rob")
	expect(t, do("PUT", "/api/v1/teams/"+net.String()+"/members/"+ada.String(), tn.token, nil), 204, "")
	var mine, shared struct{ ID string }
	r := do("POST", "/api/v1/replies", adaTok, map[string]any{"name": "Ask for logs", "body": "Could you send the log file?"})
	expect(t, r, 201, "")
	r.into(&mine)
	r = do("POST", "/api/v1/replies", adaTok, map[string]any{"name": "Network hello", "body": "Hi {{requester.name}}", "visibility": "team", "team_id": net})
	expect(t, r, 201, "")
	r.into(&shared)
	// Everyone on the workspace is admin-only; people can only share with their own team.
	expect(t, do("POST", "/api/v1/replies", adaTok, map[string]any{"name": "x", "body": "y", "visibility": "workspace"}), 403, "")
	expect(t, do("POST", "/api/v1/replies", bobTok, map[string]any{"name": "x", "body": "y", "visibility": "team", "team_id": net}), 403, "")
	expect(t, do("POST", "/api/v1/replies", adaTok, map[string]any{"name": "", "body": "y"}), 422, "validation_failed")
	var l struct{ Data []struct{ Name string } }
	do("GET", "/api/v1/replies", bobTok, nil).into(&l)
	if len(l.Data) != 0 {
		t.Fatalf("bob sees someone else's private/team replies: %+v", l)
	}
	do("GET", "/api/v1/replies", adaTok, nil).into(&l)
	if len(l.Data) != 2 {
		t.Fatalf("ada: %+v", l)
	}
	expect(t, do("GET", "/api/v1/replies", rob, nil), 403, "")
	expect(t, do("DELETE", "/api/v1/replies/"+mine.ID, bobTok, nil), 403, "")
	expect(t, do("PATCH", "/api/v1/replies/"+mine.ID, adaTok, map[string]any{"body": "Please attach the log"}), 200, "")
	expect(t, do("DELETE", "/api/v1/replies/"+mine.ID, adaTok, nil), 204, "")
	for i := 0; i < 49; i++ {
		expect(t, do("POST", "/api/v1/replies", bobTok, map[string]any{"name": fmt.Sprint("r", i), "body": "b"}), 201, "")
	}
	expect(t, do("POST", "/api/v1/replies", bobTok, map[string]any{"name": "one more", "body": "b"}), 201, "")
	expect(t, do("POST", "/api/v1/replies", bobTok, map[string]any{"name": "too many", "body": "b"}), 422, "limit_reached")
}

func TestTeamLeads(t *testing.T) {
	tn := newTenant(t)
	net, hw := tn.team("Network"), tn.team("Hardware")
	lee, leeTok := tn.newUser("agent", "lee")
	sam, _ := tn.newUser("agent", "sam")
	_, bobTok := tn.newUser("agent", "bob")
	rita, _ := tn.newUser("requester", "rita")
	put := func(tok string, team, user fmt.Stringer, body any) resp {
		return do("PUT", "/api/v1/teams/"+team.String()+"/members/"+user.String(), tok, body)
	}
	// Only an admin appoints leads.
	expect(t, put(tn.token, net, lee, map[string]any{"lead": true}), 204, "")
	expect(t, put(leeTok, net, sam, map[string]any{"lead": true}), 403, "")
	// A lead manages their own team's roster, and nobody else's.
	expect(t, put(leeTok, net, sam, nil), 204, "")
	expect(t, put(leeTok, hw, sam, nil), 403, "")
	expect(t, put(bobTok, net, sam, nil), 403, "")
	expect(t, put(leeTok, net, rita, nil), 422, "validation_failed") // staff only
	// Re-adding someone must not drop their lead flag.
	expect(t, put(leeTok, net, lee, nil), 204, "")
	var mem struct {
		Data []struct {
			Name string
			Lead bool
		}
	}
	do("GET", "/api/v1/teams/"+net.String()+"/members", tn.token, nil).into(&mem)
	leads := 0
	for _, m := range mem.Data {
		if m.Lead {
			leads++
		}
	}
	if len(mem.Data) != 2 || leads != 1 {
		t.Fatalf("roster: %+v", mem)
	}
	// /me tells the console which teams someone belongs to and leads.
	var me struct {
		Teams []struct {
			Name string
			Lead bool
		}
	}
	do("GET", "/api/v1/me", leeTok, nil).into(&me)
	if len(me.Teams) != 1 || me.Teams[0].Name != "Network" || !me.Teams[0].Lead {
		t.Fatalf("me.teams: %+v", me)
	}
	expect(t, do("DELETE", "/api/v1/teams/"+net.String()+"/members/"+sam.String(), leeTok, nil), 204, "")
	expect(t, do("DELETE", "/api/v1/teams/"+net.String()+"/members/"+lee.String(), bobTok, nil), 403, "")
	// An admin can take the flag away.
	expect(t, put(tn.token, net, lee, map[string]any{"lead": false}), 204, "")
	expect(t, put(leeTok, net, sam, nil), 403, "")
}

func TestDraftsAndOnBehalf(t *testing.T) {
	tn := newTenant(t)
	rita, ritaTok := tn.newUser("requester", "rita")
	ravi, raviTok := tn.newUser("requester", "ravi")
	_, otherTok := tn.newUser("requester", "olga")

	// Drafts are private to their owner and capped.
	var d struct{ ID string }
	r := do("POST", "/api/v1/drafts", ritaTok, map[string]any{"form": "incident", "title": "Printer", "data": map[string]any{"body": "jammed"}})
	expect(t, r, 201, "")
	r.into(&d)
	expect(t, do("PUT", "/api/v1/drafts/"+d.ID, ritaTok, map[string]any{"title": "Printer on 3"}), 200, "")
	expect(t, do("PUT", "/api/v1/drafts/"+d.ID, raviTok, map[string]any{"title": "x"}), 404, "")
	expect(t, do("POST", "/api/v1/drafts", ritaTok, map[string]any{"form": "incident", "data": []int{1}}), 422, "validation_failed")
	var list struct{ Data []struct{ Title string } }
	do("GET", "/api/v1/drafts", ritaTok, nil).into(&list)
	if len(list.Data) != 1 || list.Data[0].Title != "Printer on 3" {
		t.Fatalf("drafts: %+v", list)
	}
	do("GET", "/api/v1/drafts", raviTok, nil).into(&list)
	if len(list.Data) != 0 {
		t.Fatalf("ravi sees rita's drafts: %+v", list)
	}
	expect(t, do("DELETE", "/api/v1/drafts/"+d.ID, ritaTok, nil), 204, "")

	// An end user can file for a colleague; both can see it, nobody else can.
	var tk struct {
		Number      string
		RequesterID string `json:"requester_id"`
		SubmittedBy string `json:"submitted_by"`
	}
	r = do("POST", "/api/v1/tickets", ritaTok, map[string]any{"kind": "incident", "title": "Ravi cannot log in", "requester_id": ravi})
	expect(t, r, 201, "")
	r.into(&tk)
	if tk.RequesterID != ravi.String() || tk.SubmittedBy != rita.String() {
		t.Fatalf("ticket: %+v", tk)
	}
	expect(t, do("GET", "/api/v1/tickets/"+tk.Number, ritaTok, nil), 200, "")
	expect(t, do("GET", "/api/v1/tickets/"+tk.Number, raviTok, nil), 200, "")
	expect(t, do("GET", "/api/v1/tickets/"+tk.Number, otherTok, nil), 404, "")
	var mine struct{ Data []struct{ Number string } }
	do("GET", "/api/v1/tickets?requester_id=me", ritaTok, nil).into(&mine)
	if len(mine.Data) != 1 {
		t.Fatalf("rita's list: %+v", mine)
	}
	// Staff-only things stay staff-only, and the person must exist.
	expect(t, do("POST", "/api/v1/tickets", ritaTok, map[string]any{"kind": "change", "title": "x", "requester_id": ravi}), 403, "")
	expect(t, do("POST", "/api/v1/tickets", ritaTok, map[string]any{"kind": "incident", "title": "x", "requester_id": "00000000-0000-0000-0000-000000000001"}), 422, "validation_failed")

	// Lookup needs three characters and finds only active people by name or email.
	var found struct {
		Data []struct{ Name, Email string }
	}
	do("GET", "/api/v1/people?q=ra", ritaTok, nil).into(&found)
	if len(found.Data) != 0 {
		t.Fatalf("short query: %+v", found)
	}
	do("GET", "/api/v1/people?q=rav", ritaTok, nil).into(&found)
	if len(found.Data) != 1 {
		t.Fatalf("lookup: %+v", found)
	}

	// An admin can switch it off.
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"requesters_submit_for_others": false}), 200, "")
	expect(t, do("POST", "/api/v1/tickets", ritaTok, map[string]any{"kind": "incident", "title": "again", "requester_id": ravi}), 403, "")
	expect(t, do("GET", "/api/v1/people?q=rav", ritaTok, nil), 403, "")
	expect(t, do("POST", "/api/v1/tickets", ritaTok, map[string]any{"kind": "incident", "title": "for me"}), 201, "")
}
