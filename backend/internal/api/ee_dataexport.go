// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/parquet-go/parquet-go"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// A scheduled export writes every record of a workspace, once a day, as
//
//	<prefix>/<table>/dt=2026-12-20/part-00000.parquet
//
// which Snowflake, Databricks, BigQuery and DuckDB read as one partitioned table. The manifest is
// written last: a day without one is not complete.

const (
	partRows  = 50_000
	partBytes = 32 << 20 // of text before compression, all held in memory
	pageRows  = 500
	// exportVersion goes up when a column changes meaning or goes away. New columns do not count.
	exportVersion = 1
)

type exportRow interface {
	key() (id string, size int64)
}

type parquetTable struct {
	name string
	run  func(ctx context.Context, e *eeWorker, t target, ws uuid.UUID, dir string) (rows int64, parts int, err error)
	none func() ([]byte, error) // an empty file with the table's columns
}

type ticketRow struct {
	ID          string     `parquet:"id"`
	Number      string     `parquet:"number"`
	Kind        string     `parquet:"kind"`
	Status      string     `parquet:"status"`
	Title       string     `parquet:"title"`
	Description string     `parquet:"description"`
	Impact      int32      `parquet:"impact"`
	Urgency     int32      `parquet:"urgency"`
	Priority    int32      `parquet:"priority"`
	Category    *string    `parquet:"category,optional"`
	Labels      []string   `parquet:"labels,list"`
	RequesterID string     `parquet:"requester_id"`
	SubmittedBy *string    `parquet:"submitted_by,optional"`
	AssigneeID  *string    `parquet:"assignee_id,optional"`
	TeamID      *string    `parquet:"team_id,optional"`
	AssetID     *string    `parquet:"asset_id,optional"`
	ParentID    *string    `parquet:"parent_id,optional"`
	Resolution  *string    `parquet:"resolution,optional"`
	Custom      string     `parquet:"custom,json"`
	CreatedAt   time.Time  `parquet:"created_at,timestamp(microsecond)"`
	UpdatedAt   time.Time  `parquet:"updated_at,timestamp(microsecond)"`
	ResolvedAt  *time.Time `parquet:"resolved_at,optional,timestamp(microsecond)"`
	ClosedAt    *time.Time `parquet:"closed_at,optional,timestamp(microsecond)"`
	Size        int64      `parquet:"-"`
}

type commentRow struct {
	ID        string    `parquet:"id"`
	TicketID  string    `parquet:"ticket_id"`
	AuthorID  string    `parquet:"author_id"`
	Body      string    `parquet:"body"`
	Internal  bool      `parquet:"internal"`
	CreatedAt time.Time `parquet:"created_at,timestamp(microsecond)"`
	Size      int64     `parquet:"-"`
}

type eventRow struct {
	ID        string    `parquet:"id"`
	TicketID  string    `parquet:"ticket_id"`
	ActorID   *string   `parquet:"actor_id,optional"`
	Type      string    `parquet:"type"`
	Data      string    `parquet:"data,json"`
	CreatedAt time.Time `parquet:"created_at,timestamp(microsecond)"`
	Size      int64     `parquet:"-"`
}

type timerRow struct {
	ID            string     `parquet:"id"`
	TicketID      string     `parquet:"ticket_id"`
	Policy        *string    `parquet:"policy,optional"`
	Metric        string     `parquet:"metric"`
	StartedAt     time.Time  `parquet:"started_at,timestamp(microsecond)"`
	DueAt         *time.Time `parquet:"due_at,optional,timestamp(microsecond)"`
	MetAt         *time.Time `parquet:"met_at,optional,timestamp(microsecond)"`
	BreachedAt    *time.Time `parquet:"breached_at,optional,timestamp(microsecond)"`
	PausedSeconds int64      `parquet:"paused_seconds"`
	Size          int64      `parquet:"-"`
}

type approvalRow struct {
	ID          string     `parquet:"id"`
	TicketID    string     `parquet:"ticket_id"`
	ApproverID  string     `parquet:"approver_id"`
	RequestedBy *string    `parquet:"requested_by,optional"`
	Status      string     `parquet:"status"`
	CreatedAt   time.Time  `parquet:"created_at,timestamp(microsecond)"`
	DecidedAt   *time.Time `parquet:"decided_at,optional,timestamp(microsecond)"`
	Size        int64      `parquet:"-"`
}

type userRow struct {
	ID        string    `parquet:"id"`
	Email     string    `parquet:"email"`
	Name      string    `parquet:"name"`
	Kind      string    `parquet:"kind"`
	Role      string    `parquet:"role"`
	Active    bool      `parquet:"active"`
	Teams     []string  `parquet:"team_ids,list"`
	CreatedAt time.Time `parquet:"created_at,timestamp(microsecond)"`
	Size      int64     `parquet:"-"`
}

type teamRow struct {
	ID        string    `parquet:"id"`
	Name      string    `parquet:"name"`
	CreatedAt time.Time `parquet:"created_at,timestamp(microsecond)"`
	Size      int64     `parquet:"-"`
}

type assetRow struct {
	ID          string    `parquet:"id"`
	Class       string    `parquet:"class"`
	Name        string    `parquet:"name"`
	Status      string    `parquet:"status"`
	OwnerTeamID *string   `parquet:"owner_team_id,optional"`
	Attributes  string    `parquet:"attributes,json"`
	Custom      string    `parquet:"custom,json"`
	CreatedAt   time.Time `parquet:"created_at,timestamp(microsecond)"`
	UpdatedAt   time.Time `parquet:"updated_at,timestamp(microsecond)"`
	Size        int64     `parquet:"-"`
}

type relationRow struct {
	ID        string    `parquet:"id"`
	FromID    string    `parquet:"from_asset_id"`
	ToID      string    `parquet:"to_asset_id"`
	Type      string    `parquet:"type"`
	CreatedAt time.Time `parquet:"created_at,timestamp(microsecond)"`
	Size      int64     `parquet:"-"`
}

type articleRow struct {
	ID          string     `parquet:"id"`
	Slug        string     `parquet:"slug"`
	Title       string     `parquet:"title"`
	Summary     string     `parquet:"summary"`
	Body        string     `parquet:"body"`
	Status      string     `parquet:"status"`
	Audience    string     `parquet:"audience"`
	Category    *string    `parquet:"category,optional"`
	AuthorID    string     `parquet:"author_id"`
	PublishedAt *time.Time `parquet:"published_at,optional,timestamp(microsecond)"`
	CreatedAt   time.Time  `parquet:"created_at,timestamp(microsecond)"`
	UpdatedAt   time.Time  `parquet:"updated_at,timestamp(microsecond)"`
	Size        int64      `parquet:"-"`
}

func (r ticketRow) key() (string, int64)   { return r.ID, r.Size }
func (r commentRow) key() (string, int64)  { return r.ID, r.Size }
func (r eventRow) key() (string, int64)    { return r.ID, r.Size }
func (r timerRow) key() (string, int64)    { return r.ID, r.Size }
func (r approvalRow) key() (string, int64) { return r.ID, r.Size }
func (r userRow) key() (string, int64)     { return r.ID, r.Size }
func (r teamRow) key() (string, int64)     { return r.ID, r.Size }
func (r assetRow) key() (string, int64)    { return r.ID, r.Size }
func (r relationRow) key() (string, int64) { return r.ID, r.Size }
func (r articleRow) key() (string, int64)  { return r.ID, r.Size }

// The queries list their columns in the order of the structs. The last is the row's text size.
var parquetTables = []parquetTable{
	parquetOf[ticketRow]("tickets", `t.id::text, `+ticketNumberSQL+`, t.kind, t.status, t.title, t.description, t.impact, t.urgency, t.priority, t.category, t.labels, t.requester_id::text,
		t.submitted_by::text, t.assignee_id::text, t.team_id::text, t.ci_id::text, t.parent_id::text, t.resolution, t.custom::text, t.created_at, t.updated_at, t.resolved_at, t.closed_at,
		300 + octet_length(t.title) + octet_length(t.description) + octet_length(t.custom::text) + coalesce(octet_length(t.resolution), 0) FROM tickets t`),
	parquetOf[commentRow]("ticket_comments", `t.id::text, t.ticket_id::text, t.author_id::text, t.body, t.internal, t.created_at, 100 + octet_length(t.body) FROM ticket_comments t`),
	parquetOf[eventRow]("ticket_events", `t.id::text, t.ticket_id::text, t.actor_id::text, t.type, t.data::text, t.created_at, 150 + octet_length(t.data::text) FROM ticket_events t`),
	parquetOf[timerRow]("sla_timers", `t.id::text, t.ticket_id::text, (SELECT name FROM sla_policies p WHERE p.id = t.policy_id), t.metric, t.started_at, t.due_at, t.met_at, t.breached_at,
		coalesce(t.paused_total_s, 0), 200 FROM ticket_sla_timers t`),
	parquetOf[approvalRow]("ticket_approvals", `t.id::text, t.ticket_id::text, t.approver_id::text, t.requested_by::text, t.status, t.created_at, t.decided_at, 200 FROM ticket_approvals t`),
	parquetOf[userRow]("users", `t.id::text, t.email::text, t.name, t.kind, t.role, t.active, ARRAY(SELECT m.team_id::text FROM team_members m WHERE m.workspace_id = t.workspace_id AND m.user_id = t.id ORDER BY 1),
		t.created_at, 300 FROM users t`),
	parquetOf[teamRow]("teams", `t.id::text, t.name, t.created_at, 100 FROM teams t`),
	parquetOf[assetRow]("assets", `t.id::text, t.class, t.name, t.status, t.owner_team_id::text, t.attributes::text, t.custom::text, t.created_at, t.updated_at,
		200 + octet_length(t.attributes::text) + octet_length(t.custom::text) FROM cis t`),
	parquetOf[relationRow]("asset_relationships", `t.id::text, t.from_ci::text, t.to_ci::text, t.type, t.created_at, 150 FROM ci_relationships t`),
	parquetOf[articleRow]("help_articles", `t.id::text, t.slug, t.title, t.summary, t.body, t.status, t.audience, t.category, t.author_id::text, t.published_at, t.created_at, t.updated_at,
		300 + octet_length(t.body) + octet_length(t.summary) FROM kb_articles t`),
}

func parquetOf[T exportRow](name, sql string) parquetTable {
	sql = `SELECT ` + sql + ` WHERE t.workspace_id=$1 AND ($2::uuid IS NULL OR t.id > $2) ORDER BY t.id LIMIT $3`
	return parquetTable{name: name,
		none: func() ([]byte, error) { return encodeParquet[T](nil) },
		run: func(ctx context.Context, e *eeWorker, t target, ws uuid.UUID, dir string) (total int64, parts int, err error) {
			var after *string
			var buf []T
			var size int64
			flush := func() error {
				b, err := encodeParquet(buf)
				if err != nil {
					return err
				}
				if err := t.put(ctx, partName(dir, name, parts), b); err != nil {
					return err
				}
				total += int64(len(buf))
				parts++
				buf, size = buf[:0], 0
				return nil
			}
			for {
				rows, err := e.pool.Query(ctx, sql, ws, after, pageRows)
				if err != nil {
					return total, parts, err
				}
				page, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
				if err != nil {
					return total, parts, err
				}
				for _, r := range page {
					id, n := r.key()
					after, size, buf = &id, size+n, append(buf, r)
					if len(buf) >= partRows || size >= partBytes {
						if err := flush(); err != nil {
							return total, parts, err
						}
					}
				}
				if len(page) < pageRows {
					break
				}
			}
			if len(buf) > 0 || parts == 0 { // an empty table still gets a file, so that a query finds its columns
				err = flush()
			}
			return total, parts, err
		}}
}

func encodeParquet[T any](rows []T) ([]byte, error) {
	var b bytes.Buffer
	w := parquet.NewGenericWriter[T](&b, parquet.Compression(&parquet.Zstd))
	if _, err := w.Write(rows); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func partName(dir, table string, n int) string {
	return fmt.Sprintf("%s/%s/part-%05d.parquet", table, dir, n)
}

// ----------------------------------------------------------------- storage

// target is the customer's bucket or container.
type target struct {
	Type, Endpoint, Region, Bucket, Prefix, KeyID, Secret string
	http                                                  *http.Client
	now                                                   func() time.Time
}

func (t target) object(name string) string {
	return strings.TrimPrefix(strings.Trim(t.Prefix, "/")+"/"+name, "/")
}

func (t target) put(ctx context.Context, name string, body []byte) error {
	key := t.object(name)
	var req *http.Request
	var err error
	if t.Type == "azure" {
		req, err = http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(t.Endpoint, "/")+"/"+awsEscape(key)+"?"+strings.TrimPrefix(t.Secret, "?"), bytes.NewReader(body))
		if err != nil {
			return errors.New("the container address or SAS token is not valid")
		}
		req.Header.Set("x-ms-blob-type", "BlockBlob")
		req.Header.Set("x-ms-version", "2021-12-02")
	} else {
		base := strings.TrimRight(t.Endpoint, "/") + "/" + t.Bucket
		if t.Endpoint == "" && strings.Contains(t.Bucket, ".") { // the certificate covers one label only
			base = "https://s3." + t.Region + ".amazonaws.com/" + t.Bucket
		} else if t.Endpoint == "" {
			base = "https://" + t.Bucket + ".s3." + t.Region + ".amazonaws.com"
		}
		if req, err = http.NewRequestWithContext(ctx, http.MethodPut, base+"/"+awsEscape(key), bytes.NewReader(body)); err != nil {
			return errors.New("the address or bucket is not valid")
		}
		signS3(req, body, t.Region, t.KeyID, t.Secret, t.now().UTC())
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := t.http.Do(req)
	if err != nil {
		return errors.New("could not reach the storage: " + reason(err))
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		code := ""
		if m := storageCodeRE.FindSubmatch(msg); m != nil {
			code = " (" + string(m[1]) + ")"
		}
		return fmt.Errorf("the storage answered %d %s%s", resp.StatusCode, http.StatusText(resp.StatusCode), code)
	}
	return nil
}

var storageCodeRE = regexp.MustCompile(`<Code>([A-Za-z0-9]{1,60})</Code>`)

// awsEscape escapes a key as S3 signing needs: everything but unreserved characters and "/".
func awsEscape(key string) string {
	var b strings.Builder
	for _, c := range []byte(key) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~/", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// signS3 signs a request with AWS Signature Version 4, which S3, R2, MinIO and Google Cloud
// Storage (with HMAC keys) all accept.
func signS3(req *http.Request, body []byte, region, keyID, secret string, now time.Time) {
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	req.Header.Set("x-amz-date", stamp)
	req.Header.Set("x-amz-content-sha256", hash)
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery,
		"host:" + req.URL.Host, "x-amz-content-sha256:" + hash, "x-amz-date:" + stamp, "", signed, hash}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	csum := sha256.Sum256([]byte(canonical))
	mac := func(key []byte, s string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(s))
		return m.Sum(nil)
	}
	k := mac(mac(mac(mac([]byte("AWS4"+secret), day), region), "s3"), "aws4_request")
	sig := hex.EncodeToString(mac(k, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(csum[:])))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+keyID+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

// --------------------------------------------------------------------- runs

func (e *eeWorker) runExport(ctx context.Context, id uuid.UUID) {
	var t target
	var ws uuid.UUID
	var enc []byte
	var hour, fails int
	var lastDay *time.Time
	lastParts := map[string]int{}
	err := e.pool.QueryRow(ctx, `SELECT workspace_id, type, endpoint, region, bucket, prefix, key_id, secret_enc, hour_utc, failures, last_day, last_parts FROM data_exports WHERE id=$1`, id).
		Scan(&ws, &t.Type, &t.Endpoint, &t.Region, &t.Bucket, &t.Prefix, &t.KeyID, &enc, &hour, &fails, &lastDay, &lastParts)
	if err != nil {
		return
	}
	t.http, t.now = e.http, time.Now
	day := time.Now().UTC().Truncate(24 * time.Hour)
	if lastDay == nil || !lastDay.Equal(day) {
		lastParts = map[string]int{}
	}
	parts, total := map[string]int{}, int64(0)
	var secret []byte
	if secret, err = e.box.Open(enc, id[:]); err != nil {
		err = errors.New("the stored secret cannot be decrypted; enter it again")
	} else {
		t.Secret = string(secret)
		total, err = e.writeParquet(ctx, t, ws, day, lastParts, parts)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for k, n := range lastParts { // files of an earlier run today are still there
		parts[k] = max(parts[k], n)
	}
	next, msg := nextHour(time.Now(), hour), ""
	if err != nil {
		msg = err.Error()
		e.log.Warn("scheduled export failed", "id", id, "err", err)
		if fails++; fails < 6 {
			next = time.Now().Add(waitAfter(fails + 2))
		}
	} else {
		fails = 0
	}
	if _, err := e.pool.Exec(ctx, `UPDATE data_exports SET lease_until=NULL, next_at=$2, failures=$3, last_run_at=now(), last_error=$4, last_day=$5, last_parts=$6,
		last_ok_at = CASE WHEN $4 = '' THEN now() ELSE last_ok_at END, last_rows = CASE WHEN $4 = '' THEN $7 ELSE last_rows END WHERE id=$1`, id, next, fails, msg, day, parts, total); err != nil {
		e.log.Error("scheduled export", "id", id, "err", err)
	}
}

func nextHour(now time.Time, hour int) time.Time {
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, time.UTC)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func (e *eeWorker) writeParquet(ctx context.Context, t target, ws uuid.UUID, day time.Time, before, parts map[string]int) (int64, error) {
	dir := "dt=" + day.Format("2006-01-02")
	started := time.Now().UTC()
	counts := map[string]int64{}
	var total int64
	for _, tab := range parquetTables {
		n, made, err := tab.run(ctx, e, t, ws, dir)
		parts[tab.name] = made
		if err != nil {
			return 0, fmt.Errorf("%s: %w", tab.name, err)
		}
		counts[tab.name] = n
		total += n
		for i := made; i < before[tab.name]; i++ { // a longer run earlier today: its last files must not count twice
			b, err := tab.none()
			if err == nil {
				err = t.put(ctx, partName(dir, tab.name, i), b)
			}
			if err != nil {
				return 0, fmt.Errorf("%s: %w", tab.name, err)
			}
		}
	}
	b, err := json.MarshalIndent(map[string]any{"version": exportVersion, "workspace_id": ws, "started_at": started, "finished_at": time.Now().UTC(), "rows": counts, "parts": parts}, "", "  ")
	if err != nil {
		return 0, err
	}
	return total, t.put(ctx, "_manifests/"+dir+".json", b)
}

// ----------------------------------------------------------- administration

type dataExportDTO struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Endpoint  string     `json:"endpoint"`
	Region    string     `json:"region"`
	Bucket    string     `json:"bucket"`
	Prefix    string     `json:"prefix"`
	KeyID     string     `json:"key_id"`
	HourUTC   int        `json:"hour_utc"`
	Active    bool       `json:"active"`
	Running   bool       `json:"running"`
	NextAt    time.Time  `json:"next_at"`
	LastRunAt *time.Time `json:"last_run_at"`
	LastOKAt  *time.Time `json:"last_ok_at"`
	LastRows  int64      `json:"last_rows"`
	LastError string     `json:"last_error"`
	CreatedAt time.Time  `json:"created_at"`
}

const exportCols = `id, name, type, endpoint, region, bucket, prefix, key_id, hour_utc, active, coalesce(lease_until > now(), false), next_at, last_run_at, last_ok_at, last_rows, last_error, created_at`

func (s *Server) listDataExports(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+exportCols+` FROM data_exports WHERE workspace_id=$1 ORDER BY lower(name)`, p.WorkspaceID)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dataExportDTO])
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

var (
	bucketRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,198}$`)
	regionRE = regexp.MustCompile(`^[a-z0-9-]{2,60}$`)
	prefixRE = regexp.MustCompile(`^[A-Za-z0-9._=/-]*$`)
)

// saveDataExport creates an export, or changes the fields given.
func (s *Server) saveDataExport(create bool) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if err := personOnly(p); err != nil { // it sends everything to an address of the caller's choice
			return err
		}
		if s.box == nil {
			return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY to store the storage key encrypted")
		}
		var in struct {
			Name     *string `json:"name"`
			Type     *string `json:"type"`
			Endpoint *string `json:"endpoint"`
			Region   *string `json:"region"`
			Bucket   *string `json:"bucket"`
			Prefix   *string `json:"prefix"`
			KeyID    *string `json:"key_id"`
			Secret   *string `json:"secret"`
			HourUTC  *int    `json:"hour_utc"`
			Active   *bool   `json:"active"`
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
		var out dataExportDTO
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			d := dataExportDTO{HourUTC: 2, Active: true}
			var enc []byte
			if create {
				var n int
				if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM data_exports WHERE workspace_id=$1`, p.WorkspaceID).Scan(&n); err != nil {
					return err
				}
				if n >= 5 {
					return httpx.Conflict("too_many", "a workspace can have at most 5 scheduled exports")
				}
			} else {
				err := tx.QueryRow(r.Context(), `SELECT name, type, endpoint, region, bucket, prefix, key_id, hour_utc, active, secret_enc FROM data_exports WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).
					Scan(&d.Name, &d.Type, &d.Endpoint, &d.Region, &d.Bucket, &d.Prefix, &d.KeyID, &d.HourUTC, &d.Active, &enc)
				if err == pgx.ErrNoRows {
					return httpx.NotFound("export")
				}
				if err != nil {
					return err
				}
			}
			old, f := d, map[string]string{}
			for _, x := range []struct {
				dst *string
				src *string
			}{{&d.Name, in.Name}, {&d.Endpoint, in.Endpoint}, {&d.Region, in.Region}, {&d.Bucket, in.Bucket}, {&d.Prefix, in.Prefix}, {&d.KeyID, in.KeyID}} {
				if x.src != nil {
					*x.dst = strings.TrimSpace(*x.src)
				}
			}
			if in.Type != nil {
				if !create && *in.Type != d.Type {
					f["type"] = "cannot be changed; create another export"
				}
				d.Type = *in.Type
			}
			if in.HourUTC != nil {
				d.HourUTC = *in.HourUTC
			}
			if in.Active != nil {
				d.Active = *in.Active
			}
			secret := ""
			if in.Secret != nil {
				secret = strings.TrimSpace(*in.Secret)
			}
			if d.Type == "azure" { // people paste the whole SAS URL
				if addr, sas, ok := strings.Cut(d.Endpoint, "?"); ok {
					d.Endpoint = addr
					if secret == "" {
						secret = sas
					}
				}
			}
			if d.Name == "" || len(d.Name) > 100 {
				f["name"] = "required, at most 100 characters"
			}
			if d.HourUTC < 0 || d.HourUTC > 23 {
				f["hour_utc"] = "between 0 and 23"
			}
			if d.Prefix = strings.Trim(d.Prefix, "/"); len(d.Prefix) > 300 || !prefixRE.MatchString(d.Prefix) || strings.Contains(d.Prefix, "..") {
				f["prefix"] = "letters, digits and . _ = - / only"
			}
			if d.Endpoint != "" {
				if err := events.ValidateWebhookURL(d.Endpoint, s.cfg.AllowPrivateWebhooks); err != nil {
					f["endpoint"] = err.Error()
				} else if u, _ := url.Parse(d.Endpoint); u.RawQuery != "" || u.Fragment != "" || len(d.Endpoint) > 500 {
					f["endpoint"] = "must be a plain address"
				}
			}
			switch d.Type {
			case "s3":
				if !regionRE.MatchString(d.Region) {
					f["region"] = "required, such as eu-west-1 (auto for Cloudflare R2 and Google Cloud Storage)"
				}
				if !bucketRE.MatchString(d.Bucket) {
					f["bucket"] = "required: the bucket's name, without s3://"
				}
				if d.KeyID == "" || len(d.KeyID) > 200 || strings.ContainsAny(d.KeyID, " \r\n/,") {
					f["key_id"] = "required"
				}
			case "azure":
				d.Region, d.Bucket, d.KeyID = "", "", ""
				if u, err := url.Parse(d.Endpoint); err != nil || strings.Trim(u.Path, "/") == "" {
					f["endpoint"] = "required: the container's address, such as https://account.blob.core.windows.net/container"
				}
			default:
				f["type"] = "must be s3 or azure"
			}
			switch {
			case len(secret) > 2000 || strings.ContainsAny(secret, "\r\n"):
				f["secret"] = "at most 2000 characters, on one line"
			case secret != "":
				enc = s.box.Seal([]byte(secret), id[:])
			case len(enc) == 0:
				f["secret"] = "required"
			case !sameHost(old.Endpoint, d.Endpoint) && old.Endpoint != d.Endpoint:
				f["secret"] = "enter it again: the address changed"
			}
			if len(f) > 0 {
				return httpx.Invalid(f)
			}
			action, sql := "data_export.updated", `UPDATE data_exports SET name=$3, type=$4, endpoint=$5, region=$6, bucket=$7, prefix=$8, key_id=$9, secret_enc=$10, hour_utc=$11, active=$12, next_at=$13, failures=0, last_error='',
				last_day = CASE WHEN endpoint=$5 AND bucket=$7 AND prefix=$8 THEN last_day END WHERE workspace_id=$2 AND id=$1`
			if create {
				action, sql = "data_export.created", `INSERT INTO data_exports (id, workspace_id, name, type, endpoint, region, bucket, prefix, key_id, secret_enc, hour_utc, active, next_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`
			}
			if _, err := tx.Exec(r.Context(), sql, id, p.WorkspaceID, d.Name, d.Type, d.Endpoint, d.Region, d.Bucket, d.Prefix, d.KeyID, enc, d.HourUTC, d.Active, nextHour(time.Now(), d.HourUTC)); err != nil {
				return err
			}
			rows, err := tx.Query(r.Context(), `SELECT `+exportCols+` FROM data_exports WHERE id=$1`, id)
			if err != nil {
				return err
			}
			if out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[dataExportDTO]); err != nil {
				return err
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "data_export", EntityID: &id,
				Data: map[string]any{"name": d.Name, "type": d.Type, "endpoint": d.Endpoint, "bucket": d.Bucket, "prefix": d.Prefix, "active": d.Active}})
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

func (s *Server) deleteDataExport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "data_exports", "data_export.deleted", "data_export")
}

// testDataExport writes one small file and says how the storage answered.
func (s *Server) testDataExport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if s.box == nil {
		return httpx.NewError(503, "not_configured", "PROVOST_SECRET_KEY is not set")
	}
	t := target{http: s.outbound, now: time.Now}
	var enc []byte
	err = s.pool.QueryRow(r.Context(), `SELECT type, endpoint, region, bucket, prefix, key_id, secret_enc FROM data_exports WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id).
		Scan(&t.Type, &t.Endpoint, &t.Region, &t.Bucket, &t.Prefix, &t.KeyID, &enc)
	if err == pgx.ErrNoRows {
		return httpx.NotFound("export")
	}
	if err != nil {
		return err
	}
	secret, err := s.box.Open(enc, id[:])
	if err != nil {
		err = errors.New("the stored secret cannot be decrypted; enter it again")
	} else {
		t.Secret = string(secret)
		err = t.put(r.Context(), "_provost_test.txt", []byte("Provost can write here. You can delete this file.\n"))
	}
	if err != nil {
		httpx.WriteJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

// runNow makes a scheduled row due at once; a worker picks it up within seconds.
func (s *Server) runNow(table, action, what string) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathUUID(r, "id")
		if err != nil {
			return err
		}
		err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			var active, running bool
			err := tx.QueryRow(r.Context(), `SELECT active, coalesce(lease_until > now(), false) FROM `+table+` WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).Scan(&active, &running)
			switch {
			case err == pgx.ErrNoRows:
				return httpx.NotFound(what)
			case err != nil:
				return err
			case running:
				return httpx.Conflict("already_running", "it is running now")
			case !active:
				return httpx.Conflict("switched_off", "it is switched off; switch it on first")
			}
			if _, err := tx.Exec(r.Context(), `UPDATE `+table+` SET next_at=now(), failures=0 WHERE id=$1`, id); err != nil {
				return err
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: what, EntityID: &id})
		})
		if err != nil {
			return err
		}
		w.WriteHeader(http.StatusAccepted)
		return nil
	}
}
