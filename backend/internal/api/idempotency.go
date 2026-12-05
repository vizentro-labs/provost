package api

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type recorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
	over   bool
}

func (r *recorder) WriteHeader(c int) {
	if r.status == 0 {
		r.status = c
	}
	r.ResponseWriter.WriteHeader(c)
}
func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	if r.buf.Len()+len(b) > 1<<20 {
		r.over = true
	} else {
		r.buf.Write(b)
	}
	return r.ResponseWriter.Write(b)
}

// idempotent makes POSTs safe to retry: the first request with a given
// Idempotency-Key executes and its response is stored; retries replay it.
// Reusing a key with a different request is rejected (422).
func (s *Server) idempotent(w http.ResponseWriter, r *http.Request, p *auth.Principal, run func(http.ResponseWriter, *http.Request)) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) > 255 {
		httpx.WriteError(w, r, httpx.BadRequest("Idempotency-Key must be at most 255 characters"))
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(http.StatusRequestEntityTooLarge, "body_too_large", "request body too large"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	h := sha256.New()
	h.Write([]byte(r.Method + " " + r.URL.RequestURI() + "\n"))
	h.Write(body)
	hash := h.Sum(nil)

	ctx := r.Context()
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO idempotency_keys (workspace_id, user_id, key, request_hash) VALUES ($1,$2,$3,$4)
		ON CONFLICT DO NOTHING`, p.WorkspaceID, p.UserID, key, hash)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 { // seen before
		var (
			prev   []byte
			status *int
			ctype  *string
			resp   []byte
		)
		err := s.pool.QueryRow(ctx, `SELECT request_hash, status_code, content_type, response FROM idempotency_keys
			WHERE workspace_id=$1 AND user_id=$2 AND key=$3`, p.WorkspaceID, p.UserID, key).Scan(&prev, &status, &ctype, &resp)
		if err == pgx.ErrNoRows { // expired between statements: just run it
			run(w, r)
			return
		}
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		switch {
		case !bytes.Equal(prev, hash):
			httpx.WriteError(w, r, httpx.NewError(422, "idempotency_key_reuse", "this Idempotency-Key was used with a different request"))
		case status == nil:
			httpx.WriteError(w, r, httpx.Conflict("request_in_progress", "a request with this Idempotency-Key is still being processed"))
		default:
			if ctype != nil {
				w.Header().Set("Content-Type", *ctype)
			}
			w.Header().Set("Idempotent-Replayed", "true")
			w.WriteHeader(*status)
			_, _ = w.Write(resp)
		}
		return
	}

	rec := &recorder{ResponseWriter: w}
	run(rec, r)
	// Server errors are not memoised: release the key so the client can retry.
	if rec.status >= 500 || rec.over || rec.status == 0 {
		_, _ = s.pool.Exec(ctx, `DELETE FROM idempotency_keys WHERE workspace_id=$1 AND user_id=$2 AND key=$3`, p.WorkspaceID, p.UserID, key)
		return
	}
	ct := w.Header().Get("Content-Type")
	_, _ = s.pool.Exec(ctx, `UPDATE idempotency_keys SET status_code=$4, content_type=$5, response=$6
		WHERE workspace_id=$1 AND user_id=$2 AND key=$3`, p.WorkspaceID, p.UserID, key, rec.status, ct, rec.buf.Bytes())
}
