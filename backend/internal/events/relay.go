package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/jobs"
)

const KindWebhookDeliver = "webhook.deliver"

// Envelope is the JSON body POSTed to webhook subscribers.
type Envelope struct {
	ID          int64           `json:"id"`
	Type        string          `json:"type"`
	WorkspaceID uuid.UUID       `json:"workspace_id"`
	CreatedAt   time.Time       `json:"created_at"`
	Data        json.RawMessage `json:"data"`

	// Internal only (never serialised to webhook subscribers).
	ActorID *uuid.UUID      `json:"-"`
	Detail  json.RawMessage `json:"-"`
}

// Hook runs inside the relay's transaction for each batch of events, so a hook
// can enqueue follow-up jobs atomically with the events being marked dispatched.
// Hooks must not fail a batch over one bad event; return errors only for
// database trouble, which retries the whole batch.
type Hook func(ctx context.Context, tx pgx.Tx, evs []Envelope) error

// Relay moves committed outbox rows into the job queue (one job per matching
// subscriber), giving at-least-once delivery with retries and backoff.
type Relay struct {
	pool  *pgxpool.Pool
	log   *slog.Logger
	hooks []Hook
}

// AddHook registers a fan-out stage (see the notify package). Call before Run.
func (r *Relay) AddHook(h Hook) { r.hooks = append(r.hooks, h) }

func NewRelay(pool *pgxpool.Pool, log *slog.Logger) *Relay { return &Relay{pool: pool, log: log} }

func (r *Relay) Run(ctx context.Context) {
	idle := 500 * time.Millisecond
	for ctx.Err() == nil {
		n, err := r.dispatch(ctx, 200)
		if err != nil && ctx.Err() == nil {
			r.log.Error("outbox relay", "err", err)
			n = 0
		}
		if n == 200 {
			continue // backlog: go again immediately
		}
		select {
		case <-ctx.Done():
		case <-time.After(idle):
		}
	}
}

func (r *Relay) dispatch(ctx context.Context, batch int) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck

	rows, err := tx.Query(ctx, `
		SELECT id, workspace_id, type, payload, created_at, actor_id, detail FROM outbox_events
		WHERE dispatched_at IS NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, batch)
	if err != nil {
		return 0, err
	}
	var evs []Envelope
	for rows.Next() {
		var e Envelope
		if err := rows.Scan(&e.ID, &e.WorkspaceID, &e.Type, &e.Data, &e.CreatedAt, &e.ActorID, &e.Detail); err != nil {
			rows.Close()
			return 0, err
		}
		evs = append(evs, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(evs) == 0 {
		return 0, nil
	}

	type sub struct {
		id     uuid.UUID
		events []string
	}
	subs := map[uuid.UUID][]sub{} // per-batch cache: one query per workspace, not per event
	ids := make([]int64, 0, len(evs))
	for _, e := range evs {
		ids = append(ids, e.ID)
		list, ok := subs[e.WorkspaceID]
		if !ok {
			srows, err := tx.Query(ctx, `SELECT id, events FROM webhook_subscriptions WHERE workspace_id = $1 AND active`, e.WorkspaceID)
			if err != nil {
				return 0, err
			}
			for srows.Next() {
				var s sub
				if err := srows.Scan(&s.id, &s.events); err != nil {
					srows.Close()
					return 0, err
				}
				list = append(list, s)
			}
			srows.Close()
			if err := srows.Err(); err != nil {
				return 0, err
			}
			subs[e.WorkspaceID] = list
		}
		for _, s := range list {
			if !matches(s.events, e.Type) {
				continue
			}
			payload := map[string]any{"subscription_id": s.id, "event": e}
			key := fmt.Sprintf("wh:%s:%d", s.id, e.ID)
			if err := jobs.Enqueue(ctx, tx, KindWebhookDeliver, payload, jobs.UniqueKey(key), jobs.MaxAttempts(10)); err != nil {
				return 0, err
			}
		}
	}
	for _, h := range r.hooks {
		if err := h(ctx, tx, evs); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE outbox_events SET dispatched_at = now() WHERE id = ANY($1)`, ids); err != nil {
		return 0, err
	}
	return len(evs), tx.Commit(ctx)
}

// Matches reports whether an event type matches any subscription pattern
// ("*", an exact type, or a "ticket.*" style prefix).
func Matches(patterns []string, typ string) bool { return matches(patterns, typ) }

func matches(patterns []string, typ string) bool {
	for _, p := range patterns {
		if p == "*" || p == typ || (strings.HasSuffix(p, ".*") && strings.HasPrefix(typ, strings.TrimSuffix(p, "*"))) {
			return true
		}
	}
	return false
}

// ValidEventPattern accepts "*", "ticket.*" or a concrete type like "ticket.created".
func ValidEventPattern(p string) bool {
	if p == "*" {
		return true
	}
	if len(p) == 0 || len(p) > 64 {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c == '.' || c == '_' || c == '*') {
			return false
		}
	}
	return !strings.Contains(strings.TrimSuffix(p, ".*"), "*")
}

// ------------------------------------------------------------------ delivery

type Deliverer struct {
	pool   *pgxpool.Pool
	client *http.Client
}

func NewDeliverer(pool *pgxpool.Pool, allowPrivate bool) *Deliverer {
	return &Deliverer{pool: pool, client: SafeHTTPClient(allowPrivate)}
}

// SafeHTTPClient is an HTTP client for calling out to configured third-party
// URLs (webhooks, OIDC providers): it refuses non-public addresses (checked
// after DNS resolution, so rebinding is covered), never follows redirects and
// has short timeouts. allowPrivate is for tests and trusted networks only.
func SafeHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		// Control runs after DNS resolution, so a hostname that resolves (or
		// rebinds) to an internal address is still blocked.
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if !allowPrivate && blockedIP(host) {
				return errors.New("webhook target resolves to a non-public address")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext, MaxIdleConns: 100, MaxIdleConnsPerHost: 4,
			IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func blockedIP(host string) bool {
	a, err := netip.ParseAddr(host)
	if err != nil {
		return true
	}
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() || a.IsInterfaceLocalMulticast()
}

// ValidateWebhookURL performs the static checks done at subscription time.
func ValidateWebhookURL(raw string, allowPrivate bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("must be an absolute URL")
	}
	if u.Scheme != "https" && !(allowPrivate && u.Scheme == "http") {
		return errors.New("must use https")
	}
	if u.User != nil {
		return errors.New("must not contain credentials")
	}
	if a, err := netip.ParseAddr(u.Hostname()); err == nil && !allowPrivate && blockedIP(a.String()) {
		return errors.New("must not target a private or loopback address")
	}
	return nil
}

func Sign(secret string, ts int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// Handle is the jobs.Handler for KindWebhookDeliver.
func (d *Deliverer) Handle(ctx context.Context, j jobs.Job) error {
	var p struct {
		SubscriptionID uuid.UUID `json:"subscription_id"`
		Event          Envelope  `json:"event"`
	}
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	var target, secret string
	var active bool
	err := d.pool.QueryRow(ctx, `SELECT url, secret, active FROM webhook_subscriptions WHERE id = $1`, p.SubscriptionID).
		Scan(&target, &secret, &active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return nil // subscription removed or paused: drop silently
	}
	if err != nil {
		return err
	}
	body, _ := json.Marshal(p.Event)
	ts := time.Now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", jobs.ErrPermanent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Provost-Webhooks/1")
	req.Header.Set("X-Provost-Event", p.Event.Type)
	req.Header.Set("X-Provost-Delivery", strconv.FormatInt(p.Event.ID, 10))
	req.Header.Set("X-Provost-Signature", fmt.Sprintf("t=%d,v1=%s", ts, Sign(secret, ts, body)))
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == 410:
		return fmt.Errorf("%w: endpoint gone (410)", jobs.ErrPermanent)
	default:
		return fmt.Errorf("endpoint returned %d", resp.StatusCode)
	}
}

// Cleanup deletes rows that have served their purpose: dispatched events, idempotency keys, expired sessions and codes.
func Cleanup(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `DELETE FROM outbox_events WHERE dispatched_at < now() - interval '3 days'`); err != nil {
		return err
	}
	// Uploads that were never sent and that no saved draft mentions.
	if _, err := pool.Exec(ctx, `DELETE FROM staged_files f WHERE f.created_at < now() - interval '24 hours'
		AND NOT EXISTS (SELECT 1 FROM ticket_drafts d WHERE d.workspace_id = f.workspace_id AND d.owner_id = f.owner_id
		                AND strpos(d.data::text, f.id::text) > 0)`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM idempotency_keys WHERE created_at < now() - interval '24 hours'`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM inbound_messages WHERE created_at < now() - interval '30 days'`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM assertion_jtis WHERE expires_at < now()`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sso_states WHERE expires_at < now()`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sso_codes WHERE expires_at < now()`); err != nil {
		return err
	}
	// Short-lived credentials, kept a week after expiry for troubleshooting. Personal and service tokens stay:
	// their owners list them. The audit log keeps its own record and does not reference these rows.
	if _, err := pool.Exec(ctx, `DELETE FROM api_tokens WHERE kind IN ('session', 'assertion', 'oauth') AND expires_at < now() - interval '7 days'`); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `DELETE FROM oauth_codes WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, `DELETE FROM oauth_refresh_tokens WHERE expires_at < now()`)
	return err
}
