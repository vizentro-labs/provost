package ticket

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/fields"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Template pre-fills a new ticket. Anything the caller supplies wins.
type Template struct {
	ID               uuid.UUID       `json:"id"`
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	Kind             string          `json:"kind"`
	Title            string          `json:"title"`
	Body             string          `json:"body"`
	Impact           *int            `json:"impact"`
	Urgency          *int            `json:"urgency"`
	TeamID           *uuid.UUID      `json:"team_id"`
	AssigneeID       *uuid.UUID      `json:"assignee_id"`
	CIID             *uuid.UUID      `json:"ci_id"`
	Category         *string         `json:"category"`
	Labels           []string        `json:"labels"`
	Custom           json.RawMessage `json:"custom"`
	RequesterVisible bool            `json:"requester_visible"`
	Active           bool            `json:"active"`
	Position         int             `json:"position"`
	Slug             *string         `json:"slug"`
	FormFields       []string        `json:"form_fields"`
	FormRequired     []string        `json:"form_required"`
	AskTitle         bool            `json:"ask_title"`
	AskDescription   bool            `json:"ask_description"`
	SuccessMessage   string          `json:"success_message"`
	Layout           []Block         `json:"layout"`
}

const TemplateCols = `id, name, description, kind, title, body, impact, urgency, team_id, assignee_id, ci_id, category, labels, custom, requester_visible, active, position, slug, form_fields, form_required, ask_title, ask_description, success_message, layout`

func (t *Template) Scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&t.ID, &t.Name, &t.Description, &t.Kind, &t.Title, &t.Body, &t.Impact, &t.Urgency, &t.TeamID,
		&t.AssigneeID, &t.CIID, &t.Category, &t.Labels, &t.Custom, &t.RequesterVisible, &t.Active, &t.Position, &t.Slug, &t.FormFields, &t.FormRequired, &t.AskTitle, &t.AskDescription, &t.SuccessMessage, &t.Layout)
}

// applyTemplate fills gaps in `in` from the template. Request values win; custom
// values merge key by key. Admin-authored team/assignee defaults are trusted, so
// they are applied even for requesters (who cannot set those fields themselves).
func (s *Service) applyTemplate(ctx context.Context, p *auth.Principal, in *CreateInput) error {
	var t Template
	err := t.Scan(s.pool.QueryRow(ctx, `SELECT `+TemplateCols+` FROM ticket_templates WHERE workspace_id=$1 AND id=$2 AND active`,
		p.WorkspaceID, *in.TemplateID))
	if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && !t.RequesterVisible) {
		return httpx.Invalid(map[string]string{"template_id": "unknown template"})
	}
	if err != nil {
		return err
	}
	if in.Kind == "" {
		in.Kind = t.Kind
	} else if in.Kind != t.Kind {
		return httpx.Invalid(map[string]string{"kind": "this template creates " + t.Kind + " tickets"})
	}
	if in.Title == "" {
		in.Title = t.Title
	}
	if in.Description == "" {
		in.Description = t.Body
	}
	if in.Impact == 0 && t.Impact != nil {
		in.Impact = *t.Impact
	}
	if in.Urgency == 0 && t.Urgency != nil {
		in.Urgency = *t.Urgency
	}
	if in.TeamID == nil {
		in.TeamID = t.TeamID
	}
	if in.AssigneeID == nil {
		in.AssigneeID = t.AssigneeID
	}
	if in.CIID == nil {
		in.CIID = t.CIID
	}
	if in.Category == nil {
		in.Category = t.Category
	}
	if in.Labels == nil {
		in.Labels = t.Labels
	}
	var base, over map[string]json.RawMessage
	_ = json.Unmarshal(t.Custom, &base)
	if len(in.Custom) > 0 {
		if json.Unmarshal(in.Custom, &over) != nil || over == nil {
			return httpx.Invalid(map[string]string{"custom": "must be a JSON object"})
		}
	}
	if base == nil {
		base = map[string]json.RawMessage{}
	}
	for k, v := range over {
		base[k] = v
	}
	in.Custom, _ = json.Marshal(base)
	// What this form narrows or insists on beyond the questions themselves.
	var defs []fields.Def
	if slices.ContainsFunc(t.Layout, func(b Block) bool { return len(b.Choices) > 0 }) {
		if defs, err = fields.LoadAll(ctx, s.pool, p.WorkspaceID, "ticket"); err != nil {
			return err
		}
	}
	for _, b := range t.Layout {
		if blockHidden(b, base) {
			continue
		}
		if b.Type == "files" && b.Required && len(in.FileIDs) == 0 {
			return httpx.Invalid(map[string]string{"file_ids": "attach at least one file"})
		}
		if c := stillOffered(defs, b); len(c) > 0 && !offered(c, base[b.Key]) {
			return httpx.Invalid(map[string]string{"custom." + b.Key: "must be one of: " + strings.Join(c, ", ")})
		}
	}
	// Fields this form insists on (without making them mandatory for every other way of raising a ticket).
	for _, k := range t.FormRequired {
		if Hidden(t.Layout, k, base) {
			continue
		}
		v := strings.TrimSpace(string(base[k]))
		if v == "" || v == "null" || v == `""` || v == "[]" {
			return httpx.Invalid(map[string]string{"custom." + k: "is required"})
		}
	}
	return nil
}

// stillOffered is the part of a form's narrowed list that the question still has. The question is shared, so
// its choices can be renamed under the form; when none are left the form offers them all again.
func stillOffered(defs []fields.Def, b Block) []string {
	var out []string
	for i := range defs {
		if b.Type == "field" && defs[i].Key == b.Key {
			for _, c := range b.Choices {
				if slices.Contains(defs[i].Options, c) {
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// offered reports whether an answer (absent, one value or several) stays within the choices a form offers.
func offered(choices []string, raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	list, ok := v.([]any)
	if !ok {
		if v == nil || v == "" {
			return true
		}
		list = []any{v}
	}
	for _, x := range list {
		if s, ok := x.(string); !ok || !slices.Contains(choices, s) {
			return false
		}
	}
	return true
}

// ValidateTemplateCustom dry-runs a template's custom values against the
// current definitions so a broken template is rejected when it is saved.
func ValidateTemplateCustom(ctx context.Context, q db.Querier, ws uuid.UUID, kind string, custom json.RawMessage) error {
	defs, err := fields.LoadAll(ctx, q, ws, "ticket")
	if err != nil {
		return err
	}
	res, err := fields.Merge(defs, kind, true, false, nil, custom)
	if err != nil {
		return httpx.Invalid(map[string]string{"custom": "must be a JSON object"})
	}
	return fields.Check(ctx, q, ws, res)
}

// routeTeam picks the owning team of the ticket's configuration item (or of the
// first routes_team field that holds one) when no team was chosen explicitly.
// Returns the team and a short description of why, for the timeline.
func (s *Service) routeTeam(ctx context.Context, ws uuid.UUID, in *CreateInput, defs []fields.Def) (*uuid.UUID, string, error) {
	owner := func(ci uuid.UUID) (*uuid.UUID, error) {
		var t *uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT owner_team_id FROM cis WHERE workspace_id=$1 AND id=$2`, ws, ci).Scan(&t)
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return t, err
	}
	if in.CIID != nil {
		if t, err := owner(*in.CIID); err != nil || t != nil {
			return t, "ci_id owner", err
		}
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(in.Custom, &raw)
	vals := map[string]string{}
	for k, v := range raw {
		var str string
		if json.Unmarshal(v, &str) == nil {
			vals[k] = str
		}
	}
	for i := range defs {
		d := &defs[i]
		if !d.Active || !d.RoutesTeam {
			continue
		}
		if id, err := uuid.Parse(vals[d.Key]); err == nil {
			if t, err := owner(id); err != nil || t != nil {
				return t, "custom." + d.Key + " owner", err
			}
		}
	}
	return nil, "", nil
}
