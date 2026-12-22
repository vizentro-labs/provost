// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

// SCIM 2.0 (RFC 7643/7644) server for Okta, Microsoft Entra ID and other IdPs.
// Users map to human users; Groups map to teams. DELETE of a user deactivates
// it (history, tickets and audit trail must survive) and revokes every token
// it holds immediately, which closes the "removed at the IdP but still has
// access" gap that SSO alone leaves. Authenticate with a token that carries
// only the `scim` scope.

const (
	schemaUser  = "urn:ietf:params:scim:schemas:core:2.0:User"
	schemaGroup = "urn:ietf:params:scim:schemas:core:2.0:Group"
	schemaList  = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	schemaErr   = "urn:ietf:params:scim:api:messages:2.0:Error"
	schemaPatch = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
)

type scimErr struct {
	status int
	typ    string
	detail string
}

func (e *scimErr) Error() string { return e.detail }

func scimBad(typ, detail string) error { return &scimErr{400, typ, detail} }

func writeSCIM(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) scimRoute(pattern string, h handler) {
	h = s.gate(licence.SCIM, h)
	s.route(pattern, "scim", func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		err := h(w, r, p)
		if err == nil {
			return nil
		}
		var se *scimErr
		if !errors.As(err, &se) {
			he := httpx.Translate(r.Context(), err)
			se = &scimErr{he.Status, "", he.Detail}
			switch he.Code {
			case "already_exists":
				se.typ = "uniqueness"
			case "validation_failed":
				se.typ = "invalidValue"
			}
		}
		body := map[string]any{"schemas": []string{schemaErr}, "status": strconv.Itoa(se.status), "detail": se.detail}
		if se.typ != "" {
			body["scimType"] = se.typ
		}
		writeSCIM(w, se.status, body)
		return nil
	})
}

func lenientDecode(r *http.Request, dst any) error {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		return scimBad("invalidSyntax", "invalid JSON: "+err.Error())
	}
	return nil
}

func (s *Server) scimLocation(kind, id string) string {
	return s.cfg.PublicURL + "/scim/v2/" + kind + "/" + id
}

// ----------------------------------------------------------------- discovery

func (s *Server) scimConfig(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	writeSCIM(w, 200, map[string]any{
		"schemas":        []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":          map[string]any{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": 200},
		"changePassword": map[string]any{"supported": false},
		"sort":           map[string]any{"supported": false},
		"etag":           map[string]any{"supported": false},
		"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Bearer token",
			"description": "A Provost API token with the scim scope"}},
	})
	return nil
}

func (s *Server) scimResourceTypes(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	writeSCIM(w, 200, map[string]any{"schemas": []string{schemaList}, "totalResults": 2, "startIndex": 1, "itemsPerPage": 2,
		"Resources": []map[string]any{
			{"id": "User", "name": "User", "endpoint": "/Users", "schema": schemaUser},
			{"id": "Group", "name": "Group", "endpoint": "/Groups", "schema": schemaGroup},
		}})
	return nil
}

func (s *Server) scimSchemas(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	writeSCIM(w, 200, map[string]any{"schemas": []string{schemaList}, "totalResults": 2, "startIndex": 1, "itemsPerPage": 2,
		"Resources": []map[string]any{{"id": schemaUser, "name": "User"}, {"id": schemaGroup, "name": "Group"}}})
	return nil
}

// --------------------------------------------------------------------- users

type scimUserRes struct {
	Schemas     []string `json:"schemas"`
	ID          string   `json:"id"`
	ExternalID  *string  `json:"externalId,omitempty"`
	UserName    string   `json:"userName"`
	Name        any      `json:"name"`
	DisplayName string   `json:"displayName"`
	Emails      []any    `json:"emails"`
	Active      bool     `json:"active"`
	Roles       []any    `json:"roles"`
	Groups      []any    `json:"groups"`
	Meta        any      `json:"meta"`
}

type urow struct {
	id                         uuid.UUID
	email, name, given, family string
	role                       string
	active                     bool
	external                   *string
	created, updated           time.Time
}

const urowCols = `id, email, name, given_name, family_name, role, active, external_id, created_at, updated_at`

func scanU(r pgx.Row) (*urow, error) {
	var u urow
	err := r.Scan(&u.id, &u.email, &u.name, &u.given, &u.family, &u.role, &u.active, &u.external, &u.created, &u.updated)
	return &u, err
}

func (s *Server) renderUser(u *urow, groups []any) scimUserRes {
	return scimUserRes{
		Schemas: []string{schemaUser}, ID: u.id.String(), ExternalID: u.external, UserName: u.email,
		Name:        map[string]string{"formatted": u.name, "givenName": u.given, "familyName": u.family},
		DisplayName: u.name, Emails: []any{map[string]any{"value": u.email, "primary": true, "type": "work"}},
		Active: u.active, Roles: []any{map[string]any{"value": u.role, "primary": true}}, Groups: orEmpty(groups),
		Meta: map[string]any{"resourceType": "User", "created": u.created, "lastModified": u.updated, "location": s.scimLocation("Users", u.id.String())},
	}
}

func orEmpty(a []any) []any {
	if a == nil {
		return []any{}
	}
	return a
}

func (s *Server) userGroups(r *http.Request, ws uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]any, error) {
	out := map[uuid.UUID][]any{}
	rows, err := s.pool.Query(r.Context(), `SELECT m.user_id, t.id, t.name FROM team_members m JOIN teams t ON t.id = m.team_id
		WHERE m.workspace_id=$1 AND m.user_id = ANY($2)`, ws, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, tid uuid.UUID
		var name string
		if err := rows.Scan(&uid, &tid, &name); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], map[string]any{"value": tid.String(), "display": name, "$ref": s.scimLocation("Groups", tid.String())})
	}
	return out, rows.Err()
}

// uattrs is the set of user attributes a request wants to change.
type uattrs struct {
	email                    *string
	displayName              *string
	formatted, given, family *string
	externalID               *string
	clearExternal            bool
	active                   *bool
	role                     *string
}

func parseBool(raw json.RawMessage) (*bool, error) {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return &b, nil
	}
	var s string // Entra sends "True" / "False"
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseBool(strings.ToLower(s)); err == nil {
			return &v, nil
		}
	}
	return nil, scimBad("invalidValue", "active must be a boolean")
}

func strVal(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", scimBad("invalidValue", "expected a string value")
	}
	return s, nil
}

func normEmail(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || len(v) > 254 {
		return "", scimBad("invalidValue", "userName/email must be an email address")
	}
	return v, nil
}

var scimRoles = map[string]bool{"admin": true, "agent": true, "requester": true}

// set applies one attribute (path is the SCIM attribute path, case-insensitive).
func (a *uattrs) set(path string, raw json.RawMessage, remove bool) error {
	path = strings.ToLower(strings.TrimSpace(path))
	switch {
	case path == "active":
		if remove {
			return nil
		}
		b, err := parseBool(raw)
		a.active = b
		return err
	case path == "username":
		if remove {
			return scimBad("mutability", "userName is required")
		}
		v, err := strVal(raw)
		if err != nil {
			return err
		}
		e, err := normEmail(v)
		a.email = &e
		return err
	case path == "externalid":
		if remove {
			a.clearExternal = true
			return nil
		}
		v, err := strVal(raw)
		a.externalID = &v
		return err
	case path == "displayname":
		if remove {
			return nil
		}
		v, err := strVal(raw)
		a.displayName = &v
		return err
	case path == "name.formatted" || path == "name.givenname" || path == "name.familyname":
		if remove {
			return nil
		}
		v, err := strVal(raw)
		switch path {
		case "name.formatted":
			a.formatted = &v
		case "name.givenname":
			a.given = &v
		default:
			a.family = &v
		}
		return err
	case path == "name":
		var n struct{ Formatted, GivenName, FamilyName string }
		if json.Unmarshal(raw, &n) != nil {
			return scimBad("invalidValue", "name must be an object")
		}
		a.formatted, a.given, a.family = &n.Formatted, &n.GivenName, &n.FamilyName
		return nil
	case path == "emails" || strings.HasPrefix(path, "emails["):
		if remove {
			return nil
		}
		var list []struct {
			Value   string
			Primary bool
		}
		if json.Unmarshal(raw, &list) != nil {
			if v, err := strVal(raw); err == nil { // path emails[...].value gives a bare string
				list = append(list, struct {
					Value   string
					Primary bool
				}{Value: v, Primary: true})
			} else {
				return scimBad("invalidValue", "emails must be a list")
			}
		}
		for _, e := range list {
			if e.Primary || len(list) == 1 {
				n, err := normEmail(e.Value)
				if err != nil {
					return err
				}
				if a.email == nil {
					a.email = &n
				}
			}
		}
		return nil
	case path == "roles":
		if remove {
			return nil
		}
		var list []struct{ Value string }
		if json.Unmarshal(raw, &list) != nil {
			return scimBad("invalidValue", "roles must be a list")
		}
		best := ""
		for _, r := range list {
			if scimRoles[r.Value] && rolePower(r.Value) > rolePower(best) {
				best = r.Value
			}
		}
		if best != "" {
			a.role = &best
		}
		return nil
	}
	return nil // unknown / unsupported attributes are ignored, as the RFC allows
}

func rolePower(r string) int { return map[string]int{"requester": 1, "agent": 2, "admin": 3}[r] }

func (a *uattrs) fromResource(raw []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return scimBad("invalidSyntax", "invalid JSON")
	}
	for k, v := range m {
		switch strings.ToLower(k) {
		case "schemas", "id", "meta", "groups":
			continue
		}
		if err := a.set(k, v, false); err != nil {
			return err
		}
	}
	return nil
}

type patchOps struct {
	Operations []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"Operations"`
}

func (a *uattrs) fromPatch(p patchOps) error {
	for _, op := range p.Operations {
		kind := strings.ToLower(op.Op)
		if kind != "add" && kind != "replace" && kind != "remove" {
			return scimBad("invalidSyntax", "unsupported op: "+op.Op)
		}
		if op.Path == "" { // value is an object of attributes (Okta style)
			var m map[string]json.RawMessage
			if json.Unmarshal(op.Value, &m) != nil {
				return scimBad("invalidValue", "a pathless operation needs an object value")
			}
			for k, v := range m {
				if err := a.set(k, v, kind == "remove"); err != nil {
					return err
				}
			}
			continue
		}
		if err := a.set(op.Path, op.Value, kind == "remove"); err != nil {
			return err
		}
	}
	return nil
}

func (a *uattrs) displayFor(cur *urow) (name, given, family string) {
	name, given, family = cur.name, cur.given, cur.family
	if a.given != nil {
		given = *a.given
	}
	if a.family != nil {
		family = *a.family
	}
	switch {
	case a.displayName != nil && *a.displayName != "":
		name = *a.displayName
	case a.formatted != nil && *a.formatted != "":
		name = *a.formatted
	case a.given != nil || a.family != nil:
		if n := strings.TrimSpace(given + " " + family); n != "" {
			name = n
		}
	}
	if name == "" {
		name = cur.email[:strings.Index(cur.email, "@")]
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return
}

var filterRe = regexp.MustCompile(`^\s*([A-Za-z][A-Za-z0-9.]*)\s+(?i:eq)\s+"((?:[^"\\]|\\.)*)"\s*$`)

func (s *Server) scimListUsers(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	start, count := scimPaging(r)
	where, args := `workspace_id = $1 AND kind = 'human'`, []any{p.WorkspaceID}
	if f := r.URL.Query().Get("filter"); f != "" {
		m := filterRe.FindStringSubmatch(f)
		if m == nil {
			return scimBad("invalidFilter", "only `attribute eq \"value\"` filters are supported")
		}
		val := strings.ReplaceAll(m[2], `\"`, `"`)
		switch strings.ToLower(m[1]) {
		case "username", "emails.value":
			where += ` AND email = $2`
		case "externalid":
			where += ` AND external_id = $2`
		case "id":
			id, err := uuid.Parse(val)
			if err != nil {
				return writeEmptyList(w, start)
			}
			where += ` AND id = $2`
			args = append(args, id)
			val = ""
		case "displayname":
			where += ` AND name = $2`
		default:
			return scimBad("invalidFilter", "unsupported filter attribute: "+m[1])
		}
		if val != "" || len(args) == 1 {
			args = append(args, val)
		}
	}
	var total int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE `+where, args...).Scan(&total); err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+urowCols+` FROM users WHERE `+where+` ORDER BY created_at, id OFFSET `+strconv.Itoa(start-1)+` LIMIT `+strconv.Itoa(count), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var us []*urow
	var ids []uuid.UUID
	for rows.Next() {
		u, err := scanU(rows)
		if err != nil {
			return err
		}
		us, ids = append(us, u), append(ids, u.id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	groups, err := s.userGroups(r, p.WorkspaceID, ids)
	if err != nil {
		return err
	}
	res := []scimUserRes{}
	for _, u := range us {
		res = append(res, s.renderUser(u, groups[u.id]))
	}
	writeSCIM(w, 200, map[string]any{"schemas": []string{schemaList}, "totalResults": total, "startIndex": start, "itemsPerPage": len(res), "Resources": res})
	return nil
}

func writeEmptyList(w http.ResponseWriter, start int) error {
	writeSCIM(w, 200, map[string]any{"schemas": []string{schemaList}, "totalResults": 0, "startIndex": start, "itemsPerPage": 0, "Resources": []any{}})
	return nil
}

func scimPaging(r *http.Request) (start, count int) {
	start, count = 1, 100
	if v, err := strconv.Atoi(r.URL.Query().Get("startIndex")); err == nil && v > 1 {
		start = min(v, 1_000_000)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("count")); err == nil && v >= 0 {
		count = min(v, 200)
	}
	return
}

func (s *Server) scimGetUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	u, err := s.loadUser(r, s.pool, p.WorkspaceID, r.PathValue("id"), false)
	if err != nil {
		return err
	}
	g, err := s.userGroups(r, p.WorkspaceID, []uuid.UUID{u.id})
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.renderUser(u, g[u.id]))
	return nil
}

func (s *Server) loadUser(r *http.Request, q db.Querier, ws uuid.UUID, rawID string, lock bool) (*urow, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, &scimErr{404, "", "user not found"}
	}
	sql := `SELECT ` + urowCols + ` FROM users WHERE workspace_id=$1 AND id=$2 AND kind='human'`
	if lock {
		sql += ` FOR UPDATE`
	}
	u, err := scanU(q.QueryRow(r.Context(), sql, ws, id))
	if err == pgx.ErrNoRows {
		return nil, &scimErr{404, "", "user not found"}
	}
	return u, err
}

func (s *Server) scimCreateUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var body json.RawMessage
	if err := lenientDecode(r, &body); err != nil {
		return err
	}
	var a uattrs
	if err := a.fromResource(body); err != nil {
		return err
	}
	if a.email == nil {
		return scimBad("invalidValue", "userName is required")
	}
	active := a.active == nil || *a.active
	role := "requester"
	if a.role != nil {
		role = *a.role
	}
	var out *urow
	reactivated := false
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		existing, err := scanU(tx.QueryRow(r.Context(), `SELECT `+urowCols+` FROM users WHERE workspace_id=$1 AND email=$2 AND kind='human' FOR UPDATE`, p.WorkspaceID, *a.email))
		if err == nil {
			if existing.active || existing.external == nil {
				return &scimErr{409, "uniqueness", "a user with this userName already exists"}
			}
			reactivated = true // a SCIM-managed user that was deprovisioned and is now re-assigned
		} else if err != pgx.ErrNoRows {
			return err
		}
		cur := &urow{email: *a.email}
		name, given, family := a.displayFor(cur)
		if reactivated {
			out, err = scanU(tx.QueryRow(r.Context(), `UPDATE users SET name=$3, given_name=$4, family_name=$5, role=$6, custom_role_id=CASE WHEN role=$6 THEN custom_role_id END, active=$7, external_id=coalesce($8, external_id), updated_at=now()
				WHERE workspace_id=$1 AND id=$2 RETURNING `+urowCols, p.WorkspaceID, existing.id, name, given, family, role, active, a.externalID))
		} else {
			out, err = scanU(tx.QueryRow(r.Context(), `INSERT INTO users (id, workspace_id, email, name, given_name, family_name, kind, role, active, external_id)
				VALUES ($1,$2,$3,$4,$5,$6,'human',$7,$8,$9) RETURNING `+urowCols,
				uuid.Must(uuid.NewV7()), p.WorkspaceID, *a.email, name, given, family, role, active, a.externalID))
		}
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "scim.user.created", EntityType: "user", EntityID: &out.id,
			Data: map[string]any{"email": out.email, "role": out.role, "active": out.active, "reactivated": reactivated}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	w.Header().Set("Location", s.scimLocation("Users", out.id.String()))
	writeSCIM(w, 201, s.renderUser(out, nil))
	return nil
}

// scimUpdateUser handles PUT (replace) and PATCH.
func (s *Server) scimUpdateUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var a uattrs
	patch := r.Method == http.MethodPatch
	if patch {
		var ops patchOps
		if err := lenientDecode(r, &ops); err != nil {
			return err
		}
		if err := a.fromPatch(ops); err != nil {
			return err
		}
	} else {
		var body json.RawMessage
		if err := lenientDecode(r, &body); err != nil {
			return err
		}
		if err := a.fromResource(body); err != nil {
			return err
		}
		if a.email == nil {
			return scimBad("invalidValue", "userName is required")
		}
	}
	var out *urow
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := s.loadUser(r, tx, p.WorkspaceID, r.PathValue("id"), true)
		if err != nil {
			return err
		}
		email, role, active, ext := cur.email, cur.role, cur.active, cur.external
		if a.email != nil {
			email = *a.email
		}
		if a.role != nil {
			role = *a.role
		}
		if a.active != nil {
			active = *a.active
		} else if !patch {
			active = true // PUT without `active` means active (the schema default)
		}
		if a.externalID != nil {
			ext = a.externalID
		}
		if a.clearExternal {
			ext = nil
		}
		name, given, family := a.displayFor(cur)
		out, err = scanU(tx.QueryRow(r.Context(), `UPDATE users SET email=$3, name=$4, given_name=$5, family_name=$6, role=$7, custom_role_id=CASE WHEN role=$7 THEN custom_role_id END, active=$8, external_id=$9, updated_at=now()
			WHERE workspace_id=$1 AND id=$2 RETURNING `+urowCols, p.WorkspaceID, cur.id, email, name, given, family, role, active, ext))
		if err != nil {
			return err
		}
		if cur.active && !out.active {
			if err := revokeAllTokens(r, tx, p.WorkspaceID, out.id); err != nil {
				return err
			}
		}
		act := "scim.user.updated"
		if cur.active && !out.active {
			act = "scim.user.deactivated"
		} else if !cur.active && out.active {
			act = "scim.user.reactivated"
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: act, EntityType: "user", EntityID: &out.id,
			Data: map[string]any{"email": out.email, "role": out.role, "active": out.active}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	g, err := s.userGroups(r, p.WorkspaceID, []uuid.UUID{out.id})
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.renderUser(out, g[out.id]))
	return nil
}

// revokeAllTokens ends every session and token a deprovisioned user holds.
func revokeAllTokens(r *http.Request, tx pgx.Tx, ws, user uuid.UUID) error {
	_, err := tx.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = now() WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL`, ws, user)
	if err != nil {
		return err
	}
	return dropOAuthGrants(r.Context(), tx, ws, user)
}

func (s *Server) scimDeleteUser(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := s.loadUser(r, tx, p.WorkspaceID, r.PathValue("id"), true)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET active=false, updated_at=now() WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, cur.id); err != nil {
			return err
		}
		if err := revokeAllTokens(r, tx, p.WorkspaceID, cur.id); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "scim.user.deactivated", EntityType: "user", EntityID: &cur.id,
			Data: map[string]any{"email": cur.email, "via": "DELETE"}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	w.WriteHeader(204)
	return nil
}

// -------------------------------------------------------------------- groups

type grow struct {
	id       uuid.UUID
	name     string
	external *string
	created  time.Time
}

func (s *Server) renderGroup(r *http.Request, ws uuid.UUID, g *grow) (map[string]any, error) {
	rows, err := s.pool.Query(r.Context(), `SELECT u.id, u.name FROM team_members m JOIN users u ON u.id = m.user_id WHERE m.workspace_id=$1 AND m.team_id=$2 ORDER BY u.name`, ws, g.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []any{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		members = append(members, map[string]any{"value": id.String(), "display": name, "$ref": s.scimLocation("Users", id.String())})
	}
	out := map[string]any{"schemas": []string{schemaGroup}, "id": g.id.String(), "displayName": g.name, "members": members,
		"meta": map[string]any{"resourceType": "Group", "created": g.created, "location": s.scimLocation("Groups", g.id.String())}}
	if g.external != nil {
		out["externalId"] = *g.external
	}
	return out, rows.Err()
}

func (s *Server) scimListGroups(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	start, count := scimPaging(r)
	where, args := `workspace_id = $1`, []any{p.WorkspaceID}
	if f := r.URL.Query().Get("filter"); f != "" {
		m := filterRe.FindStringSubmatch(f)
		if m == nil {
			return scimBad("invalidFilter", "only `attribute eq \"value\"` filters are supported")
		}
		switch strings.ToLower(m[1]) {
		case "displayname":
			where += ` AND name = $2`
		case "externalid":
			where += ` AND external_id = $2`
		default:
			return scimBad("invalidFilter", "unsupported filter attribute: "+m[1])
		}
		args = append(args, strings.ReplaceAll(m[2], `\"`, `"`))
	}
	var total int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM teams WHERE `+where, args...).Scan(&total); err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, name, external_id, created_at FROM teams WHERE `+where+` ORDER BY name OFFSET `+strconv.Itoa(start-1)+` LIMIT `+strconv.Itoa(count), args...)
	if err != nil {
		return err
	}
	var gs []*grow
	for rows.Next() {
		var g grow
		if err := rows.Scan(&g.id, &g.name, &g.external, &g.created); err != nil {
			rows.Close()
			return err
		}
		gs = append(gs, &g)
	}
	rows.Close()
	res := []map[string]any{}
	for _, g := range gs {
		rg, err := s.renderGroup(r, p.WorkspaceID, g)
		if err != nil {
			return err
		}
		res = append(res, rg)
	}
	writeSCIM(w, 200, map[string]any{"schemas": []string{schemaList}, "totalResults": total, "startIndex": start, "itemsPerPage": len(res), "Resources": res})
	return nil
}

func (s *Server) loadGroup(r *http.Request, q db.Querier, ws uuid.UUID, rawID string, lock bool) (*grow, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, &scimErr{404, "", "group not found"}
	}
	sql := `SELECT id, name, external_id, created_at FROM teams WHERE workspace_id=$1 AND id=$2`
	if lock {
		sql += ` FOR UPDATE`
	}
	var g grow
	if err := q.QueryRow(r.Context(), sql, ws, id).Scan(&g.id, &g.name, &g.external, &g.created); err != nil {
		if err == pgx.ErrNoRows {
			return nil, &scimErr{404, "", "group not found"}
		}
		return nil, err
	}
	return &g, nil
}

func (s *Server) scimGetGroup(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	g, err := s.loadGroup(r, s.pool, p.WorkspaceID, r.PathValue("id"), false)
	if err != nil {
		return err
	}
	out, err := s.renderGroup(r, p.WorkspaceID, g)
	if err != nil {
		return err
	}
	writeSCIM(w, 200, out)
	return nil
}

type member struct{ Value string }

func memberIDs(ms []member) ([]uuid.UUID, error) {
	ids := []uuid.UUID{}
	for _, m := range ms {
		id, err := uuid.Parse(m.Value)
		if err != nil {
			return nil, scimBad("invalidValue", "member value must be a user id")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (s *Server) addMembers(r *http.Request, tx pgx.Tx, ws, team uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	tag, err := tx.Exec(r.Context(), `INSERT INTO team_members (workspace_id, team_id, user_id)
		SELECT $1, $2, u.id FROM users u WHERE u.workspace_id=$1 AND u.id = ANY($3) AND u.kind='human'
		ON CONFLICT DO NOTHING`, ws, team, ids)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1 AND id = ANY($2) AND kind='human'`, ws, ids).Scan(&n); err != nil {
		return err
	}
	_ = tag
	if n != len(dedupeIDs(ids)) {
		return scimBad("invalidValue", "a member refers to an unknown user")
	}
	return nil
}

func dedupeIDs(in []uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, id := range in {
		if !seen[id] {
			seen[id], out = true, append(out, id)
		}
	}
	return out
}

func (s *Server) scimCreateGroup(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		DisplayName string   `json:"displayName"`
		ExternalID  *string  `json:"externalId"`
		Members     []member `json:"members"`
	}
	if err := lenientDecode(r, &in); err != nil {
		return err
	}
	if in.DisplayName = strings.TrimSpace(in.DisplayName); in.DisplayName == "" || len(in.DisplayName) > 200 {
		return scimBad("invalidValue", "displayName is required (max 200 characters)")
	}
	ids, err := memberIDs(in.Members)
	if err != nil {
		return err
	}
	g := &grow{id: uuid.Must(uuid.NewV7())}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `INSERT INTO teams (id, workspace_id, name, external_id) VALUES ($1,$2,$3,$4) RETURNING name, external_id, created_at`,
			g.id, p.WorkspaceID, in.DisplayName, in.ExternalID).Scan(&g.name, &g.external, &g.created); err != nil {
			return err
		}
		if err := s.addMembers(r, tx, p.WorkspaceID, g.id, ids); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "scim.group.created", EntityType: "team", EntityID: &g.id,
			Data: map[string]any{"name": g.name, "members": len(ids)}})
	})
	if err != nil {
		return err
	}
	out, err := s.renderGroup(r, p.WorkspaceID, g)
	if err != nil {
		return err
	}
	w.Header().Set("Location", s.scimLocation("Groups", g.id.String()))
	writeSCIM(w, 201, out)
	return nil
}

var memberPathRe = regexp.MustCompile(`(?i)^members\[value\s+eq\s+"([^"]+)"\]$`)

func (s *Server) scimUpdateGroup(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	patch := r.Method == http.MethodPatch
	var ops patchOps
	var put struct {
		DisplayName string   `json:"displayName"`
		ExternalID  *string  `json:"externalId"`
		Members     []member `json:"members"`
	}
	if patch {
		if err := lenientDecode(r, &ops); err != nil {
			return err
		}
	} else if err := lenientDecode(r, &put); err != nil {
		return err
	}
	var g *grow
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		if g, err = s.loadGroup(r, tx, p.WorkspaceID, r.PathValue("id"), true); err != nil {
			return err
		}
		setMembers := func(ids []uuid.UUID) error {
			if _, err := tx.Exec(r.Context(), `DELETE FROM team_members WHERE workspace_id=$1 AND team_id=$2`, p.WorkspaceID, g.id); err != nil {
				return err
			}
			return s.addMembers(r, tx, p.WorkspaceID, g.id, ids)
		}
		if !patch {
			if put.DisplayName = strings.TrimSpace(put.DisplayName); put.DisplayName == "" {
				return scimBad("invalidValue", "displayName is required")
			}
			g.name, g.external = put.DisplayName, put.ExternalID
			ids, err := memberIDs(put.Members)
			if err != nil {
				return err
			}
			if err := setMembers(ids); err != nil {
				return err
			}
		}
		for _, op := range ops.Operations {
			kind, path := strings.ToLower(op.Op), strings.TrimSpace(op.Path)
			switch {
			case strings.EqualFold(path, "members") || (path == "" && kind != "remove"):
				var ms []member
				if path == "" { // {"members":[...], "displayName": ...}
					var obj struct {
						Members     []member `json:"members"`
						DisplayName *string  `json:"displayName"`
					}
					if json.Unmarshal(op.Value, &obj) != nil {
						return scimBad("invalidValue", "invalid value")
					}
					if obj.DisplayName != nil {
						g.name = strings.TrimSpace(*obj.DisplayName)
					}
					ms = obj.Members
				} else if json.Unmarshal(op.Value, &ms) != nil && kind != "remove" {
					return scimBad("invalidValue", "members must be a list")
				}
				ids, err := memberIDs(ms)
				if err != nil {
					return err
				}
				switch kind {
				case "add":
					err = s.addMembers(r, tx, p.WorkspaceID, g.id, ids)
				case "replace":
					err = setMembers(ids)
				case "remove":
					if len(ids) == 0 { // remove all members
						_, err = tx.Exec(r.Context(), `DELETE FROM team_members WHERE workspace_id=$1 AND team_id=$2`, p.WorkspaceID, g.id)
					} else {
						_, err = tx.Exec(r.Context(), `DELETE FROM team_members WHERE workspace_id=$1 AND team_id=$2 AND user_id = ANY($3)`, p.WorkspaceID, g.id, ids)
					}
				}
				if err != nil {
					return err
				}
			case memberPathRe.MatchString(path):
				id, err := uuid.Parse(memberPathRe.FindStringSubmatch(path)[1])
				if err != nil {
					return scimBad("invalidValue", "member value must be a user id")
				}
				if kind != "remove" {
					return scimBad("invalidSyntax", "only remove is supported on a member filter path")
				}
				if _, err := tx.Exec(r.Context(), `DELETE FROM team_members WHERE workspace_id=$1 AND team_id=$2 AND user_id=$3`, p.WorkspaceID, g.id, id); err != nil {
					return err
				}
			case strings.EqualFold(path, "displayName"):
				v, err := strVal(op.Value)
				if err != nil || strings.TrimSpace(v) == "" {
					return scimBad("invalidValue", "displayName must be a non-empty string")
				}
				g.name = strings.TrimSpace(v)
			case strings.EqualFold(path, "externalId"):
				v, err := strVal(op.Value)
				if err != nil {
					return err
				}
				g.external = &v
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE teams SET name=$3, external_id=$4 WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, g.id, g.name, g.external); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "scim.group.updated", EntityType: "team", EntityID: &g.id, Data: map[string]any{"name": g.name}})
	})
	if err != nil {
		return err
	}
	out, err := s.renderGroup(r, p.WorkspaceID, g)
	if err != nil {
		return err
	}
	writeSCIM(w, 200, out)
	return nil
}

func (s *Server) scimDeleteGroup(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		g, err := s.loadGroup(r, tx, p.WorkspaceID, r.PathValue("id"), true)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM teams WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, g.id); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "scim.group.deleted", EntityType: "team", EntityID: &g.id, Data: map[string]any{"name": g.name}})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
