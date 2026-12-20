package api

import (
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/jobs"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/notify"
	"github.com/vizentro-labs/provost/internal/secrets"
)

// NewNotifier builds the notification service from configuration. box may be
// nil when PROVOST_SECRET_KEY is unset (chat channels then cannot be used).
func NewNotifier(cfg *config.Config, pool *pgxpool.Pool, box *secrets.Box, log *slog.Logger, lic *licence.Manager) *notify.Service {
	return notify.New(pool, notify.Config{
		Box: box, Client: events.SafeHTTPClient(cfg.AllowPrivateWebhooks), AllowPrivate: cfg.AllowPrivateWebhooks,
		SMTP: notify.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword,
			From: cfg.SMTPFrom, Security: cfg.SMTPSecurity},
		TicketURL: cfg.TicketURLTemplate, ReplyTo: cfg.InboundAddress,
		SenderName: brandName(pool, lic, log),
	}, log)
}

// ------------------------------------------------------------------- channels

type channelDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Host      string    `json:"url_host"` // the URL itself is a secret and is never returned
	Events    []string  `json:"events"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

const channelCols = `id, name, type, url_host, events, active, created_at`

func scanChannel(r pgx.Row) (*channelDTO, error) {
	var c channelDTO
	err := r.Scan(&c.ID, &c.Name, &c.Type, &c.Host, &c.Events, &c.Active, &c.CreatedAt)
	return &c, err
}

// validateChannelURL checks where a channel posts. Chat types take an incoming-webhook URL (Slack and Discord only on
// their own hosts; Teams Workflows webhooks live on varying hosts); email takes up to 20 comma-separated addresses.
func (s *Server) validateChannelURL(typ, raw string) string {
	if typ == "email" {
		addrs := splitAddrs(raw)
		if len(addrs) == 0 || len(addrs) > 20 || len(raw) > 2000 {
			return "1 to 20 email addresses, separated by commas"
		}
		for _, a := range addrs {
			if _, err := mail.ParseAddress(a); err != nil || strings.ContainsAny(a, "\r\n<>\",;") {
				return a + " is not a plain email address"
			}
		}
		return ""
	}
	if err := events.ValidateWebhookURL(raw, s.cfg.AllowPrivateWebhooks); err != nil {
		return err.Error()
	}
	u, _ := url.Parse(raw)
	switch typ {
	case "slack":
		if !s.cfg.AllowPrivateWebhooks && u.Hostname() != "hooks.slack.com" {
			return "a Slack incoming webhook URL looks like https://hooks.slack.com/services/..."
		}
	case "discord":
		h := u.Hostname()
		if !s.cfg.AllowPrivateWebhooks && !(h == "discord.com" || h == "discordapp.com" || strings.HasSuffix(h, ".discord.com") || strings.HasSuffix(h, ".discordapp.com")) {
			return "a Discord webhook URL looks like https://discord.com/api/webhooks/..."
		}
	}
	return ""
}

// splitAddrsOrSelf normalises an email list (spaces, trailing commas) and leaves a URL alone.
func splitAddrsOrSelf(typ, raw string) []string {
	if typ == "email" {
		return splitAddrs(raw)
	}
	return []string{raw}
}

func splitAddrs(raw string) []string {
	var out []string
	for _, a := range strings.Split(raw, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// channelHost is what the console shows for a destination whose URL or address list stays secret.
func channelHost(typ, raw string) string {
	if typ == "email" {
		a := splitAddrs(raw)
		if len(a) > 1 {
			return a[0] + " +" + strconv.Itoa(len(a)-1)
		}
		return a[0]
	}
	u, _ := url.Parse(raw)
	return u.Hostname()
}

func validEvents(evs []string) bool {
	if len(evs) == 0 || len(evs) > 20 {
		return false
	}
	for _, e := range evs {
		if !events.ValidEventPattern(e) {
			return false
		}
	}
	return true
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+channelCols+` FROM notification_channels WHERE workspace_id=$1 ORDER BY name`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*channelDTO{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return err
		}
		out = append(out, c)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if s.box == nil {
		return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY to store notification channel URLs encrypted")
	}
	var in struct {
		Name   string   `json:"name"`
		Type   string   `json:"type"`
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	if !slices.Contains([]string{"slack", "teams", "discord", "email"}, in.Type) {
		f["type"] = "must be slack, teams, discord or email"
	} else if msg := s.validateChannelURL(in.Type, in.URL); msg != "" {
		f["url"] = msg
	}
	if in.Events == nil {
		in.Events = []string{"ticket.*"}
	}
	if !validEvents(in.Events) {
		f["events"] = "1 to 20 patterns such as ticket.created or ticket.*"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	in.URL = strings.Join(splitAddrsOrSelf(in.Type, in.URL), ",")
	id := uuid.Must(uuid.NewV7())
	var c *channelDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		c, err = scanChannel(tx.QueryRow(r.Context(), `
			INSERT INTO notification_channels (id, workspace_id, name, type, url_enc, url_host, events)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+channelCols, id, p.WorkspaceID, in.Name, in.Type, s.box.Seal([]byte(in.URL), id[:]), channelHost(in.Type, in.URL), in.Events))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "notification_channel.created", EntityType: "notification_channel", EntityID: &id,
			Data: map[string]any{"name": c.Name, "type": c.Type, "host": c.Host, "events": c.Events}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, c)
	return nil
}

func (s *Server) patchChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name   *string   `json:"name"`
		URL    *string   `json:"url"`
		Events *[]string `json:"events"`
		Active *bool     `json:"active"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var c *channelDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var typ string
		var enc []byte
		cur, err := scanChannel(tx.QueryRow(r.Context(), `SELECT `+channelCols+` FROM notification_channels WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("notification channel")
		}
		if err != nil {
			return err
		}
		typ = cur.Type
		f := map[string]string{}
		if in.Name != nil {
			if n := strings.TrimSpace(*in.Name); n == "" || len(n) > 100 {
				f["name"] = "required, at most 100 characters"
			} else {
				cur.Name = n
			}
		}
		if in.Events != nil {
			if !validEvents(*in.Events) {
				f["events"] = "1 to 20 patterns such as ticket.created or ticket.*"
			}
			cur.Events = *in.Events
		}
		if in.Active != nil {
			cur.Active = *in.Active
		}
		if in.URL != nil {
			if s.box == nil {
				return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY first")
			}
			if msg := s.validateChannelURL(typ, *in.URL); msg != "" {
				f["url"] = msg
			} else {
				v := strings.Join(splitAddrsOrSelf(typ, *in.URL), ",")
				cur.Host = channelHost(typ, v)
				enc = s.box.Seal([]byte(v), id[:])
			}
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if enc != nil {
			_, err = tx.Exec(r.Context(), `UPDATE notification_channels SET url_enc=$3, url_host=$4 WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id, enc, cur.Host)
			if err != nil {
				return err
			}
		}
		c, err = scanChannel(tx.QueryRow(r.Context(), `UPDATE notification_channels SET name=$3, events=$4, active=$5, updated_at=now()
			WHERE workspace_id=$1 AND id=$2 RETURNING `+channelCols, p.WorkspaceID, id, cur.Name, cur.Events, cur.Active))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "notification_channel.updated", EntityType: "notification_channel", EntityID: &id,
			Data: map[string]any{"name": c.Name, "events": c.Events, "active": c.Active, "url_changed": enc != nil}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, c)
	return nil
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "notification_channels", "notification_channel.deleted", "notification_channel")
}

// testChannel posts a sample message so admins can confirm a channel works.
func (s *Server) testChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var typ string
	var enc []byte
	if err := s.pool.QueryRow(r.Context(), `SELECT type, url_enc FROM notification_channels WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id).Scan(&typ, &enc); err == pgx.ErrNoRows {
		return httpx.NotFound("notification channel")
	} else if err != nil {
		return err
	}
	if err := s.notify.SendTest(r.Context(), id, typ, enc); err != nil {
		return httpx.NewError(502, "channel_failed", "the channel did not accept the test message: "+strings.TrimPrefix(err.Error(), jobs.ErrPermanent.Error()+": "))
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

// ---------------------------------------------------------------- preferences

type prefsDTO struct {
	EmailEnabled bool     `json:"email_enabled"`
	Events       []string `json:"events"`
	EmailReady   bool     `json:"email_configured"` // false when the server has no SMTP relay
}

func (s *Server) getPrefs(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	d := prefsDTO{EmailEnabled: true, Events: notify.DefaultEmailEvents, EmailReady: s.cfg.SMTPHost != ""}
	err := s.pool.QueryRow(r.Context(), `SELECT email_enabled, events FROM notification_prefs WHERE workspace_id=$1 AND user_id=$2`, p.WorkspaceID, p.UserID).
		Scan(&d.EmailEnabled, &d.Events)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

func (s *Server) putPrefs(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		EmailEnabled *bool     `json:"email_enabled"`
		Events       *[]string `json:"events"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	d := prefsDTO{EmailEnabled: true, Events: slices.Clone(notify.DefaultEmailEvents), EmailReady: s.cfg.SMTPHost != ""}
	_ = s.pool.QueryRow(r.Context(), `SELECT email_enabled, events FROM notification_prefs WHERE workspace_id=$1 AND user_id=$2`, p.WorkspaceID, p.UserID).Scan(&d.EmailEnabled, &d.Events)
	if in.EmailEnabled != nil {
		d.EmailEnabled = *in.EmailEnabled
	}
	if in.Events != nil {
		if !validEvents(*in.Events) {
			return httpx.Invalid(map[string]string{"events": "1 to 20 patterns such as ticket.commented or ticket.*"})
		}
		d.Events = *in.Events
	}
	if _, err := s.pool.Exec(r.Context(), `
		INSERT INTO notification_prefs (workspace_id, user_id, email_enabled, events) VALUES ($1,$2,$3,$4)
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET email_enabled=$3, events=$4, updated_at=now()`,
		p.WorkspaceID, p.UserID, d.EmailEnabled, d.Events); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}
