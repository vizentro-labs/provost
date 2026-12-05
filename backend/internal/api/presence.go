package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Presence: which colleagues have this ticket open. The page sends a heartbeat every ~20s;
// anyone seen in the last 45s counts as viewing. Staff see staff; requesters take no part,
// so an end user never learns who on the team is looking at their ticket.

const viewerWindow = "45 seconds"

type viewer struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	Since  time.Time `json:"last_seen"`
}

func (s *Server) presenceHeartbeat(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	ctx := r.Context()
	empty := map[string]any{"data": []viewer{}, "marker": ""}
	if p.IsRequester() {
		httpx.WriteJSON(w, 200, empty)
		return nil
	}
	t, err := s.tickets.Get(ctx, p, r.PathValue("ref")) // 404 for a ticket this person may not see
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO ticket_viewers (ticket_id, user_id, last_seen) VALUES ($1,$2,now())
		ON CONFLICT (ticket_id, user_id) DO UPDATE SET last_seen = now()`, t.ID, p.UserID); err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM ticket_viewers WHERE last_seen < now() - interval '10 minutes'`)
	rows, err := s.pool.Query(ctx, `SELECT u.id, coalesce(nullif(u.name,''), u.email), u.kind, v.last_seen
		FROM ticket_viewers v JOIN users u ON u.id = v.user_id
		WHERE v.ticket_id = $1 AND v.user_id <> $2 AND v.last_seen > now() - interval '`+viewerWindow+`' AND u.workspace_id = $3
		ORDER BY v.last_seen DESC LIMIT 20`, t.ID, p.UserID, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []viewer{}
	for rows.Next() {
		var v viewer
		if err := rows.Scan(&v.UserID, &v.Name, &v.Kind, &v.Since); err != nil {
			return err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// marker changes whenever the ticket or its conversation does, so open pages know to refresh.
	var marker string
	if err := s.pool.QueryRow(ctx, `SELECT t.version::text || '-' || (SELECT count(*) FROM ticket_comments c WHERE c.ticket_id = t.id)::text
		|| '-' || (SELECT count(*) FROM ticket_events e WHERE e.ticket_id = t.id)::text FROM tickets t WHERE t.id = $1`, t.ID).Scan(&marker); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out, "marker": marker})
	return nil
}

func (s *Server) presenceLeave(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM ticket_viewers WHERE ticket_id=$1 AND user_id=$2`, t.ID, p.UserID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
