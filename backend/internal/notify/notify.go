// Package notify turns domain events into notifications: chat messages in Slack
// and Microsoft Teams channels, and email to the people involved in a ticket.
//
// It plugs into the outbox relay as a hook, so notifications share the
// at-least-once, retried, transactional machinery that webhooks use. Internal
// notes never reach the outbox, so they can never be notified.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/jobs"
	"github.com/vizentro-labs/provost/internal/secrets"
	"github.com/vizentro-labs/provost/internal/ticket"
)

const (
	KindChannel = "notify.channel"
	KindEmail   = "notify.email"
)

// DefaultEmailEvents is what a user with no saved preferences is emailed about.
var DefaultEmailEvents = []string{"ticket.created", "ticket.assigned", "ticket.transitioned", "ticket.commented", "ticket.sla_breached", "ticket.approval_requested", "ticket.approval_decided", "ticket.sla_warning", "ticket.escalated"}

type Config struct {
	Box          *secrets.Box
	Client       *http.Client
	SMTP         SMTP
	TicketURL    string // template with {ref}
	ReplyTo      string
	AllowPrivate bool
	// SenderName, when set, returns the name a workspace sends email under ("" = the one in SMTP.From).
	SenderName func(ctx context.Context, ws uuid.UUID) string
}

type Service struct {
	pool *pgxpool.Pool
	cfg  Config
	log  *slog.Logger
}

func New(pool *pgxpool.Pool, cfg Config, log *slog.Logger) *Service {
	return &Service{pool: pool, cfg: cfg, log: log}
}

// Message is everything a notification needs, resolved once when the event is
// relayed so delivery never has to touch the ticket again.
type Message struct {
	EventID  int64     `json:"event_id"`
	Type     string    `json:"type"`
	Ticket   uuid.UUID `json:"ticket_id"`
	Number   string    `json:"number"`
	Title    string    `json:"title"`
	Status   string    `json:"status"`
	Priority int       `json:"priority"`
	Headline string    `json:"headline"`
	Lines    []string  `json:"lines"`
	URL      string    `json:"url,omitempty"`
}

type channelJob struct {
	ChannelID uuid.UUID `json:"channel_id"`
	Message   Message   `json:"message"`
}

type emailJob struct {
	To      string    `json:"to"`
	Name    string    `json:"name"`
	Domain  string    `json:"domain"`
	Message Message   `json:"message"`
	Created time.Time `json:"created_at"`
	Sender  string    `json:"sender,omitempty"`
	Notice  bool      `json:"notice,omitempty"` // not about a ticket: the subject is Message.Title and it starts no thread
}

// Notice emails people about something other than a ticket. key makes it at most once per person.
func (s *Service) Notice(ctx context.Context, tx pgx.Tx, ws uuid.UUID, to []uuid.UUID, key, title string, lines []string, url string) error {
	if !s.cfg.SMTP.Enabled() || len(to) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT u.id, u.email::text, u.name FROM users u LEFT JOIN notification_prefs p ON p.workspace_id = u.workspace_id AND p.user_id = u.id
		WHERE u.workspace_id=$1 AND u.id = ANY($2) AND u.active AND u.kind = 'human' AND u.email NOT LIKE '%.invalid' AND coalesce(p.email_enabled, true)`, ws, to)
	if err != nil {
		return err
	}
	type person struct {
		ID          uuid.UUID
		Email, Name string
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[person])
	if err != nil {
		return err
	}
	sender := s.sender(ctx, ws)
	for _, p := range people {
		j := emailJob{To: p.Email, Name: p.Name, Domain: domainOf(s.cfg.SMTP.From), Notice: true, Created: time.Now(), Sender: sender,
			Message: Message{Title: title, Lines: lines, URL: url}}
		if err := jobs.Enqueue(ctx, tx, KindEmail, j, jobs.UniqueKey("nn:"+p.ID.String()+":"+key), jobs.MaxAttempts(8)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) sender(ctx context.Context, ws uuid.UUID) string {
	if s.cfg.SenderName == nil {
		return ""
	}
	return s.cfg.SenderName(ctx, ws)
}

type info struct {
	ID          uuid.UUID
	Number      string
	Title       string
	Status      string
	Priority    int
	RequesterID uuid.UUID
	AssigneeID  *uuid.UUID
	SubmittedBy *uuid.UUID
}

// Hook is the events.Hook that fans events out into notification jobs.
func (s *Service) Hook(ctx context.Context, tx pgx.Tx, evs []events.Envelope) error {
	type ch struct {
		id     uuid.UUID
		events []string
	}
	chans := map[uuid.UUID][]ch{}
	names := map[uuid.UUID]string{}
	for _, e := range evs {
		if !strings.HasPrefix(e.Type, "ticket.") {
			continue
		}
		inf, extra, err := s.resolve(ctx, tx, e)
		if err != nil {
			return err
		}
		if inf == nil {
			continue
		}
		actor := ""
		if e.ActorID != nil {
			if n, ok := names[*e.ActorID]; ok {
				actor = n
			} else {
				_ = tx.QueryRow(ctx, `SELECT name FROM users WHERE workspace_id=$1 AND id=$2`, e.WorkspaceID, *e.ActorID).Scan(&actor)
				names[*e.ActorID] = actor
			}
		}
		base := s.message(e, inf, actor, extra)

		// ---- chat channels
		list, ok := chans[e.WorkspaceID]
		if !ok {
			rows, err := tx.Query(ctx, `SELECT id, events FROM notification_channels WHERE workspace_id=$1 AND active`, e.WorkspaceID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var c ch
				if err := rows.Scan(&c.id, &c.events); err != nil {
					rows.Close()
					return err
				}
				list = append(list, c)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			chans[e.WorkspaceID] = list
		}
		for _, c := range list {
			if !events.Matches(c.events, e.Type) {
				continue
			}
			if err := jobs.Enqueue(ctx, tx, KindChannel, channelJob{ChannelID: c.id, Message: base},
				jobs.UniqueKey(fmt.Sprintf("nc:%s:%d", c.id, e.ID)), jobs.MaxAttempts(8)); err != nil {
				return err
			}
		}

		// ---- email to the people involved (never to the person who caused it)
		if !s.cfg.SMTP.Enabled() {
			continue
		}
		who := []uuid.UUID{inf.RequesterID}
		if inf.SubmittedBy != nil {
			who = append(who, *inf.SubmittedBy)
		}
		if inf.AssigneeID != nil {
			who = append(who, *inf.AssigneeID)
		}
		switch e.Type {
		case "ticket.escalated":
			// Only the person the rule names.
			who = nil
			if extra.escalateTo != nil {
				who = []uuid.UUID{*extra.escalateTo}
			}
		case "ticket.sla_warning":
			// An internal early warning: the person working it, not the requester.
			who = nil
			if inf.AssigneeID != nil {
				who = []uuid.UUID{*inf.AssigneeID}
			}
		case "ticket.approval_requested":
			// Only the approver is asked; the ticket's requester has no business seeing it by email.
			who = nil
			if extra.approver != nil {
				who = []uuid.UUID{*extra.approver}
			}
		case "ticket.approval_decided":
			who = []uuid.UUID{}
			if inf.AssigneeID != nil {
				who = append(who, *inf.AssigneeID)
			}
			if extra.approvalID != nil {
				var by uuid.UUID
				if err := tx.QueryRow(ctx, `SELECT requested_by FROM ticket_approvals WHERE id=$1`, *extra.approvalID).Scan(&by); err == nil {
					who = append(who, by)
				}
			}
		}
		rows, err := tx.Query(ctx, `
			SELECT u.id, u.email, u.name, coalesce(p.email_enabled, true), coalesce(p.events, $3::text[])
			FROM users u LEFT JOIN notification_prefs p ON p.workspace_id = u.workspace_id AND p.user_id = u.id
			WHERE u.workspace_id = $1 AND u.id = ANY($2) AND u.active AND u.kind = 'human' AND u.email NOT LIKE '%.invalid'`,
			e.WorkspaceID, who, DefaultEmailEvents)
		if err != nil {
			return err
		}
		type rcpt struct {
			id          uuid.UUID
			email, name string
			enabled     bool
			events      []string
		}
		var rs []rcpt
		for rows.Next() {
			var r rcpt
			if err := rows.Scan(&r.id, &r.email, &r.name, &r.enabled, &r.events); err != nil {
				rows.Close()
				return err
			}
			rs = append(rs, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, r := range rs {
			if (e.ActorID != nil && r.id == *e.ActorID) || !r.enabled {
				continue
			}
			typ := e.Type
			m := base
			switch {
			case typ == "ticket.updated":
				// Only worth an email to the person it was just assigned to.
				if extra.newAssignee == nil || *extra.newAssignee != r.id {
					continue
				}
				m.Headline = "Assigned to you" + by(actor)
				typ = "ticket.assigned"
				if !events.Matches(r.events, typ) {
					continue
				}
			case !events.Matches(r.events, typ):
				continue
			}
			j := emailJob{To: r.email, Name: r.name, Domain: domainOf(s.cfg.SMTP.From), Message: m, Created: e.CreatedAt, Sender: s.sender(ctx, e.WorkspaceID)}
			if err := jobs.Enqueue(ctx, tx, KindEmail, j, jobs.UniqueKey(fmt.Sprintf("ne:%s:%d", r.id, e.ID)), jobs.MaxAttempts(8)); err != nil {
				return err
			}
		}
	}
	return nil
}

type extras struct {
	escalateTo  *uuid.UUID
	rule        string
	approver    *uuid.UUID
	approvalID  *uuid.UUID
	decision    string
	comment     string
	newAssignee *uuid.UUID
	changed     []string
	from, to    string
	body        string
	metric      string
	kind        string
}

// resolve extracts the ticket summary (and event specifics) from an envelope.
func (s *Service) resolve(ctx context.Context, tx pgx.Tx, e events.Envelope) (*info, extras, error) {
	var x extras
	var inf info
	if e.Type == "ticket.sla_breached" || e.Type == "ticket.sla_warning" {
		var d struct {
			TicketID uuid.UUID `json:"ticket_id"`
			Metric   string    `json:"metric"`
		}
		if json.Unmarshal(e.Data, &d) != nil {
			return nil, x, nil
		}
		var kind string
		var n int64
		err := tx.QueryRow(ctx, `SELECT id, kind, number, title, status, priority, requester_id, assignee_id FROM tickets WHERE workspace_id=$1 AND id=$2`,
			e.WorkspaceID, d.TicketID).Scan(&inf.ID, &kind, &n, &inf.Title, &inf.Status, &inf.Priority, &inf.RequesterID, &inf.AssigneeID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, x, nil
		}
		if err != nil {
			return nil, x, err
		}
		inf.Number = ticket.FormatNumber(ticket.Kind(kind), n)
		x.metric = d.Metric
		return &inf, x, nil
	}
	var t struct {
		ID          uuid.UUID  `json:"id"`
		Kind        string     `json:"kind"`
		Number      string     `json:"number"`
		Status      string     `json:"status"`
		Title       string     `json:"title"`
		Priority    int        `json:"priority"`
		RequesterID uuid.UUID  `json:"requester_id"`
		AssigneeID  *uuid.UUID `json:"assignee_id"`
		SubmittedBy *uuid.UUID `json:"submitted_by"`
	}
	if json.Unmarshal(e.Data, &t) != nil || t.ID == uuid.Nil {
		return nil, x, nil
	}
	inf = info{ID: t.ID, Number: t.Number, Title: t.Title, Status: t.Status, Priority: t.Priority, RequesterID: t.RequesterID, AssigneeID: t.AssigneeID, SubmittedBy: t.SubmittedBy}
	x.kind = t.Kind
	var d struct {
		ApproverID *uuid.UUID                 `json:"approver_id"`
		ApprovalID *uuid.UUID                 `json:"approval_id"`
		Decision   string                     `json:"decision"`
		Comment    string                     `json:"comment"`
		Body       string                     `json:"body"`
		From       string                     `json:"from"`
		To         string                     `json:"to"`
		Changes    map[string]json.RawMessage `json:"changes"`
		UserID     *uuid.UUID                 `json:"user_id"`
		Rule       string                     `json:"rule"`
	}
	_ = json.Unmarshal(e.Detail, &d)
	x.body, x.from, x.to = d.Body, d.From, d.To
	x.escalateTo, x.rule = d.UserID, d.Rule
	x.approver, x.approvalID, x.decision, x.comment = d.ApproverID, d.ApprovalID, d.Decision, d.Comment
	for k := range d.Changes {
		x.changed = append(x.changed, k)
	}
	sort.Strings(x.changed)
	if _, ok := d.Changes["assignee_id"]; ok && t.AssigneeID != nil {
		x.newAssignee = t.AssigneeID
	}
	return &inf, x, nil
}

func by(actor string) string {
	if actor == "" {
		return ""
	}
	return " by " + actor
}

func trunc(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func (s *Service) message(e events.Envelope, i *info, actor string, x extras) Message {
	m := Message{EventID: e.ID, Type: e.Type, Ticket: i.ID, Number: i.Number, Title: i.Title, Status: i.Status, Priority: i.Priority}
	if t := s.cfg.TicketURL; t != "" {
		if u := strings.ReplaceAll(t, "{ref}", url.PathEscape(i.Number)); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
			m.URL = u
		}
	}
	who := actor
	if who == "" {
		who = "Someone"
	}
	switch e.Type {
	case "ticket.created":
		m.Headline = "New " + x.kind + " created" + by(actor)
		m.Lines = []string{fmt.Sprintf("Priority P%d · Status %s", i.Priority, i.Status)}
	case "ticket.transitioned":
		m.Headline = fmt.Sprintf("%s moved it from %s to %s", who, x.from, x.to)
	case "ticket.commented":
		m.Headline = who + " commented"
		m.Lines = []string{trunc(x.body, 1500)}
	case "ticket.updated":
		m.Headline = "Updated" + by(actor)
		if len(x.changed) > 0 {
			m.Lines = []string{"Changed: " + strings.Join(x.changed, ", ")}
		}
	case "ticket.sla_breached":
		m.Headline = "SLA breached: " + x.metric
	case "ticket.sla_warning":
		m.Headline = "SLA due soon: " + x.metric
	case "ticket.escalated":
		m.Headline = "Escalated to you"
		if x.rule != "" {
			m.Lines = []string{"Rule: " + x.rule}
		}
	case "ticket.approval_requested":
		m.Headline = "Your approval is requested" + by(actor)
		if x.comment != "" {
			m.Lines = []string{trunc(x.comment, 1000)}
		}
	case "ticket.approval_decided":
		m.Headline = who + " " + x.decision + " the request"
		if x.comment != "" {
			m.Lines = []string{trunc(x.comment, 1000)}
		}
	default:
		m.Headline = strings.TrimPrefix(e.Type, "ticket.") + by(actor)
	}
	return m
}

func domainOf(from string) string {
	a, err := mail.ParseAddress(from)
	if err != nil {
		return "provost.invalid"
	}
	if i := strings.LastIndex(a.Address, "@"); i >= 0 {
		return a.Address[i+1:]
	}
	return "provost.invalid"
}

// ThreadID is the Message-ID root every notification for a ticket references,
// so mail clients group them into one conversation.
func ThreadID(ticketID uuid.UUID, domain string) string {
	return "<ticket-" + ticketID.String() + "@" + domain + ">"
}

// ---------------------------------------------------------------------- email

// HandleEmail is the jobs.Handler for KindEmail.
func (s *Service) HandleEmail(ctx context.Context, j jobs.Job) error {
	var p emailJob
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	if !s.cfg.SMTP.Enabled() {
		return nil
	}
	addr, err := mail.ParseAddress(p.To)
	if err != nil || strings.ContainsAny(p.To, "\r\n") {
		return fmt.Errorf("%w: bad recipient", jobs.ErrPermanent)
	}
	msg := s.renderEmail(p, addr)
	if err := s.cfg.SMTP.Send(ctx, []string{addr.Address}, msg); err != nil {
		// 5xx replies from the server are permanent; everything else is retried.
		var te *textproto.Error
		if errors.As(err, &te) && te.Code >= 500 {
			return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
		}
		return err
	}
	return nil
}

func (s *Service) renderEmail(p emailJob, to *mail.Address) []byte {
	m := p.Message
	from, _ := mail.ParseAddress(s.cfg.SMTP.From)
	thread := ThreadID(m.Ticket, p.Domain)
	subject := fmt.Sprintf("[%s] %s", m.Number, header(m.Title))
	var body strings.Builder
	if p.Notice {
		subject = header(m.Title)
		body.WriteString(subject + "\r\n")
	} else {
		body.WriteString(m.Headline + "\r\n\r\n")
		body.WriteString(fmt.Sprintf("[%s] %s\r\nStatus: %s · Priority: P%d\r\n", m.Number, header(m.Title), m.Status, m.Priority))
	}
	for _, l := range m.Lines {
		body.WriteString("\r\n" + strings.ReplaceAll(l, "\n", "\r\n") + "\r\n")
	}
	if m.URL != "" {
		body.WriteString("\r\nOpen: " + m.URL + "\r\n")
	}
	if s.cfg.ReplyTo != "" && !p.Notice {
		body.WriteString("\r\nReply to this email to add a comment to the ticket.\r\n")
	}
	var qp bytes.Buffer
	w := quotedprintable.NewWriter(&qp)
	_, _ = io.WriteString(w, body.String())
	_ = w.Close()

	var h bytes.Buffer
	put := func(k, v string) { h.WriteString(k + ": " + header(v) + "\r\n") }
	if from != nil && p.Sender != "" {
		from.Name = header(p.Sender)
	}
	put("From", from.String())
	put("To", (&mail.Address{Name: header(p.Name), Address: to.Address}).String())
	if s.cfg.ReplyTo != "" && !p.Notice {
		put("Reply-To", s.cfg.ReplyTo)
	}
	put("Subject", mime.QEncoding.Encode("utf-8", subject))
	put("Date", p.Created.UTC().Format(time.RFC1123Z))
	if p.Notice {
		put("Message-ID", fmt.Sprintf("<notice-%s@%s>", uuid.NewString(), p.Domain))
	} else if m.Type == "ticket.created" {
		put("Message-ID", thread)
	} else {
		put("Message-ID", fmt.Sprintf("<evt-%d.%s@%s>", m.EventID, strings.ReplaceAll(to.Address, "@", "."), p.Domain))
		put("In-Reply-To", thread)
		put("References", thread)
	}
	put("Auto-Submitted", "auto-generated") // keeps vacation responders and other robots from replying
	put("X-Auto-Response-Suppress", "All")
	if !p.Notice {
		put("X-Provost-Ticket", m.Number)
	}
	put("MIME-Version", "1.0")
	put("Content-Type", `text/plain; charset="utf-8"`)
	put("Content-Transfer-Encoding", "quoted-printable")
	h.WriteString("\r\n")
	h.Write(qp.Bytes())
	return h.Bytes()
}

// ----------------------------------------------------------------------- chat

// HandleChannel is the jobs.Handler for KindChannel.
func (s *Service) HandleChannel(ctx context.Context, j jobs.Job) error {
	var p channelJob
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	var typ string
	var enc []byte
	var active bool
	err := s.pool.QueryRow(ctx, `SELECT type, url_enc, active FROM notification_channels WHERE id=$1`, p.ChannelID).Scan(&typ, &enc, &active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.post(ctx, p.ChannelID, typ, enc, p.Message)
}

// SendTest posts a sample message to one channel (used by the API's test endpoint).
func (s *Service) SendTest(ctx context.Context, id uuid.UUID, typ string, enc []byte) error {
	return s.post(ctx, id, typ, enc, Message{Type: "ticket.test", Number: "INC-000000", Title: "Test notification from Provost",
		Status: "open", Priority: 3, Headline: "This channel is connected", Lines: []string{"You will see ticket events here."}})
}

func (s *Service) post(ctx context.Context, id uuid.UUID, typ string, enc []byte, m Message) error {
	if s.cfg.Box == nil {
		return fmt.Errorf("%w: PROVOST_SECRET_KEY is not configured", jobs.ErrPermanent)
	}
	raw, err := s.cfg.Box.Open(enc, id[:])
	if err != nil {
		return fmt.Errorf("%w: cannot decrypt channel URL (was PROVOST_SECRET_KEY changed?)", jobs.ErrPermanent)
	}
	var body []byte
	switch typ {
	case "slack":
		body = slackBody(m)
	case "teams":
		body = teamsBody(m)
	case "discord":
		body = discordBody(m)
	case "email":
		return s.sendChannelEmail(ctx, id, strings.Split(string(raw), ","), m)
	default:
		return fmt.Errorf("%w: unknown channel type", jobs.ErrPermanent)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, string(raw), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Provost-Notifications/1")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == 429 || resp.StatusCode >= 500:
		return fmt.Errorf("channel returned %d", resp.StatusCode)
	default: // revoked webhook, bad payload, ...: retrying cannot help
		return fmt.Errorf("%w: channel returned %d", jobs.ErrPermanent, resp.StatusCode)
	}
}

// discordBody posts an embed. allowed_mentions stays empty so ticket text can never ping @everyone or a role.
func discordBody(m Message) []byte {
	desc := m.Headline
	for _, l := range m.Lines {
		desc += "\n> " + strings.ReplaceAll(l, "\n", "\n> ")
	}
	embed := map[string]any{"title": trunc(fmt.Sprintf("[%s] %s", m.Number, m.Title), 256), "description": trunc(desc, 4000)}
	if m.URL != "" {
		embed["url"] = m.URL
	}
	b, _ := json.Marshal(map[string]any{
		"content":          trunc(fmt.Sprintf("[%s] %s", m.Number, m.Headline), 300),
		"embeds":           []any{embed},
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	return b
}

// sendChannelEmail mails one notification to a channel's fixed recipient list (a shared inbox, an on-call list).
func (s *Service) sendChannelEmail(ctx context.Context, id uuid.UUID, to []string, m Message) error {
	if !s.cfg.SMTP.Enabled() {
		return fmt.Errorf("%w: this server has no mail relay (set PROVOST_SMTP_HOST)", jobs.ErrPermanent)
	}
	from, err := mail.ParseAddress(s.cfg.SMTP.From)
	if err != nil {
		return fmt.Errorf("%w: PROVOST_SMTP_FROM is not an address", jobs.ErrPermanent)
	}
	var rcpt, hdr []string
	for _, a := range to {
		addr, err := mail.ParseAddress(strings.TrimSpace(a))
		if err != nil || strings.ContainsAny(a, "\r\n") {
			continue
		}
		rcpt = append(rcpt, addr.Address)
		hdr = append(hdr, addr.String())
	}
	if len(rcpt) == 0 {
		return fmt.Errorf("%w: no valid recipients", jobs.ErrPermanent)
	}
	var body strings.Builder
	body.WriteString(m.Headline + "\r\n\r\n")
	body.WriteString(fmt.Sprintf("[%s] %s\r\nStatus: %s · Priority: P%d\r\n", m.Number, header(m.Title), m.Status, m.Priority))
	for _, l := range m.Lines {
		body.WriteString("\r\n" + strings.ReplaceAll(l, "\n", "\r\n") + "\r\n")
	}
	if m.URL != "" {
		body.WriteString("\r\nOpen: " + m.URL + "\r\n")
	}
	var qp bytes.Buffer
	w := quotedprintable.NewWriter(&qp)
	_, _ = io.WriteString(w, body.String())
	_ = w.Close()
	domain := domainOf(from.Address)
	var h bytes.Buffer
	put := func(k, v string) { h.WriteString(k + ": " + header(v) + "\r\n") }
	put("From", from.String())
	put("To", strings.Join(hdr, ", "))
	put("Subject", mime.QEncoding.Encode("utf-8", fmt.Sprintf("[%s] %s", m.Number, header(m.Title))))
	put("Date", time.Now().UTC().Format(time.RFC1123Z))
	put("Message-ID", fmt.Sprintf("<chan-%s-%d@%s>", id.String()[:8], time.Now().UnixNano(), domain))
	put("Auto-Submitted", "auto-generated")
	put("X-Auto-Response-Suppress", "All")
	put("X-Provost-Ticket", m.Number)
	put("MIME-Version", "1.0")
	put("Content-Type", `text/plain; charset="utf-8"`)
	put("Content-Transfer-Encoding", "quoted-printable")
	h.WriteString("\r\n")
	h.Write(qp.Bytes())
	if err := s.cfg.SMTP.Send(ctx, rcpt, h.Bytes()); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) && te.Code >= 500 {
			return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
		}
		return err
	}
	return nil
}

func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func slackBody(m Message) []byte {
	title := fmt.Sprintf("*[%s]* %s", m.Number, slackEscape(m.Title))
	if m.URL != "" {
		title = fmt.Sprintf("*<%s|[%s]>* %s", m.URL, m.Number, slackEscape(m.Title))
	}
	text := title + "\n" + slackEscape(m.Headline)
	for _, l := range m.Lines {
		text += "\n>" + strings.ReplaceAll(slackEscape(l), "\n", "\n>")
	}
	b, _ := json.Marshal(map[string]any{"text": slackEscape(fmt.Sprintf("[%s] %s: %s", m.Number, m.Title, m.Headline)),
		"blocks": []any{map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text}}}})
	return b
}

// teamsText keeps text people typed from turning into a link that hides where it goes: a TextBlock renders
// [label](address), so a zero-width space goes between the two halves.
func teamsText(s string) string { return strings.ReplaceAll(s, "](", "]\u200b(") }

func teamsBody(m Message) []byte {
	card := []any{
		map[string]any{"type": "TextBlock", "weight": "Bolder", "size": "Medium", "wrap": true, "text": teamsText(fmt.Sprintf("[%s] %s", m.Number, m.Title))},
		map[string]any{"type": "TextBlock", "wrap": true, "text": teamsText(m.Headline)},
	}
	for _, l := range m.Lines {
		card = append(card, map[string]any{"type": "TextBlock", "wrap": true, "isSubtle": true, "text": teamsText(l)})
	}
	content := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.4", "body": card}
	if m.URL != "" {
		content["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": "Open ticket", "url": m.URL}}
	}
	b, _ := json.Marshal(map[string]any{"type": "message",
		"attachments": []any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": content}}})
	return b
}
