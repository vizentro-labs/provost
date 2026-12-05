package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/jobs"
)

type delivery struct {
	body []byte
	hdr  http.Header
}

func TestWebhookDeliveryEndToEnd(t *testing.T) {
	tn := newTenant(t)
	var mu sync.Mutex
	var got []delivery
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, delivery{b, r.Header.Clone()})
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer recv.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer failing.Close()

	var hook struct {
		Webhook struct{ ID uuid.UUID }
		Secret  string
	}
	tn.must201("POST", "/api/v1/webhooks", tn.token, map[string]any{"url": recv.URL, "events": []string{"ticket.created"}}, &hook)
	var bad struct{ Webhook struct{ ID uuid.UUID } }
	tn.must201("POST", "/api/v1/webhooks", tn.token, map[string]any{"url": failing.URL, "events": []string{"ticket.*"}}, &bad)
	expect(t, do("POST", "/api/v1/webhooks", tn.token, map[string]any{"url": "ftp://x"}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/webhooks", tn.token, map[string]any{"url": recv.URL, "events": []string{"Bad Event!"}}), 422, "validation_failed")

	x := tn.ticket(map[string]any{"title": "webhook me"})
	// An internal note must never leave the system; a public comment is not subscribed by `recv`.
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "SECRET", "internal": true}), 201, "")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := jobs.NewRunner(pool, 4, log)
	runner.Register(events.KindWebhookDeliver, events.NewDeliverer(pool, true).Handle)
	go runner.Run(ctx)
	go events.NewRelay(pool, log).Run(ctx)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("receiver got %d deliveries, want exactly 1 (ticket.created only)", len(got))
	}
	d := got[0]
	if d.hdr.Get("X-Provost-Event") != "ticket.created" {
		t.Fatalf("event header %q", d.hdr.Get("X-Provost-Event"))
	}
	if bytesContains(d.body, "SECRET") {
		t.Fatal("internal note leaked to webhook")
	}
	// Verify the signature the way a consumer would.
	var ts int64
	var sig string
	if _, err := sscanSig(d.hdr.Get("X-Provost-Signature"), &ts, &sig); err != nil {
		t.Fatal(err)
	}
	if want := events.Sign(hook.Secret, ts, d.body); want != sig {
		t.Fatalf("bad signature: %s vs %s", sig, want)
	}
	if bytesContains(d.body, hook.Secret) {
		t.Fatal("secret leaked in body")
	}

	// The failing endpoint's job must be retained for retry with backoff.
	time.Sleep(500 * time.Millisecond)
	var state, lastErr string
	var attempts int
	err := pool.QueryRow(context.Background(),
		`SELECT state, attempts, coalesce(last_error,'') FROM jobs WHERE unique_key LIKE $1 ORDER BY id LIMIT 1`,
		"wh:"+bad.Webhook.ID.String()+":%").Scan(&state, &attempts, &lastErr)
	if err != nil {
		t.Fatal(err)
	}
	if state != "queued" || attempts < 1 || lastErr == "" {
		t.Fatalf("failing delivery should be queued for retry: %s %d %q", state, attempts, lastErr)
	}
}

func TestWebhookSSRFProtection(t *testing.T) {
	for _, u := range []string{"http://example.com/h", "https://127.0.0.1/h", "https://10.0.0.5/h", "https://169.254.169.254/latest", "https://[::1]/h", "https://user:pw@example.com/h", "/relative"} {
		if events.ValidateWebhookURL(u, false) == nil {
			t.Errorf("%s should be rejected", u)
		}
	}
	if err := events.ValidateWebhookURL("https://hooks.example.com/x", false); err != nil {
		t.Error(err)
	}
	// Delivery-time guard: even a registered URL pointing at loopback is refused by the dialer.
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached a loopback target")
	}))
	defer loop.Close()
	tn := newTenant(t)
	var id uuid.UUID
	_ = id
	subID := uuid.Must(uuid.NewV7())
	_, err := pool.Exec(context.Background(), `INSERT INTO webhook_subscriptions (id, workspace_id, url, secret) VALUES ($1,$2,$3,'s')`, subID, tn.ws, loop.URL)
	must(t, err)
	d := events.NewDeliverer(pool, false)
	payload := []byte(`{"subscription_id":"` + subID.String() + `","event":{"id":1,"type":"x","data":{}}}`)
	if err := d.Handle(context.Background(), jobs.Job{Payload: payload}); err == nil {
		t.Fatal("delivery to loopback must fail when private targets are not allowed")
	}
}
