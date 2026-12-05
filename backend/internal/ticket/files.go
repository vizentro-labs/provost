package ticket

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
)

const maxFilesAtCreate = 10

// checkStaged rejects file ids that are not the caller's own uploads, before a ticket number is taken.
func checkStaged(ctx context.Context, q db.Querier, p *auth.Principal, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	bad := httpx.Invalid(map[string]string{"file_ids": "choose the files again; one is no longer available"})
	if len(ids) > maxFilesAtCreate {
		return httpx.Invalid(map[string]string{"file_ids": "at most 10 files"})
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM staged_files WHERE workspace_id=$1 AND owner_id=$2 AND id = ANY($3)`,
		p.WorkspaceID, p.UserID, ids).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) { // also catches the same id twice
		return bad
	}
	return nil
}

// attachStaged moves the caller's uploads onto a ticket that was just created.
func attachStaged(ctx context.Context, tx pgx.Tx, p *auth.Principal, t *Ticket, ids []uuid.UUID) error {
	for _, id := range ids {
		var name string
		var size int64
		err := tx.QueryRow(ctx, `
			INSERT INTO ticket_attachments (id, workspace_id, ticket_id, uploader_id, filename, content_type, size_bytes, sha256, internal)
			SELECT id, workspace_id, $4, owner_id, filename, content_type, size_bytes, sha256, false
			FROM staged_files WHERE workspace_id=$1 AND owner_id=$2 AND id=$3
			RETURNING filename, size_bytes`, p.WorkspaceID, p.UserID, id, t.ID).Scan(&name, &size)
		if err == pgx.ErrNoRows {
			return httpx.Invalid(map[string]string{"file_ids": "choose the files again; one is no longer available"})
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO attachment_blobs (attachment_id, data) SELECT id, data FROM staged_files WHERE id=$1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM staged_files WHERE id=$1`, id); err != nil {
			return err
		}
		evt := map[string]any{"attachment_id": id, "filename": name, "size_bytes": size, "internal": false}
		data, err := json.Marshal(evt)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_events (id, workspace_id, ticket_id, actor_id, type, data) VALUES ($1,$2,$3,$4,'ticket.attachment_added',$5)`,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, t.ID, p.UserID, data); err != nil {
			return err
		}
		if err := events.EmitBy(ctx, tx, p.WorkspaceID, "ticket.attachment_added", "ticket", t.ID,
			map[string]any{"ticket_id": t.ID, "number": t.Number, "attachment_id": id, "filename": name, "size_bytes": size}, &p.UserID, evt); err != nil {
			return err
		}
	}
	return nil
}
