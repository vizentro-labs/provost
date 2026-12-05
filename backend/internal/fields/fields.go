// Package fields defines, validates and filters admin-configured custom fields.
package fields

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

var Types = []string{"text", "long_text", "email", "url", "phone", "time", "number", "boolean", "date", "select", "multiselect", "user", "ci"}
var Kinds = []string{"incident", "request", "problem", "change"}

type Def struct {
	ID                uuid.UUID `json:"id"`
	Key               string    `json:"key"`
	Label             string    `json:"label"`
	Description       string    `json:"description"`
	Type              string    `json:"type"`
	Options           []string  `json:"options"`
	CIClass           *string   `json:"ci_class"`
	Required          bool      `json:"required"`
	RequiredToResolve bool      `json:"required_to_resolve"`
	AgentOnly         bool      `json:"agent_only"`
	Kinds             []string  `json:"kinds"`
	Entity            string    `json:"entity"`  // "ticket" or "ci"
	Classes           []string  `json:"classes"` // entity ci: restrict to these CI classes (empty = all)
	RoutesTeam        bool      `json:"routes_team"`
	Position          int       `json:"position"`
	Active            bool      `json:"active"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

const Cols = `id, key, label, description, type, options, ci_class, required, required_to_resolve, agent_only, kinds, entity, classes, routes_team, position, active, created_at, updated_at`

func (d *Def) Scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&d.ID, &d.Key, &d.Label, &d.Description, &d.Type, &d.Options, &d.CIClass, &d.Required,
		&d.RequiredToResolve, &d.AgentOnly, &d.Kinds, &d.Entity, &d.Classes, &d.RoutesTeam, &d.Position, &d.Active, &d.CreatedAt, &d.UpdatedAt)
}

// appliesTo reports whether the field is in scope: for ticket fields `kind` is
// the ticket kind, for CI fields it is the CI class (no classes = every class).
func (d *Def) appliesTo(kind string) bool {
	if d.Entity == "ci" {
		return len(d.Classes) == 0 || slices.Contains(d.Classes, kind)
	}
	return slices.Contains(d.Kinds, kind)
}

// LoadAll returns every definition (active or not) of one entity ("ticket" or
// "ci"; "" means both) for a workspace.
func LoadAll(ctx context.Context, q db.Querier, ws uuid.UUID, entity string) ([]Def, error) {
	rows, err := q.Query(ctx, `SELECT `+Cols+` FROM custom_field_defs WHERE workspace_id = $1 AND ($2 = '' OR entity = $2) ORDER BY position, key`, ws, entity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Def
	for rows.Next() {
		var d Def
		if err := d.Scan(rows); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Ref is a reference value (user / CMDB item) the caller must verify exists.
type Ref struct {
	Key   string
	Type  string
	ID    uuid.UUID
	Class string
}

type Change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

type Result struct {
	Merged  json.RawMessage
	Changes map[string]Change // keyed "custom.<key>"
	Refs    []Ref
	Errors  map[string]string // keyed "custom.<key>"
}

func compact(b json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return string(b)
	}
	return buf.String()
}

func parseObject(b json.RawMessage) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(b)) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, fmt.Errorf("must be a JSON object")
	}
	return m, nil
}

// Merge applies a JSON-merge-patch style `patch` (null removes a key) onto
// `existing` under the rules in defs. When creating, required fields are enforced.
// isAgent=false (requesters) may neither write nor be required to fill agent_only fields.
func Merge(defs []Def, kind string, isAgent, creating bool, existing, patch json.RawMessage) (*Result, error) {
	cur, err := parseObject(existing)
	if err != nil {
		return nil, fmt.Errorf("stored custom data: %w", err)
	}
	p, err := parseObject(patch)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Def{}
	for i := range defs {
		byKey[defs[i].Key] = &defs[i]
	}
	r := &Result{Changes: map[string]Change{}, Errors: map[string]string{}}
	fail := func(k, msg string) { r.Errors["custom."+k] = msg }

	for k, raw := range p {
		d := byKey[k]
		switch {
		case d == nil || !d.Active:
			fail(k, "unknown custom field")
			continue
		case !d.appliesTo(kind):
			fail(k, "not available for "+kind)
			continue
		case d.AgentOnly && !isAgent:
			fail(k, "only agents may set this field")
			continue
		}
		old, had := cur[k]
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			if d.Required {
				fail(k, "is required and cannot be cleared")
				continue
			}
			if had {
				delete(cur, k)
				r.Changes["custom."+k] = Change{From: json.RawMessage(old), To: nil}
			}
			continue
		}
		val, ref, msg := validate(d, raw)
		if msg != "" {
			fail(k, msg)
			continue
		}
		if ref != nil {
			r.Refs = append(r.Refs, *ref)
		}
		if !had || compact(old) != compact(val) {
			var from any
			if had {
				from = json.RawMessage(old)
			}
			r.Changes["custom."+k] = Change{From: from, To: json.RawMessage(val)}
		}
		cur[k] = val
	}
	if creating {
		for i := range defs {
			d := &defs[i]
			if d.Active && d.Required && d.appliesTo(kind) && (isAgent || !d.AgentOnly) {
				if _, ok := cur[d.Key]; !ok {
					fail(d.Key, "is required")
				}
			}
		}
	}
	if r.Merged, err = json.Marshal(cur); err != nil {
		return nil, err
	}
	return r, nil
}

// MissingToResolve lists fields that must be filled before a ticket is resolved.
func MissingToResolve(defs []Def, kind string, custom json.RawMessage) map[string]string {
	cur, _ := parseObject(custom)
	out := map[string]string{}
	for i := range defs {
		d := &defs[i]
		if d.Active && (d.Required || d.RequiredToResolve) && d.appliesTo(kind) {
			if _, ok := cur[d.Key]; !ok {
				out["custom."+d.Key] = "is required to resolve this ticket"
			}
		}
	}
	return out
}

// StripAgentOnly removes agent-only fields so requesters never see them.
func StripAgentOnly(defs []Def, custom json.RawMessage) json.RawMessage {
	hidden := false
	for i := range defs {
		if defs[i].AgentOnly {
			hidden = true
		}
	}
	if !hidden {
		return custom
	}
	cur, err := parseObject(custom)
	if err != nil {
		return custom
	}
	for i := range defs {
		if defs[i].AgentOnly {
			delete(cur, defs[i].Key)
		}
	}
	b, _ := json.Marshal(cur)
	return b
}

// FilterObject builds the jsonb-containment object for ?cf.<key>=<value> filters.
func FilterObject(defs []Def, isAgent bool, params map[string]string) (json.RawMessage, error) {
	obj := map[string]any{}
	for k, v := range params {
		var d *Def
		for i := range defs {
			if defs[i].Key == k && defs[i].Active {
				d = &defs[i]
			}
		}
		if d == nil || (d.AgentOnly && !isAgent) {
			return nil, fmt.Errorf("unknown custom field %q", k)
		}
		switch d.Type {
		case "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("cf.%s must be a number", k)
			}
			obj[k] = n
		case "boolean":
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, fmt.Errorf("cf.%s must be true or false", k)
			}
			obj[k] = b
		case "multiselect":
			obj[k] = []string{v} // containment: the array includes this value
		default:
			obj[k] = v
		}
	}
	return json.Marshal(obj)
}

// validate checks one value against its definition and returns the normalised JSON.
func validate(d *Def, raw json.RawMessage) (json.RawMessage, *Ref, string) {
	switch d.Type {
	case "text":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, nil, "must be a string"
		}
		if n := len([]rune(s)); n > 2000 {
			return nil, nil, "at most 2000 characters"
		}
		return mustJSON(s), nil, ""
	case "long_text", "email", "url", "phone", "time":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, nil, "must be a string"
		}
		if msg := checkText(d.Type, s); msg != "" {
			return nil, nil, msg
		}
		return mustJSON(s), nil, ""
	case "number":
		var n float64
		if json.Unmarshal(raw, &n) != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, nil, "must be a number"
		}
		return mustJSON(n), nil, ""
	case "boolean":
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, nil, "must be true or false"
		}
		return mustJSON(b), nil, ""
	case "date":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, nil, "must be a date string YYYY-MM-DD"
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, nil, "must be a valid date YYYY-MM-DD"
		}
		return mustJSON(s), nil, ""
	case "select":
		var s string
		if json.Unmarshal(raw, &s) != nil || !slices.Contains(d.Options, s) {
			return nil, nil, "must be one of: " + join(d.Options)
		}
		return mustJSON(s), nil, ""
	case "multiselect":
		var vs []string
		if json.Unmarshal(raw, &vs) != nil || len(vs) > 50 {
			return nil, nil, "must be an array of up to 50 options"
		}
		seen := map[string]bool{}
		out := make([]string, 0, len(vs))
		for _, v := range vs {
			if !slices.Contains(d.Options, v) {
				return nil, nil, "values must be among: " + join(d.Options)
			}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		slices.Sort(out)
		return mustJSON(out), nil, ""
	case "user", "ci":
		var s string
		id, err := uuid.Parse("")
		if json.Unmarshal(raw, &s) == nil {
			id, err = uuid.Parse(s)
		}
		if err != nil || id == uuid.Nil {
			return nil, nil, "must be a UUID"
		}
		ref := &Ref{Key: d.Key, Type: d.Type, ID: id}
		if d.CIClass != nil {
			ref.Class = *d.CIClass
		}
		return mustJSON(id.String()), ref, ""
	}
	return nil, nil, "unsupported field type"
}

var phoneRE = regexp.MustCompile(`^[0-9+()\-. ]{3,40}$`)

func checkText(typ, s string) string {
	switch typ {
	case "long_text":
		if len([]rune(s)) > 10000 {
			return "at most 10000 characters"
		}
	case "email":
		if a, err := mail.ParseAddress(s); err != nil || a.Address != s || len(s) > 254 {
			return "must be an email address"
		}
	case "url":
		if u, err := url.Parse(s); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 2000 {
			return "must be a web address starting with http:// or https://"
		}
	case "phone":
		if !phoneRE.MatchString(s) {
			return "must be a phone number"
		}
	case "time":
		if _, err := time.Parse("15:04", s); err != nil {
			return "must be a time HH:MM"
		}
	}
	return ""
}

func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func join(s []string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// VerifyRefs checks that referenced users / CMDB items exist in the workspace
// (and match the configured CMDB class). Returns errors keyed "custom.<key>".
func VerifyRefs(ctx context.Context, q db.Querier, ws uuid.UUID, refs []Ref) (map[string]string, error) {
	errs := map[string]string{}
	for _, r := range refs {
		var ok bool
		var err error
		switch r.Type {
		case "user":
			err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$2 AND active)`, ws, r.ID).Scan(&ok)
		case "ci":
			err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cis WHERE workspace_id=$1 AND id=$2 AND ($3 = '' OR class = $3))`,
				ws, r.ID, r.Class).Scan(&ok)
		}
		if err != nil {
			return nil, err
		}
		if !ok {
			msg := "referenced " + r.Type + " does not exist in this workspace"
			if r.Type == "ci" && r.Class != "" {
				msg = "must reference an existing configuration item of class " + r.Class
			}
			errs["custom."+r.Key] = msg
		}
	}
	return errs, nil
}

// Check turns a Merge result's validation errors and unresolved references
// into a single 422 (nil when everything is valid).
func Check(ctx context.Context, q db.Querier, ws uuid.UUID, res *Result) error {
	errs := res.Errors
	if len(res.Refs) > 0 {
		refErrs, err := VerifyRefs(ctx, q, ws, res.Refs)
		if err != nil {
			return err
		}
		for k, v := range refErrs {
			errs[k] = v
		}
	}
	if len(errs) > 0 {
		return httpx.Invalid(errs)
	}
	return nil
}
