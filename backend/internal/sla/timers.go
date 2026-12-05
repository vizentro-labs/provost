package sla

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
)

// Ticket is the slice of a ticket the engine needs (avoids an import cycle).
type Ticket struct {
	ID          uuid.UUID
	WorkspaceID uuid.UUID
	Kind        string
	Number      string
	Priority    int
	Status      string
	CreatedAt   time.Time
}

type Timer struct {
	Metric     string     `json:"metric"`
	StartedAt  time.Time  `json:"started_at"`
	DueAt      time.Time  `json:"due_at"`
	PausedAt   *time.Time `json:"paused_at"`
	MetAt      *time.Time `json:"met_at"`
	BreachedAt *time.Time `json:"breached_at"`
	State      string     `json:"state"` // running | paused | met | breached | met_late
}

func (t *Timer) derive() {
	switch {
	case t.MetAt != nil && t.BreachedAt != nil:
		t.State = "met_late"
	case t.MetAt != nil:
		t.State = "met"
	case t.BreachedAt != nil:
		t.State = "breached"
	case t.PausedAt != nil:
		t.State = "paused"
	default:
		t.State = "running"
	}
}

// Apply (re)computes timers for a ticket from the first matching active policy.
// Timers already met or breached are preserved; running ones are recomputed
// from the ticket's creation time plus the business time already spent paused, so a
// priority change re-targets the SLA without losing pause credit.
func Apply(ctx context.Context, tx db.Querier, t Ticket) error {
	var (
		policyID   uuid.UUID
		respMin    *int
		resMin     *int
		tz         *string
		windowsRaw []byte
	)
	err := tx.QueryRow(ctx, `
		SELECT p.id, p.response_minutes, p.resolution_minutes, c.timezone, c.windows
		FROM sla_policies p
		LEFT JOIN sla_calendars c ON c.workspace_id = p.workspace_id AND c.id = p.calendar_id
		WHERE p.workspace_id = $1 AND p.active AND $2 = ANY(p.kinds) AND $3 = ANY(p.priorities)
		ORDER BY p.position, p.id LIMIT 1`, t.WorkspaceID, t.Kind, int16(t.Priority)).
		Scan(&policyID, &respMin, &resMin, &tz, &windowsRaw)
	noPolicy := err == pgx.ErrNoRows
	if err != nil && !noPolicy {
		return err
	}
	// Keep what the old timers already know: when a pause began and how much business time was
	// paused, so re-targeting (a priority change) does not throw the pause credit away.
	type carried struct {
		pausedAt *time.Time
		total    time.Duration
	}
	prior := map[string]carried{}
	pr, err := tx.Query(ctx, `SELECT metric, paused_at, paused_total_s FROM ticket_sla_timers
		WHERE ticket_id = $1 AND met_at IS NULL AND breached_at IS NULL`, t.ID)
	if err != nil {
		return err
	}
	for pr.Next() {
		var (
			metric string
			p      *time.Time
			secs   int64
		)
		if err := pr.Scan(&metric, &p, &secs); err != nil {
			pr.Close()
			return err
		}
		prior[metric] = carried{p, time.Duration(secs) * time.Second}
	}
	pr.Close()
	if err := pr.Err(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ticket_sla_timers
		WHERE ticket_id = $1 AND met_at IS NULL AND breached_at IS NULL`, t.ID); err != nil {
		return err
	}
	if noPolicy {
		return nil
	}
	var cal *Calendar
	if tz != nil {
		if cal, err = ParseCalendar(*tz, windowsRaw); err != nil {
			return err
		}
	}
	for _, m := range []struct {
		metric  string
		minutes *int
	}{{"response", respMin}, {"resolution", resMin}} {
		if m.minutes == nil {
			continue
		}
		c := prior[m.metric]
		var pausedAt *time.Time
		if t.Status == "pending" {
			pausedAt = c.pausedAt // keep when this pause began
			if pausedAt == nil {
				now := time.Now()
				pausedAt = &now
			}
		}
		due := cal.Add(t.CreatedAt, time.Duration(*m.minutes)*time.Minute+c.total)
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_sla_timers (id, workspace_id, ticket_id, policy_id, metric, started_at, due_at, paused_at, paused_total_s)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (ticket_id, metric) DO NOTHING`,
			uuid.Must(uuid.NewV7()), t.WorkspaceID, t.ID, policyID, m.metric, t.CreatedAt, due, pausedAt, int64(c.total/time.Second)); err != nil {
			return err
		}
	}
	return nil
}

// MarkMet stops a timer. If it is already past due, it is recorded as breached
// at its due time so the verdict does not depend on scanner timing.
func MarkMet(ctx context.Context, tx db.Querier, ticketID uuid.UUID, metric string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE ticket_sla_timers
		SET met_at = $3,
		    breached_at = CASE WHEN breached_at IS NULL AND due_at < $3 AND paused_at IS NULL THEN due_at ELSE breached_at END
		WHERE ticket_id = $1 AND metric = $2 AND met_at IS NULL`, ticketID, metric, now)
	return err
}

// Pause freezes running timers (ticket went to "pending").
func Pause(ctx context.Context, tx db.Querier, ticketID uuid.UUID, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE ticket_sla_timers SET paused_at = $2
		WHERE ticket_id = $1 AND met_at IS NULL AND breached_at IS NULL AND paused_at IS NULL`, ticketID, now)
	return err
}

// Resume unfreezes timers, pushing due_at out by the BUSINESS time spent paused.
func Resume(ctx context.Context, tx db.Querier, ticketID uuid.UUID, now time.Time) error {
	rows, err := tx.Query(ctx, `
		SELECT s.id, s.due_at, s.paused_at, c.timezone, c.windows
		FROM ticket_sla_timers s
		LEFT JOIN sla_policies p ON p.workspace_id = s.workspace_id AND p.id = s.policy_id
		LEFT JOIN sla_calendars c ON c.workspace_id = p.workspace_id AND c.id = p.calendar_id
		WHERE s.ticket_id = $1 AND s.paused_at IS NOT NULL AND s.met_at IS NULL
		FOR UPDATE OF s`, ticketID)
	if err != nil {
		return err
	}
	type upd struct {
		id     uuid.UUID
		due    time.Time
		paused time.Duration
	}
	var updates []upd
	for rows.Next() {
		var (
			id      uuid.UUID
			due, p  time.Time
			tz      *string
			windows []byte
		)
		if err := rows.Scan(&id, &due, &p, &tz, &windows); err != nil {
			rows.Close()
			return err
		}
		var cal *Calendar
		if tz != nil {
			if cal, err = ParseCalendar(*tz, windows); err != nil {
				rows.Close()
				return err
			}
		}
		paused := cal.Between(p, now)
		updates = append(updates, upd{id, cal.Add(due, paused), paused})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, u := range updates {
		if _, err := tx.Exec(ctx, `UPDATE ticket_sla_timers SET due_at = $2, paused_at = NULL, paused_total_s = paused_total_s + $3 WHERE id = $1`, u.id, u.due, int64(u.paused/time.Second)); err != nil {
			return err
		}
	}
	return nil
}

func ForTicket(ctx context.Context, q db.Querier, ticketID uuid.UUID) ([]Timer, error) {
	rows, err := q.Query(ctx, `
		SELECT metric, started_at, due_at, paused_at, met_at, breached_at
		FROM ticket_sla_timers WHERE ticket_id = $1 ORDER BY metric DESC`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Timer{}
	for rows.Next() {
		var t Timer
		if err := rows.Scan(&t.Metric, &t.StartedAt, &t.DueAt, &t.PausedAt, &t.MetAt, &t.BreachedAt); err != nil {
			return nil, err
		}
		t.derive()
		out = append(out, t)
	}
	return out, rows.Err()
}

// ScanBreaches marks overdue running timers as breached and emits an event for
// each. Safe to run concurrently on any number of replicas (SKIP LOCKED).
func ScanBreaches(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, batch int) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	rows, err := tx.Query(ctx, `
		WITH due AS (
			SELECT id FROM ticket_sla_timers
			WHERE due_at <= now() AND met_at IS NULL AND breached_at IS NULL AND paused_at IS NULL
			ORDER BY due_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		UPDATE ticket_sla_timers s SET breached_at = s.due_at
		FROM due WHERE s.id = due.id
		RETURNING s.workspace_id, s.ticket_id, s.metric, s.due_at`, batch)
	if err != nil {
		return 0, err
	}
	type hit struct {
		ws, ticket uuid.UUID
		metric     string
		due        time.Time
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.ws, &h.ticket, &h.metric, &h.due); err != nil {
			rows.Close()
			return 0, err
		}
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, h := range hits {
		payload := map[string]any{"ticket_id": h.ticket, "metric": h.metric, "due_at": h.due}
		if err := events.Emit(ctx, tx, h.ws, "ticket.sla_breached", "ticket", h.ticket, payload); err != nil {
			return 0, err
		}
		if err := addHistory(ctx, tx, h.ws, h.ticket, "ticket.sla_breached", payload); err != nil {
			return 0, err
		}
	}
	return len(hits), tx.Commit(ctx)
}

// ScanWarnings emits one "ticket.sla_warning" for each running timer that has
// used three quarters of its target. Safe on any number of replicas.
func ScanWarnings(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, batch int) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	rows, err := tx.Query(ctx, `
		WITH near AS (
			SELECT id FROM ticket_sla_timers
			WHERE warned_at IS NULL AND met_at IS NULL AND breached_at IS NULL AND paused_at IS NULL
			  AND due_at > now() AND now() >= started_at + (due_at - started_at) * 0.75
			ORDER BY due_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		UPDATE ticket_sla_timers s SET warned_at = now()
		FROM near WHERE s.id = near.id
		RETURNING s.workspace_id, s.ticket_id, s.metric, s.due_at`, batch)
	if err != nil {
		return 0, err
	}
	type hit struct {
		ws, ticket uuid.UUID
		metric     string
		due        time.Time
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.ws, &h.ticket, &h.metric, &h.due); err != nil {
			rows.Close()
			return 0, err
		}
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, h := range hits {
		payload := map[string]any{"ticket_id": h.ticket, "metric": h.metric, "due_at": h.due}
		if err := events.Emit(ctx, tx, h.ws, "ticket.sla_warning", "ticket", h.ticket, payload); err != nil {
			return 0, err
		}
		if err := addHistory(ctx, tx, h.ws, h.ticket, "ticket.sla_warning", payload); err != nil {
			return 0, err
		}
	}
	return len(hits), tx.Commit(ctx)
}

// addHistory writes a system entry (no actor) to the ticket's history so staff see SLA warnings
// and breaches in the timeline, not only in webhooks.
func addHistory(ctx context.Context, tx pgx.Tx, ws, ticket uuid.UUID, typ string, payload map[string]any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data)
		VALUES ($1,$2,$3,NULL,$4,$5)`, uuid.Must(uuid.NewV7()), ws, ticket, typ, b)
	return err
}
