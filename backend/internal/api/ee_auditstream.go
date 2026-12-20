// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
)

const (
	streamBatch = 200
	streamBytes = 3 << 20
	// Rows are sent in id order. An id is made before its transaction commits, so a row may appear
	// after a later one; waiting this long first means none is passed over.
	streamSettle = 60 * time.Second
)

type auditStreamDTO struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	URL       string     `json:"url"`
	HasSecret bool       `json:"has_secret"`
	Active    bool       `json:"active"`
	Sent      int64      `json:"sent"`
	LastOKAt  *time.Time `json:"last_ok_at"`
	LastError string     `json:"last_error"`
	CreatedAt time.Time  `json:"created_at"`
}

const streamCols = `id, name, type, url, secret_enc IS NOT NULL, active, sent, last_ok_at, last_error, created_at`

func (s *Server) listAuditStreams(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+streamCols+` FROM audit_streams WHERE workspace_id=$1 ORDER BY lower(name)`, p.WorkspaceID)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[auditStreamDTO])
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

// streamURL checks an address and adds the path each product needs.
func streamURL(typ, raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 400 {
		return "", errors.New("must be a URL")
	}
	if err := events.ValidateWebhookURL(u.String(), allowPrivate); err != nil {
		return "", err
	}
	if bare := u.Path == "" || u.Path == "/"; bare && typ == "splunk" {
		u.Path = "/services/collector/event"
	} else if bare && typ == "datadog" {
		u.Path = "/api/v2/logs"
	}
	return u.String(), nil
}

func sameHost(a, b string) bool {
	x, e1 := url.Parse(a)
	y, e2 := url.Parse(b)
	return e1 == nil && e2 == nil && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

// saveAuditStream creates a stream, or changes the fields given.
func (s *Server) saveAuditStream(create bool) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if s.box == nil {
			return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY to store the token encrypted")
		}
		var in struct {
			Name   *string `json:"name"`
			Type   *string `json:"type"`
			URL    *string `json:"url"`
			Secret *string `json:"secret"`
			Active *bool   `json:"active"`
			From   string  `json:"from"` // create only: now (default) or beginning
		}
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
		}
		var out auditStreamDTO
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			var name, typ, addr string
			var enc []byte
			active := true
			if create {
				var n int
				if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM audit_streams WHERE workspace_id=$1`, p.WorkspaceID).Scan(&n); err != nil {
					return err
				}
				if n >= 10 {
					return httpx.Conflict("too_many", "a workspace can have at most 10 audit streams")
				}
			} else {
				err := tx.QueryRow(r.Context(), `SELECT name, type, url, secret_enc, active FROM audit_streams WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).Scan(&name, &typ, &addr, &enc, &active)
				if err == pgx.ErrNoRows {
					return httpx.NotFound("audit stream")
				}
				if err != nil {
					return err
				}
			}
			f := map[string]string{}
			if in.Name != nil {
				name = strings.TrimSpace(*in.Name)
			}
			if name == "" || len(name) > 100 {
				f["name"] = "required, at most 100 characters"
			}
			if in.Type != nil && (create || *in.Type == typ) {
				typ = *in.Type
			} else if in.Type != nil {
				f["type"] = "cannot be changed; create another stream"
			}
			if !slices.Contains([]string{"http", "splunk", "datadog"}, typ) {
				f["type"] = "must be http, splunk or datadog"
			}
			if in.URL != nil || create {
				raw := ""
				if in.URL != nil {
					raw = *in.URL
				}
				next, err := streamURL(typ, raw, s.cfg.AllowPrivateWebhooks)
				if err != nil {
					f["url"] = err.Error()
				} else if len(enc) > 0 && in.Secret == nil && !sameHost(addr, next) {
					f["secret"] = "enter it again: the address changed"
				}
				addr = next
			}
			if in.Secret != nil {
				if v := strings.TrimSpace(*in.Secret); len(v) > 2000 || strings.ContainsAny(v, "\r\n") {
					f["secret"] = "at most 2000 characters, on one line"
				} else if v == "" {
					enc = nil
				} else {
					enc = s.box.Seal([]byte(v), id[:])
				}
			}
			if typ != "http" && len(enc) == 0 && f["secret"] == "" {
				f["secret"] = "required"
			}
			if create && !slices.Contains([]string{"", "now", "beginning"}, in.From) {
				f["from"] = "must be now or beginning"
			}
			if in.Active != nil {
				active = *in.Active
			}
			if len(f) > 0 {
				return httpx.Invalid(f)
			}
			var err error
			action := "audit_stream.updated"
			if create {
				action = "audit_stream.created"
				var cursor *uuid.UUID
				if in.From != "beginning" {
					c := idBefore(time.Now())
					cursor = &c
				}
				_, err = tx.Exec(r.Context(), `INSERT INTO audit_streams (id, workspace_id, name, type, url, secret_enc, active, cursor_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, p.WorkspaceID, name, typ, addr, enc, active, cursor)
			} else {
				_, err = tx.Exec(r.Context(), `UPDATE audit_streams SET name=$3, url=$4, secret_enc=$5, active=$6, failures=0, next_at=now(), last_error='' WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id, name, addr, enc, active)
			}
			if err != nil {
				return err
			}
			rows, err := tx.Query(r.Context(), `SELECT `+streamCols+` FROM audit_streams WHERE id=$1`, id)
			if err != nil {
				return err
			}
			if out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[auditStreamDTO]); err != nil {
				return err
			}
			u, _ := url.Parse(addr)
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "audit_stream", EntityID: &id,
				Data: map[string]any{"name": name, "type": typ, "host": u.Host, "active": active}})
		})
		if err != nil {
			return err
		}
		status := 200
		if create {
			status = 201
		}
		httpx.WriteJSON(w, status, out)
		return nil
	}
}

func (s *Server) deleteAuditStream(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "audit_streams", "audit_stream.deleted", "audit_stream")
}

// testAuditStream sends one made-up row and says how the receiver answered.
func (s *Server) testAuditStream(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var st stream
	err = s.pool.QueryRow(r.Context(), `SELECT id, type, url, secret_enc FROM audit_streams WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id).Scan(&st.ID, &st.Type, &st.URL, &st.Enc)
	if err == pgx.ErrNoRows {
		return httpx.NotFound("audit stream")
	}
	if err != nil {
		return err
	}
	row := audit.Row{ID: uuid.Must(uuid.NewV7()), ActorID: &p.UserID, Action: "audit_stream.test", EntityType: "audit_stream", EntityID: &id, Data: json.RawMessage(`{"test":true}`), CreatedAt: time.Now().UTC()}
	out := map[string]any{"ok": true}
	if s.box == nil {
		return httpx.NewError(503, "not_configured", "PROVOST_SECRET_KEY is not set")
	}
	if _, err := st.send(r.Context(), s.outbound, s.box, []audit.Row{row}); err != nil {
		out = map[string]any{"ok": false, "error": err.Error()}
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

// idBefore is the smallest UUIDv7 of a moment, to compare ids with times.
func idBefore(t time.Time) uuid.UUID {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(t.UnixMilli()))
	var id uuid.UUID
	copy(id[:6], b[2:])
	id[6], id[8] = 0x70, 0x80
	return id
}

// ---------------------------------------------------------------- delivery

type stream struct {
	ID, WorkspaceID uuid.UUID
	Type, URL       string
	Enc             []byte
	Cursor          *uuid.UUID
	Failures        int
}

type opener interface {
	Open(sealed, aad []byte) ([]byte, error)
}

type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// send posts as many of the rows as fit into one request and returns how many that was.
func (st *stream) send(ctx context.Context, client *http.Client, box opener, rows []audit.Row) (int, error) {
	secret := ""
	if len(st.Enc) > 0 {
		b, err := box.Open(st.Enc, st.ID[:])
		if err != nil {
			return 0, errors.New("the stored token cannot be decrypted; enter it again")
		}
		secret = string(b)
	}
	var body bytes.Buffer
	n := 0
	for _, row := range rows {
		var v any = row
		switch st.Type {
		case "splunk":
			v = map[string]any{"time": float64(row.CreatedAt.UnixMilli()) / 1000, "source": "provost", "sourcetype": "provost:audit", "event": row}
		case "datadog":
			v = map[string]any{"ddsource": "provost", "service": "provost", "timestamp": row.CreatedAt.UnixMilli(), "message": row.Action, "audit": row}
		}
		b, err := json.Marshal(v)
		if err != nil {
			return 0, err
		}
		if n > 0 && body.Len()+len(b) > streamBytes {
			break
		}
		if st.Type == "datadog" {
			body.WriteByte(",["[b2i(n == 0)])
		}
		body.Write(b)
		if st.Type != "datadog" {
			body.WriteByte('\n')
		}
		n++
	}
	if st.Type == "datadog" {
		body.WriteByte(']')
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.URL, &body)
	if err != nil {
		return 0, errors.New("the address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	switch {
	case st.Type == "splunk":
		req.Header.Set("Authorization", "Splunk "+secret)
	case st.Type == "datadog":
		req.Header.Set("DD-API-KEY", secret)
	default:
		req.Header.Set("Content-Type", "application/x-ndjson")
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, errors.New("could not reach it: " + reason(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return 0, &statusError{resp.StatusCode, fmt.Sprintf("it answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))}
	}
	return n, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// streamAudit sends one stream everything that is waiting, for up to a minute and a half.
func (e *eeWorker) streamAudit(ctx context.Context, id uuid.UUID) {
	var st stream
	err := e.pool.QueryRow(ctx, `SELECT id, workspace_id, type, url, secret_enc, cursor_id, failures FROM audit_streams WHERE id=$1`, id).
		Scan(&st.ID, &st.WorkspaceID, &st.Type, &st.URL, &st.Enc, &st.Cursor, &st.Failures)
	if err != nil {
		return // deleted meanwhile, or tried again when the lease runs out
	}
	size := streamBatch
	for err == nil {
		var rows []audit.Row
		settled := idBefore(time.Now().Add(-streamSettle))
		if rows, err = audit.ListAfter(ctx, e.pool, st.WorkspaceID, audit.Filter{Cursor: st.Cursor, Limit: size}); err != nil {
			err = errors.New("the audit log could not be read")
			break
		}
		if i := slices.IndexFunc(rows, func(r audit.Row) bool { return bytes.Compare(r.ID[:], settled[:]) >= 0 }); i >= 0 {
			rows = rows[:i]
		}
		if len(rows) == 0 {
			break
		}
		var n int
		n, err = st.send(ctx, e.http, e.box, rows)
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusRequestEntityTooLarge {
			if size = len(rows) / 2; size > 0 {
				err = nil
				continue
			}
			// One row the receiver can never take: send it without its details, so the rest can follow.
			size, rows[0].Data = 1, json.RawMessage(`{"omitted":"too large for the receiver"}`)
			n, err = st.send(ctx, e.http, e.box, rows[:1])
		}
		if err != nil {
			break
		}
		st.Cursor, st.Failures = &rows[n-1].ID, 0
		if _, err = e.pool.Exec(ctx, `UPDATE audit_streams SET cursor_id=$2, sent=sent+$3, failures=0, last_ok_at=now(), last_error='', lease_until = now() + interval '2 minutes' WHERE id=$1`, id, st.Cursor, n); err != nil {
			err = errors.New("progress could not be saved")
		}
		size = min(streamBatch, size*2)
	}
	// Finish with a fresh context: this must be written even when time ran out.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	wait, msg, fails := 10*time.Second, "", 0
	if err != nil {
		wait, msg, fails = waitAfter(st.Failures), err.Error(), st.Failures+1
	}
	if _, err := e.pool.Exec(ctx, `UPDATE audit_streams SET lease_until=NULL, next_at = now() + $2::interval, failures=$3, last_error=$4 WHERE id=$1`, id, wait.String(), fails, msg); err != nil {
		e.log.Error("audit stream", "id", id, "err", err)
	}
}
