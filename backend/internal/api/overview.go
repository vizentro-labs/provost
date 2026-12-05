package api

import (
	"net/http"
	"time"

	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

var startedAt = time.Now()

// adminOverview is the admin landing page: is the platform healthy, and who and what is in it.
// Uptime and the queue are this replica's and the shared database's view; the rest is workspace data.
func (s *Server) adminOverview(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	ctx := r.Context()
	ws := p.WorkspaceID
	out := map[string]any{}

	t0 := time.Now()
	if err := s.pool.Ping(ctx); err != nil {
		return err
	}
	out["server"] = map[string]any{
		"started_at": startedAt.UTC(), "uptime_seconds": int64(time.Since(startedAt).Seconds()),
		"database_ms": float64(time.Since(t0).Microseconds()) / 1000, "mcp_enabled": s.cfg.MCPEnabled,
	}

	var queued, running, dead, outbox, hooks int64
	var oldest *float64
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE state='queued'), count(*) FILTER (WHERE state='running'), count(*) FILTER (WHERE state='dead'),
		extract(epoch FROM now() - min(run_at) FILTER (WHERE state='queued' AND run_at <= now()))
		FROM jobs`).Scan(&queued, &running, &dead, &oldest); err != nil {
		return err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE dispatched_at IS NULL`).Scan(&outbox); err != nil {
		return err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM webhook_subscriptions WHERE workspace_id=$1 AND active`, ws).Scan(&hooks); err != nil {
		return err
	}
	out["queue"] = map[string]any{"queued": queued, "running": running, "dead": dead, "oldest_waiting_seconds": oldest, "events_waiting": outbox, "webhooks": hooks}

	var humans, agents, services, inactive, tokens int64
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE active AND kind='human'), count(*) FILTER (WHERE active AND kind='agent'),
		count(*) FILTER (WHERE active AND kind NOT IN ('human','agent')), count(*) FILTER (WHERE NOT active)
		FROM users WHERE workspace_id=$1`, ws).Scan(&humans, &agents, &services, &inactive); err != nil {
		return err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE workspace_id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, ws).Scan(&tokens); err != nil {
		return err
	}
	roles := []map[string]any{}
	rr, err := s.pool.Query(ctx, `SELECT role, count(*) FROM users WHERE workspace_id=$1 AND active GROUP BY role ORDER BY role`, ws)
	if err != nil {
		return err
	}
	for rr.Next() {
		var role string
		var n int64
		if err := rr.Scan(&role, &n); err != nil {
			rr.Close()
			return err
		}
		roles = append(roles, map[string]any{"role": role, "count": n})
	}
	rr.Close()
	out["people"] = map[string]any{"humans": humans, "ai_agents": agents, "service_accounts": services, "deactivated": inactive, "active_tokens": tokens, "by_role": roles}

	teams := []map[string]any{}
	tr, err := s.pool.Query(ctx, `SELECT t.id, t.name, count(m.user_id), t.id = w.default_team_id,
		(SELECT count(*) FROM tickets k WHERE k.workspace_id=t.workspace_id AND k.team_id=t.id AND k.status NOT IN ('closed','cancelled'))
		FROM teams t JOIN workspaces w ON w.id=t.workspace_id LEFT JOIN team_members m ON m.team_id=t.id
		WHERE t.workspace_id=$1 GROUP BY t.id, t.name, w.default_team_id ORDER BY t.name LIMIT 50`, ws)
	if err != nil {
		return err
	}
	for tr.Next() {
		var id any
		var name string
		var members, open int64
		var def *bool
		if err := tr.Scan(&id, &name, &members, &def, &open); err != nil {
			tr.Close()
			return err
		}
		teams = append(teams, map[string]any{"id": id, "name": name, "members": members, "open_tickets": open, "default": def != nil && *def})
	}
	tr.Close()
	out["teams"] = teams

	var open, created24, resolved7, unrouted int64
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status NOT IN ('closed','cancelled')), count(*) FILTER (WHERE created_at > now() - interval '24 hours'),
		count(*) FILTER (WHERE resolved_at > now() - interval '7 days'),
		count(*) FILTER (WHERE team_id IS NULL AND status NOT IN ('closed','cancelled'))
		FROM tickets WHERE workspace_id=$1`, ws).Scan(&open, &created24, &resolved7, &unrouted); err != nil {
		return err
	}
	var audit24 int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND created_at > now() - interval '24 hours'`, ws).Scan(&audit24); err != nil {
		return err
	}
	out["tickets"] = map[string]any{"open": open, "created_24h": created24, "resolved_7d": resolved7, "without_team": unrouted, "audit_events_24h": audit24}

	httpx.WriteJSON(w, 200, out)
	return nil
}
