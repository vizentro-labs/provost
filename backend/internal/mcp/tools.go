package mcp

import "net/http"

// Tool maps one MCP tool onto one REST route.
type Tool struct {
	Name, Title, Description string
	Scope                    string // scope the REST route requires ("" = any authenticated user)
	Method, Path             string
	PathParams               []string
	Required                 []string
	Props                    map[string]any
	ReadOnly                 bool
}

func (t *Tool) schema() map[string]any {
	props := map[string]any{}
	for k, v := range t.Props {
		props[k] = v
	}
	for _, p := range t.PathParams {
		if _, ok := props[p]; !ok {
			props[p] = str("Identifier.")
		}
	}
	if t.Method == http.MethodPatch || (t.Method == http.MethodPost && hasPath(t, "transitions")) {
		props["if_match"] = map[string]any{"type": "integer", "description": "Optional: the ticket/item `version` you last read. The call fails with 412 if it changed since (optimistic concurrency)."}
	}
	req := append([]string{}, t.PathParams...)
	req = append(req, t.Required...)
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(req) > 0 {
		s["required"] = dedupe(req)
	}
	return s
}

func hasPath(t *Tool, s string) bool {
	return len(t.Path) >= len(s) && t.Path[len(t.Path)-len(s):] == s
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func uid(desc string) map[string]any {
	return map[string]any{"type": "string", "format": "uuid", "description": desc}
}
func num(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func enum(desc string, v ...string) map[string]any {
	return map[string]any{"type": "string", "enum": v, "description": desc}
}
func obj(desc string) map[string]any { return map[string]any{"type": "object", "description": desc} }

const customHelp = "Custom field values keyed by field key, e.g. {\"environment\":\"production\",\"application\":\"<ci uuid>\"}. " +
	"Call list_custom_fields for the keys, types and required fields. On updates this is a merge: only given keys change; null clears an optional field."

var listArgs = map[string]any{
	"limit":  num("Page size, 1-200 (default 50)."),
	"cursor": str("next_cursor from the previous page."),
}

func with(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// Tools is the catalogue. Deletes are intentionally absent.
func Tools() []Tool {
	ref := map[string]any{"ref": str("Ticket number like INC-000123, or its UUID.")}
	return []Tool{
		{Name: "whoami", Title: "Who am I", Description: "Return the authenticated user, workspace and token scopes.",
			Method: "GET", Path: "/api/v1/me", ReadOnly: true},

		// ---- tickets
		{Name: "search_tickets", Title: "Search tickets", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets", ReadOnly: true,
			Description: "List/search tickets, newest first. Filters combine with AND. `q` does full-text search or an exact ticket number. " +
				"`custom` filters on custom fields, e.g. {\"environment\":\"production\"}.",
			Props: with(listArgs, map[string]any{
				"q":            str("Free text or ticket number."),
				"kind":         str("incident, request, problem or change; comma separated."),
				"status":       str("Comma separated statuses, e.g. new,in_progress."),
				"priority":     str("Comma separated 1 (critical) to 4 (low)."),
				"assignee_id":  str("User UUID or 'me'."),
				"requester_id": str("User UUID or 'me'."),
				"team_id":      uid("Team."),
				"ci_id":        uid("Linked configuration item."),
				"open":         flag("Only open tickets."),
				"unassigned":   flag("Only tickets without an assignee."),
				"custom":       obj("Custom-field filters keyed by field key."),
			})},
		{Name: "get_ticket", Title: "Get ticket", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/{ref}", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Fetch one ticket with its custom fields, `version` and the statuses it can move to (`transitions`).", Props: ref},
		{Name: "get_ticket_timeline", Title: "Ticket timeline", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/{ref}/timeline", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Field-level history of a ticket (who changed what, before and after).", Props: with(ref, listArgs)},
		{Name: "list_ticket_comments", Title: "List comments", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/{ref}/comments", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Comments on a ticket (internal notes are hidden from requesters).", Props: with(ref, listArgs)},
		{Name: "get_ticket_sla", Title: "Ticket SLA", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/{ref}/sla", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Response/resolution SLA timers: due times, paused, met or breached.", Props: ref},
		{Name: "ticket_stats", Title: "Ticket statistics", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/stats", ReadOnly: true,
			Description: "Counts of open tickets by kind, priority and status (cached for a few seconds)."},
		{Name: "create_ticket", Title: "Create ticket", Scope: "tickets:write", Method: "POST", Path: "/api/v1/tickets",
			Description: "Create a ticket. Use `template_id` to pre-fill from a template (list_templates). Required custom fields are enforced (422 names the missing ones). " +
				"If a team is not given, it is routed to the owner team of the linked application.",
			Props: map[string]any{
				"title": str("Short summary (max 300 chars)."), "description": str("Details."),
				"kind":   enum("Default incident.", "incident", "request", "problem", "change"),
				"impact": num("1 high, 2 medium, 3 low."), "urgency": num("1 high, 2 medium, 3 low."),
				"assignee_id": uid("Assignee (agents only)."), "team_id": uid("Team (agents only)."),
				"ci_id": uid("Affected configuration item."), "category": str("Category."),
				"labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"custom": obj(customHelp), "template_id": uid("Template to pre-fill from."),
			}},
		{Name: "update_ticket", Title: "Update ticket", Scope: "tickets:write", Method: "PATCH", Path: "/api/v1/tickets/{ref}", PathParams: []string{"ref"},
			Description: "Change ticket fields (agents). Only provided fields change; set assignee_id/team_id/ci_id/category to null to clear. Status changes use transition_ticket.",
			Props: with(ref, map[string]any{
				"title": str("Title."), "description": str("Description."), "impact": num("1-3"), "urgency": num("1-3"),
				"assignee_id": uid("Assignee or null."), "team_id": uid("Team or null."), "ci_id": uid("CI or null."),
				"category": str("Category or null."), "labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"custom": obj(customHelp),
			})},
		{Name: "transition_ticket", Title: "Change ticket status", Scope: "tickets:write", Method: "POST", Path: "/api/v1/tickets/{ref}/transitions", PathParams: []string{"ref"}, Required: []string{"to"},
			Description: "Move a ticket through its workflow (see `transitions` on get_ticket). Resolving may require a resolution and fields such as root_cause; supply them in `custom`.",
			Props: with(ref, map[string]any{
				"to": str("Target status."), "resolution": str("Resolution notes (when resolving)."),
				"comment": str("Optional comment recorded with the change."), "custom": obj(customHelp),
			})},
		{Name: "add_comment", Title: "Comment on ticket", Scope: "tickets:write", Method: "POST", Path: "/api/v1/tickets/{ref}/comments", PathParams: []string{"ref"}, Required: []string{"body"},
			Description: "Add a comment. Set internal=true for an agent-only note.",
			Props:       with(ref, map[string]any{"body": str("Comment text."), "internal": flag("Hide from requesters (agents only).")})},
		{Name: "link_tickets", Title: "Link tickets", Scope: "tickets:write", Method: "POST", Path: "/api/v1/tickets/{ref}/links", PathParams: []string{"ref"}, Required: []string{"ticket"},
			Description: "Link this ticket to another.",
			Props:       with(ref, map[string]any{"ticket": str("Other ticket number or UUID."), "type": enum("Default related.", "related", "duplicate_of", "caused_by", "blocks")})},

		// ---- configuration
		{Name: "list_custom_fields", Title: "List custom fields", Scope: "tickets:read", Method: "GET", Path: "/api/v1/custom-fields", ReadOnly: true,
			Description: "Admin-defined fields: key, type, options, which are required (at creation or to resolve) and which kinds they apply to. Use entity=ci for CMDB fields.",
			Props:       map[string]any{"kind": str("Only fields for this ticket kind."), "entity": enum("ticket (default), ci or all.", "ticket", "ci", "all")}},
		{Name: "list_templates", Title: "List ticket templates", Scope: "tickets:read", Method: "GET", Path: "/api/v1/templates", ReadOnly: true,
			Description: "Templates that pre-fill new tickets (pass template_id to create_ticket)."},
		{Name: "list_teams", Title: "List teams", Scope: "teams:read", Method: "GET", Path: "/api/v1/teams", ReadOnly: true,
			Description: "Teams in the workspace.", Props: listArgs},
		{Name: "list_team_members", Title: "List team members", Scope: "teams:read", Method: "GET", Path: "/api/v1/teams/{id}/members", PathParams: []string{"id"}, ReadOnly: true,
			Description: "Members of a team.", Props: map[string]any{"id": uid("Team.")}},
		{Name: "search_users", Title: "Search users", Scope: "users:read", Method: "GET", Path: "/api/v1/users", ReadOnly: true,
			Description: "Find users by name or email.", Props: with(listArgs, map[string]any{"q": str("Name or email fragment."), "role": enum("Role.", "admin", "agent", "requester")})},

		// ---- CMDB
		{Name: "search_cis", Title: "Search configuration items", Scope: "cmdb:read", Method: "GET", Path: "/api/v1/cis", ReadOnly: true,
			Description: "Search CMDB items (applications, servers, services...). `custom` filters on CI custom fields.",
			Props: with(listArgs, map[string]any{"q": str("Name search."), "class": str("e.g. application, server."), "status": enum("Lifecycle status.", "planned", "active", "maintenance", "retired"),
				"custom": obj("Custom-field filters keyed by field key.")})},
		{Name: "get_ci", Title: "Get configuration item", Scope: "cmdb:read", Method: "GET", Path: "/api/v1/cis/{id}", PathParams: []string{"id"}, ReadOnly: true,
			Description: "One configuration item with owner team, attributes and custom fields.", Props: map[string]any{"id": uid("CI.")}},
		{Name: "ci_impact", Title: "CI impact graph", Scope: "cmdb:read", Method: "GET", Path: "/api/v1/cis/{id}/graph", PathParams: []string{"id"}, ReadOnly: true,
			Description: "Dependency graph. upstream = what depends on this CI (blast radius); downstream = what it depends on.",
			Props:       map[string]any{"id": uid("CI."), "direction": enum("Default upstream.", "upstream", "downstream"), "depth": num("1-10, default 3.")}},
		{Name: "ci_impact_report", Title: "CI impact report", Scope: "cmdb:read", Method: "GET", Path: "/api/v1/cis/{id}/impact", PathParams: []string{"id"}, ReadOnly: true,
			Description: "Blast-radius summary: affected CIs by class, open tickets already on them, and the teams that own them. Use before approving a change.",
			Props:       map[string]any{"id": uid("CI."), "direction": enum("Default upstream.", "upstream", "downstream"), "depth": num("1-10, default 3.")}},
		{Name: "ticket_impact", Title: "Ticket impact", Scope: "cmdb:read", Method: "GET", Path: "/api/v1/tickets/{ref}/impact", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Blast radius of the CI a ticket is raised against (staff only).", Props: ref},
		{Name: "search_kb", Title: "Search knowledge base", Scope: "kb:read", Method: "GET", Path: "/api/v1/kb/articles", ReadOnly: true,
			Description: "Search knowledge articles by relevance. Search here before answering a how-to question or resolving a ticket.",
			Props:       with(listArgs, map[string]any{"q": str("Search terms."), "category": str("Category."), "tag": str("Tag.")})},
		{Name: "get_kb_article", Title: "Get knowledge article", Scope: "kb:read", Method: "GET", Path: "/api/v1/kb/articles/{ref}", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Full article body by slug or id.", Props: map[string]any{"ref": str("Article slug or UUID.")}},
		{Name: "suggest_kb_for_ticket", Title: "Suggest articles for ticket", Scope: "kb:read", Method: "GET", Path: "/api/v1/tickets/{ref}/kb/suggest", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Knowledge articles that match the ticket's title.", Props: ref},
		{Name: "link_kb_article", Title: "Link article to ticket", Scope: "kb:write", Method: "POST", Path: "/api/v1/tickets/{ref}/kb", PathParams: []string{"ref"}, Required: []string{"article_id"},
			Description: "Record that an article is relevant to (or solved) a ticket.", Props: map[string]any{"ref": ref["ref"], "article_id": uid("Article.")}},
		{Name: "list_ticket_approvals", Title: "Ticket approvals", Scope: "tickets:read", Method: "GET", Path: "/api/v1/tickets/{ref}/approvals", PathParams: []string{"ref"}, ReadOnly: true,
			Description: "Approval requests on a change or problem and their decisions.", Props: ref},
		{Name: "my_pending_approvals", Title: "My pending approvals", Scope: "tickets:read", Method: "GET", Path: "/api/v1/approvals", ReadOnly: true,
			Description: "Approvals waiting for the token's user to decide."},
		{Name: "get_action_request", Title: "Held action", Method: "GET", Path: "/api/v1/action-requests/{id}", PathParams: []string{"id"}, ReadOnly: true,
			Description: "Check an action that was held for a person's approval (a call that returned status pending_approval with an action_request_id). Nothing has changed until its status is done.", Props: map[string]any{"id": uid("The action_request_id.")}},
		{Name: "create_ci", Title: "Create configuration item", Scope: "cmdb:write", Method: "POST", Path: "/api/v1/cis", Required: []string{"class", "name"},
			Description: "Create a CMDB item.",
			Props: map[string]any{"class": str("e.g. application, server, database."), "name": str("Unique within the class."),
				"status": enum("Default active.", "planned", "active", "maintenance", "retired"), "owner_team_id": uid("Owning team (drives ticket routing)."),
				"attributes": obj("Free-form attributes."), "custom": obj(customHelp)}},
		{Name: "update_ci", Title: "Update configuration item", Scope: "cmdb:write", Method: "PATCH", Path: "/api/v1/cis/{id}", PathParams: []string{"id"},
			Description: "Update a CMDB item; only provided fields change.",
			Props: map[string]any{"id": uid("CI."), "name": str("Name."), "status": enum("Status.", "planned", "active", "maintenance", "retired"),
				"owner_team_id": uid("Owning team or null."), "attributes": obj("Replaces attributes."), "custom": obj(customHelp)}},
		{Name: "add_ci_relationship", Title: "Relate configuration items", Scope: "cmdb:write", Method: "POST", Path: "/api/v1/cis/{id}/relationships", PathParams: []string{"id"}, Required: []string{"to_ci"},
			Description: "Record that this CI depends on (or otherwise relates to) another.",
			Props:       map[string]any{"id": uid("Source CI."), "to_ci": uid("Target CI."), "type": str("Default depends_on.")}},
	}
}
