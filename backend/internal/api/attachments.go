package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/ticket"
)

const (
	maxAttachmentsPerTicket = 50
	maxTicketAttachmentSum  = 100 << 20
)

// safeTypes are the only types ever echoed back in Content-Type. Everything else
// is served as application/octet-stream, and always as a download.
var safeTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"application/pdf": true, "text/plain": true, "application/zip": true,
	"application/json": true, "text/csv": true,
}

type attachmentDTO struct {
	ID          uuid.UUID  `json:"id"`
	TicketID    uuid.UUID  `json:"ticket_id"`
	UploaderID  uuid.UUID  `json:"uploader_id"`
	Filename    string     `json:"filename"`
	ContentType string     `json:"content_type"`
	Size        int64      `json:"size_bytes"`
	SHA256      string     `json:"sha256"`
	Internal    bool       `json:"internal"`
	CommentID   *uuid.UUID `json:"comment_id"`
	CreatedAt   time.Time  `json:"created_at"`
	DownloadURL string     `json:"download_url"`
}

const attCols = `id, ticket_id, uploader_id, filename, content_type, size_bytes, encode(sha256,'hex'), internal, comment_id, created_at`

func scanAtt(r pgx.Row) (*attachmentDTO, error) {
	var a attachmentDTO
	err := r.Scan(&a.ID, &a.TicketID, &a.UploaderID, &a.Filename, &a.ContentType, &a.Size, &a.SHA256, &a.Internal, &a.CommentID, &a.CreatedAt)
	a.DownloadURL = "/api/v1/attachments/" + a.ID.String()
	return &a, err
}

// cleanFilename keeps only a harmless base name: no path, no control or
// bidi-override characters (which can disguise "invoice.pdf‮exe").
func cleanFilename(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	s = path.Base(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || (r >= 0x200B && r <= 0x200F) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." || out == "/" {
		return "attachment"
	}
	if r := []rune(out); len(r) > 200 {
		out = string(r[:200])
	}
	return out
}

// uploadAttachment accepts multipart/form-data with a `file` part and an
// optional `internal` field ("true" hides the file from requesters).
func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, number, status, err := s.tickets.Lookup(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	if ticket.IsTerminal(status) {
		return httpx.Conflict("ticket_closed", "closed and cancelled tickets cannot take attachments")
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return httpx.BadRequest("send multipart/form-data with a `file` part")
	}
	internal := false
	var data []byte
	var name string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return tooBig(s.cfg.MaxAttachmentBytes)
			}
			return httpx.BadRequest("malformed multipart body")
		}
		switch part.FormName() {
		case "internal":
			v, _ := io.ReadAll(io.LimitReader(part, 8))
			internal = strings.EqualFold(strings.TrimSpace(string(v)), "true")
		case "file":
			if data != nil {
				return httpx.BadRequest("send exactly one `file` part")
			}
			name = part.FileName()
			if data, err = readLimited(part, s.cfg.MaxAttachmentBytes); err != nil {
				return err
			}
		}
	}
	if data == nil {
		return httpx.Invalid(map[string]string{"file": "required"})
	}
	if len(data) == 0 {
		return httpx.Invalid(map[string]string{"file": "is empty"})
	}
	if internal && p.IsRequester() {
		return httpx.Forbidden("requesters cannot upload internal attachments")
	}
	sum := sha256.Sum256(data)
	ctype, _, _ := strings.Cut(http.DetectContentType(data), ";")
	a := attachmentDTO{ID: uuid.Must(uuid.NewV7()), TicketID: id, UploaderID: p.UserID, Filename: cleanFilename(name),
		ContentType: ctype, Size: int64(len(data)), Internal: internal}
	var out *attachmentDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		// Serialise concurrent uploads to the same ticket so the limits hold.
		if _, err := tx.Exec(r.Context(), `SELECT 1 FROM tickets WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id); err != nil {
			return err
		}
		var n int
		var total int64
		if err := tx.QueryRow(r.Context(), `SELECT count(*), coalesce(sum(size_bytes),0) FROM ticket_attachments WHERE workspace_id=$1 AND ticket_id=$2`, p.WorkspaceID, id).Scan(&n, &total); err != nil {
			return err
		}
		if n >= maxAttachmentsPerTicket || total+a.Size > maxTicketAttachmentSum {
			return httpx.NewError(http.StatusRequestEntityTooLarge, "attachment_quota", fmt.Sprintf("a ticket may hold at most %d files and %d MB", maxAttachmentsPerTicket, maxTicketAttachmentSum>>20))
		}
		var err error
		out, err = scanAtt(tx.QueryRow(r.Context(), `
			INSERT INTO ticket_attachments (id, workspace_id, ticket_id, uploader_id, filename, content_type, size_bytes, sha256, internal)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+attCols, a.ID, p.WorkspaceID, id, p.UserID, a.Filename, a.ContentType, a.Size, sum[:], internal))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO attachment_blobs (attachment_id, data) VALUES ($1,$2)`, a.ID, data); err != nil {
			return err
		}
		evt := map[string]any{"attachment_id": a.ID, "filename": a.Filename, "size_bytes": a.Size, "internal": internal}
		if _, err := tx.Exec(r.Context(), `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data) VALUES ($1,$2,$3,$4,'ticket.attachment_added',$5)`,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, id, p.UserID, mustJSON(evt)); err != nil {
			return err
		}
		if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "ticket.attachment_added", EntityType: "ticket", EntityID: &id,
			Data: map[string]any{"number": number, "attachment": evt}}); err != nil {
			return err
		}
		if internal { // like internal notes, these never reach the outbox
			return nil
		}
		return events.EmitBy(r.Context(), tx, p.WorkspaceID, "ticket.attachment_added", "ticket", id,
			map[string]any{"ticket_id": id, "number": number, "attachment_id": a.ID, "filename": a.Filename, "size_bytes": a.Size}, &p.UserID, evt)
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, out)
	return nil
}

func tooBig(max int64) error {
	return httpx.NewError(http.StatusRequestEntityTooLarge, "attachment_too_large", fmt.Sprintf("files may be at most %d bytes", max))
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(r, max+1))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, tooBig(max)
		}
		return nil, httpx.BadRequest("could not read the upload")
	}
	if n > max {
		return nil, tooBig(max)
	}
	return buf.Bytes(), nil
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func formatRef(kind string, n int64) string { return ticket.FormatNumber(ticket.Kind(kind), n) }

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func (s *Server) listAttachments(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, _, _, err := s.tickets.Lookup(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+attCols+` FROM ticket_attachments WHERE workspace_id=$1 AND ticket_id=$2 AND ($3 OR NOT internal) ORDER BY id`,
		p.WorkspaceID, id, !p.IsRequester())
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*attachmentDTO{}
	for rows.Next() {
		a, err := scanAtt(rows)
		if err != nil {
			return err
		}
		out = append(out, a)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

// downloadAttachment always serves a download, never inline content, with a
// locked-down CSP, so an uploaded HTML or SVG file cannot run as this origin.
func (s *Server) downloadAttachment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var (
		name, ctype string
		size        int64
		internal    bool
		requester   bool
		data        []byte
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT a.filename, a.content_type, a.size_bytes, a.internal, COALESCE(t.requester_id = $3 OR t.submitted_by = $3, false), b.data
		FROM ticket_attachments a
		JOIN tickets t ON t.workspace_id = a.workspace_id AND t.id = a.ticket_id
		JOIN attachment_blobs b ON b.attachment_id = a.id
		WHERE a.workspace_id = $1 AND a.id = $2`, p.WorkspaceID, id, p.UserID).Scan(&name, &ctype, &size, &internal, &requester, &data)
	if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && (internal || !requester)) {
		return httpx.NotFound("attachment")
	}
	if err != nil {
		return err
	}
	if !safeTypes[ctype] {
		ctype = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Length", fmt.Sprint(len(data)))
	w.WriteHeader(200)
	_, _ = w.Write(data)
	return nil
}

// deleteAttachment lets the uploader, or any agent or admin, remove a file.
func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var ticketID, uploader uuid.UUID
		var requester bool
		var internal bool
		var name string
		err := tx.QueryRow(r.Context(), `
			SELECT a.ticket_id, a.uploader_id, a.filename, a.internal, COALESCE(t.requester_id = $3 OR t.submitted_by = $3, false) FROM ticket_attachments a
			JOIN tickets t ON t.workspace_id = a.workspace_id AND t.id = a.ticket_id
			WHERE a.workspace_id=$1 AND a.id=$2 FOR UPDATE OF a`, p.WorkspaceID, id, p.UserID).Scan(&ticketID, &uploader, &name, &internal, &requester)
		if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && (internal || !requester)) {
			return httpx.NotFound("attachment")
		}
		if err != nil {
			return err
		}
		if p.IsRequester() && uploader != p.UserID {
			return httpx.Forbidden("you can only delete files you uploaded")
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM ticket_attachments WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "ticket.attachment_deleted", EntityType: "ticket", EntityID: &ticketID,
			Data: map[string]any{"attachment_id": id, "filename": name}})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
