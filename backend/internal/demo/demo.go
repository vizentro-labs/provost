// Package demo fills an empty workspace with a believable company that has been using Provost for a few months.
//
// Everything is created through the product's own API (called in-process), so routing, numbering, workflow,
// approvals and validation behave exactly as they do for real people. Only the clock is faked: after each step the
// new rows are moved back to when the step "happened", and SLA timers are recomputed from those times with the
// real engine. The audit log is append-only by design, so it keeps the time the seed ran.
package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/sla"
)

type Options struct {
	Workspace string // slug; "default" if empty
	Tickets   int    // incidents and requests to create; 700 if zero
	Days      int    // how far back the history goes; 120 if zero
	// Sign-in tokens to give the three demo people besides the admin, so someone can look through their eyes.
	// An empty one creates no token.
	LeadToken, AgentToken, UserToken string
}

// Personas are the demo people whose tokens Options carries.
const (
	LeadEmail  = "marcus.bell@" + domain
	AgentEmail = "jo.park@" + domain
	UserEmail  = "sam.okafor@" + domain
)

var (
	// ErrSeeded means this workspace was already filled, so there is nothing to do.
	ErrSeeded = errors.New("demo data is already there")
	// ErrNotEmpty protects real data: only an empty workspace is ever filled.
	ErrNotEmpty = errors.New("this workspace already has data (or an earlier seed did not finish); the demo seed only fills an empty one")
)

type person struct {
	id          uuid.UUID
	name, email string
	token       string
}

type ref struct {
	ID     uuid.UUID `json:"id"`
	Number string    `json:"number"`
}

type seeder struct {
	ctx   context.Context
	pool  *pgxpool.Pool
	h     http.Handler
	rng   *rand.Rand
	loc   *time.Location
	work  *sla.Calendar
	now   time.Time // the database's clock when the seed began: everything backdated is before it
	ws    uuid.UUID
	admin person

	teamID    map[string]uuid.UUID
	members   map[string][]person // staff by team, lead first
	users     []person            // end users
	lead      person
	agent     person
	user      person
	ci        map[string]uuid.UUID
	laptops   []string
	formID    map[string]uuid.UUID
	articleID map[string]uuid.UUID
}

type failure struct{ err error }

func (s *seeder) check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

// Run seeds the workspace. It returns ErrSeeded or ErrNotEmpty without changing anything.
func Run(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, o Options) (err error) {
	if o.Workspace == "" {
		o.Workspace = "default"
	}
	if o.Tickets == 0 {
		o.Tickets = 700
	}
	if o.Days == 0 {
		o.Days = 120
	}
	quiet := *cfg
	quiet.RateLimitRPS, quiet.MCPEnabled, quiet.RequestTimeout = 0, false, time.Minute
	if quiet.MaxBodyBytes == 0 {
		quiet.MaxBodyBytes = 1 << 20
	}
	s := &seeder{ctx: ctx, pool: pool, rng: rand.New(rand.NewPCG(7, 11)),
		h:      api.NewServer(&quiet, pool, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler(),
		teamID: map[string]uuid.UUID{}, members: map[string][]person{}, ci: map[string]uuid.UUID{},
		formID: map[string]uuid.UUID{}, articleID: map[string]uuid.UUID{}}
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			err = f.err
		}
	}()
	if s.loc, err = time.LoadLocation(timezone); err != nil {
		return err
	}
	if s.work, err = sla.NewCalendar(timezone, []sla.Window{{Days: []int{1, 2, 3, 4, 5}, Start: "08:00", End: "18:00"}}); err != nil {
		return err
	}
	if err := s.guard(o.Workspace); err != nil {
		return err
	}

	s.admin.token = s.mint(s.admin.id, "demo-seed")
	s.people()
	s.setup()
	s.catalogue()
	s.knowledge()
	s.history(o)
	s.extras()
	s.finish(o)
	return nil
}

// guard finds the admin to act as and refuses anything but an empty workspace.
func (s *seeder) guard(slug string) error {
	err := s.pool.QueryRow(s.ctx, `SELECT w.id, u.id, u.name, u.email, now() FROM workspaces w
		JOIN users u ON u.workspace_id = w.id AND u.role = 'admin' AND u.kind = 'human' AND u.active
		WHERE w.slug = $1 ORDER BY u.id LIMIT 1`, slug).Scan(&s.ws, &s.admin.id, &s.admin.name, &s.admin.email, &s.now)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no admin in workspace %q: run `provost bootstrap` first", slug)
	}
	if err != nil {
		return err
	}
	var seeded, used bool
	if err := s.pool.QueryRow(s.ctx, `SELECT
		EXISTS (SELECT 1 FROM audit_log WHERE workspace_id = $1 AND action = 'demo.seeded'),
		EXISTS (SELECT 1 FROM tickets WHERE workspace_id = $1)
		OR EXISTS (SELECT 1 FROM cis WHERE workspace_id = $1)
		OR EXISTS (SELECT 1 FROM ticket_templates WHERE workspace_id = $1)
		OR EXISTS (SELECT 1 FROM kb_articles WHERE workspace_id = $1)
		OR EXISTS (SELECT 1 FROM users WHERE workspace_id = $1 AND kind = 'human' AND role <> 'admin')`, s.ws).Scan(&seeded, &used); err != nil {
		return err
	}
	switch {
	case seeded:
		return ErrSeeded
	case used:
		return ErrNotEmpty
	}
	return nil
}

// ------------------------------------------------------------- plumbing

type response struct {
	code   int
	body   bytes.Buffer
	header http.Header
}

func (r *response) Header() http.Header         { return r.header }
func (r *response) WriteHeader(c int)           { r.code = c }
func (r *response) Write(b []byte) (int, error) { return r.body.Write(b) }

func (s *seeder) send(token, method, path, contentType string, body []byte, out any) {
	req, err := http.NewRequestWithContext(s.ctx, method, "/api/v1"+path, bytes.NewReader(body))
	s.check(err)
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res := &response{code: 200, header: http.Header{}}
	s.h.ServeHTTP(res, req)
	if res.code >= 300 {
		s.check(fmt.Errorf("%s %s: %d %s (sent %s)", method, path, res.code, res.body.String(), body))
	}
	if out != nil {
		s.check(json.Unmarshal(res.body.Bytes(), out))
	}
}

// call makes one API request as the holder of token.
func (s *seeder) call(token, method, path string, body, out any) {
	var b []byte
	if body != nil {
		var err error
		b, err = json.Marshal(body)
		s.check(err)
	}
	s.send(token, method, path, "application/json", b, out)
}

// create posts and returns the new thing's id.
func (s *seeder) create(token, path string, body any) uuid.UUID {
	var r ref
	s.call(token, "POST", path, body, &r)
	return r.ID
}

func (s *seeder) exec(sql string, args ...any) {
	_, err := s.pool.Exec(s.ctx, sql, args...)
	s.check(err)
}

func (s *seeder) mint(user uuid.UUID, name string) string {
	plain, hash, prefix := auth.NewToken()
	s.insertToken(user, name, prefix, hash)
	return plain
}

func (s *seeder) insertToken(user uuid.UUID, name, prefix string, hash []byte) {
	s.exec(`INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash) VALUES ($1,$2,$3,$4,$5,$6)`,
		uuid.Must(uuid.NewV7()), s.ws, user, name, prefix, hash)
}

func pick[T any](s *seeder, list []T) T { return list[s.rng.IntN(len(list))] }

func (s *seeder) chance(p float64) bool { return s.rng.Float64() < p }

// between is a random moment from a to b.
func (s *seeder) between(a, b time.Time) time.Time {
	if !b.After(a) {
		return a.Add(time.Minute)
	}
	return a.Add(time.Duration(s.rng.Int64N(int64(b.Sub(a)))))
}

func (s *seeder) past(t time.Time) bool { return t.Before(s.now.Add(-2 * time.Minute)) }

func (s *seeder) daysAgo(n, hour, minute int) time.Time {
	d := s.now.In(s.loc).AddDate(0, 0, -n)
	return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, s.loc)
}

// ------------------------------------------------------- people and setup

func (s *seeder) newUser(name, role string, taken map[string]bool) person {
	base := strings.ToLower(strings.ReplaceAll(name, " ", "."))
	email := base + "@" + domain
	for i := 2; taken[email]; i++ {
		email = fmt.Sprintf("%s%d@%s", base, i, domain)
	}
	taken[email] = true
	u := person{id: s.create(s.admin.token, "/users", map[string]any{"email": email, "name": name, "role": role}), name: name, email: email}
	u.token = s.mint(u.id, "demo-seed")
	return u
}

func (s *seeder) people() {
	s.call(s.admin.token, "PATCH", "/workspace", map[string]any{"name": companyName}, nil)
	taken := map[string]bool{s.admin.email: true}
	name := func() string { return pick(s, firstNames) + " " + pick(s, lastNames) }

	var existing struct {
		Data []struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"data"`
	}
	s.call(s.admin.token, "GET", "/teams", nil, &existing)
	for _, t := range existing.Data {
		s.teamID[t.Name] = t.ID
	}
	s.lead = s.newUser("Marcus Bell", "agent", taken)
	s.agent = s.newUser("Jo Park", "agent", taken)
	s.user = s.newUser("Sam Okafor", "requester", taken)
	for _, t := range teams {
		if s.teamID[t.name] == uuid.Nil {
			s.teamID[t.name] = s.create(s.admin.token, "/teams", map[string]any{"name": t.name})
		}
		var m []person
		if t.name == desk {
			m = []person{s.lead, s.agent}
		}
		for len(m) < t.size {
			m = append(m, s.newUser(name(), "agent", taken))
		}
		for i, u := range m {
			body := any(nil)
			if i == 0 {
				body = map[string]any{"lead": true}
			}
			s.call(s.admin.token, "PUT", fmt.Sprintf("/teams/%s/members/%s", s.teamID[t.name], u.id), body, nil)
		}
		s.members[t.name] = m
	}
	s.users = []person{s.user}
	for len(s.users) < 140 {
		s.users = append(s.users, s.newUser(name(), "requester", taken))
	}
}

// setup creates SLA targets, configuration items and the shared questions.
func (s *seeder) setup() {
	cal := s.create(s.admin.token, "/sla/calendars", map[string]any{"name": "Business hours", "timezone": timezone,
		"windows": []map[string]any{{"days": []int{1, 2, 3, 4, 5}, "start": "08:00", "end": "18:00"}}})
	for i, p := range []struct {
		name            string
		priority        int
		response, solve int
		calendar        *uuid.UUID
	}{{"Critical, around the clock", 1, 15, 240, nil}, {"High", 2, 60, 480, &cal}, {"Normal", 3, 240, 1440, &cal}, {"Low", 4, 480, 2400, &cal}} {
		s.call(s.admin.token, "POST", "/sla/policies", map[string]any{"name": p.name, "kinds": []string{"incident", "request"},
			"priorities": []int{p.priority}, "response_minutes": p.response, "resolution_minutes": p.solve,
			"calendar_id": p.calendar, "position": (i + 1) * 10}, nil)
	}

	newCI := func(class, name, team, status string, attrs map[string]any) {
		if attrs == nil {
			attrs = map[string]any{}
		}
		s.ci[name] = s.create(s.admin.token, "/cis", map[string]any{"class": class, "name": name, "status": status,
			"owner_team_id": s.teamID[team], "attributes": attrs})
	}
	// Laptops first: the asset list shows the newest first, and services and servers are the interesting part.
	models := []string{"ThinkPad T14", "MacBook Air 13", "Latitude 5450", "EliteBook 840"}
	for i := range 90 {
		tag := fmt.Sprintf("HL-%05d", 4800+i)
		status := "active"
		if i%23 == 0 {
			status = "retired"
		}
		newCI("laptop", tag, desk, status, map[string]any{"model": pick(s, models), "assigned_to": s.users[i%len(s.users)].name})
		s.laptops = append(s.laptops, tag)
	}
	for _, c := range slices.Backward(configItems) {
		newCI(c.class, c.name, c.team, c.status, c.attrs)
	}
	for _, c := range configItems {
		for _, to := range c.on {
			s.call(s.admin.token, "POST", fmt.Sprintf("/cis/%s/relationships", s.ci[c.name]),
				map[string]any{"to_ci": s.ci[to], "type": "depends_on"}, nil)
		}
	}

	for i, q := range questions {
		body := map[string]any{"key": q.key, "label": q.label, "type": q.typ, "description": q.help, "kinds": q.kinds,
			"agent_only": q.agentOnly, "position": (i + 1) * 10}
		if len(q.options) > 0 {
			body["options"] = q.options
		}
		s.call(s.admin.token, "POST", "/custom-fields", body, nil)
	}
}

// catalogue creates the request forms, saved replies and automation rules.
func (s *seeder) catalogue() {
	for i, f := range forms {
		body := map[string]any{"name": f.name, "description": f.description, "kind": f.kind, "slug": f.slug,
			"team_id": s.teamID[f.team], "category": f.category, "title": f.title, "success_message": f.success,
			"requester_visible": true, "active": true, "position": (i + 1) * 10, "layout": f.layout}
		if f.impact > 0 {
			body["impact"], body["urgency"] = f.impact, f.urgency
		}
		if len(f.required) > 0 {
			body["form_required"] = f.required
		}
		s.formID[f.slug] = s.create(s.admin.token, "/templates", body)
	}
	for _, r := range savedReplies {
		body := map[string]any{"name": r.name, "body": r.body, "visibility": r.visibility}
		if r.team != "" {
			body["team_id"] = s.teamID[r.team]
		}
		s.call(s.admin.token, "POST", "/replies", body, nil)
	}
	type m = map[string]any
	for i, r := range []m{
		{"name": "Tell the lead about every P1", "trigger": "ticket.created",
			"conditions": []m{{"field": "priority", "op": "is", "value": "1"}},
			"actions":    []m{{"type": "notify", "value": s.lead.id.String()}, {"type": "add_label", "value": "major"}}},
		{"name": "Phishing goes to Security", "trigger": "ticket.created",
			"conditions": []m{{"field": "title", "op": "contains", "value": "phishing"}},
			"actions":    []m{{"type": "set_team", "value": s.teamID[sec].String()}, {"type": "add_label", "value": "security"}}},
		{"name": "Flag breached tickets", "trigger": "ticket.sla_breached", "conditions": []m{},
			"actions": []m{{"type": "add_label", "value": "sla-breached"}, {"type": "add_note", "value": "This ticket has passed its target time. Update the requester."}}},
	} {
		r["position"] = (i + 1) * 10
		s.call(s.admin.token, "POST", "/automation/rules", r, nil)
	}
}

func (s *seeder) knowledge() {
	for i, a := range articles {
		author := pick(s, s.members[desk])
		audience := a.audience
		if audience == "" {
			audience = "all"
		}
		id := s.create(author.token, "/kb/articles", map[string]any{"title": a.title, "summary": a.summary, "body": a.body,
			"audience": audience, "category": a.category, "tags": a.tags, "featured": a.featured})
		if !a.draft {
			s.call(author.token, "POST", fmt.Sprintf("/kb/articles/%s/publish", id), nil, nil)
		}
		s.articleID[a.title] = id
		at := s.daysAgo(110-i*6, 11, 5*i%60)
		s.exec(`UPDATE kb_articles SET created_at = $2, updated_at = $2, published_at = CASE WHEN published_at IS NULL THEN NULL ELSE $2::timestamptz END WHERE id = $1`, id, at)
		s.exec(`UPDATE kb_article_versions SET created_at = $2 WHERE article_id = $1`, id, at)
	}
}

// --------------------------------------------------------------- history

// job is something that happened; jobs run oldest first, so ids and ticket numbers ascend with time.
type job struct {
	at  time.Time
	run func(at time.Time)
}

func (s *seeder) arrival(days int) time.Time {
	hours := []int{6, 7, 8, 8, 9, 9, 9, 9, 10, 10, 10, 11, 11, 12, 13, 14, 14, 15, 15, 16, 17, 18, 20}
	for {
		back := int(float64(days) * math.Pow(s.rng.Float64(), 1.15)) // leaning recent: the company is growing
		t := s.daysAgo(back, pick(s, hours), s.rng.IntN(60)).Add(time.Duration(s.rng.IntN(60)) * time.Second)
		if wd := t.Weekday(); (wd == time.Saturday || wd == time.Sunday) && !s.chance(0.15) {
			continue
		}
		if t.Before(s.now.Add(-5 * time.Minute)) {
			return t
		}
	}
}

func (s *seeder) scenario() scenario {
	total := 0
	for _, c := range scenarios {
		total += c.weight
	}
	n := s.rng.IntN(total)
	for _, c := range scenarios {
		if n -= c.weight; n < 0 {
			return c
		}
	}
	return scenarios[0]
}

func (s *seeder) history(o Options) {
	var jobs []job
	for range o.Tickets {
		jobs = append(jobs, job{s.arrival(o.Days), func(at time.Time) { s.ticket(at, s.scenario(), pick(s, s.users), nil, "") }})
	}
	// The demo end user and agent always have something of their own to look at.
	for i, back := range []int{34, 12, 6, 2, 1} {
		jobs = append(jobs, job{s.daysAgo(back, 9, 7*i), func(at time.Time) {
			sc := []int{11, 7, 12, 1, 0}[i]
			s.ticket(at, scenarios[sc], s.user, &s.agent, []string{"", "", "open", "open", ""}[i])
		}})
	}
	for i := range 4 {
		jobs = append(jobs, job{s.now.Add(-time.Duration(20+i*55) * time.Minute), func(at time.Time) {
			s.ticket(at, scenarios[[]int{7, 0, 12, 2}[i]], pick(s, s.users), &s.agent, "open")
		}})
	}
	jobs = append(jobs, s.outage()...)
	jobs = append(jobs, s.problems(o.Days)...)
	jobs = append(jobs, s.changes(o.Days)...)
	jobs = slices.DeleteFunc(jobs, func(j job) bool { return !s.past(j.at) })
	slices.SortStableFunc(jobs, func(a, b job) int { return a.at.Compare(b.at) })
	for _, j := range jobs {
		j.run(j.at)
	}
}

// stamp moves whatever the last step wrote about a ticket back to when it happened.
func (s *seeder) stamp(id uuid.UUID, at time.Time) {
	for _, q := range []string{
		`UPDATE ticket_events SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
		`UPDATE ticket_comments SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
		`UPDATE ticket_attachments SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
		`UPDATE ticket_approvals SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
		`UPDATE ticket_approvals SET decided_at = $2 WHERE ticket_id = $1 AND decided_at >= $3`,
		`UPDATE ticket_links SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
		`UPDATE ticket_kb_links SET created_at = $2 WHERE ticket_id = $1 AND created_at >= $3`,
	} {
		s.exec(q, id, at, s.now)
	}
}

// life is the times that matter for one ticket, kept while it is replayed.
type life struct {
	ref
	created, last                         time.Time
	responded, resolved, closed, pausedAt *time.Time
	status                                string
}

func (s *seeder) comment(l *life, who person, body string, internal bool, at time.Time) {
	s.call(who.token, "POST", "/tickets/"+l.Number+"/comments", map[string]any{"body": body, "internal": internal}, nil)
	s.stamp(l.ID, at)
	l.last = at
}

func (s *seeder) move(l *life, who person, to string, extra map[string]any, at time.Time) {
	body := map[string]any{"to": to}
	for k, v := range extra {
		body[k] = v
	}
	s.call(who.token, "POST", "/tickets/"+l.Number+"/transitions", body, nil)
	s.stamp(l.ID, at)
	l.last, l.status = at, to
}

func (s *seeder) patch(l *life, who person, body map[string]any, at time.Time) {
	s.call(who.token, "PATCH", "/tickets/"+l.Number, body, nil)
	s.stamp(l.ID, at)
	l.last = at
}

func (s *seeder) open(who person, body map[string]any, at time.Time) *life {
	l := &life{created: at, last: at, status: "new"}
	s.call(who.token, "POST", "/tickets", body, &l.ref)
	s.stamp(l.ID, at)
	return l
}

// settle writes the ticket's own times and recomputes its SLA timers as the engine would have left them.
func (s *seeder) settle(l *life) {
	s.exec(`UPDATE tickets SET created_at = $2, updated_at = $3, resolved_at = $4, closed_at = $5 WHERE id = $1`,
		l.ID, l.created, l.last, l.resolved, l.closed)
	var kind string
	var priority int
	s.check(s.pool.QueryRow(s.ctx, `SELECT kind, priority FROM tickets WHERE id = $1`, l.ID).Scan(&kind, &priority))
	s.exec(`DELETE FROM ticket_sla_timers WHERE ticket_id = $1`, l.ID)
	if l.status == "cancelled" {
		return
	}
	s.check(sla.Apply(s.ctx, s.pool, sla.Ticket{ID: l.ID, WorkspaceID: s.ws, Kind: kind, Number: l.Number,
		Priority: priority, Status: "open", CreatedAt: l.created}))
	if l.responded != nil {
		s.check(sla.MarkMet(s.ctx, s.pool, l.ID, "response", *l.responded))
	}
	if l.resolved != nil {
		s.check(sla.MarkMet(s.ctx, s.pool, l.ID, "resolution", *l.resolved))
	}
	if l.status == "pending" && l.pausedAt != nil {
		// A clock that had already run out stays breached rather than pausing.
		s.exec(`UPDATE ticket_sla_timers SET paused_at = $2 WHERE ticket_id = $1 AND met_at IS NULL AND due_at > $2`, l.ID, *l.pausedAt)
	}
}

var targets = map[int]struct{ response, solve time.Duration }{
	1: {15 * time.Minute, 4 * time.Hour}, 2: {time.Hour, 8 * time.Hour}, 3: {4 * time.Hour, 24 * time.Hour}, 4: {8 * time.Hour, 40 * time.Hour},
}

// fraction of a target time: mostly inside it, now and then well over.
func (s *seeder) fraction(late float64) float64 {
	if s.chance(late) {
		return 1.1 + s.rng.Float64()
	}
	return 0.08 + 0.75*s.rng.Float64()
}

// ticket replays one incident or request from arrival to wherever it has got to by now. force keeps it open.
func (s *seeder) ticket(at time.Time, sc scenario, who person, owner *person, force string) *life {
	title, desc := pick(s, sc.titles), pick(s, sc.descriptions)
	impact, urgency := sc.impact, sc.urgency
	if s.chance(0.2) {
		urgency = max(1, min(3, urgency+s.rng.IntN(3)-1))
	}
	office := pick(s, offices)
	custom := map[string]any{}
	body := map[string]any{"kind": sc.kind, "impact": impact, "urgency": urgency, "category": sc.category}
	if sc.ci != "" {
		body["ci_id"] = s.ci[sc.ci]
	}
	someday := func(from, to int) string { return at.AddDate(0, 0, from+s.rng.IntN(to-from)).Format("2006-01-02") }
	switch sc.form {
	case "vpn", "printer":
		custom["office"] = office
	case "phishing":
		custom["clicked_link"] = s.chance(0.15)
		custom["suspicious_sender"] = pick(s, []string{"ceo.office@harb0rline.example", "billing@invoices-now.example", "it-support@secure-login.example"})
	case "equipment":
		gear := []string{pick(s, []string{"Laptop", "Monitor", "Dock", "Headset", "Handheld scanner"})}
		if gear[0] == "Monitor" && s.chance(0.5) {
			gear = append(gear, "Dock")
		}
		custom["equipment"], custom["office"], custom["needed_by"] = gear, office, someday(5, 20)
		title = "Equipment request: " + strings.Join(gear, " and ")
	case "access":
		system := pick(s, []string{"CRM", "Payroll", "Warehouse Management", "Design suite", "Project planner", "Data warehouse"})
		level := pick(s, []string{"Read only", "Read only", "Edit", "Edit", "Admin"})
		custom["software"], custom["access_level"] = system, level
		custom["business_reason"] = pick(s, []string{"I’ve moved to a new role and need it for daily work.", "Covering a colleague while they are on leave.", "Month-end reporting."})
		title = fmt.Sprintf("Access request: %s (%s)", system, strings.ToLower(level))
	case "new-starter":
		joiner := pick(s, firstNames) + " " + pick(s, lastNames)
		custom["department"] = pick(s, []string{"Finance", "Operations", "Sales", "People", "Customer Support"})
		custom["start_date"], custom["office"] = someday(7, 30), office
		custom["manager"] = who.id
		custom["equipment"] = []string{"Laptop", pick(s, []string{"Headset", "Monitor", "Phone"})}
		title = "New starter setup: " + joiner
	default:
		if sc.kind == "incident" {
			custom["office"] = office
			if sc.ci == "" && s.chance(0.7) {
				tag := pick(s, s.laptops)
				custom["asset_tag"], body["ci_id"] = tag, s.ci[tag]
			}
			if office != "Remote" && s.chance(0.25) {
				title += " (" + office + ")"
			}
		}
	}
	if sc.form != "" {
		body["template_id"] = s.formID[sc.form]
		// A form routes on its own; the way it was triaged is what matters here.
		delete(body, "impact")
		delete(body, "urgency")
		if sc.form != "phishing" {
			body["impact"], body["urgency"] = impact, urgency
		}
	}
	body["title"], body["description"], body["custom"] = title, desc, custom

	agent := pick(s, s.members[sc.team])
	if owner != nil && sc.team == desk {
		agent = *owner
	}
	creator := who
	if sc.kind == "incident" && s.chance(0.12) { // phoned in: an agent files it for the caller
		creator = agent
		body["requester_id"], body["labels"] = who.id, []string{"phoned-in"}
	}
	l := s.open(creator, body, at)
	if s.chance(0.03) {
		s.attach(l, creator, at.Add(30*time.Second))
	}

	var priority int
	s.check(s.pool.QueryRow(s.ctx, `SELECT priority FROM tickets WHERE id = $1`, l.ID).Scan(&priority))
	cal := s.work
	if priority == 1 {
		cal = nil
	}
	t := targets[priority]
	respond := cal.Add(at, time.Duration(float64(t.response)*s.fraction(0.08)))
	solve := cal.Add(at, time.Duration(float64(t.solve)*s.fraction(0.11)))
	if solve.Before(respond.Add(10 * time.Minute)) {
		solve = respond.Add(time.Duration(10+s.rng.IntN(90)) * time.Minute)
	}
	age := s.now.Sub(at)
	stuck := force == "open" || (age < 5*24*time.Hour && s.chance(0.3)) || (age < 25*24*time.Hour && s.chance(0.035))
	if age < 6*time.Hour && force == "" && s.chance(0.5) {
		s.settle(l) // just in, nobody has picked it up
		return l
	}
	if s.chance(0.04) && force == "" {
		if c := s.between(at, respond); s.past(c) {
			s.move(l, who, "cancelled", map[string]any{"comment": pick(s, []string{"Sorted itself out, no longer needed.", "Raised by mistake.", "A colleague already reported this."})}, c)
		}
		s.settle(l)
		return l
	}
	if !s.past(respond) {
		if force == "" || !s.past(at.Add(4*time.Minute)) {
			s.settle(l)
			return l
		}
		respond = s.between(at.Add(3*time.Minute), s.now.Add(-3*time.Minute))
	}

	triage := s.between(at.Add(time.Minute), respond)
	s.patch(l, agent, map[string]any{"assignee_id": agent.id, "team_id": s.teamID[sc.team]}, triage)
	s.move(l, agent, "open", nil, respond)
	l.responded = &respond
	reply := respond.Add(time.Minute)
	if len(sc.replies) > 0 && s.past(reply) {
		s.comment(l, agent, pick(s, sc.replies), false, reply)
	}
	end := solve
	if !s.past(end) || stuck {
		end = s.now.Add(-3 * time.Minute)
	}
	cur := l.last
	if len(sc.notes) > 0 && s.chance(0.35) {
		cur = s.between(cur, end)
		if s.past(cur) {
			s.comment(l, agent, pick(s, sc.notes), true, cur)
		}
	}
	answered := false
	if len(sc.answers) > 0 && s.chance(0.5) {
		wait := s.chance(0.4)
		a := s.between(cur, end)
		b := s.between(a, end)
		if s.past(b) && b.After(a) {
			if wait {
				s.move(l, agent, "pending", nil, a)
				l.pausedAt = &a
			}
			s.comment(l, who, pick(s, sc.answers), false, b)
			if wait {
				s.move(l, agent, "open", nil, b.Add(time.Second))
			}
			answered = true
		}
	}
	if s.chance(0.05) && len(s.articleFor(sc)) > 0 && s.past(l.last.Add(time.Minute)) {
		s.call(agent.token, "POST", "/tickets/"+l.Number+"/kb", map[string]any{"article_id": s.articleID[s.articleFor(sc)]}, nil)
		s.stamp(l.ID, l.last.Add(time.Minute))
	}

	switch {
	case stuck || !s.past(solve):
		// Still being worked on. Some are waiting on the requester.
		if !answered && s.chance(0.4) {
			w := s.between(l.last, s.now.Add(-3*time.Minute))
			if s.past(w) {
				s.comment(l, agent, "Could you send me a screenshot or a bit more detail when you get a moment?", false, w)
				s.move(l, agent, "pending", nil, w.Add(time.Second))
				l.pausedAt = &w
			}
		}
	default:
		if solve.Before(l.last) {
			solve = l.last.Add(5 * time.Minute)
		}
		if !s.past(solve) {
			break
		}
		s.move(l, agent, "resolved", map[string]any{"resolution": pick(s, sc.resolutions)}, solve)
		l.resolved = &solve
		if thanks := solve.Add(time.Duration(5+s.rng.IntN(200)) * time.Minute); s.chance(0.2) && s.past(thanks) {
			s.comment(l, who, pick(s, []string{"All good now, thank you!", "Thanks for the quick help.", "Confirmed, working."}), false, thanks)
		}
		if done := solve.Add(time.Duration(24+s.rng.IntN(48)) * time.Hour); s.past(done) && s.chance(0.93) {
			s.move(l, who, "closed", nil, done)
			l.closed = &done
		}
	}
	s.settle(l)
	return l
}

func (s *seeder) articleFor(sc scenario) string {
	return map[string]string{"sso": "Reset your password", "vpn-gw-01": "Connect to the VPN from home", "BOS-PRN-3F": "Clear a printer jam",
		"DAL-LABEL-01": "Change the ribbon on a label printer", "dal-wifi-ctl": "Warehouse scanners and Wi-Fi", "mail": "Add the shared mailbox"}[sc.ci]
}

func (s *seeder) attach(l *life, who person, at time.Time) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	f, err := w.CreateFormFile("file", "error-details.txt")
	s.check(err)
	_, err = fmt.Fprintf(f, "Captured %s\nError: the operation timed out after 30 seconds.\n", at.Format(time.RFC1123))
	s.check(err)
	s.check(w.Close())
	s.send(who.token, "POST", "/tickets/"+l.Number+"/attachments", w.FormDataContentType(), buf.Bytes(), nil)
	s.stamp(l.ID, at)
}

func (s *seeder) link(from, to *life, typ string, at time.Time) {
	s.call(s.admin.token, "POST", "/tickets/"+from.Number+"/links", map[string]any{"ticket": to.Number, "type": typ}, nil)
	s.stamp(from.ID, at)
	s.stamp(to.ID, at) // a link is in both tickets' histories
}

// outage is one finished major incident (with its duplicates, problem and fix) and one that is going on now.
func (s *seeder) outage() []job {
	var main, problem *life
	owner := func() person { return s.members[apps][0] }
	start := s.daysAgo(9, 10, 14)
	jobs := []job{{start, func(at time.Time) {
		a := owner()
		main = s.open(pick(s, s.users), map[string]any{"kind": "incident", "title": "Order Portal returns errors at checkout", "category": "Applications",
			"description": "Customers see “502 Bad Gateway” when placing an order. Sales are on the phone with several of them.", "impact": 1, "urgency": 1, "ci_id": s.ci["order-api"]}, at)
		step := func(m int) time.Time { return at.Add(time.Duration(m) * time.Minute) }
		s.patch(main, a, map[string]any{"assignee_id": a.id, "team_id": s.teamID[apps], "labels": []string{"major"}}, step(3))
		s.move(main, a, "open", nil, step(6))
		r := step(6)
		main.responded = &r
		s.comment(main, a, "Major incident declared. Bridge call is open; next update in 30 minutes.", false, step(8))
		s.comment(main, a, "order-api is exhausting its database connections. Restarting instances one at a time.", true, step(41))
		s.comment(main, a, "Orders are going through again. We’re watching it before we close.", false, step(96))
		solved := step(168)
		s.move(main, a, "resolved", map[string]any{"resolution": "Restarted order-api and raised the connection limit as a stopgap."}, solved)
		main.resolved = &solved
		done := solved.Add(48 * time.Hour)
		s.move(main, a, "closed", nil, done)
		main.closed = &done
		s.settle(main)
	}}}
	for i, title := range []string{"Cannot place customer order", "Checkout page shows an error", "Order stuck after payment step", "Customer reports portal is down"} {
		jobs = append(jobs, job{start.Add(time.Duration(9+i*7) * time.Minute), func(at time.Time) {
			a := owner()
			l := s.open(pick(s, s.users), map[string]any{"kind": "incident", "title": title, "category": "Applications", "impact": 2, "urgency": 1, "ci_id": s.ci["order-web"]}, at)
			s.link(l, main, "related", at.Add(4*time.Minute))
			s.patch(l, a, map[string]any{"assignee_id": a.id}, at.Add(5*time.Minute))
			s.move(l, a, "open", nil, at.Add(6*time.Minute))
			r, solved := at.Add(6*time.Minute), start.Add(170*time.Minute)
			s.move(l, a, "resolved", map[string]any{"resolution": "Fixed with the Order Portal outage."}, solved)
			l.responded, l.resolved = &r, &solved
			s.settle(l)
		}})
	}
	jobs = append(jobs, job{start.Add(26 * time.Hour), func(at time.Time) {
		a := owner()
		problem = s.open(a, map[string]any{"kind": "problem", "title": "order-api runs out of database connections under load", "category": "Applications",
			"description": "Follow-up to the checkout outage. Connections are not released when a payment call times out.", "impact": 1, "urgency": 2,
			"team_id": s.teamID[apps], "assignee_id": a.id, "ci_id": s.ci["order-api"]}, at)
		s.move(problem, a, "open", nil, at.Add(time.Hour))
		s.move(problem, a, "known_error", map[string]any{"custom": map[string]any{"root_cause": "Timed-out payment calls never return their database connection to the pool."}}, at.Add(30*time.Hour))
		s.comment(problem, a, "Workaround: restart order-api when active connections pass 180.", true, at.Add(31*time.Hour))
		s.link(main, problem, "caused_by", at.Add(31*time.Hour))
		s.settle(problem)
	}})
	jobs = append(jobs, job{start.Add(72 * time.Hour), func(at time.Time) {
		c := s.change(at, "Release connections when payment calls time out (order-api)", apps, "order-api", "done", owner())
		if c != nil && problem != nil {
			s.link(c, problem, "related", at.Add(time.Hour))
		}
	}})

	live := s.now.Add(-75 * time.Minute)
	var wifi *life
	jobs = append(jobs, job{live, func(at time.Time) {
		a := s.members[netT][0]
		wifi = s.open(pick(s, s.users), map[string]any{"kind": "incident", "title": "Wi-Fi down across the Reno warehouse", "category": "Network",
			"description": "No handheld can connect. Picking has stopped.", "impact": 1, "urgency": 1, "ci_id": s.ci["rno-wifi-ctl"]}, at)
		s.patch(wifi, a, map[string]any{"assignee_id": a.id, "team_id": s.teamID[netT], "labels": []string{"major"}}, at.Add(2*time.Minute))
		s.move(wifi, a, "open", nil, at.Add(5*time.Minute))
		r := at.Add(5 * time.Minute)
		wifi.responded = &r
		s.comment(wifi, a, "The wireless controller is in a restart loop. On site team is moving to the spare.", false, at.Add(12*time.Minute))
		s.comment(wifi, a, "Spare controller needs the current config; restoring from last night’s backup.", true, at.Add(40*time.Minute))
		s.settle(wifi)
	}})
	for i, title := range []string{"Scanner will not connect", "Cannot sync pick list in Reno"} {
		jobs = append(jobs, job{live.Add(time.Duration(8+i*9) * time.Minute), func(at time.Time) {
			l := s.open(pick(s, s.users), map[string]any{"kind": "incident", "title": title, "category": "Network", "impact": 2, "urgency": 1, "ci_id": s.ci["rno-wifi-ctl"]}, at)
			s.link(l, wifi, "related", at.Add(3*time.Minute))
			s.settle(l)
		}})
	}
	return jobs
}

func (s *seeder) problems(days int) []job {
	list := []struct {
		title, team, ci, cause, fix, upTo string
		back                              int
	}{
		{"Label printers lose their settings after a power cut", work, "DAL-LABEL-01", "Settings are held in memory only until saved from the front panel.", "Saved settings to flash and added it to the setup guide.", "closed", 96},
		{"Accounts lock repeatedly after a password change", desk, "sso", "Phones keep retrying the old password.", "Added the step to the password reset article.", "resolved", 61},
		{"VPN sessions drop at rekey", netT, "vpn-gw-01", "Old client versions fail to renegotiate.", "", "known_error", 24},
		{"Pick list slows down every afternoon", apps, "wms-app", "A scheduled report locks the stock table.", "", "known_error", 15},
		{"Intermittent email delivery delays", infra, "mail", "", "", "open", 7},
		{"Warehouse Wi-Fi coverage gaps near new racking", netT, "dal-wifi-ctl", "", "", "open", 4},
		{"CRM exports occasionally come out empty", apps, "crm", "", "", "new", 1},
	}
	var jobs []job
	for _, p := range list {
		if p.back >= days {
			continue
		}
		jobs = append(jobs, job{s.daysAgo(p.back, 11, 20), func(at time.Time) {
			a := pick(s, s.members[p.team])
			l := s.open(a, map[string]any{"kind": "problem", "title": p.title, "description": "Several incidents point at the same underlying cause.",
				"impact": 2, "urgency": 2, "team_id": s.teamID[p.team], "assignee_id": a.id, "ci_id": s.ci[p.ci]}, at)
			custom := map[string]any{"custom": map[string]any{"root_cause": p.cause}}
			step := func(h int) time.Time { return at.Add(time.Duration(h) * time.Hour) }
			if p.upTo != "new" && s.past(step(2)) {
				s.move(l, a, "open", nil, step(2))
			}
			if (p.upTo == "known_error" || p.upTo == "resolved" || p.upTo == "closed") && s.past(step(20)) {
				s.move(l, a, "known_error", custom, step(20))
			}
			if (p.upTo == "resolved" || p.upTo == "closed") && s.past(step(70)) {
				done := step(70)
				s.move(l, a, "resolved", map[string]any{"resolution": p.fix}, done)
				l.resolved = &done
				if p.upTo == "closed" && s.past(step(120)) {
					c := step(120)
					s.move(l, a, "closed", nil, c)
					l.closed = &c
				}
			}
			s.settle(l)
		}})
	}
	return jobs
}

// change runs a change as far as the calendar and `upTo` allow: approval, waiting, rejected, scheduled or done.
func (s *seeder) change(at time.Time, title, team, ci, upTo string, a person) *life {
	if !s.past(at) {
		return nil
	}
	l := s.open(a, map[string]any{"kind": "change", "title": title, "category": "Change",
		"description": "**Plan:** apply during the agreed window and check the service afterwards.\n\n**Back-out:** restore the previous version.",
		"impact":      2, "urgency": 1 + s.rng.IntN(3), "team_id": s.teamID[team], "assignee_id": a.id, "ci_id": s.ci[ci]}, at)
	s.progress(l, at, upTo, a)
	s.settle(l)
	return l
}

func (s *seeder) progress(l *life, at time.Time, upTo string, a person) {
	step := func(h int) time.Time { return at.Add(time.Duration(h) * time.Hour) }
	if upTo == "new" || !s.past(step(1)) {
		return
	}
	s.move(l, a, "open", nil, step(1))
	if !s.past(step(2)) {
		return
	}
	approver := s.lead
	if upTo == "waiting-admin" || a.id == approver.id {
		approver = s.admin
	}
	var approval ref
	s.call(a.token, "POST", "/tickets/"+l.Number+"/approvals", map[string]any{"approver_id": approver.id, "comment": "Please review before the window."}, &approval)
	s.stamp(l.ID, step(2))
	l.last = step(2)
	if strings.HasPrefix(upTo, "waiting") || !s.past(step(20)) {
		return
	}
	decision, note := "approved", "Looks good. Keep the back-out ready."
	if upTo == "rejected" {
		decision, note = "rejected", "Clashes with month end. Please pick another week."
	}
	s.call(approver.token, "POST", fmt.Sprintf("/approvals/%s/decision", approval.ID), map[string]any{"decision": decision, "comment": note}, nil)
	s.stamp(l.ID, step(20))
	l.last = step(20)
	if upTo == "rejected" || !s.past(step(22)) {
		return
	}
	s.move(l, a, "scheduled", nil, step(22))
	if upTo == "scheduled" || !s.past(step(74)) {
		return
	}
	s.move(l, a, "implementing", nil, step(74))
	if !s.past(step(76)) {
		return
	}
	s.move(l, a, "review", nil, step(76))
	if !s.past(step(98)) {
		return
	}
	done := step(98)
	s.move(l, a, "resolved", map[string]any{"resolution": "Implemented in the window. Service checks passed."}, done)
	l.resolved = &done
	if s.past(step(150)) {
		c := step(150)
		s.move(l, a, "closed", nil, c)
		l.closed = &c
	}
}

func (s *seeder) changes(days int) []job {
	kinds := []struct{ title, team, ci string }{
		{"Monthly security patches for %s", infra, "app-01"}, {"Monthly security patches for %s", infra, "app-02"},
		{"Upgrade the database engine on %s", infra, "db-01"}, {"Firmware upgrade on %s", netT, "bos-fw-01"},
		{"Firmware upgrade on %s", netT, "chi-fw-01"}, {"New firewall rule on %s for the carrier API", netT, "bos-fw-01"},
		{"Release the new version of %s", apps, "wms-app"}, {"Release the new version of %s", apps, "order-web"},
		{"Rotate certificates for %s", sec, "sso"}, {"Add storage to %s", infra, "file-01"},
	}
	var jobs []job
	add := func(back, hour int, upTo string, i int) {
		k := kinds[i%len(kinds)]
		if back >= days {
			return
		}
		jobs = append(jobs, job{s.daysAgo(back, hour, 10), func(at time.Time) {
			s.change(at, fmt.Sprintf(k.title, k.ci), k.team, k.ci, upTo, pick(s, s.members[k.team]))
		}})
	}
	for i := range 28 { // finished work
		add(8+i*4, 10, "done", i)
	}
	add(12, 14, "rejected", 6)
	add(3, 11, "scheduled", 2)
	add(2, 15, "scheduled", 7)
	add(2, 9, "waiting", 3)
	add(1, 10, "waiting", 8)
	add(1, 11, "waiting-admin", 5)
	add(1, 16, "waiting-admin", 9)
	add(0, 0, "new", 1)
	return jobs
}

// ---------------------------------------------------------------- extras

// extras are the things people build on top of their tickets: views, dashboards and a half-written draft.
func (s *seeder) extras() {
	type m = map[string]any
	where := func(field, op string, value any) m { return m{"field": field, "op": op, "value": value} }
	live := where("status", "not_in", []string{"resolved", "closed", "cancelled"})
	incidents := where("kind", "eq", "incident")
	view := func(name, visibility string, team *uuid.UUID, sort string, filters ...m) {
		s.call(s.admin.token, "POST", "/views", m{"name": name, "visibility": visibility, "team_id": team,
			"query": m{"mode": "rows", "sort": sort, "limit": 50, "filters": filters}}, nil)
	}
	view("Urgent open incidents", "workspace", nil, "urgent", live, incidents, where("priority", "in", []int{1, 2}))
	view("Unassigned", "workspace", nil, "oldest", live, where("assignee_id", "is_null", nil))
	view("Past or near target", "workspace", nil, "sla", live, where("sla", "in", []string{"breached", "due_4h", "due_24h"}))
	view("Waiting on someone", "workspace", nil, "updated", where("status", "eq", "pending"))
	net := s.teamID[netT]
	view("Network queue", "team", &net, "urgent", live, where("team_id", "eq", net))

	widget := func(id, typ, title string, span int, query m) m {
		return m{"id": id, "type": typ, "title": title, "span": span, "query": query}
	}
	board := s.create(s.admin.token, "/dashboards", m{"name": "Service desk overview", "visibility": "workspace", "widgets": []m{
		widget("open", "stat", "Open tickets", 1, m{"filters": []m{live}}),
		widget("late", "stat", "Past target now", 1, m{"filters": []m{live, where("sla", "in", []string{"breached"})}}),
		widget("week", "stat", "Raised in the last 7 days", 1, m{"days": 7}),
		widget("trend", "line", "Raised per day, last 30 days", 3, m{"group_by": "created_day", "days": 30, "limit": 40}),
		widget("team", "bar", "Open by team", 1, m{"group_by": "team", "filters": []m{live}}),
		widget("prio", "bar", "Open by priority", 1, m{"group_by": "priority", "filters": []m{live}}),
		widget("cat", "bar", "Raised by category, last 30 days", 1, m{"group_by": "category", "days": 30}),
		widget("speed", "bar", "Average hours to resolve, by team", 3, m{"group_by": "team", "metric": "avg_resolution_hours", "days": 90, "filters": []m{incidents}}),
		widget("urgent", "table", "Needs attention", 3, m{"sort": "urgent", "limit": 10, "filters": []m{live}}),
	}})
	for _, who := range []person{s.admin, s.lead, s.agent} {
		s.call(who.token, "PUT", "/me/home-dashboard", m{"dashboard_id": board}, nil)
	}
	s.call(s.user.token, "POST", "/drafts", m{"form": "incident", "title": "Monitor goes black for a second when docked",
		"data": m{"body": "Happens a few times an hour since", "custom": m{}, "who": nil, "files": []any{}}}, nil)
}

// finish tidies the clocks, keeps the history from setting off webhooks or rules, and hands out the persona tokens.
func (s *seeder) finish(o Options) {
	s.exec(`UPDATE ticket_sla_timers SET breached_at = due_at WHERE workspace_id = $1 AND met_at IS NULL AND paused_at IS NULL
		AND breached_at IS NULL AND due_at <= now()`, s.ws)
	s.exec(`UPDATE ticket_sla_timers SET warned_at = now() WHERE workspace_id = $1 AND warned_at IS NULL
		AND (met_at IS NOT NULL OR breached_at IS NOT NULL)`, s.ws)
	s.exec(`UPDATE outbox_events SET dispatched_at = now() WHERE workspace_id = $1 AND dispatched_at IS NULL`, s.ws)
	// People, teams, equipment and forms existed before the first ticket.
	before := s.daysAgo(o.Days+20, 9, 0)
	for _, table := range []string{"users", "teams", "cis", "ticket_templates"} {
		s.exec(`UPDATE `+table+` SET created_at = $2 WHERE workspace_id = $1`, s.ws, before)
	}
	s.exec(`DELETE FROM api_tokens WHERE workspace_id = $1 AND name = 'demo-seed'`, s.ws)
	for _, p := range []struct {
		who   person
		token string
	}{{s.lead, o.LeadToken}, {s.agent, o.AgentToken}, {s.user, o.UserToken}} {
		if p.token != "" {
			s.insertToken(p.who.id, "demo", p.token[:min(len(p.token), len(auth.TokenPrefix)+6)], auth.Hash(p.token))
		}
	}
	s.exec(`INSERT INTO audit_log (id, workspace_id, actor_id, action, entity_type, entity_id) VALUES ($1,$2,$3,'demo.seeded','workspace',$2)`,
		uuid.Must(uuid.NewV7()), s.ws, s.admin.id)
}
