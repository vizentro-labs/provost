// Package httpx holds transport-level helpers shared by the API and the domain
// packages: RFC 7807 problem errors, JSON decoding, pagination and patch types.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Error is a client-visible failure. Domain code returns these; anything else
// is treated as an internal error and never leaked to the client.
type Error struct {
	Status int
	Code   string
	Detail string
	Fields map[string]string
}

func (e *Error) Error() string { return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Detail) }

func NewError(status int, code, detail string) *Error {
	return &Error{Status: status, Code: code, Detail: detail}
}
func BadRequest(detail string) *Error   { return NewError(400, "bad_request", detail) }
func Unauthorized(detail string) *Error { return NewError(401, "unauthorized", detail) }
func Forbidden(detail string) *Error    { return NewError(403, "forbidden", detail) }
func NotFound(what string) *Error       { return NewError(404, "not_found", what+" not found") }
func Conflict(code, detail string) *Error {
	return NewError(409, code, detail)
}
func Invalid(fields map[string]string) *Error {
	return &Error{Status: 422, Code: "validation_failed", Detail: "one or more fields are invalid", Fields: fields}
}

type problem struct {
	Title     string            `json:"title"`
	Status    int               `json:"status"`
	Code      string            `json:"code"`
	Detail    string            `json:"detail,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
	Errors    map[string]string `json:"errors,omitempty"`
}

type ctxKey int

const requestIDKey ctxKey = 1

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}
func RequestID(ctx context.Context) string {
	s, _ := ctx.Value(requestIDKey).(string)
	return s
}

// Translate maps any error to a client-safe Error (logging unexpected ones).
func Translate(ctx context.Context, err error) *Error {
	var he *Error
	if errors.As(err, &he) {
		return he
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return NotFound("resource")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return NewError(http.StatusGatewayTimeout, "timeout", "request timed out")
	}
	if errors.Is(err, context.Canceled) {
		return NewError(499, "canceled", "request canceled")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return Conflict("already_exists", "a resource with these unique values already exists")
		case "23503":
			return Invalid(map[string]string{"reference": "a referenced resource does not exist in this workspace"})
		case "23514", "22P02", "22P05", "22021", "22001", "22007", "22023":
			return NewError(422, "validation_failed", "a value was rejected by the database: "+pgErr.Message)
		case "40001", "40P01":
			return NewError(503, "retry", "temporary contention, retry the request")
		case "57014":
			return NewError(http.StatusGatewayTimeout, "timeout", "query timed out")
		}
	}
	slog.ErrorContext(ctx, "internal error", "err", err, "request_id", RequestID(ctx))
	return NewError(500, "internal", "internal server error")
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	e := Translate(r.Context(), err)
	w.Header().Set("Content-Type", "application/problem+json")
	if (e.Status == 429 || e.Status == 503) && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(problem{
		Title: http.StatusText(e.Status), Status: e.Status, Code: e.Code, Detail: e.Detail,
		RequestID: RequestID(r.Context()), Errors: e.Fields,
	})
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Decode reads exactly one JSON value, rejecting unknown fields and trailing data.
func Decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		switch {
		case errors.As(err, &mbe):
			return NewError(http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		case errors.Is(err, io.EOF):
			return BadRequest("request body is required")
		}
		return BadRequest("invalid JSON: " + err.Error())
	}
	if dec.More() {
		return BadRequest("request body must contain a single JSON value")
	}
	return nil
}

// Opt distinguishes "field absent" from "field explicitly null" in PATCH bodies.
type Opt[T any] struct {
	Set bool
	Val *T // nil when explicitly null
}

func (o *Opt[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Val = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Val = &v
	return nil
}

// Page is the list envelope. NextCursor is empty on the last page.
type Page[T any] struct {
	Data       []T    `json:"data"`
	NextCursor string `json:"next_cursor,omitempty"`
}

func QueryInt(r *http.Request, key string, def, lo, hi int) (int, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, BadRequest(fmt.Sprintf("%s must be an integer between %d and %d", key, lo, hi))
	}
	return n, nil
}
