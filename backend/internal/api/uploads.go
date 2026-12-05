package api

import (
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// What one person may have waiting to be sent.
const (
	maxStagedFiles = 60
	maxStagedSum   = 150 << 20
)

// stageFile holds a file picked on a form until the ticket is created (see ticket.CreateInput.FileIDs).
func (s *Server) stageFile(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	mr, err := r.MultipartReader()
	if err != nil {
		return httpx.BadRequest("send multipart/form-data with a `file` part")
	}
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
		if part.FormName() != "file" {
			continue
		}
		if data != nil {
			return httpx.BadRequest("send exactly one `file` part")
		}
		name = part.FileName()
		if data, err = readLimited(part, s.cfg.MaxAttachmentBytes); err != nil {
			return err
		}
	}
	if len(data) == 0 {
		return httpx.Invalid(map[string]string{"file": "is missing or empty"})
	}
	var n int
	var total int64
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*), coalesce(sum(size_bytes),0) FROM staged_files WHERE workspace_id=$1 AND owner_id=$2`,
		p.WorkspaceID, p.UserID).Scan(&n, &total); err != nil {
		return err
	}
	if n >= maxStagedFiles || total+int64(len(data)) > maxStagedSum {
		return httpx.NewError(http.StatusRequestEntityTooLarge, "attachment_quota", "too many files are waiting to be sent; send or delete a draft, or try again tomorrow")
	}
	sum := sha256.Sum256(data)
	ctype, _, _ := strings.Cut(http.DetectContentType(data), ";")
	id, filename := uuid.Must(uuid.NewV7()), cleanFilename(name)
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO staged_files (id, workspace_id, owner_id, filename, content_type, size_bytes, sha256, data)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, p.WorkspaceID, p.UserID, filename, ctype, len(data), sum[:], data); err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"id": id, "filename": filename, "size_bytes": len(data)})
	return nil
}
