package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/sla"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// -------------------------------------------------------------- calendars

type calendarDTO struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	Timezone  string          `json:"timezone"`
	Windows   json.RawMessage `json:"windows"`
	CreatedAt time.Time       `json:"created_at"`
}

func (s *Server) listCalendars(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT id, name, timezone, windows, created_at FROM sla_calendars WHERE workspace_id=$1 ORDER BY name`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []calendarDTO{}
	for rows.Next() {
		var c calendarDTO
		if err := rows.Scan(&c.ID, &c.Name, &c.Timezone, &c.Windows, &c.CreatedAt); err != nil {
			return err
		}
		out = append(out, c)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) createCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name     string       `json:"name"`
		Timezone string       `json:"timezone"`
		Windows  []sla.Window `json:"windows"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	if _, err := sla.NewCalendar(in.Timezone, in.Windows); err != nil {
		f["windows"] = err.Error()
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	wb, _ := json.Marshal(in.Windows)
	c := calendarDTO{ID: uuid.Must(uuid.NewV7()), Name: in.Name, Timezone: in.Timezone, Windows: wb}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `INSERT INTO sla_calendars (id, workspace_id, name, timezone, windows) VALUES ($1,$2,$3,$4,$5) RETURNING created_at`,
			c.ID, p.WorkspaceID, c.Name, c.Timezone, wb).Scan(&c.CreatedAt); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "sla.calendar_created", EntityType: "sla_calendar", EntityID: &c.ID})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, c)
	return nil
}

func (s *Server) deleteCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "sla_calendars", "sla.calendar_deleted", "calendar")
}

func (s *Server) deleteByID(w http.ResponseWriter, r *http.Request, p *auth.Principal, table, action, what string) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM `+table+` WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound(what)
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: what, EntityID: &id})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// --------------------------------------------------------------- policies

type policyDTO struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	Kinds             []string   `json:"kinds"`
	Priorities        []int16    `json:"priorities"`
	ResponseMinutes   *int       `json:"response_minutes"`
	ResolutionMinutes *int       `json:"resolution_minutes"`
	CalendarID        *uuid.UUID `json:"calendar_id"`
	Position          int        `json:"position"`
	Active            bool       `json:"active"`
	CreatedAt         time.Time  `json:"created_at"`
}

const policyCols = `id, name, kinds, priorities, response_minutes, resolution_minutes, calendar_id, position, active, created_at`

func scanPolicy(r pgx.Row) (*policyDTO, error) {
	var p policyDTO
	err := r.Scan(&p.ID, &p.Name, &p.Kinds, &p.Priorities, &p.ResponseMinutes, &p.ResolutionMinutes, &p.CalendarID, &p.Position, &p.Active, &p.CreatedAt)
	return &p, err
}

func (s *Server) listPolicies(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+policyCols+` FROM sla_policies WHERE workspace_id=$1 ORDER BY position, id`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*policyDTO{}
	for rows.Next() {
		x, err := scanPolicy(rows)
		if err != nil {
			return err
		}
		out = append(out, x)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

type policyInput struct {
	Name              *string    `json:"name"`
	Kinds             []string   `json:"kinds"`
	Priorities        []int16    `json:"priorities"`
	ResponseMinutes   *int       `json:"response_minutes"`
	ResolutionMinutes *int       `json:"resolution_minutes"`
	CalendarID        *uuid.UUID `json:"calendar_id"`
	Position          *int       `json:"position"`
	Active            *bool      `json:"active"`
}

func (in *policyInput) validate(creating bool) error {
	f := map[string]string{}
	if creating && (in.Name == nil || strings.TrimSpace(*in.Name) == "") {
		f["name"] = "required"
	}
	if creating && len(in.Kinds) == 0 {
		f["kinds"] = "required"
	}
	for _, k := range in.Kinds {
		if !ticket.ValidKind(k) {
			f["kinds"] = "unknown kind: " + k
		}
	}
	if creating && in.Priorities == nil {
		in.Priorities = []int16{1, 2, 3, 4}
	}
	for _, pr := range in.Priorities {
		if pr < 1 || pr > 4 {
			f["priorities"] = "must be between 1 and 4"
		}
	}
	if in.ResponseMinutes != nil && (*in.ResponseMinutes < 1 || *in.ResponseMinutes > 525600) {
		f["response_minutes"] = "must be between 1 and 525600"
	}
	if in.ResolutionMinutes != nil && (*in.ResolutionMinutes < 1 || *in.ResolutionMinutes > 525600) {
		f["resolution_minutes"] = "must be between 1 and 525600"
	}
	if creating && in.ResponseMinutes == nil && in.ResolutionMinutes == nil {
		f["response_minutes"] = "set at least one of response_minutes or resolution_minutes"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	return nil
}

func (s *Server) createPolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in policyInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if err := in.validate(true); err != nil {
		return err
	}
	pos, active := 100, true
	if in.Position != nil {
		pos = *in.Position
	}
	if in.Active != nil {
		active = *in.Active
	}
	var out *policyDTO
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		out, err = scanPolicy(tx.QueryRow(r.Context(), `
			INSERT INTO sla_policies (id, workspace_id, name, kinds, priorities, response_minutes, resolution_minutes, calendar_id, position, active)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+policyCols,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, strings.TrimSpace(*in.Name), in.Kinds, in.Priorities,
			in.ResponseMinutes, in.ResolutionMinutes, in.CalendarID, pos, active))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "sla.policy_created", EntityType: "sla_policy", EntityID: &out.ID, Data: out})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, out)
	return nil
}

func (s *Server) patchPolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in policyInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if err := in.validate(false); err != nil {
		return err
	}
	var out *policyDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := scanPolicy(tx.QueryRow(r.Context(), `SELECT `+policyCols+` FROM sla_policies WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("policy")
		}
		if err != nil {
			return err
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
		}
		if in.Kinds != nil {
			cur.Kinds = in.Kinds
		}
		if in.Priorities != nil {
			cur.Priorities = in.Priorities
		}
		if in.ResponseMinutes != nil {
			cur.ResponseMinutes = in.ResponseMinutes
		}
		if in.ResolutionMinutes != nil {
			cur.ResolutionMinutes = in.ResolutionMinutes
		}
		if in.CalendarID != nil {
			cur.CalendarID = in.CalendarID
		}
		if in.Position != nil {
			cur.Position = *in.Position
		}
		if in.Active != nil {
			cur.Active = *in.Active
		}
		out, err = scanPolicy(tx.QueryRow(r.Context(), `
			UPDATE sla_policies SET name=$3, kinds=$4, priorities=$5, response_minutes=$6, resolution_minutes=$7,
			       calendar_id=$8, position=$9, active=$10
			WHERE workspace_id=$1 AND id=$2 RETURNING `+policyCols,
			p.WorkspaceID, id, cur.Name, cur.Kinds, cur.Priorities, cur.ResponseMinutes, cur.ResolutionMinutes, cur.CalendarID, cur.Position, cur.Active))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "sla.policy_updated", EntityType: "sla_policy", EntityID: &out.ID, Data: out})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

func (s *Server) deletePolicy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "sla_policies", "sla.policy_deleted", "policy")
}

// --------------------------------------------------------------- webhooks

type webhookDTO struct {
	ID        uuid.UUID `json:"id"`
	URL       string    `json:"url"`
	Events    []string  `json:"events"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT id, url, events, active, created_at FROM webhook_subscriptions WHERE workspace_id=$1 ORDER BY id DESC`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []webhookDTO{}
	for rows.Next() {
		var x webhookDTO
		if err := rows.Scan(&x.ID, &x.URL, &x.Events, &x.Active, &x.CreatedAt); err != nil {
			return err
		}
		out = append(out, x)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if err := events.ValidateWebhookURL(in.URL, s.cfg.AllowPrivateWebhooks); err != nil {
		f["url"] = err.Error()
	}
	if len(in.Events) == 0 {
		in.Events = []string{"*"}
	}
	if slices.ContainsFunc(in.Events, func(e string) bool { return !events.ValidEventPattern(e) }) || len(in.Events) > 20 {
		f["events"] = `use "*", "ticket.*" or concrete types like "ticket.created" (at most 20)`
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	secret := "whsec_" + base64.RawURLEncoding.EncodeToString(b)
	x := webhookDTO{ID: uuid.Must(uuid.NewV7()), URL: in.URL, Events: in.Events, Active: true}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `INSERT INTO webhook_subscriptions (id, workspace_id, url, secret, events) VALUES ($1,$2,$3,$4,$5) RETURNING created_at`,
			x.ID, p.WorkspaceID, x.URL, secret, x.Events).Scan(&x.CreatedAt); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "webhook.created", EntityType: "webhook", EntityID: &x.ID, Data: map[string]any{"url": x.URL}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"webhook": x, "secret": secret}) // secret shown once
	return nil
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "webhook_subscriptions", "webhook.deleted", "webhook")
}
