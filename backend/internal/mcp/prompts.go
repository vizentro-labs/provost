package mcp

import "strings"

type promptArg struct {
	Name, Description string
	Required          bool
}

type prompt struct {
	Name, Title, Description string
	Args                     []promptArg
	Build                    func(a map[string]string) string
}

var prompts = []prompt{
	{"triage_ticket", "Triage a ticket", "Classify a ticket, pick priority and team, and suggest next steps.",
		[]promptArg{{"ticket", "Ticket number or id", true}},
		func(a map[string]string) string {
			return "Triage ticket " + a["ticket"] + ". Read it with get_ticket (and get_ticket_timeline if it has history). " +
				"Check list_custom_fields for required fields that are missing. Use suggest_kb_for_ticket for known fixes and ticket_impact if a CI is linked. " +
				"Then recommend: priority (1 critical to 4 low) with reasoning, the right team (list_teams), missing information to request, and the first three actions. " +
				"Do not change the ticket unless asked; present the recommendation first."
		}},
	{"draft_resolution", "Draft a resolution note", "Write a resolution comment for a ticket from its history and the knowledge base.",
		[]promptArg{{"ticket", "Ticket number or id", true}},
		func(a map[string]string) string {
			return "Draft a resolution note for ticket " + a["ticket"] + ". Read the ticket and its comments, search the knowledge base with search_kb, " +
				"and write a concise note for the requester: what was wrong, what fixed it, and what to do if it recurs. Show the draft; post it with add_comment only after the user confirms."
		}},
	{"change_risk_review", "Review a change for risk", "Assess the risk of a change using impact analysis and its approvals.",
		[]promptArg{{"ticket", "Change ticket number or id", true}},
		func(a map[string]string) string {
			return "Review change " + a["ticket"] + " for risk. Get the ticket, list_ticket_approvals, and ticket_impact for its CI. " +
				"Report: blast radius (affected CIs, owning teams, open tickets already on them), whether the schedule or window looks risky, rollback and test evidence present or missing, " +
				"and a go / no-go recommendation. Never approve or reject on the user's behalf."
		}},
	{"summarize_queue", "Summarize my queue", "Summarise open tickets assigned to me or my team, ranked by urgency.",
		[]promptArg{{"team", "Optional team name to focus on", false}},
		func(a map[string]string) string {
			msg := "Summarise my open tickets: search_tickets with assignee_id=me and open=true"
			if a["team"] != "" {
				msg += ", plus unassigned tickets for team " + a["team"] + " (use list_teams to find its id)"
			}
			return msg + ". Group by priority, call out anything near or past its SLA (get_ticket_sla), and suggest what to work on first."
		}},
}

func promptList() []map[string]any {
	out := []map[string]any{}
	for _, p := range prompts {
		args := []map[string]any{}
		for _, a := range p.Args {
			args = append(args, map[string]any{"name": a.Name, "description": a.Description, "required": a.Required})
		}
		out = append(out, map[string]any{"name": p.Name, "title": p.Title, "description": p.Description, "arguments": args})
	}
	return out
}

func getPrompt(name string, args map[string]string) (map[string]any, string) {
	for _, p := range prompts {
		if p.Name != name {
			continue
		}
		if args == nil {
			args = map[string]string{}
		}
		for _, a := range p.Args {
			v := strings.TrimSpace(args[a.Name])
			if a.Required && v == "" {
				return nil, "missing required argument: " + a.Name
			}
			if len(v) > 200 {
				return nil, "argument too long: " + a.Name
			}
			args[a.Name] = v
		}
		return map[string]any{"description": p.Description, "messages": []map[string]any{
			{"role": "user", "content": map[string]any{"type": "text", "text": p.Build(args)}}}}, ""
	}
	return nil, "unknown prompt: " + name
}
