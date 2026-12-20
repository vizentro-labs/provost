// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Agent traces go to the workspace's own OTLP endpoint. The messages are built here and not with
// the OpenTelemetry exporter: that one also reads the operator's OTEL_* variables, so it could
// send the operator's credentials to an address a customer chose.

type traceSettings struct {
	Configured  bool       `json:"configured"`
	Endpoint    string     `json:"endpoint"`
	HeaderNames []string   `json:"header_names"` // the values are secret and never returned
	LastOKAt    *time.Time `json:"last_ok_at"`
	LastError   string     `json:"last_error"`
}

func (s *Server) getAgentTraces(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	d := traceSettings{Configured: true, HeaderNames: []string{}}
	err := s.pool.QueryRow(r.Context(), `SELECT endpoint, header_names, last_ok_at, last_error FROM workspace_traces WHERE workspace_id=$1`, p.WorkspaceID).
		Scan(&d.Endpoint, &d.HeaderNames, &d.LastOKAt, &d.LastError)
	if err == pgx.ErrNoRows {
		d.Configured, err = false, nil
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

var headerNameRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,100}$`)

// putAgentTraces sets the endpoint and headers. Leaving headers out keeps the stored ones, but
// only for the same host: stored credentials must not follow a changed address.
func (s *Server) putAgentTraces(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if s.box == nil {
		return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY to store the headers encrypted")
	}
	var in struct {
		Endpoint string             `json:"endpoint"`
		Headers  *map[string]string `json:"headers"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	u, err := url.Parse(strings.TrimSpace(in.Endpoint))
	if err != nil || len(in.Endpoint) > 450 {
		f["endpoint"] = "must be a URL"
	} else if err := events.ValidateWebhookURL(u.String(), s.cfg.AllowPrivateWebhooks); err != nil {
		f["endpoint"] = err.Error()
	} else if !strings.HasSuffix(u.Path, "/v1/traces") {
		u = u.JoinPath("v1", "traces")
	}
	names := []string{}
	if in.Headers != nil {
		for k, v := range *in.Headers {
			if !headerNameRE.MatchString(k) || slices.Contains([]string{"host", "content-length", "content-type", "transfer-encoding", "connection"}, strings.ToLower(k)) {
				f["headers"] = k + " cannot be used as a header name"
			} else if v == "" || len(v) > 4000 || strings.ContainsAny(v, "\r\n\x00") {
				f["headers"] = k + " needs a value of at most 4000 characters on one line"
			}
			names = append(names, k)
		}
		if len(names) > 10 {
			f["headers"] = "at most 10 headers"
		}
		slices.Sort(names)
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var enc []byte
		if in.Headers != nil {
			b, err := json.Marshal(*in.Headers)
			if err != nil {
				return err
			}
			enc = s.box.Seal(b, p.WorkspaceID[:])
		} else {
			var old string
			err := tx.QueryRow(r.Context(), `SELECT endpoint, headers_enc, header_names FROM workspace_traces WHERE workspace_id=$1 FOR UPDATE`, p.WorkspaceID).Scan(&old, &enc, &names)
			if err != nil && err != pgx.ErrNoRows {
				return err
			}
			if o, perr := url.Parse(old); len(names) > 0 && (perr != nil || o.Scheme != u.Scheme || o.Host != u.Host) {
				return httpx.Invalid(map[string]string{"headers": "enter the headers again: the address changed"})
			}
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO workspace_traces (workspace_id, endpoint, headers_enc, header_names) VALUES ($1,$2,$3,$4)
			ON CONFLICT (workspace_id) DO UPDATE SET endpoint=$2, headers_enc=$3, header_names=$4, last_ok_at=NULL, last_error='', updated_at=now()`,
			p.WorkspaceID, u.String(), enc, names); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agent_traces.updated", EntityType: "workspace", EntityID: &p.WorkspaceID,
			Data: map[string]any{"host": u.Host, "header_names": names}})
	})
	if err != nil {
		return err
	}
	return s.getAgentTraces(w, r, p)
}

func (s *Server) deleteAgentTraces(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM workspace_traces WHERE workspace_id=$1`, p.WorkspaceID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agent_traces.removed", EntityType: "workspace", EntityID: &p.WorkspaceID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testAgentTraces sends one span and says how the endpoint answered.
func (s *Server) testAgentTraces(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	e := agentEvent{ID: uuid.Must(uuid.NewV7()), WorkspaceID: p.WorkspaceID, UserID: p.UserID, Action: "test", Tool: "provost_connection_test", Decision: "allowed", Status: 200, Start: time.Now(), Took: time.Millisecond}
	found, err := s.sendWorkspaceTraces(r.Context(), p.WorkspaceID, []agentEvent{e})
	if !found && err == nil {
		return httpx.NotFound("trace endpoint")
	}
	if err != nil {
		httpx.WriteJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (s *Server) sendTraces(ctx context.Context, batch []agentEvent) {
	byWS := map[uuid.UUID][]agentEvent{}
	for _, e := range batch {
		byWS[e.WorkspaceID] = append(byWS[e.WorkspaceID], e)
	}
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for ws, list := range byWS {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			_, _ = s.sendWorkspaceTraces(ctx, ws, list) // the outcome is stored for the admin
		}()
	}
	wg.Wait()
}

// sendWorkspaceTraces posts spans to the workspace's endpoint, if it has one, and records how it
// went. Spans are not kept for a retry: traces are for diagnosis, the activity log is the record.
func (s *Server) sendWorkspaceTraces(ctx context.Context, ws uuid.UUID, list []agentEvent) (found bool, err error) {
	var endpoint string
	var enc []byte
	err = s.pool.QueryRow(ctx, `SELECT endpoint, headers_enc FROM workspace_traces WHERE workspace_id=$1`, ws).Scan(&endpoint, &enc)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.postTraces(ctx, ws, endpoint, enc, list)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if _, derr := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE workspace_traces SET last_ok_at = CASE WHEN $2 = '' THEN now() ELSE last_ok_at END, last_error=$2 WHERE workspace_id=$1`, ws, msg); derr != nil {
		s.log.Error("agent traces status", "err", derr)
	}
	return true, err
}

func (s *Server) postTraces(ctx context.Context, ws uuid.UUID, endpoint string, enc []byte, list []agentEvent) error {
	headers := map[string]string{}
	if len(enc) > 0 {
		if s.box == nil {
			return errors.New("PROVOST_SECRET_KEY is not set, so the headers cannot be read")
		}
		b, err := s.box.Open(enc, ws[:])
		if err != nil {
			return errors.New("the stored headers cannot be decrypted; enter them again")
		}
		if err := json.Unmarshal(b, &headers); err != nil {
			return errors.New("the stored headers cannot be read; enter them again")
		}
	}
	names, err := s.subjectNames(ctx, ws, list)
	if err != nil {
		return errors.New("could not prepare the spans")
	}
	body, err := proto.Marshal(buildTraces(list, names))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("the address is not valid")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := s.outbound.Do(req)
	if err != nil {
		return errors.New("could not reach the endpoint: " + reason(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the endpoint answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return nil
}

// reason is a transport error without the URL, which can hold a secret.
func reason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

func (s *Server) subjectNames(ctx context.Context, ws uuid.UUID, list []agentEvent) (map[string]string, error) {
	var users []uuid.UUID
	var apps []string
	for _, e := range list {
		if e.App != "" {
			apps = append(apps, e.App)
		} else {
			users = append(users, e.UserID)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, name FROM users WHERE workspace_id=$1 AND kind='agent' AND id = ANY($2) UNION ALL SELECT client_id, client_name FROM oauth_clients WHERE client_id = ANY($3)`, ws, users, apps)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var id, name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { out[id] = name; return nil })
	return out, err
}

// buildTraces makes one span per request, named as the OpenTelemetry conventions for GenAI tool
// calls say. It carries no ticket text, arguments or target.
func buildTraces(list []agentEvent, names map[string]string) *collector.ExportTraceServiceRequest {
	str := func(k, v string) *common.KeyValue {
		return &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: v}}}
	}
	spans := make([]*trace.Span, 0, len(list))
	for _, e := range list {
		subject := e.UserID.String()
		if e.App != "" {
			subject = e.App
		}
		sp := &trace.Span{SpanId: randomBytes(8), StartTimeUnixNano: uint64(e.Start.UnixNano()), EndTimeUnixNano: uint64(e.Start.Add(e.Took).UnixNano()),
			Name: e.Route, Kind: trace.Span_SPAN_KIND_SERVER, Status: &trace.Status{},
			Attributes: []*common.KeyValue{str("gen_ai.agent.id", subject), str("gen_ai.agent.name", names[subject]), str("provost.action", e.Action), str("provost.decision", e.Decision), str("provost.request_id", e.RequestID),
				{Key: "http.response.status_code", Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: int64(e.Status)}}}}}
		if e.Route != "" {
			sp.Attributes = append(sp.Attributes, str("http.route", e.Route))
		}
		if e.Tool != "" {
			sp.Name, sp.Kind = "execute_tool "+e.Tool, trace.Span_SPAN_KIND_INTERNAL
			sp.Attributes = append(sp.Attributes, str("gen_ai.operation.name", "execute_tool"), str("gen_ai.tool.name", e.Tool))
		}
		if e.Parent.IsValid() {
			tid, sid := e.Parent.TraceID(), e.Parent.SpanID()
			sp.TraceId, sp.ParentSpanId = tid[:], sid[:]
		} else {
			sp.TraceId = randomBytes(16)
		}
		if e.Status >= 400 {
			sp.Status.Code = trace.Status_STATUS_CODE_ERROR
			sp.Attributes = append(sp.Attributes, str("error.type", fmt.Sprint(e.Status)))
		}
		spans = append(spans, sp)
	}
	return &collector.ExportTraceServiceRequest{ResourceSpans: []*trace.ResourceSpans{{
		Resource:   &resource.Resource{Attributes: []*common.KeyValue{str("service.name", "provost")}},
		ScopeSpans: []*trace.ScopeSpans{{Scope: &common.InstrumentationScope{Name: "provost.agents"}, Spans: spans}},
	}}}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
