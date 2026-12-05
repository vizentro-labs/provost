package api

import (
	csvenc "encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/ticket"
)

const maxImportRows = 500

type importRow struct {
	Row    int               `json:"row"`
	Result string            `json:"result"` // created | updated | unchanged | would_create | would_update | error
	ID     *uuid.UUID        `json:"id,omitempty"`
	Ref    string            `json:"ref,omitempty"`
	Error  string            `json:"error,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

type importReport struct {
	DryRun  bool        `json:"dry_run"`
	Total   int         `json:"total"`
	Created int         `json:"created"`
	Updated int         `json:"updated"`
	Failed  int         `json:"failed"`
	Rows    []importRow `json:"rows"`
}

func (rep *importReport) fail(n int, err error) {
	rep.Failed++
	row := importRow{Row: n, Result: "error", Error: err.Error()}
	var he *httpx.Error
	if errors.As(err, &he) {
		row.Error = he.Detail
		row.Fields = he.Fields
	}
	rep.Rows = append(rep.Rows, row)
}

// readRecords accepts {"items":[{...}]} JSON or CSV (first row = header). CSV cells are
// strings; headers "attributes.x" and "custom.x" fill those objects, "labels" is
// semicolon separated. Row numbers are 1-based data rows.
func readRecords(r *http.Request) ([]map[string]any, error) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var out []map[string]any
	if mt == "text/csv" {
		cr := csvenc.NewReader(r.Body)
		cr.FieldsPerRecord = -1
		head, err := cr.Read()
		if err != nil {
			return nil, httpx.BadRequest("CSV needs a header row")
		}
		for i := range head {
			head[i] = strings.TrimSpace(head[i])
		}
		for {
			rec, err := cr.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					return nil, httpx.NewError(413, "body_too_large", "request body too large")
				}
				return nil, httpx.BadRequest("invalid CSV: " + err.Error())
			}
			m := map[string]any{}
			for i, v := range rec {
				if i >= len(head) || head[i] == "" || v == "" {
					continue
				}
				if k, ok := strings.CutPrefix(head[i], "attributes."); ok {
					sub, _ := m["attributes"].(map[string]any)
					if sub == nil {
						sub = map[string]any{}
						m["attributes"] = sub
					}
					sub[k] = v
				} else if k, ok := strings.CutPrefix(head[i], "custom."); ok {
					sub, _ := m["custom"].(map[string]any)
					if sub == nil {
						sub = map[string]any{}
						m["custom"] = sub
					}
					sub[k] = v
				} else {
					m[head[i]] = v
				}
			}
			out = append(out, m)
			if len(out) > maxImportRows {
				return nil, httpx.BadRequest("at most " + strconv.Itoa(maxImportRows) + " rows per import")
			}
		}
		return out, nil
	}
	var in struct {
		Items []map[string]any `json:"items"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Items) > maxImportRows {
		return nil, httpx.BadRequest("at most " + strconv.Itoa(maxImportRows) + " rows per import")
	}
	return in.Items, nil
}

// convert maps a record onto a typed input via JSON, rejecting unknown keys.
func convert(rec map[string]any, dst any) error {
	b, _ := json.Marshal(rec)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return httpx.BadRequest(err.Error())
	}
	return nil
}

func dryRun(r *http.Request) bool { v := r.URL.Query().Get("dry_run"); return v == "1" || v == "true" }

// importCIs upserts configuration items by (class, name). Rows are independent: one bad row
// does not stop the others. With ?dry_run=true nothing is written.
func (s *Server) importCIs(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	recs, err := readRecords(r)
	if err != nil {
		return err
	}
	rep := &importReport{DryRun: dryRun(r), Total: len(recs), Rows: []importRow{}}
	for i, rec := range recs {
		n := i + 1
		// owner_team may be given by name
		if tn, ok := rec["owner_team"].(string); ok {
			delete(rec, "owner_team")
			var id uuid.UUID
			if err := s.pool.QueryRow(r.Context(), `SELECT id FROM teams WHERE workspace_id=$1 AND name=$2`, p.WorkspaceID, tn).Scan(&id); err != nil {
				if err == pgx.ErrNoRows {
					rep.fail(n, httpx.Invalid(map[string]string{"owner_team": "unknown team"}))
					continue
				}
				return err
			}
			rec["owner_team_id"] = id
		}
		var in cmdb.CreateInput
		if err := convert(rec, &in); err != nil {
			rep.fail(n, err)
			continue
		}
		in.Class, in.Name = strings.TrimSpace(in.Class), strings.TrimSpace(in.Name)
		var existing uuid.UUID
		err := s.pool.QueryRow(r.Context(), `SELECT id FROM cis WHERE workspace_id=$1 AND class=$2 AND name=$3 ORDER BY created_at LIMIT 1`, p.WorkspaceID, in.Class, in.Name).Scan(&existing)
		switch {
		case err == nil:
			patch := cmdb.PatchInput{}
			if in.Status != "" {
				patch.Status = &in.Status
			}
			if in.Attributes != nil {
				patch.Attributes = &in.Attributes
			}
			if in.Custom != nil {
				patch.Custom = &in.Custom
			}
			if in.OwnerTeamID != nil {
				patch.OwnerTeamID = httpx.Opt[uuid.UUID]{Set: true, Val: in.OwnerTeamID}
			}
			if rep.DryRun {
				rep.Rows = append(rep.Rows, importRow{Row: n, Result: "would_update", ID: &existing})
				rep.Updated++
				continue
			}
			c, err := s.cmdb.Update(r.Context(), p, existing, patch, 0)
			if err != nil {
				rep.fail(n, err)
				continue
			}
			rep.Updated++
			rep.Rows = append(rep.Rows, importRow{Row: n, Result: "updated", ID: &c.ID})
		case err == pgx.ErrNoRows:
			in.DryRun = rep.DryRun
			c, err := s.cmdb.Create(r.Context(), p, in)
			if err != nil {
				rep.fail(n, err)
				continue
			}
			res := "created"
			if rep.DryRun {
				res = "would_create"
			}
			rep.Created++
			row := importRow{Row: n, Result: res}
			if !rep.DryRun {
				row.ID = &c.ID
			}
			rep.Rows = append(rep.Rows, row)
		default:
			return err
		}
	}
	httpx.WriteJSON(w, 200, rep)
	return nil
}

// importTickets creates tickets in bulk. requester_email / assignee_email / team (name) are
// resolved by name so exports from other tools can be loaded without UUID lookups.
// Imports are not idempotent: re-sending creates duplicates, so run a dry_run first.
func (s *Server) importTickets(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("bulk import is for staff")
	}
	recs, err := readRecords(r)
	if err != nil {
		return err
	}
	rep := &importReport{DryRun: dryRun(r), Total: len(recs), Rows: []importRow{}}
	for i, rec := range recs {
		n := i + 1
		bad := false
		for _, k := range []string{"requester_email", "assignee_email"} {
			email, ok := rec[k].(string)
			if !ok {
				continue
			}
			delete(rec, k)
			var id uuid.UUID
			if err := s.pool.QueryRow(r.Context(), `SELECT id FROM users WHERE workspace_id=$1 AND email=$2 AND active`, p.WorkspaceID, email).Scan(&id); err != nil {
				if err == pgx.ErrNoRows {
					rep.fail(n, httpx.Invalid(map[string]string{k: "no active user with this email"}))
					bad = true
					break
				}
				return err
			}
			rec[strings.TrimSuffix(k, "_email")+"_id"] = id
		}
		if bad {
			continue
		}
		if tn, ok := rec["team"].(string); ok {
			delete(rec, "team")
			var id uuid.UUID
			if err := s.pool.QueryRow(r.Context(), `SELECT id FROM teams WHERE workspace_id=$1 AND name=$2`, p.WorkspaceID, tn).Scan(&id); err != nil {
				if err == pgx.ErrNoRows {
					rep.fail(n, httpx.Invalid(map[string]string{"team": "unknown team"}))
					continue
				}
				return err
			}
			rec["team_id"] = id
		}
		// CSV gives strings: coerce numeric and list fields
		for _, k := range []string{"impact", "urgency"} {
			if v, ok := rec[k].(string); ok {
				if x, err := strconv.Atoi(v); err == nil {
					rec[k] = x
				}
			}
		}
		if v, ok := rec["labels"].(string); ok {
			rec["labels"] = strings.Split(v, ";")
		}
		var in ticket.CreateInput
		if err := convert(rec, &in); err != nil {
			rep.fail(n, err)
			continue
		}
		in.DryRun = rep.DryRun
		t, err := s.tickets.Create(r.Context(), p, in)
		if err != nil {
			rep.fail(n, err)
			continue
		}
		rep.Created++
		row := importRow{Row: n, Result: "created"}
		if rep.DryRun {
			row.Result = "would_create"
		} else {
			row.ID, row.Ref = &t.ID, t.Number
		}
		rep.Rows = append(rep.Rows, row)
	}
	httpx.WriteJSON(w, 200, rep)
	return nil
}
