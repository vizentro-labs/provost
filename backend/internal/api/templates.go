package api

import (
	"context"
	"encoding/json"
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
	"github.com/vizentro-labs/provost/internal/ticket"
)

type templateInput struct {
	Name             *string              `json:"name"`
	Description      *string              `json:"description"`
	Kind             *string              `json:"kind"`
	Title            *string              `json:"title"`
	Body             *string              `json:"body"`
	Impact           httpx.Opt[int]       `json:"impact"`
	Urgency          httpx.Opt[int]       `json:"urgency"`
	TeamID           httpx.Opt[uuid.UUID] `json:"team_id"`
	AssigneeID       httpx.Opt[uuid.UUID] `json:"assignee_id"`
	CIID             httpx.Opt[uuid.UUID] `json:"ci_id"`
	Category         httpx.Opt[string]    `json:"category"`
	Labels           *[]string            `json:"labels"`
	Custom           *json.RawMessage     `json:"custom"`
	RequesterVisible *bool                `json:"requester_visible"`
	Active           *bool                `json:"active"`
	Position         *int                 `json:"position"`
	Slug             httpx.Opt[string]    `json:"slug"`
	FormFields       *[]string            `json:"form_fields"`
	FormRequired     *[]string            `json:"form_required"`
	AskTitle         *bool                `json:"ask_title"`
	AskDescription   *bool                `json:"ask_description"`
	SuccessMessage   *string              `json:"success_message"`
	Layout           *[]ticket.Block      `json:"layout"`
}

// listTemplates: agents see all; requesters only active, requester-visible ones.
func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	where := ""
	if p.IsRequester() {
		where = " AND active AND requester_visible"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+ticket.TemplateCols+` FROM ticket_templates WHERE workspace_id=$1`+where+` ORDER BY position, name`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []ticket.Template{}
	for rows.Next() {
		var t ticket.Template
		if err := t.Scan(rows); err != nil {
			return err
		}
		if p.IsRequester() { // hide agent routing details
			t.TeamID, t.AssigneeID = nil, nil
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

func (s *Server) getTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var t ticket.Template
	err = t.Scan(s.pool.QueryRow(r.Context(), `SELECT `+ticket.TemplateCols+` FROM ticket_templates WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && (!t.Active || !t.RequesterVisible)) {
		return httpx.NotFound("template")
	}
	if err != nil {
		return err
	}
	if p.IsRequester() {
		t.TeamID, t.AssigneeID = nil, nil
	}
	httpx.WriteJSON(w, 200, t)
	return nil
}

// apply copies provided fields onto t and validates the result.
func (in *templateInput) apply(t *ticket.Template) map[string]string {
	f := map[string]string{}
	if in.Name != nil {
		t.Name = strings.TrimSpace(*in.Name)
	}
	if n := len(t.Name); n == 0 || n > 100 {
		f["name"] = "required, at most 100 characters"
	}
	if in.Description != nil {
		t.Description = *in.Description
	}
	if len(t.Description) > 500 {
		f["description"] = "at most 500 characters"
	}
	if in.Kind != nil {
		t.Kind = *in.Kind
	}
	if !ticket.ValidKind(t.Kind) {
		f["kind"] = "must be one of incident, request, problem, change"
	}
	if in.Title != nil {
		t.Title = *in.Title
	}
	if len([]rune(t.Title)) > 300 {
		f["title"] = "at most 300 characters"
	}
	if in.Body != nil {
		t.Body = *in.Body
	}
	if len(t.Body) > 100000 {
		f["body"] = "at most 100000 characters"
	}
	level := func(o httpx.Opt[int], cur *int, name string) *int {
		if !o.Set {
			return cur
		}
		if o.Val == nil {
			return nil
		}
		if *o.Val < 1 || *o.Val > 3 {
			f[name] = "must be 1, 2 or 3"
		}
		return o.Val
	}
	t.Impact, t.Urgency = level(in.Impact, t.Impact, "impact"), level(in.Urgency, t.Urgency, "urgency")
	if in.TeamID.Set {
		t.TeamID = in.TeamID.Val
	}
	if in.AssigneeID.Set {
		t.AssigneeID = in.AssigneeID.Val
	}
	if in.CIID.Set {
		t.CIID = in.CIID.Val
	}
	if in.Category.Set {
		t.Category = in.Category.Val
	}
	if in.Labels != nil {
		t.Labels = *in.Labels
	}
	if len(t.Labels) > 50 || slices.Contains(t.Labels, "") {
		f["labels"] = "at most 50 non-empty labels"
	}
	if in.Custom != nil {
		var m map[string]json.RawMessage
		if json.Unmarshal(*in.Custom, &m) != nil || m == nil {
			f["custom"] = "must be a JSON object"
		} else {
			t.Custom = *in.Custom
		}
	}
	if in.RequesterVisible != nil {
		t.RequesterVisible = *in.RequesterVisible
	}
	if in.Active != nil {
		t.Active = *in.Active
	}
	if in.Position != nil {
		t.Position = *in.Position
	}
	if in.Slug.Set {
		t.Slug = in.Slug.Val
	}
	if t.Slug != nil && !slugRE.MatchString(*t.Slug) {
		f["slug"] = "2-60 characters: lower-case letters, digits and hyphens, starting with a letter or digit"
	}
	if in.FormFields != nil {
		t.FormFields = *in.FormFields
		if in.Layout == nil {
			t.Layout = []ticket.Block{} // a client that only knows field lists gets the standard order
		}
	}
	if in.Layout != nil {
		t.Layout = append([]ticket.Block{}, *in.Layout...)
		if msg := ticket.CheckLayout(t.Layout); msg != "" {
			f["layout"] = msg
		} else if len(t.Layout) > 0 {
			// The layout decides what is asked.
			t.FormFields = []string{}
			asks := map[string]bool{}
			for _, b := range t.Layout {
				asks[b.Type] = true
				if b.Type == "field" {
					t.FormFields = append(t.FormFields, b.Key)
				}
			}
			title, details := asks["summary"], asks["details"]
			in.AskTitle, in.AskDescription = &title, &details
		}
	}
	if len(t.FormFields) > 40 {
		f["form_fields"] = "at most 40 fields"
	}
	if in.FormRequired != nil {
		t.FormRequired = *in.FormRequired
	}
	for _, k := range t.FormRequired {
		if !slices.Contains(t.FormFields, k) {
			f["form_required"] = k + " must also be one of form_fields"
		}
	}
	if in.AskTitle != nil {
		t.AskTitle = *in.AskTitle
	}
	if in.AskDescription != nil {
		t.AskDescription = *in.AskDescription
	}
	if !t.AskTitle && strings.TrimSpace(t.Title) == "" {
		f["ask_title"] = "set a title on the template when the form does not ask for one"
	}
	if in.SuccessMessage != nil {
		t.SuccessMessage = *in.SuccessMessage
	}
	if len(t.SuccessMessage) > 500 {
		f["success_message"] = "at most 500 characters"
	}
	return f
}

func (s *Server) saveTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal, id *uuid.UUID) error {
	var in templateInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	t := ticket.Template{Active: true, Position: 100, Labels: []string{}, Custom: json.RawMessage(`{}`), FormFields: []string{}, FormRequired: []string{}, AskTitle: true, AskDescription: true, Layout: []ticket.Block{}}
	status, action := 201, "template.created"
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if id != nil {
			status, action = 200, "template.updated"
			err := t.Scan(tx.QueryRow(r.Context(), `SELECT `+ticket.TemplateCols+` FROM ticket_templates WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, *id))
			if err == pgx.ErrNoRows {
				return httpx.NotFound("template")
			}
			if err != nil {
				return err
			}
		}
		if f := in.apply(&t); len(f) > 0 {
			return httpx.Invalid(f)
		}
		if err := ticket.ValidateTemplateCustom(r.Context(), tx, p.WorkspaceID, t.Kind, t.Custom); err != nil {
			return err
		}
		if err := validateFormFields(r.Context(), tx, p.WorkspaceID, &t); err != nil {
			return err
		}
		if id == nil {
			t.ID = uuid.Must(uuid.NewV7())
			if err := t.Scan(tx.QueryRow(r.Context(), `
				INSERT INTO ticket_templates (id, workspace_id, name, description, kind, title, body, impact, urgency, team_id,
					assignee_id, ci_id, category, labels, custom, requester_visible, active, position,
					slug, form_fields, form_required, ask_title, ask_description, success_message, layout)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25) RETURNING `+ticket.TemplateCols,
				t.ID, p.WorkspaceID, t.Name, t.Description, t.Kind, t.Title, t.Body, t.Impact, t.Urgency, t.TeamID, t.AssigneeID,
				t.CIID, t.Category, t.Labels, string(t.Custom), t.RequesterVisible, t.Active, t.Position,
				t.Slug, t.FormFields, t.FormRequired, t.AskTitle, t.AskDescription, t.SuccessMessage, t.Layout)); err != nil {
				return err
			}
		} else if err := t.Scan(tx.QueryRow(r.Context(), `
			UPDATE ticket_templates SET name=$3, description=$4, kind=$5, title=$6, body=$7, impact=$8, urgency=$9, team_id=$10,
				assignee_id=$11, ci_id=$12, category=$13, labels=$14, custom=$15, requester_visible=$16, active=$17,
				position=$18, slug=$19, form_fields=$20, form_required=$21, ask_title=$22, ask_description=$23, success_message=$24, layout=$25, updated_at=now()
			WHERE workspace_id=$1 AND id=$2 RETURNING `+ticket.TemplateCols,
			p.WorkspaceID, *id, t.Name, t.Description, t.Kind, t.Title, t.Body, t.Impact, t.Urgency, t.TeamID, t.AssigneeID,
			t.CIID, t.Category, t.Labels, string(t.Custom), t.RequesterVisible, t.Active, t.Position,
			t.Slug, t.FormFields, t.FormRequired, t.AskTitle, t.AskDescription, t.SuccessMessage, t.Layout)); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "template", EntityID: &t.ID, Data: t})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, status, t)
	return nil
}

func (s *Server) createTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.saveTemplate(w, r, p, nil)
}

func (s *Server) patchTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	return s.saveTemplate(w, r, p, &id)
}

func (s *Server) deleteTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "ticket_templates", "template.deleted", "template")
}

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,59}$`)

// validateFormFields checks that every field a form asks for exists, is active, applies to the template's kind and
// is visible to requesters (a form cannot ask end users for an agent-only field).
func validateFormFields(ctx context.Context, q db.Querier, ws uuid.UUID, t *ticket.Template) error {
	if len(t.FormFields) == 0 {
		return nil
	}
	defs, err := fields.LoadAll(ctx, q, ws, "ticket")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, k := range t.FormFields {
		if seen[k] {
			return httpx.Invalid(map[string]string{"form_fields": "duplicate field " + k})
		}
		seen[k] = true
		i := slices.IndexFunc(defs, func(d fields.Def) bool { return d.Key == k })
		switch {
		case i < 0 || !defs[i].Active:
			return httpx.Invalid(map[string]string{"form_fields": "unknown or inactive custom field " + k})
		case defs[i].AgentOnly:
			return httpx.Invalid(map[string]string{"form_fields": k + " is agent-only and cannot be asked on a form"})
		case !slices.Contains(defs[i].Kinds, t.Kind):
			return httpx.Invalid(map[string]string{"form_fields": k + " does not apply to " + t.Kind + " tickets"})
		case slices.ContainsFunc(t.Layout, func(b ticket.Block) bool {
			return b.Key == k && slices.ContainsFunc(b.Choices, func(c string) bool { return !slices.Contains(defs[i].Options, c) })
		}):
			return httpx.Invalid(map[string]string{"layout": k + " offers a choice the question does not have"})
		case defs[i].Required && slices.ContainsFunc(t.Layout, func(b ticket.Block) bool { return b.Key == k && b.ShowIf != nil }):
			return httpx.Invalid(map[string]string{"layout": k + " is required on every ticket, so it cannot be hidden"})
		}
	}
	return nil
}

// getForm returns a form (a requester-visible template with a slug) together with the definitions of the fields it
// asks for, in order, so a client can render it without a second round trip.
func (s *Server) getForm(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var t ticket.Template
	err := t.Scan(s.pool.QueryRow(r.Context(), `SELECT `+ticket.TemplateCols+` FROM ticket_templates WHERE workspace_id=$1 AND slug=$2`, p.WorkspaceID, r.PathValue("slug")))
	if err == pgx.ErrNoRows || (err == nil && p.IsRequester() && (!t.Active || !t.RequesterVisible)) {
		return httpx.NotFound("form")
	}
	if err != nil {
		return err
	}
	if p.IsRequester() {
		t.TeamID, t.AssigneeID = nil, nil
	}
	defs, err := fields.LoadAll(r.Context(), s.pool, p.WorkspaceID, "ticket")
	if err != nil {
		return err
	}
	out := []fields.Def{}
	for _, k := range t.FormFields {
		if i := slices.IndexFunc(defs, func(d fields.Def) bool { return d.Key == k && d.Active && !d.AgentOnly }); i >= 0 {
			out = append(out, defs[i])
		}
	}
	httpx.WriteJSON(w, 200, map[string]any{"form": t, "fields": out})
	return nil
}
