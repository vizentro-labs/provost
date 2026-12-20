// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/mcp"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// agentEvent is one governed request. It never holds the body, the arguments or ticket text.
type agentEvent struct {
	ID, WorkspaceID, UserID     uuid.UUID
	App                         string
	Action, Route, Tool, Target string
	Write                       bool
	Decision                    string
	Status                      int
	Start                       time.Time
	Took                        time.Duration
	RequestID                   string
	Parent                      oteltrace.SpanContext
}

type callerSpanKey struct{} // context key: the span the caller said it is in

func (s *Server) logAgent(w *statusWriter, r *http.Request, p *auth.Principal, pattern string, act action, decision string, start time.Time) {
	if !s.lic.Allows(licence.AgentGovernance) {
		return
	}
	target := r.PathValue("ref")
	if target == "" {
		target = r.PathValue("id")
	}
	if len(target) > 200 {
		target = target[:200]
	}
	status := w.status
	if status == 0 {
		status = 200
	}
	sc, _ := r.Context().Value(callerSpanKey{}).(oteltrace.SpanContext)
	e := agentEvent{ID: uuid.Must(uuid.NewV7()), WorkspaceID: p.WorkspaceID, UserID: p.UserID, App: p.OAuthClient, Action: act.Key, Route: pattern,
		Tool: mcp.ToolName(r.Context()), Target: target, Write: act.Write, Decision: decision, Status: status, Start: start, Took: time.Since(start),
		RequestID: p.RequestID, Parent: sc}
	for _, ch := range []chan agentEvent{s.agents.log, s.agents.traces} {
		select {
		case ch <- e:
		default: // full: losing a row is better than holding up a request
		}
	}
}

func (s *Server) startAgentLog() {
	s.agents.stopped.Add(2)
	go func() {
		defer s.agents.stopped.Done()
		s.drain(s.agents.log, 2*time.Second, s.writeActivity)
	}()
	go func() {
		defer s.agents.stopped.Done()
		s.drain(s.agents.traces, 5*time.Second, s.sendTraces)
	}()
}

// Close writes what is still in memory. Call it once no more requests are served.
func (s *Server) Close() {
	s.agents.stopOnce.Do(func() { close(s.agents.stop) })
	s.agents.stopped.Wait()
}

// drain hands events on in batches: when 500 are waiting, or after the given time.
func (s *Server) drain(ch chan agentEvent, every time.Duration, flush func(context.Context, []agentEvent)) {
	t := time.NewTicker(every)
	defer t.Stop()
	var batch []agentEvent
	send := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		flush(ctx, batch)
		batch = nil
	}
	for {
		select {
		case e := <-ch:
			if batch = append(batch, e); len(batch) >= 500 {
				send()
			}
		case <-t.C:
			send()
		case <-s.agents.stop:
			for {
				select {
				case e := <-ch:
					batch = append(batch, e)
					continue
				default:
				}
				send()
				return
			}
		}
	}
}

func (s *Server) writeActivity(ctx context.Context, batch []agentEvent) {
	_, err := s.pool.CopyFrom(ctx, pgx.Identifier{"agent_activity"},
		[]string{"id", "workspace_id", "user_id", "oauth_client", "action", "route", "tool", "target", "is_write", "decision", "status", "duration_ms", "request_id", "trace_id", "created_at"},
		pgx.CopyFromSlice(len(batch), func(i int) ([]any, error) {
			e := batch[i]
			trace := ""
			if e.Parent.IsValid() {
				trace = e.Parent.TraceID().String()
			}
			return []any{e.ID, e.WorkspaceID, e.UserID, e.App, e.Action, e.Route, e.Tool, e.Target, e.Write, e.Decision, e.Status, int(e.Took.Milliseconds()), e.RequestID, trace, e.Start}, nil
		}))
	if err != nil {
		s.log.Error("agent activity lost", "rows", len(batch), "err", err)
	}
}

type agentReportRow struct {
	Kind           string     `json:"kind"`
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Requests       int        `json:"requests"`
	Writes         int        `json:"writes"` // changes that went through, approved ones included
	Denied         int        `json:"denied"`
	Limited        int        `json:"limited"`
	Failed         int        `json:"failed"`
	Approved       int        `json:"approved"`
	Rejected       int        `json:"rejected"`
	Expired        int        `json:"expired"`
	Pending        int        `json:"pending"`
	TicketsTouched int        `json:"tickets_touched"`
	LastSeen       *time.Time `json:"last_seen"`
}

// agentReport sums up what each agent and connected app did over the last ?days (30, at most 90).
func (s *Server) agentReport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	days, err := httpx.QueryInt(r, "days", 30, 1, 90)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `
		WITH act AS (
			SELECT CASE WHEN oauth_client = '' THEN 'agent' ELSE 'app' END AS kind, CASE WHEN oauth_client = '' THEN user_id::text ELSE oauth_client END AS subject, *
			FROM agent_activity WHERE workspace_id=$1 AND created_at > now() - make_interval(days => $2)
		), sums AS (
			SELECT kind, subject, count(*) AS requests, count(*) FILTER (WHERE is_write AND decision='allowed' AND status < 400) AS writes,
			       count(*) FILTER (WHERE decision IN ('denied','paused')) AS denied, count(*) FILTER (WHERE decision='limited') AS limited,
			       count(*) FILTER (WHERE decision='allowed' AND status >= 400) AS failed, max(created_at) AS last_seen
			FROM act GROUP BY 1, 2
		), held AS (
			SELECT CASE WHEN oauth_client = '' THEN 'agent' ELSE 'app' END AS kind, CASE WHEN oauth_client = '' THEN user_id::text ELSE oauth_client END AS subject,
			       count(*) FILTER (WHERE status='done') AS done,
			       count(*) FILTER (WHERE status IN ('running','done','failed','stale','unknown')) AS approved, count(*) FILTER (WHERE status='rejected') AS rejected,
			       count(*) FILTER (WHERE status='expired' OR status='pending' AND expires_at <= now()) AS expired,
			       count(*) FILTER (WHERE status='pending' AND expires_at > now()) AS pending, max(created_at) AS last_seen
			FROM agent_action_requests WHERE workspace_id=$1 AND created_at > now() - make_interval(days => $2) GROUP BY 1, 2
		), touched AS (
			SELECT x.kind, x.subject, count(DISTINCT t.id) AS n FROM (
				SELECT DISTINCT kind, subject, target FROM act WHERE is_write AND decision='allowed' AND status < 400 AND action LIKE 'ticket.%' AND route LIKE '%/tickets/{ref}%'
				UNION
				SELECT CASE WHEN oauth_client = '' THEN 'agent' ELSE 'app' END, CASE WHEN oauth_client = '' THEN user_id::text ELSE oauth_client END, target_ref
				FROM agent_action_requests WHERE workspace_id=$1 AND created_at > now() - make_interval(days => $2) AND status='done' AND target_type='ticket'
			) x JOIN LATERAL (
				SELECT id FROM tickets WHERE workspace_id=$1 AND number = substring(x.target FROM '^[A-Za-z]{3}-([0-9]{1,12})$')::bigint
				  AND kind = CASE upper(left(x.target, 3)) WHEN 'INC' THEN 'incident' WHEN 'REQ' THEN 'request' WHEN 'PRB' THEN 'problem' ELSE 'change' END
				UNION ALL
				SELECT id FROM tickets WHERE workspace_id=$1 AND id = CASE WHEN x.target ~* '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN x.target::uuid END
			) t ON true GROUP BY 1, 2
		)
		SELECT k.kind, k.subject, coalesce(u.name, c.client_name, 'Removed'), coalesce(a.requests, 0)::int, (coalesce(a.writes, 0) + coalesce(h.done, 0))::int, coalesce(a.denied, 0)::int,
		       coalesce(a.limited, 0)::int, coalesce(a.failed, 0)::int, coalesce(h.approved, 0)::int, coalesce(h.rejected, 0)::int, coalesce(h.expired, 0)::int, coalesce(h.pending, 0)::int,
		       coalesce(t.n, 0)::int, greatest(a.last_seen, h.last_seen)
		FROM (SELECT kind, subject FROM sums UNION SELECT kind, subject FROM held) k
		LEFT JOIN sums a USING (kind, subject) LEFT JOIN held h USING (kind, subject) LEFT JOIN touched t USING (kind, subject)
		LEFT JOIN users u ON u.workspace_id=$1 AND k.kind='agent' AND u.id::text = k.subject LEFT JOIN oauth_clients c ON k.kind='app' AND c.client_id = k.subject
		ORDER BY 4 DESC, 3 LIMIT 500`, p.WorkspaceID, days)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentReportRow])
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"days": days, "data": out})
	return nil
}

type agentEventDTO struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	App        string    `json:"app"`
	Action     string    `json:"action"`
	Route      string    `json:"route"`
	Tool       string    `json:"tool"`
	Target     string    `json:"target"`
	Write      bool      `json:"write"`
	Decision   string    `json:"decision"`
	Status     int       `json:"status"`
	DurationMS int       `json:"duration_ms"`
	RequestID  string    `json:"request_id"`
	TraceID    string    `json:"trace_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// listAgentEvents lists single requests, newest first. Filters: subject (an agent or app id),
// decision, writes=true.
func (s *Server) listAgentEvents(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rows, err := s.pool.Query(r.Context(), `SELECT e.id, coalesce(u.name, 'Removed'), coalesce(c.client_name, ''), e.action, e.route, e.tool, e.target, e.is_write, e.decision, e.status,
		e.duration_ms, e.request_id, e.trace_id, e.created_at
		FROM agent_activity e LEFT JOIN users u ON u.id = e.user_id LEFT JOIN oauth_clients c ON c.client_id = e.oauth_client
		WHERE e.workspace_id=$1 AND ($2::uuid IS NULL OR e.id < $2) AND ($3 = '' OR e.oauth_client = $3 OR (e.oauth_client = '' AND e.user_id::text = $3))
		  AND ($4 = '' OR e.decision = $4) AND (NOT $5 OR e.is_write)
		ORDER BY e.id DESC LIMIT $6`, p.WorkspaceID, cursor, q.Get("subject"), q.Get("decision"), q.Get("writes") == "true", limit+1)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentEventDTO])
	if err != nil {
		return err
	}
	page := httpx.Page[agentEventDTO]{Data: list}
	if len(list) > limit {
		page.Data, page.NextCursor = list[:limit], list[limit-1].ID.String()
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}
