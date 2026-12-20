package api

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Downloading everything a workspace holds is free in all editions: people must be able to leave
// with their data.

const exportPath = "/api/v1/export" // withTimeout lets this one run long

// exportTables are the records in the archive. Sign-in secrets, tokens, webhook and channel
// addresses, private drafts, replies and views are left out; the README in the archive says so.
var exportTables = []struct{ name, where string }{
	{"workspaces", "t.id = $1"},
	{"users", ""}, {"teams", ""}, {"team_members", ""}, {"custom_roles", ""},
	{"tickets", ""}, {"ticket_comments", ""}, {"ticket_events", ""}, {"ticket_links", ""}, {"ticket_sla_timers", ""}, {"ticket_approvals", ""},
	{"ticket_attachments", ""}, {"ticket_kb_links", ""}, {"ticket_templates", ""}, {"custom_field_defs", ""},
	{"cis", ""}, {"ci_relationships", ""},
	{"kb_articles", ""}, {"kb_article_versions", "t.article_id IN (SELECT id FROM kb_articles WHERE workspace_id = $1)"},
	{"sla_calendars", ""}, {"sla_policies", ""}, {"automation_rules", ""}, {"agent_policies", ""}, {"agent_policy_bindings", ""},
	{"canned_replies", "t.workspace_id = $1 AND t.visibility <> 'private'"}, {"saved_views", "t.workspace_id = $1 AND t.visibility <> 'private'"}, {"dashboards", "t.workspace_id = $1 AND t.visibility <> 'private'"},
}

// notExported are columns that are secret, or only an index over other columns.
const notExported = `'{tsv,password_hash}'::text[]`

const exportReadme = `This archive holds the records of one Provost workspace.

data/<table>.ndjson   one JSON object per line. Ids join the files to each other: a
                      comment's ticket_id is the id of a line in tickets.ndjson.
attachments/<id>/     the files attached to tickets. <id> is the id in
                      ticket_attachments.ndjson.
manifest.json         the number of lines per file. It is written last, so an archive
                      without it is incomplete.

Not included: passwords, API tokens, sign-in providers, webhook and notification
channel addresses, people's private drafts, replies, views and dashboards, and the
audit log, which has its own export under Settings, Security, Audit log.
`

// exportAll streams a ZIP of the whole workspace, as it was at one moment.
func (s *Server) exportAll(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := personOnly(p); err != nil {
		return err
	}
	if !s.exporting.TryLock() { // each holds a database connection and a snapshot for a long time
		w.Header().Set("Retry-After", "60")
		return httpx.NewError(http.StatusTooManyRequests, "export_running", "another export is running; try again in a minute")
	}
	defer s.exporting.Unlock()
	ctx := r.Context()
	if err := audit.Record(ctx, s.pool, p.WorkspaceID, p, audit.Entry{Action: "workspace.exported", EntityType: "workspace", EntityID: &p.WorkspaceID}); err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="provost-export-`+time.Now().UTC().Format("2006-01-02")+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := s.writeExport(ctx, tx, p, &patientWriter{w: w, rc: http.NewResponseController(w)}); err != nil {
		if ctx.Err() == nil {
			s.log.Error("workspace export stopped", "err", err)
		}
		// The status is long sent. Break the connection, so that the download fails visibly
		// instead of ending as an archive that is missing records.
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (s *Server) writeExport(ctx context.Context, tx pgx.Tx, p *auth.Principal, w io.Writer) error {
	z := zip.NewWriter(w)
	add := func(name string) (io.Writer, error) {
		return z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now().UTC()})
	}
	f, err := add("README.txt")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, exportReadme); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, t := range exportTables {
		if f, err = add("data/" + t.name + ".ndjson"); err != nil {
			return err
		}
		where := t.where
		if where == "" {
			where = "t.workspace_id = $1"
		}
		rows, err := tx.Query(ctx, `SELECT (to_jsonb(t) - `+notExported+`)::text FROM `+t.name+` t WHERE `+where, p.WorkspaceID)
		if err != nil {
			return err
		}
		b := bufio.NewWriterSize(f, 64<<10)
		var line string
		if _, err := pgx.ForEachRow(rows, []any{&line}, func() error {
			counts[t.name]++
			_, err := b.WriteString(line + "\n")
			return err
		}); err != nil {
			return err
		}
		if err := b.Flush(); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT id::text, filename FROM ticket_attachments WHERE workspace_id=$1 ORDER BY id`, p.WorkspaceID)
	if err != nil {
		return err
	}
	type file struct{ ID, Name string }
	files, err := pgx.CollectRows(rows, pgx.RowToStructByPos[file])
	if err != nil {
		return err
	}
	for _, a := range files {
		var data []byte
		err := tx.QueryRow(ctx, `SELECT data FROM attachment_blobs WHERE attachment_id=$1::uuid`, a.ID).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if f, err = add("attachments/" + a.ID + "/" + safeFileName(a.Name)); err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			return err
		}
		counts["attachments"]++
	}
	if f, err = add("manifest.json"); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(map[string]any{"workspace_id": p.WorkspaceID, "exported_at": time.Now().UTC(), "rows": counts}); err != nil {
		return err
	}
	return z.Close()
}

// safeFileName keeps an uploaded name from leaving its folder, or being refused, when unpacked.
func safeFileName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, n)
	if n = strings.TrimRight(n, ". "); n == "" {
		return "file"
	}
	return n
}

// patientWriter moves the connection's write deadline along while data still flows, so a long
// download is not cut off but a stalled one is.
type patientWriter struct {
	w    io.Writer
	rc   *http.ResponseController
	last time.Time
}

func (p *patientWriter) Write(b []byte) (int, error) {
	if now := time.Now(); now.Sub(p.last) > 5*time.Second {
		_ = p.rc.SetWriteDeadline(now.Add(2 * time.Minute))
		p.last = now
	}
	return p.w.Write(b)
}
