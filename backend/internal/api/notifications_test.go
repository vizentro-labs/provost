package api_test

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/jobs"
	"github.com/vizentro-labs/provost/internal/notify"
	"github.com/vizentro-labs/provost/internal/secrets"
)

// fakeSMTP is a minimal plaintext SMTP sink.
type fakeSMTP struct {
	ln   net.Listener
	mu   sync.Mutex
	msgs []string
	to   []string
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	f := &fakeSMTP{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	say("220 fake ESMTP")
	var rcpt string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-fake")
			say("250 8BITMIME")
		case strings.HasPrefix(cmd, "MAIL"):
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT"):
			rcpt = strings.TrimSpace(line[strings.Index(line, ":")+1:])
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, b.String())
			f.to = append(f.to, rcpt)
			f.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.msgs) }

func (f *fakeSMTP) waitFor(t *testing.T, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		if f.count() >= n {
			return
		}
	}
	t.Fatalf("expected %d emails, have %d", n, f.count())
}

func startNotifyWorkers(t *testing.T, smtpAddr string) {
	t.Helper()
	c := *cfg
	host, port, _ := net.SplitHostPort(smtpAddr)
	c.SMTPHost, c.SMTPSecurity, c.SMTPFrom, c.InboundAddress = host, "none", "Provost <support@example.com>", "support@example.com"
	c.SMTPPort = atoi(port)
	c.TicketURLTemplate = "https://app.example.com/tickets/{ref}"
	box, err := secrets.New(c.SecretKey)
	must(t, err)
	// Earlier tests leave undelivered outbox rows behind; this relay must only see our own.
	_, err = pool.Exec(context.Background(), `UPDATE outbox_events SET dispatched_at = now() WHERE dispatched_at IS NULL`)
	must(t, err)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	n := api.NewNotifier(&c, pool, box, log, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	runner := jobs.NewRunner(pool, 4, log)
	runner.Register(events.KindWebhookDeliver, events.NewDeliverer(pool, true).Handle)
	runner.Register(notify.KindChannel, n.HandleChannel)
	runner.Register(notify.KindEmail, n.HandleEmail)
	relay := events.NewRelay(pool, log)
	relay.AddHook(n.Hook)
	go runner.Run(ctx)
	go relay.Run(ctx)
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestNotificationsEmailSlackTeams(t *testing.T) {
	tn := newTenant(t)
	smtpd := newFakeSMTP(t)

	var mu sync.Mutex
	var slackBodies, teamsBodies []string
	slack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		slackBodies = append(slackBodies, string(b))
		mu.Unlock()
	}))
	defer slack.Close()
	teams := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		teamsBodies = append(teamsBodies, string(b))
		mu.Unlock()
	}))
	defer teams.Close()

	// ---- channel administration
	_, agentTok := tn.newUser("agent", "ann")
	expect(t, do("POST", "/api/v1/notification-channels", agentTok, map[string]any{"name": "x", "type": "slack", "url": slack.URL}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "x", "type": "irc", "url": slack.URL}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "x", "type": "slack", "url": "ftp://x"}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "x", "type": "slack", "url": slack.URL, "events": []string{"Bad!"}}), 422, "validation_failed")
	var ch struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "ops-slack", "type": "slack", "url": slack.URL + "/hooks/SECRETPATH", "events": []string{"ticket.commented", "ticket.transitioned"}}, &ch)
	tn.must201("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "ops-teams", "type": "teams", "url": teams.URL + "/workflow/SECRETPATH2", "events": []string{"ticket.created"}}, nil)
	if l := do("GET", "/api/v1/notification-channels", tn.token, nil); strings.Contains(string(l.Body), "SECRETPATH") {
		t.Fatal("channel URL (a bearer secret) must never be returned")
	}
	var enc int
	must(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_channels WHERE workspace_id=$1 AND position(convert_to('SECRETPATH','UTF8') in url_enc) > 0`, tn.ws).Scan(&enc))
	if enc != 0 {
		t.Fatal("channel URL stored in plaintext")
	}
	expect(t, do("POST", "/api/v1/notification-channels/"+ch.ID.String()+"/test", tn.token, nil), 200, "")
	mu.Lock()
	if len(slackBodies) != 1 {
		t.Fatalf("test message not delivered: %d", len(slackBodies))
	}
	slackBodies = nil
	mu.Unlock()

	startNotifyWorkers(t, smtpd.ln.Addr().String())

	// ---- a requester files a ticket; an agent works it
	robID, robTok := tn.newUser("requester", "rob")
	annID, _ := tn.newUser("agent", "ann2")
	var x tk
	r := do("POST", "/api/v1/tickets", robTok, map[string]any{"title": "Printer\r\nBcc: evil@x.test jams", "kind": "incident"})
	expect(t, r, 201, "")
	r.into(&x)
	// The actor is never emailed about their own action, so nothing yet; Teams (created) is notified.
	waitCount := func(get func() int, n int, what string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
			if get() >= n {
				return
			}
		}
		t.Fatalf("%s: wanted %d", what, n)
	}
	waitCount(func() int { mu.Lock(); defer mu.Unlock(); return len(teamsBodies) }, 1, "teams")

	// Internal notes reach nobody.
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "INTERNAL-NOTE", "internal": true}), 201, "")
	// A public comment emails the requester and posts to Slack.
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "Try turning it off and on"}), 201, "")
	smtpd.waitFor(t, 1)
	waitCount(func() int { mu.Lock(); defer mu.Unlock(); return len(slackBodies) }, 1, "slack")

	smtpd.mu.Lock()
	msg, to := smtpd.msgs[0], smtpd.to[0]
	smtpd.mu.Unlock()
	if !strings.Contains(to, "rob@x.test") {
		t.Fatalf("recipient %q", to)
	}
	for _, want := range []string{"Subject: [" + x.Number + "]", "Reply-To: support@example.com", "Auto-Submitted: auto-generated", "In-Reply-To: <ticket-" + x.ID.String(), "https://app.example.com/tickets/" + x.Number} {
		if !strings.Contains(msg, want) {
			t.Fatalf("email missing %q:\n%s", want, msg)
		}
	}
	if regexp.MustCompile(`(?m)^Bcc:`).MatchString(msg) || strings.Contains(msg, "INTERNAL-NOTE") {
		t.Fatalf("header injection or internal note leaked:\n%s", msg)
	}
	mu.Lock()
	if strings.Contains(strings.Join(slackBodies, ""), "INTERNAL-NOTE") {
		t.Fatal("internal note reached Slack")
	}
	mu.Unlock()

	// Assigning notifies the new assignee ("Assigned to you"), who has a human email.
	n0 := smtpd.count()
	expect(t, do("PATCH", "/api/v1/tickets/"+x.Number, tn.token, map[string]any{"assignee_id": annID}, "If-Match", "1"), 200, "")
	smtpd.waitFor(t, n0+1)
	smtpd.mu.Lock()
	last, lastTo := smtpd.msgs[len(smtpd.msgs)-1], smtpd.to[len(smtpd.to)-1]
	smtpd.mu.Unlock()
	if !strings.Contains(lastTo, "ann2@x.test") || !strings.Contains(last, "Assigned to you") {
		t.Fatalf("assignment mail wrong (%s):\n%s", lastTo, last)
	}

	// ---- preferences: opting out stops email but not the ticket
	var prefs struct {
		EmailEnabled bool `json:"email_enabled"`
		Ready        bool `json:"email_configured"`
	}
	do("GET", "/api/v1/me/notifications", robTok, nil).into(&prefs)
	if !prefs.EmailEnabled {
		t.Fatal("email should default to on")
	}
	expect(t, do("PUT", "/api/v1/me/notifications", robTok, map[string]any{"events": []string{"Bad!"}}), 422, "validation_failed")
	expect(t, do("PUT", "/api/v1/me/notifications", robTok, map[string]any{"email_enabled": false}), 200, "")
	n1 := smtpd.count()
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "second public reply"}), 201, "")
	waitCount(func() int { mu.Lock(); defer mu.Unlock(); return len(slackBodies) }, 2, "slack second")
	time.Sleep(300 * time.Millisecond)
	smtpd.mu.Lock()
	for _, rcpt := range smtpd.to[n1:] {
		if strings.Contains(rcpt, "rob@x.test") {
			t.Fatal("opted-out user was emailed")
		}
	}
	smtpd.mu.Unlock()
	_ = robID
}
