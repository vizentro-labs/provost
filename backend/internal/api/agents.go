package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

// Pausing every AI agent is free in all editions: it is an emergency stop. What each agent may do
// (policies), approvals, limits, the activity report and traces are in the ee_agent*.go files.

// personOnly refuses agents and connected apps, whatever scopes they hold: they must never loosen
// the controls that apply to them.
func personOnly(p *auth.Principal) error {
	if p.Governed() {
		return httpx.Forbidden("only a person can change or decide this, not an agent or a connected app")
	}
	return nil
}

func licenceRequired(feature string) error {
	return httpx.NewError(http.StatusPaymentRequired, "licence_required", "this feature ("+feature+") needs an enterprise licence that includes it")
}

type agentSettingsDTO struct {
	Paused       bool       `json:"paused"`
	PausedAt     *time.Time `json:"paused_at"`
	PausedBy     *string    `json:"paused_by"`
	MCPAgentOnly bool       `json:"mcp_agents_only"`
}

func (s *Server) getAgentSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var d agentSettingsDTO
	err := s.pool.QueryRow(r.Context(), `SELECT w.agents_paused_at IS NOT NULL, w.agents_paused_at,
		(SELECT name FROM users u WHERE u.workspace_id = w.id AND u.id = w.agents_paused_by), w.mcp_agents_only
		FROM workspaces w WHERE w.id=$1`, p.WorkspaceID).Scan(&d.Paused, &d.PausedAt, &d.PausedBy, &d.MCPAgentOnly)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

// patchAgentSettings pauses or resumes every agent and connected app. It takes effect at once on
// this server and within the token cache's 15 seconds on others.
func (s *Server) patchAgentSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := personOnly(p); err != nil {
		return err
	}
	var in struct {
		Paused       *bool `json:"paused"`
		MCPAgentOnly *bool `json:"mcp_agents_only"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.MCPAgentOnly != nil && *in.MCPAgentOnly && !s.lic.Allows(licence.AgentGovernance) {
		return licenceRequired(licence.AgentGovernance)
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if in.Paused != nil {
			tag, err := tx.Exec(r.Context(), `UPDATE workspaces SET agents_paused_at = CASE WHEN $2 THEN now() END, agents_paused_by = CASE WHEN $2 THEN $3::uuid END
				WHERE id=$1 AND (agents_paused_at IS NOT NULL) <> $2`, p.WorkspaceID, *in.Paused, p.UserID)
			if err != nil {
				return err
			}
			action := "agents.resumed"
			if *in.Paused {
				action = "agents.paused"
			}
			if tag.RowsAffected() > 0 {
				if err := audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "workspace", EntityID: &p.WorkspaceID}); err != nil {
					return err
				}
			}
		}
		if in.MCPAgentOnly != nil {
			if _, err := tx.Exec(r.Context(), `UPDATE workspaces SET mcp_agents_only=$2 WHERE id=$1`, p.WorkspaceID, *in.MCPAgentOnly); err != nil {
				return err
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "agents.settings_updated", EntityType: "workspace", EntityID: &p.WorkspaceID,
				Data: map[string]any{"mcp_agents_only": *in.MCPAgentOnly}})
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	return s.getAgentSettings(w, r, p)
}

var errAgentsPaused = httpx.NewError(http.StatusForbidden, "agents_paused", "an admin has paused all agents in this workspace; nothing was done")

// governAgent runs before any handler for an agent or a connected app. It returns false when it
// has already answered (refused, or held for approval); done records the outcome either way.
func (s *Server) governAgent(w *statusWriter, r *http.Request, p *auth.Principal, pattern, scope string) (done func(), proceed bool) {
	start, act := time.Now(), agentAction(pattern, scope)
	decision := "allowed"
	done = func() { s.logAgent(w, r, p, pattern, act, decision, start) }
	if p.AgentsPaused {
		decision = "paused"
		httpx.WriteError(w, r, errAgentsPaused)
		return done, false
	}
	var err error
	if decision, err = s.applyAgentPolicy(w, r, p, act); err != nil {
		httpx.WriteError(w, r, err)
		return done, false
	}
	return done, decision == "allowed"
}

// ------------------------------------------------------------------- actions

// action is what a route does, in the terms an admin sets policy in.
type action struct {
	Key      string
	Write    bool
	Holdable bool // can wait for approval: a JSON request with no secret, file or batch in it
}

// writeActions names every route that changes something and is not admin-only.
// TestEveryWriteRouteHasAnAction fails when a new route is missing here; until it is added, an
// agent under a policy is refused it.
var writeActions = map[string]string{
	"POST /tickets":                         "ticket.create",
	"PATCH /tickets/{ref}":                  "ticket.update",
	"POST /tickets/{ref}/transitions":       "ticket.transition",
	"POST /tickets/{ref}/comments":          "ticket.comment",
	"POST /tickets/{ref}/merge":             "ticket.merge",
	"POST /tickets/{ref}/links":             "ticket.link",
	"DELETE /tickets/{ref}/links":           "ticket.link",
	"POST /tickets/{ref}/approvals":         "ticket.request_approval",
	"DELETE /approvals/{id}":                "ticket.request_approval",
	"POST /approvals/{id}/decision":         "ticket.decide_approval",
	"POST /tickets/bulk":                    "ticket.bulk",
	"POST /tickets/import":                  "ticket.import",
	"POST /inbound/email":                   "ticket.import",
	"POST /uploads":                         "ticket.attach",
	"POST /tickets/{ref}/attachments":       "ticket.attach",
	"DELETE /attachments/{id}":              "ticket.attach",
	"POST /cis":                             "asset.create",
	"PATCH /cis/{id}":                       "asset.update",
	"DELETE /cis/{id}":                      "asset.delete",
	"POST /cis/import":                      "asset.import",
	"POST /cis/{id}/relationships":          "asset.relate",
	"DELETE /relationships/{id}":            "asset.relate",
	"POST /kb/articles":                     "article.write",
	"PATCH /kb/articles/{ref}":              "article.write",
	"POST /kb/articles/{ref}/publish":       "article.publish",
	"POST /kb/articles/{ref}/unpublish":     "article.publish",
	"POST /kb/articles/{ref}/archive":       "article.publish",
	"POST /tickets/{ref}/kb":                "article.link",
	"DELETE /tickets/{ref}/kb/{article_id}": "article.link",
	"POST /views":                           "report.write",
	"PATCH /views/{id}":                     "report.write",
	"DELETE /views/{id}":                    "report.write",
	"POST /dashboards":                      "report.write",
	"PATCH /dashboards/{id}":                "report.write",
	"DELETE /dashboards/{id}":               "report.write",
	"POST /replies":                         "reply.write",
	"PATCH /replies/{id}":                   "reply.write",
	"DELETE /replies/{id}":                  "reply.write",
	"PUT /teams/{id}/members/{user_id}":     "team.members",
	"DELETE /teams/{id}/members/{user_id}":  "team.members",
	"POST /assistant/chat":                  "assistant.use",
	"PUT /me/home-dashboard":                "account.change",
	"POST /drafts":                          "account.change",
	"PUT /drafts/{id}":                      "account.change",
	"DELETE /drafts/{id}":                   "account.change",
	"POST /tickets/{ref}/presence":          "account.change",
	"DELETE /tickets/{ref}/presence":        "account.change",
	"POST /tokens":                          "account.change",
	"DELETE /tokens/{id}":                   "account.change",
	"POST /tokens/{id}/rotate":              "account.change",
	"POST /oauth/authorize":                 "account.change",
	"POST /me/password":                     "account.change",
	"PUT /me/notifications":                 "account.change",
	"DELETE /sessions":                      "account.change",
	"POST /auth/logout":                     "account.change",
	"POST /action-requests/{id}/decision":   "agent.decide",
}

var holdable = map[string]bool{
	"ticket.create": true, "ticket.update": true, "ticket.transition": true, "ticket.comment": true, "ticket.merge": true, "ticket.link": true,
	"ticket.request_approval": true, "asset.create": true, "asset.update": true, "asset.delete": true, "asset.relate": true,
	"article.write": true, "article.publish": true, "article.link": true, "report.write": true, "reply.write": true, "team.members": true,
}

// agentAction maps a route onto its action. A write nobody has named gets the key "unknown".
func agentAction(pattern, scope string) action {
	method, path, _ := strings.Cut(pattern, " ")
	path = strings.TrimPrefix(path, "/api/v1")
	if method == http.MethodGet || path == "/reports/run" {
		area, _, _ := strings.Cut(scope, ":")
		switch area {
		case "tickets", "sla":
			return action{Key: "read.tickets"}
		case "cmdb":
			return action{Key: "read.assets"}
		case "kb":
			return action{Key: "read.knowledge"}
		case "users", "teams":
			return action{Key: "read.people"}
		case "reports":
			return action{Key: "read.reports"}
		case "admin", "scim":
			return action{Key: "read.settings"}
		}
		return action{Key: "read.own"} // who am I, my sessions
	}
	if scope == "admin" || scope == "scim" {
		return action{Key: "settings.change", Write: true}
	}
	if k := writeActions[method+" "+path]; k != "" {
		return action{Key: k, Write: true, Holdable: holdable[k]}
	}
	return action{Key: "unknown", Write: true}
}

func agentSubject(p *auth.Principal) (kind, key string) {
	if p.ViaApp() {
		return "app", p.OAuthClient
	}
	return "agent", p.UserID.String()
}

type approvedKey struct{} // context key: the principal of an approved action, see runApproved
