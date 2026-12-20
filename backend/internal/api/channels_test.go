package api_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/secrets"
)

// Discord and email channels: stored encrypted, validated, and delivered in the right shape.
func TestDiscordAndEmailChannels(t *testing.T) {
	tn := newTenant(t)
	var mu sync.Mutex
	var bodies []string
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent) // what Discord answers
	}))
	defer discord.Close()

	var dc struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "ops-discord", "type": "discord", "url": discord.URL + "/api/webhooks/1/SECRETTOKEN"}, &dc)
	expect(t, do("POST", "/api/v1/notification-channels/"+dc.ID.String()+"/test", tn.token, nil), 200, "")
	mu.Lock()
	got := strings.Join(bodies, "")
	mu.Unlock()
	if !strings.Contains(got, `"embeds"`) || !strings.Contains(got, `"allowed_mentions":{"parse":[]}`) {
		t.Fatalf("discord body must carry an embed and block mentions: %s", got)
	}

	// email: a plain list of addresses, validated, stored encrypted, shown without the full list
	for _, bad := range []string{"", "not-an-address", "a@b.test, Evil <x@y.test>", "a@b.test\r\nBcc: x@y.test", strings.Repeat("a@b.test,", 21)} {
		expect(t, do("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "mail", "type": "email", "url": bad}), 422, "validation_failed")
	}
	var mc struct {
		ID   uuid.UUID
		Host string `json:"url_host"`
	}
	tn.must201("POST", "/api/v1/notification-channels", tn.token, map[string]any{"name": "oncall", "type": "email", "url": " oncall@example.com, lead@example.com ,"}, &mc)
	if mc.Host != "oncall@example.com +1" {
		t.Fatalf("display name: %q", mc.Host)
	}
	if l := do("GET", "/api/v1/notification-channels", tn.token, nil); strings.Contains(string(l.Body), "lead@example.com") {
		t.Fatal("the recipient list must not be returned")
	}
	// this server has no mail relay: the admin is told so instead of a silent success
	expect(t, do("POST", "/api/v1/notification-channels/"+mc.ID.String()+"/test", tn.token, nil), 502, "channel_failed")

	// with a relay, one message is addressed to every recipient
	smtpd := newFakeSMTP(t)
	c := *cfg
	host, port, _ := net.SplitHostPort(smtpd.ln.Addr().String())
	c.SMTPHost, c.SMTPSecurity, c.SMTPFrom, c.SMTPPort = host, "none", "Provost <support@example.com>", atoi(port)
	box, err := secrets.New(c.SecretKey)
	must(t, err)
	n := api.NewNotifier(&c, pool, box, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	var typ string
	var enc []byte
	must(t, pool.QueryRow(context.Background(), `SELECT type, url_enc FROM notification_channels WHERE id=$1`, mc.ID).Scan(&typ, &enc))
	must(t, n.SendTest(context.Background(), mc.ID, typ, enc))
	smtpd.waitFor(t, 1)
	smtpd.mu.Lock()
	defer smtpd.mu.Unlock()
	m := smtpd.msgs[0]
	if len(smtpd.msgs) != 1 || !strings.Contains(m, "oncall@example.com") || !strings.Contains(m, "lead@example.com") || !strings.Contains(m, "Subject: [INC-000000]") {
		t.Fatalf("one message to both recipients expected, got %d: %.300s", len(smtpd.msgs), m)
	}
}
