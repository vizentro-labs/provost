// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bufio"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
	"net/http"
)

// exportAudit streams the audit log as NDJSON (one JSON object per line) for a
// SIEM or archive. It pages through the table by key so memory stays flat, and
// is oldest-first so a collector can resume from the last id it saw
// (?after=<id>). Filters: since, until, action, entity_type.
func (s *Server) exportAudit(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	q := r.URL.Query()
	since, err := queryTime(r, "since")
	if err != nil {
		return err
	}
	until, err := queryTime(r, "until")
	if err != nil {
		return err
	}
	var after *uuid.UUID
	if v := q.Get("after"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.BadRequest("after must be an audit row id")
		}
		after = &id
	}
	max, err := httpx.QueryInt(r, "limit", 100000, 1, 1000000)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	bw := bufio.NewWriterSize(w, 64<<10)
	enc := json.NewEncoder(bw)
	sent, last := 0, after
	for sent < max {
		batch := min(1000, max-sent)
		rows, err := audit.ListAfter(r.Context(), s.pool, p.WorkspaceID, audit.Filter{
			Action: q.Get("action"), EntityType: q.Get("entity_type"), Since: since, Until: until, Cursor: last, Limit: batch})
		if err != nil {
			if sent == 0 {
				return err
			}
			s.log.Error("audit export aborted", "err", err)
			break
		}
		for i := range rows {
			if err := enc.Encode(rows[i]); err != nil {
				return nil // client went away
			}
		}
		sent += len(rows)
		if len(rows) < batch {
			break
		}
		last = &rows[len(rows)-1].ID
	}
	_ = bw.Flush()
	return nil
}
