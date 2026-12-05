package api

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/fields"
	"github.com/vizentro-labs/provost/internal/httpx"
)

var fieldKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// listCustomFields returns the definitions. Requesters only see the fields they
// are allowed to fill in (agent-only fields are not even disclosed).
func (s *Server) listCustomFields(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	defs, err := fields.LoadAll(r.Context(), s.pool, p.WorkspaceID, entityFilter(r))
	if err != nil {
		return err
	}
	out := make([]fields.Def, 0, len(defs))
	for _, d := range defs {
		if p.IsRequester() && (d.AgentOnly || !d.Active) {
			continue
		}
		if kind := r.URL.Query().Get("kind"); kind != "" && d.Entity == "ticket" && !slices.Contains(d.Kinds, kind) {
			continue
		}
		out = append(out, d)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

// entityFilter: ?entity=ci|all; the default is ticket fields.
func entityFilter(r *http.Request) string {
	switch e := r.URL.Query().Get("entity"); e {
	case "ci":
		return "ci"
	case "all":
		return ""
	}
	return "ticket"
}

func (s *Server) getCustomField(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var d fields.Def
	err = d.Scan(s.pool.QueryRow(r.Context(), `SELECT `+fields.Cols+` FROM custom_field_defs WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && d.AgentOnly) {
		return httpx.NotFound("custom field")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

type fieldInput struct {
	Key               string    `json:"key"`
	Label             *string   `json:"label"`
	Description       *string   `json:"description"`
	Type              string    `json:"type"`
	Options           *[]string `json:"options"`
	CIClass           *string   `json:"ci_class"`
	Required          *bool     `json:"required"`
	RequiredToResolve *bool     `json:"required_to_resolve"`
	AgentOnly         *bool     `json:"agent_only"`
	Kinds             *[]string `json:"kinds"`
	Entity            string    `json:"entity"`
	Classes           *[]string `json:"classes"`
	RoutesTeam        *bool     `json:"routes_team"`
	Position          *int      `json:"position"`
	Active            *bool     `json:"active"`
}

func validateOptions(typ string, opts []string, f map[string]string) {
	if typ != "select" && typ != "multiselect" {
		if len(opts) > 0 {
			f["options"] = "only select and multiselect fields have options"
		}
		return
	}
	if len(opts) == 0 || len(opts) > 200 {
		f["options"] = "provide between 1 and 200 options"
		return
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if o == "" || len(o) > 100 || seen[o] {
			f["options"] = "options must be unique, non-empty and at most 100 characters"
			return
		}
		seen[o] = true
	}
}

func validateKinds(kinds []string, f map[string]string) {
	if len(kinds) == 0 {
		f["kinds"] = "at least one kind is required"
	}
	for _, k := range kinds {
		if !slices.Contains(fields.Kinds, k) {
			f["kinds"] = "unknown kind: " + k
		}
	}
}

// validateEntityScope checks the flags that only make sense for one entity.
func validateEntityScope(entity string, classes []string, routes *bool, typ string, toResolve, agentOnly *bool, f map[string]string) {
	if entity == "ci" {
		if routes != nil && *routes {
			f["routes_team"] = "only ticket fields can route to a team"
		}
		if toResolve != nil && *toResolve {
			f["required_to_resolve"] = "only ticket fields can gate resolution"
		}
		if agentOnly != nil && *agentOnly {
			f["agent_only"] = "configuration items are only visible to agents; agent_only does not apply"
		}
	} else if len(classes) > 0 {
		f["classes"] = "only ci-entity fields have classes"
	}
	if len(classes) > 50 {
		f["classes"] = "at most 50 classes"
	}
	if routes != nil && *routes && typ != "ci" {
		f["routes_team"] = "only fields of type ci can route to a team"
	}
}

func (s *Server) createCustomField(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in fieldInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if !fieldKeyRe.MatchString(in.Key) {
		f["key"] = "must match ^[a-z][a-z0-9_]{0,39}$ (immutable once created)"
	}
	if in.Label == nil || strings.TrimSpace(*in.Label) == "" || len(*in.Label) > 100 {
		f["label"] = "required, at most 100 characters"
	}
	if !slices.Contains(fields.Types, in.Type) {
		f["type"] = "must be one of " + strings.Join(fields.Types, ", ") + " (immutable once created)"
	}
	var opts []string
	if in.Options != nil {
		opts = *in.Options
	}
	validateOptions(in.Type, opts, f)
	if in.CIClass != nil && in.Type != "ci" {
		f["ci_class"] = "only ci fields have a ci_class"
	}
	if in.Entity == "" {
		in.Entity = "ticket"
	}
	if in.Entity != "ticket" && in.Entity != "ci" {
		f["entity"] = "must be ticket or ci (immutable once created)"
	}
	kinds := slices.Clone(fields.Kinds)
	if in.Kinds != nil {
		kinds = *in.Kinds
	}
	validateKinds(kinds, f)
	classes := []string{}
	if in.Classes != nil {
		classes = *in.Classes
	}
	validateEntityScope(in.Entity, classes, in.RoutesTeam, in.Type, in.RequiredToResolve, in.AgentOnly, f)
	if in.Description != nil && len(*in.Description) > 500 {
		f["description"] = "at most 500 characters"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	b := func(v *bool, def bool) bool {
		if v == nil {
			return def
		}
		return *v
	}
	pos := 100
	if in.Position != nil {
		pos = *in.Position
	}
	desc := ""
	if in.Description != nil {
		desc = *in.Description
	}
	if opts == nil {
		opts = []string{}
	}
	var d fields.Def
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := d.Scan(tx.QueryRow(r.Context(), `
			INSERT INTO custom_field_defs (id, workspace_id, key, label, description, type, options, ci_class,
				required, required_to_resolve, agent_only, kinds, position, active, entity, classes, routes_team)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING `+fields.Cols,
			uuid.Must(uuid.NewV7()), p.WorkspaceID, in.Key, strings.TrimSpace(*in.Label), desc, in.Type, opts, in.CIClass,
			b(in.Required, false), b(in.RequiredToResolve, false), b(in.AgentOnly, false), kinds, pos, b(in.Active, true), in.Entity, classes, b(in.RoutesTeam, false))); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "custom_field.created", EntityType: "custom_field", EntityID: &d.ID, Data: d})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, d)
	return nil
}

// patchCustomField edits everything except key and type, which are immutable so
// stored ticket values can never silently become invalid.
func (s *Server) patchCustomField(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in fieldInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Key != "" || in.Type != "" || in.Entity != "" {
		return httpx.Invalid(map[string]string{"key": "key, type and entity cannot be changed; create a new field and deactivate this one"})
	}
	var d fields.Def
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		err := d.Scan(tx.QueryRow(r.Context(), `SELECT `+fields.Cols+` FROM custom_field_defs WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("custom field")
		}
		if err != nil {
			return err
		}
		f := map[string]string{}
		if in.Label != nil {
			if strings.TrimSpace(*in.Label) == "" || len(*in.Label) > 100 {
				f["label"] = "required, at most 100 characters"
			}
			d.Label = strings.TrimSpace(*in.Label)
		}
		if in.Description != nil {
			if len(*in.Description) > 500 {
				f["description"] = "at most 500 characters"
			}
			d.Description = *in.Description
		}
		if in.Options != nil {
			d.Options = *in.Options
		}
		if in.Kinds != nil {
			d.Kinds = *in.Kinds
		}
		if in.CIClass != nil {
			if d.Type != "ci" {
				f["ci_class"] = "only ci fields have a ci_class"
			}
			d.CIClass = in.CIClass
		}
		if in.RequiredToResolve != nil {
			d.RequiredToResolve = *in.RequiredToResolve
		}
		if in.AgentOnly != nil {
			d.AgentOnly = *in.AgentOnly
		}
		if in.Classes != nil {
			d.Classes = *in.Classes
		}
		if in.RoutesTeam != nil {
			d.RoutesTeam = *in.RoutesTeam
		}
		validateOptions(d.Type, d.Options, f)
		validateKinds(d.Kinds, f)
		validateEntityScope(d.Entity, d.Classes, &d.RoutesTeam, d.Type, &d.RequiredToResolve, &d.AgentOnly, f)
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if in.Required != nil {
			d.Required = *in.Required
		}
		if in.Position != nil {
			d.Position = *in.Position
		}
		if in.Active != nil {
			d.Active = *in.Active
		}
		if err := d.Scan(tx.QueryRow(r.Context(), `
			UPDATE custom_field_defs SET label=$3, description=$4, options=$5, ci_class=$6, required=$7, required_to_resolve=$8,
			       agent_only=$9, kinds=$10, position=$11, active=$12, classes=$13, routes_team=$14, updated_at=now()
			WHERE workspace_id=$1 AND id=$2 RETURNING `+fields.Cols,
			p.WorkspaceID, id, d.Label, d.Description, d.Options, d.CIClass, d.Required, d.RequiredToResolve,
			d.AgentOnly, d.Kinds, d.Position, d.Active, d.Classes, d.RoutesTeam)); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "custom_field.updated", EntityType: "custom_field", EntityID: &d.ID, Data: d})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

// deleteCustomField removes the definition only. Values already stored on tickets
// are kept (nothing is destroyed); the key simply stops being writable.
// Prefer PATCH {"active": false} to retire a field.
func (s *Server) deleteCustomField(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "custom_field_defs", "custom_field.deleted", "custom_field")
}
