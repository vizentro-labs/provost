package api

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/ticket"
)

//go:embed openapi.yaml
var openapiSpec []byte

func (s *Server) routes() {
	const v = "/api/v1"

	// Operational endpoints (unauthenticated).
	s.route("GET /healthz", "-", func(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
		httpx.WriteJSON(w, 200, map[string]string{"status": "ok"})
		return nil
	})
	s.route("GET /readyz", "-", func(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
		if err := s.pool.Ping(r.Context()); err != nil {
			return httpx.NewError(503, "not_ready", "database unavailable")
		}
		httpx.WriteJSON(w, 200, map[string]string{"status": "ready"})
		return nil
	})
	s.route("GET /metrics", "-", func(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		s.metrics.Write(w)
		return nil
	})
	s.route("GET "+v+"/openapi.yaml", "-", func(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(openapiSpec)
		return nil
	})

	// Identity.
	s.route("GET "+v+"/me", "", s.getMe)
	s.route("GET "+v+"/people", "tickets:write", s.findPeople)
	s.route("GET "+v+"/drafts", "tickets:write", s.listDrafts)
	s.route("POST "+v+"/drafts", "tickets:write", s.saveDraft(true))
	s.route("PUT "+v+"/drafts/{id}", "tickets:write", s.saveDraft(false))
	s.route("DELETE "+v+"/drafts/{id}", "tickets:write", s.deleteDraft)
	s.route("GET "+v+"/users", "users:read", s.listUsers)
	s.route("POST "+v+"/users", "admin", s.createUser)
	s.route("GET "+v+"/users/{id}", "users:read", s.getUser)
	s.route("PATCH "+v+"/users/{id}", "admin", s.patchUser)
	s.route("POST "+v+"/tokens", "", s.createToken)
	s.route("GET "+v+"/tokens", "", s.listTokens)
	s.route("DELETE "+v+"/tokens/{id}", "", s.revokeToken)
	s.route("POST "+v+"/tokens/{id}/rotate", "", s.rotateToken)
	s.route("GET "+v+"/teams", "teams:read", s.listTeams)
	s.route("POST "+v+"/teams", "admin", s.createTeam)
	s.route("PATCH "+v+"/teams/{id}", "admin", s.renameTeam)
	s.route("DELETE "+v+"/teams/{id}", "admin", s.deleteTeam)
	s.route("GET "+v+"/teams/{id}/members", "teams:read", s.listTeamMembers)
	s.route("PUT "+v+"/teams/{id}/members/{user_id}", "tickets:write", s.addTeamMember) // admin or that team's lead, checked in the handler
	s.route("DELETE "+v+"/teams/{id}/members/{user_id}", "tickets:write", s.removeTeamMember)

	// Tickets.
	s.route("POST "+v+"/tickets", "tickets:write", s.createTicket)
	s.route("GET "+v+"/tickets", "tickets:read", s.listTickets)
	s.route("GET "+v+"/tickets/stats", "tickets:read", s.ticketStats)
	s.route("GET "+v+"/tickets/{ref}", "tickets:read", s.getTicket)
	s.route("PATCH "+v+"/tickets/{ref}", "tickets:write", s.patchTicket)
	s.route("POST "+v+"/tickets/bulk", "tickets:write", s.bulkTickets)
	s.route("GET "+v+"/replies", "tickets:write", s.listReplies)
	s.route("POST "+v+"/replies", "tickets:write", s.saveReply(true))
	s.route("PATCH "+v+"/replies/{id}", "tickets:write", s.saveReply(false))
	s.route("DELETE "+v+"/replies/{id}", "tickets:write", s.deleteReply)
	s.route("POST "+v+"/tickets/{ref}/merge", "tickets:write", s.mergeTicket)
	s.route("POST "+v+"/tickets/{ref}/transitions", "tickets:write", s.transitionTicket)
	s.route("GET "+v+"/tickets/{ref}/comments", "tickets:read", s.listComments)
	s.route("POST "+v+"/tickets/{ref}/comments", "tickets:write", s.addComment)
	s.route("GET "+v+"/tickets/{ref}/timeline", "tickets:read", s.timeline)
	s.route("POST "+v+"/tickets/{ref}/presence", "tickets:read", s.presenceHeartbeat)
	s.route("DELETE "+v+"/tickets/{ref}/presence", "tickets:read", s.presenceLeave)
	s.route("GET "+v+"/tickets/{ref}/sla", "tickets:read", s.ticketSLA)
	s.route("GET "+v+"/tickets/{ref}/links", "tickets:read", s.listLinks)
	s.route("POST "+v+"/tickets/{ref}/links", "tickets:write", s.addLink)
	s.route("DELETE "+v+"/tickets/{ref}/links", "tickets:write", s.removeLink)

	// Custom field definitions (read: any ticket user; write: admin).
	s.route("GET "+v+"/custom-fields", "tickets:read", s.listCustomFields)
	s.route("POST "+v+"/custom-fields", "admin", s.createCustomField)
	s.route("GET "+v+"/custom-fields/{id}", "tickets:read", s.getCustomField)
	s.route("PATCH "+v+"/custom-fields/{id}", "admin", s.patchCustomField)
	s.route("DELETE "+v+"/custom-fields/{id}", "admin", s.deleteCustomField)

	// Service accounts / agents and their key pairs, plus key-pair login.
	s.route("GET "+v+"/service-accounts", "admin", s.listServiceAccounts)
	s.route("POST "+v+"/service-accounts", "admin", s.createServiceAccount)
	s.route("GET "+v+"/service-accounts/{id}", "admin", s.getServiceAccount)
	s.route("PATCH "+v+"/service-accounts/{id}", "admin", s.patchServiceAccount)
	s.route("GET "+v+"/service-accounts/{id}/keys", "admin", s.listKeys)
	s.route("POST "+v+"/service-accounts/{id}/keys", "admin", s.createKey)
	s.route("DELETE "+v+"/service-accounts/{id}/keys/{key_id}", "admin", s.revokeKey)
	s.route("POST "+v+"/auth/token", "-", s.keyLogin)
	s.route("GET /.well-known/oauth-protected-resource", "-", s.protectedResourceMetadata)
	s.route("GET /.well-known/oauth-protected-resource/mcp", "-", s.protectedResourceMetadata)
	s.route("GET /.well-known/oauth-authorization-server", "-", s.authServerMetadata)
	s.route("GET /oauth/clients/{id}", "-", s.oauthPublic(s.oauthClientInfo))
	s.route("POST /oauth/register", "-", s.oauthPublic(s.oauthRegister))
	s.route("GET /oauth/authorize", "-", s.oauthPublic(s.oauthAuthorize))
	s.route("POST /oauth/token", "-", s.oauthPublic(s.oauthToken))
	s.route("POST /oauth/revoke", "-", s.oauthPublic(s.oauthRevoke))
	s.route("POST "+v+"/oauth/authorize", "", s.oauthApprove)
	s.route("GET "+v+"/assistant", "", s.assistantStatus)
	s.route("POST "+v+"/assistant/chat", "tickets:write", s.assistantChat)
	s.route("GET "+v+"/settings/ai", "admin", s.getAISettings)
	s.route("PUT "+v+"/settings/ai", "admin", s.putAISettings)
	s.route("DELETE "+v+"/settings/ai", "admin", s.deleteAISettings)
	s.route("POST "+v+"/settings/ai/test", "admin", s.testAISettings)
	s.route("GET "+v+"/licence", "admin", s.getLicence)
	s.route("PUT "+v+"/licence", "admin", s.putLicence)
	s.route("DELETE "+v+"/licence", "admin", s.deleteLicence)

	// Agent governance: the pause is free, the rest is licensed. Reading, removing and deciding need
	// no licence, so a lapsed one leaves nothing stuck.
	s.route("GET "+v+"/agents/settings", "admin", s.getAgentSettings)
	s.route("PATCH "+v+"/agents/settings", "admin", s.patchAgentSettings)
	s.route("GET "+v+"/agents", "admin", s.listAgentSubjects)
	s.route("PUT "+v+"/agents/{kind}/{id}/policy", "admin", s.bindAgentPolicy)
	s.route("GET "+v+"/agents/actions", "admin", s.listAgentActions)
	s.route("GET "+v+"/agents/policies", "admin", s.listAgentPolicies)
	s.route("POST "+v+"/agents/policies", "admin", s.gate(licence.AgentGovernance, s.saveAgentPolicy(true)))
	s.route("PUT "+v+"/agents/policies/{id}", "admin", s.gate(licence.AgentGovernance, s.saveAgentPolicy(false)))
	s.route("DELETE "+v+"/agents/policies/{id}", "admin", s.deleteAgentPolicy)
	s.route("GET "+v+"/agents/report", "admin", s.gate(licence.AgentGovernance, s.agentReport))
	s.route("GET "+v+"/agents/activity", "admin", s.gate(licence.AgentGovernance, s.listAgentEvents))
	s.route("GET "+v+"/agents/traces", "admin", s.getAgentTraces)
	s.route("PUT "+v+"/agents/traces", "admin", s.gate(licence.AgentGovernance, s.putAgentTraces))
	s.route("DELETE "+v+"/agents/traces", "admin", s.deleteAgentTraces)
	s.route("POST "+v+"/agents/traces/test", "admin", s.gate(licence.AgentGovernance, s.testAgentTraces))
	s.route("GET "+v+"/action-requests", "", s.listActionRequests)
	s.route("GET "+v+"/action-requests/{id}", "", s.getActionRequest)
	s.route("POST "+v+"/action-requests/{id}/decision", "", s.decideActionRequest)

	// SCIM 2.0 provisioning (token with the scim scope).
	const sc = "/scim/v2"
	s.scimRoute("GET "+sc+"/ServiceProviderConfig", s.scimConfig)
	s.scimRoute("GET "+sc+"/ResourceTypes", s.scimResourceTypes)
	s.scimRoute("GET "+sc+"/Schemas", s.scimSchemas)
	s.scimRoute("GET "+sc+"/Users", s.scimListUsers)
	s.scimRoute("POST "+sc+"/Users", s.scimCreateUser)
	s.scimRoute("GET "+sc+"/Users/{id}", s.scimGetUser)
	s.scimRoute("PUT "+sc+"/Users/{id}", s.scimUpdateUser)
	s.scimRoute("PATCH "+sc+"/Users/{id}", s.scimUpdateUser)
	s.scimRoute("DELETE "+sc+"/Users/{id}", s.scimDeleteUser)
	s.scimRoute("GET "+sc+"/Groups", s.scimListGroups)
	s.scimRoute("POST "+sc+"/Groups", s.scimCreateGroup)
	s.scimRoute("GET "+sc+"/Groups/{id}", s.scimGetGroup)
	s.scimRoute("PUT "+sc+"/Groups/{id}", s.scimUpdateGroup)
	s.scimRoute("PATCH "+sc+"/Groups/{id}", s.scimUpdateGroup)
	s.scimRoute("DELETE "+sc+"/Groups/{id}", s.scimDeleteGroup)

	// Ticket templates.
	s.route("GET "+v+"/templates", "tickets:read", s.listTemplates)
	s.route("POST "+v+"/templates", "admin", s.createTemplate)
	s.route("GET "+v+"/templates/{id}", "tickets:read", s.getTemplate)
	s.route("PATCH "+v+"/templates/{id}", "admin", s.patchTemplate)
	s.route("DELETE "+v+"/templates/{id}", "admin", s.deleteTemplate)
	s.route("GET "+v+"/forms/{slug}", "tickets:read", s.getForm)
	s.route("GET "+v+"/admin/overview", "admin", s.adminOverview)
	s.route("GET "+v+"/admin/monitoring", "admin", s.adminMonitoring)

	// Reports: structured queries, saved views and dashboards (see reports.go).
	s.route("POST "+v+"/reports/run", "reports:read", s.runReportHandler)
	s.route("GET "+v+"/views", "reports:read", s.listShared(viewKind))
	s.route("POST "+v+"/views", "reports:write", s.saveShared(viewKind, true))
	s.route("GET "+v+"/views/{id}", "reports:read", s.getSharedHandler(viewKind))
	s.route("PATCH "+v+"/views/{id}", "reports:write", s.saveShared(viewKind, false))
	s.route("DELETE "+v+"/views/{id}", "reports:write", s.deleteShared(viewKind))
	s.route("GET "+v+"/dashboards", "reports:read", s.listShared(dashKind))
	s.route("POST "+v+"/dashboards", "reports:write", s.saveShared(dashKind, true))
	s.route("GET "+v+"/dashboards/{id}", "reports:read", s.getSharedHandler(dashKind))
	s.route("PATCH "+v+"/dashboards/{id}", "reports:write", s.saveShared(dashKind, false))
	s.route("DELETE "+v+"/dashboards/{id}", "reports:write", s.deleteShared(dashKind))
	s.route("PUT "+v+"/me/home-dashboard", "reports:read", s.setHome)

	// CMDB.
	s.route("POST "+v+"/cis", "cmdb:write", s.createCI)
	s.route("GET "+v+"/cis", "cmdb:read", s.listCIs)
	s.route("POST "+v+"/cis/import", "cmdb:write", s.importCIs)
	s.route("POST "+v+"/tickets/import", "tickets:write", s.importTickets)
	s.route("GET "+v+"/cis/{id}", "cmdb:read", s.getCI)
	s.route("PATCH "+v+"/cis/{id}", "cmdb:write", s.patchCI)
	s.route("DELETE "+v+"/cis/{id}", "cmdb:write", s.deleteCI)
	s.route("GET "+v+"/cis/{id}/graph", "cmdb:read", s.ciGraph)
	s.route("GET "+v+"/cis/{id}/impact", "cmdb:read", s.ciImpact)
	s.route("GET "+v+"/tickets/{ref}/impact", "cmdb:read", s.ticketImpact)
	s.route("POST "+v+"/cis/{id}/relationships", "cmdb:write", s.addRelationship)
	s.route("DELETE "+v+"/relationships/{id}", "cmdb:write", s.removeRelationship)

	// SLA configuration.
	s.route("GET "+v+"/automation/rules", "admin", s.listRules)
	s.route("POST "+v+"/automation/rules", "admin", s.saveRule(true))
	s.route("PATCH "+v+"/automation/rules/{id}", "admin", s.saveRule(false))
	s.route("DELETE "+v+"/automation/rules/{id}", "admin", s.deleteRule)
	s.route("GET "+v+"/automation/runs", "admin", s.listRuleRuns)

	s.route("GET "+v+"/sla/calendars", "sla:read", s.listCalendars)
	s.route("POST "+v+"/sla/calendars", "admin", s.createCalendar)
	s.route("DELETE "+v+"/sla/calendars/{id}", "admin", s.deleteCalendar)
	s.route("GET "+v+"/sla/policies", "sla:read", s.listPolicies)
	s.route("POST "+v+"/sla/policies", "admin", s.createPolicy)
	s.route("PATCH "+v+"/sla/policies/{id}", "admin", s.patchPolicy)
	s.route("DELETE "+v+"/sla/policies/{id}", "admin", s.deletePolicy)

	// Single sign-on: admin configuration, then the public login flow.
	s.route("GET "+v+"/sso/providers", "admin", s.listSSOProviders)
	s.route("POST "+v+"/sso/providers", "admin", s.createSSOProvider)
	s.route("PATCH "+v+"/sso/providers/{id}", "admin", s.patchSSOProvider)
	s.route("DELETE "+v+"/sso/providers/{id}", "admin", s.deleteSSOProvider)
	s.route("GET "+v+"/auth/status", "-", s.authStatus)
	s.route("POST "+v+"/setup", "-", s.setup)
	s.route("POST "+v+"/auth/login", "-", s.passwordLogin)
	s.route("POST "+v+"/me/password", "", s.changeMyPassword)
	s.route("POST "+v+"/users/{id}/password", "admin", s.setUserPassword)
	s.route("GET "+v+"/auth/sso/providers", "-", s.ssoLoginOptions)
	s.route("GET "+v+"/auth/sso/callback", "-", s.ssoCallback)
	s.route("GET "+v+"/auth/sso/{id}/login", "-", s.ssoLogin)
	s.route("POST "+v+"/auth/sso/token", "-", s.ssoToken)
	s.route("GET "+v+"/auth/saml/{id}/metadata", "-", s.samlMetadata)
	s.route("POST "+v+"/auth/saml/{id}/acs", "-", s.samlACS)

	// Governance.
	s.route("GET "+v+"/audit", "admin", s.listAudit)
	s.route("GET "+v+"/audit/export", "admin", s.gate(licence.AuditExport, s.exportAudit))
	s.route("GET "+v+"/audit/streams", "admin", s.listAuditStreams)
	s.route("POST "+v+"/audit/streams", "admin", s.gate(licence.AuditExport, s.saveAuditStream(true)))
	s.route("PATCH "+v+"/audit/streams/{id}", "admin", s.gate(licence.AuditExport, s.saveAuditStream(false)))
	s.route("DELETE "+v+"/audit/streams/{id}", "admin", s.deleteAuditStream)
	s.route("POST "+v+"/audit/streams/{id}/test", "admin", s.gate(licence.AuditExport, s.testAuditStream))
	s.route("GET "+exportPath, "admin", s.exportAll)
	s.route("GET "+v+"/data-exports", "admin", s.listDataExports)
	s.route("POST "+v+"/data-exports", "admin", s.gate(licence.DataExport, s.saveDataExport(true)))
	s.route("PATCH "+v+"/data-exports/{id}", "admin", s.gate(licence.DataExport, s.saveDataExport(false)))
	s.route("DELETE "+v+"/data-exports/{id}", "admin", s.deleteDataExport)
	s.route("POST "+v+"/data-exports/{id}/test", "admin", s.gate(licence.DataExport, s.testDataExport))
	s.route("POST "+v+"/data-exports/{id}/run", "admin", s.gate(licence.DataExport, s.runNow("data_exports", "data_export.run", "data_export")))
	s.route("GET "+v+"/asset-sources", "admin", s.listAssetSources)
	s.route("POST "+v+"/asset-sources", "admin", s.gate(licence.AssetSync, s.saveAssetSource(true)))
	s.route("PATCH "+v+"/asset-sources/{id}", "admin", s.gate(licence.AssetSync, s.saveAssetSource(false)))
	s.route("DELETE "+v+"/asset-sources/{id}", "admin", s.deleteAssetSource)
	s.route("POST "+v+"/asset-sources/{id}/run", "admin", s.gate(licence.AssetSync, s.runNow("asset_sources", "asset_source.run", "asset_source")))
	s.route("GET "+v+"/branding", "-", s.getBranding)
	s.route("PUT "+v+"/branding", "admin", s.gate(licence.Branding, s.putBranding))
	s.route("DELETE "+v+"/branding", "admin", s.deleteBranding)
	s.route("GET "+v+"/workspace", "", s.getWorkspace)
	s.route("GET "+v+"/kb/articles", "kb:read", s.listArticles)
	s.route("POST "+v+"/kb/articles", "kb:write", s.createArticle)
	s.route("GET "+v+"/kb/articles/{ref}", "kb:read", s.getArticle)
	s.route("PATCH "+v+"/kb/articles/{ref}", "kb:write", s.patchArticle)
	s.route("DELETE "+v+"/kb/articles/{ref}", "admin", s.deleteArticle)
	s.route("POST "+v+"/kb/articles/{ref}/publish", "kb:write", s.setArticleStatus("published"))
	s.route("POST "+v+"/kb/articles/{ref}/unpublish", "kb:write", s.setArticleStatus("draft"))
	s.route("POST "+v+"/kb/articles/{ref}/archive", "kb:write", s.setArticleStatus("archived"))
	s.route("GET "+v+"/kb/articles/{ref}/versions", "kb:write", s.articleVersions)
	s.route("GET "+v+"/tickets/{ref}/kb", "kb:read", s.ticketArticles)
	s.route("POST "+v+"/tickets/{ref}/kb", "kb:write", s.linkArticle)
	s.route("DELETE "+v+"/tickets/{ref}/kb/{article_id}", "kb:write", s.unlinkArticle)
	s.route("GET "+v+"/tickets/{ref}/kb/suggest", "kb:read", s.suggestArticles)
	s.route("POST "+v+"/tickets/{ref}/approvals", "tickets:write", s.requestApproval)
	s.route("GET "+v+"/tickets/{ref}/approvals", "tickets:read", s.listTicketApprovals)
	s.route("GET "+v+"/approvals", "tickets:read", s.myApprovals)
	s.route("POST "+v+"/approvals/{id}/decision", "tickets:write", s.decideApproval)
	s.route("DELETE "+v+"/approvals/{id}", "tickets:write", s.cancelApproval)
	s.route("GET "+v+"/roles", "admin", s.gate(licence.CustomRoles, s.listRoles))
	s.route("POST "+v+"/roles", "admin", s.gate(licence.CustomRoles, s.createRole))
	s.route("GET "+v+"/roles/{id}", "admin", s.gate(licence.CustomRoles, s.getRole))
	s.route("PATCH "+v+"/roles/{id}", "admin", s.gate(licence.CustomRoles, s.patchRole))
	s.route("DELETE "+v+"/roles/{id}", "admin", s.gate(licence.CustomRoles, s.deleteRole))
	s.route("POST "+v+"/uploads", "tickets:write", s.stageFile)
	s.route("POST "+v+"/tickets/{ref}/attachments", "tickets:write", s.uploadAttachment)
	s.route("GET "+v+"/tickets/{ref}/attachments", "tickets:read", s.listAttachments)
	s.route("GET "+v+"/attachments/{id}", "tickets:read", s.downloadAttachment)
	s.route("DELETE "+v+"/attachments/{id}", "tickets:write", s.deleteAttachment)
	s.route("POST "+v+"/inbound/email", "inbound", s.inboundEmail)
	s.route("GET "+v+"/notification-channels", "admin", s.listChannels)
	s.route("POST "+v+"/notification-channels", "admin", s.createChannel)
	s.route("PATCH "+v+"/notification-channels/{id}", "admin", s.patchChannel)
	s.route("DELETE "+v+"/notification-channels/{id}", "admin", s.deleteChannel)
	s.route("POST "+v+"/notification-channels/{id}/test", "admin", s.testChannel)
	s.route("GET "+v+"/me/notifications", "", s.getPrefs)
	s.route("PUT "+v+"/me/notifications", "", s.putPrefs)
	s.route("PATCH "+v+"/workspace", "admin", s.patchWorkspace)
	s.route("GET "+v+"/sessions", "", s.listSessions)
	s.route("DELETE "+v+"/sessions", "", s.revokeSessions)
	s.route("POST "+v+"/auth/logout", "", s.logout)
	s.route("POST "+v+"/users/{id}/revoke-tokens", "admin", s.revokeUserTokens)
	s.route("GET "+v+"/webhooks", "admin", s.listWebhooks)
	s.route("POST "+v+"/webhooks", "admin", s.createWebhook)
	s.route("DELETE "+v+"/webhooks/{id}", "admin", s.deleteWebhook)
}

// ---------------------------------------------------------------- helpers

func customFilters(r *http.Request) map[string]string {
	var out map[string]string
	for k, vs := range r.URL.Query() {
		if name, ok := strings.CutPrefix(k, "cf."); ok && len(vs) > 0 {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = vs[0]
		}
	}
	return out
}

func pathUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, httpx.NotFound(name)
	}
	return id, nil
}

func queryUUID(r *http.Request, name string, p *auth.Principal) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	if v == "me" {
		return &p.UserID, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, httpx.BadRequest(name + " must be a UUID")
	}
	return &id, nil
}

func cursorParam(r *http.Request) (*uuid.UUID, int, error) {
	limit, err := httpx.QueryInt(r, "limit", 50, 1, 200)
	if err != nil {
		return nil, 0, err
	}
	c := r.URL.Query().Get("cursor")
	if c == "" {
		return nil, limit, nil
	}
	id, err := uuid.Parse(c)
	if err != nil {
		return nil, 0, httpx.BadRequest("invalid cursor")
	}
	return &id, limit, nil
}

func csv(r *http.Request, name string) []string {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// ifMatch parses a strong or weak ETag holding the integer row version.
func ifMatch(r *http.Request) (int, error) {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "" || h == "*" {
		return 0, nil
	}
	h = strings.Trim(strings.TrimPrefix(h, "W/"), `"`)
	n, err := strconv.Atoi(h)
	if err != nil || n < 1 {
		return 0, httpx.BadRequest("If-Match must be the ticket's ETag (its version number)")
	}
	return n, nil
}

func etag(w http.ResponseWriter, version int) {
	w.Header().Set("ETag", `"`+strconv.Itoa(version)+`"`)
}

// ---------------------------------------------------------------- tickets

func (s *Server) createTicket(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in ticket.CreateInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	t, err := s.tickets.Create(r.Context(), p, in)
	if err != nil {
		return err
	}
	etag(w, t.Version)
	w.Header().Set("Location", "/api/v1/tickets/"+t.ID.String())
	httpx.WriteJSON(w, 201, t)
	return nil
}

func (s *Server) getTicket(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	etag(w, t.Version)
	httpx.WriteJSON(w, 200, t)
	return nil
}

func (s *Server) listTickets(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	f := ticket.ListFilter{Kinds: csv(r, "kind"), Statuses: csv(r, "status"), Q: r.URL.Query().Get("q"),
		OpenOnly: r.URL.Query().Get("open") == "true", Unassigned: r.URL.Query().Get("unassigned") == "true",
		Cursor: cursor, Limit: limit}
	for _, k := range f.Kinds {
		if !ticket.ValidKind(k) {
			return httpx.BadRequest("unknown kind: " + k)
		}
	}
	for _, pr := range csv(r, "priority") {
		n, err := strconv.Atoi(pr)
		if err != nil || n < 1 || n > 4 {
			return httpx.BadRequest("priority must be 1-4")
		}
		f.Priorities = append(f.Priorities, n)
	}
	f.CustomRaw = customFilters(r) // ?cf.cost_center=CC-42
	if f.AssigneeID, err = queryUUID(r, "assignee_id", p); err != nil {
		return err
	}
	if f.RequesterID, err = queryUUID(r, "requester_id", p); err != nil {
		return err
	}
	if f.TeamID, err = queryUUID(r, "team_id", p); err != nil {
		return err
	}
	if f.CIID, err = queryUUID(r, "ci_id", p); err != nil {
		return err
	}
	page, err := s.tickets.List(r.Context(), p, f)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) patchTicket(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in ticket.PatchInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	v, err := ifMatch(r)
	if err != nil {
		return err
	}
	t, err := s.tickets.Update(r.Context(), p, r.PathValue("ref"), in, v)
	if err != nil {
		return err
	}
	etag(w, t.Version)
	httpx.WriteJSON(w, 200, t)
	return nil
}

func (s *Server) transitionTicket(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in ticket.TransitionInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	v, err := ifMatch(r)
	if err != nil {
		return err
	}
	t, err := s.tickets.Transition(r.Context(), p, r.PathValue("ref"), in, v)
	if err != nil {
		return err
	}
	etag(w, t.Version)
	httpx.WriteJSON(w, 200, t)
	return nil
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	page, err := s.tickets.Comments(r.Context(), p, r.PathValue("ref"), cursor, limit)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
		// Files already uploaded to this ticket, to show with the comment.
		AttachmentIDs []uuid.UUID `json:"attachment_ids"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	c, err := s.tickets.AddComment(r.Context(), p, r.PathValue("ref"), in.Body, in.Internal, in.AttachmentIDs)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, c)
	return nil
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	page, err := s.tickets.Timeline(r.Context(), p, r.PathValue("ref"), cursor, limit)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) ticketSLA(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	timers, err := s.tickets.SLA(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": timers})
	return nil
}

type linkBody struct {
	Ticket string `json:"ticket"`
	Type   string `json:"type"`
}

func (s *Server) mergeTicket(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Into string `json:"into"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Into == "" {
		return httpx.Invalid(map[string]string{"into": "required"})
	}
	t, err := s.tickets.Merge(r.Context(), p, r.PathValue("ref"), in.Into)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, t)
	return nil
}

func (s *Server) listLinks(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	links, err := s.tickets.Links(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": links})
	return nil
}

func (s *Server) addLink(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in linkBody
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Type == "" {
		in.Type = "related"
	}
	if err := s.tickets.AddLink(r.Context(), p, r.PathValue("ref"), in.Ticket, in.Type); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) removeLink(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in linkBody
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Type == "" {
		in.Type = "related"
	}
	if err := s.tickets.RemoveLink(r.Context(), p, r.PathValue("ref"), in.Ticket, in.Type); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// statsTTL bounds how stale the dashboard counters can be. The aggregate is
// O(open tickets), so it is computed at most once per TTL per workspace (and
// concurrent callers share the in-flight computation) instead of per request.
const statsTTL = 5 * time.Second

type statRow struct {
	Kind     string `json:"kind"`
	Priority int    `json:"priority"`
	Status   string `json:"status"`
	Count    int64  `json:"count"`
}

func (s *Server) ticketStats(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	compute := func() ([]byte, error) {
		args := []any{p.WorkspaceID}
		extra := ""
		if p.IsRequester() {
			args = append(args, p.UserID)
			extra = " AND (requester_id = $2 OR submitted_by = $2)"
		} else if ticket.Restricted(p) {
			args = append(args, p.UserID)
			extra = " AND " + ticket.VisibleCond("tickets", "$2")
		}
		rows, err := s.pool.Query(r.Context(), `
			SELECT kind, priority, status, count(*) FROM tickets
			WHERE workspace_id = $1 AND status NOT IN ('closed','cancelled')`+extra+`
			GROUP BY kind, priority, status ORDER BY kind, priority, status`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []statRow{}
		for rows.Next() {
			var x statRow
			if err := rows.Scan(&x.Kind, &x.Priority, &x.Status, &x.Count); err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"open": out, "as_of": time.Now().UTC()})
	}
	var body []byte
	var err error
	if p.IsRequester() || ticket.Restricted(p) { // per-user: cheap, not worth caching
		body, err = compute()
	} else {
		body, err = s.stats.get(p.WorkspaceID.String(), statsTTL, compute)
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(body, '\n'))
	return nil
}

// ------------------------------------------------------------------- CMDB

func (s *Server) createCI(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in cmdb.CreateInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	c, err := s.cmdb.Create(r.Context(), p, in)
	if err != nil {
		return err
	}
	etag(w, c.Version)
	httpx.WriteJSON(w, 201, c)
	return nil
}

func (s *Server) getCI(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	c, err := s.cmdb.Get(r.Context(), p, id)
	if err != nil {
		return err
	}
	etag(w, c.Version)
	httpx.WriteJSON(w, 200, c)
	return nil
}

func (s *Server) listCIs(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	f := cmdb.ListFilter{Class: q.Get("class"), Status: q.Get("status"), Q: q.Get("q"), Cursor: cursor, Limit: limit, CustomRaw: customFilters(r)}
	if a := q.Get("attr"); a != "" { // e.g. attr={"env":"prod"}
		if !json.Valid([]byte(a)) {
			return httpx.BadRequest("attr must be a JSON object")
		}
		f.Attr = json.RawMessage(a)
	}
	page, err := s.cmdb.List(r.Context(), p, f)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func (s *Server) patchCI(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in cmdb.PatchInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	v, err := ifMatch(r)
	if err != nil {
		return err
	}
	c, err := s.cmdb.Update(r.Context(), p, id, in, v)
	if err != nil {
		return err
	}
	etag(w, c.Version)
	httpx.WriteJSON(w, 200, c)
	return nil
}

func (s *Server) deleteCI(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if err := s.cmdb.Delete(r.Context(), p, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) ciGraph(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	dir := r.URL.Query().Get("direction")
	if dir == "" {
		dir = "upstream"
	}
	if dir != "upstream" && dir != "downstream" {
		return httpx.BadRequest("direction must be upstream or downstream")
	}
	depth, err := httpx.QueryInt(r, "depth", 3, 1, 10)
	if err != nil {
		return err
	}
	g, err := s.cmdb.Impact(r.Context(), p, id, dir, depth)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, g)
	return nil
}

func (s *Server) addRelationship(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		ToCI uuid.UUID `json:"to_ci"`
		Type string    `json:"type"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	rel, err := s.cmdb.AddRelationship(r.Context(), p, id, in.ToCI, in.Type)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, rel)
	return nil
}

func (s *Server) removeRelationship(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if err := s.cmdb.RemoveRelationship(r.Context(), p, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// ------------------------------------------------------------------ audit

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	cursor, limit, err := cursorParam(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	f := audit.Filter{Action: q.Get("action"), EntityType: q.Get("entity_type"), Cursor: cursor, Limit: limit}
	if f.EntityID, err = queryUUID(r, "entity_id", p); err != nil {
		return err
	}
	if f.ActorID, err = queryUUID(r, "actor_id", p); err != nil {
		return err
	}
	if f.Since, err = queryTime(r, "since"); err != nil {
		return err
	}
	if f.Until, err = queryTime(r, "until"); err != nil {
		return err
	}
	page, err := audit.List(r.Context(), s.pool, p.WorkspaceID, f)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page)
	return nil
}

func queryTime(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, httpx.BadRequest(name + " must be an RFC 3339 timestamp")
	}
	return &t, nil
}
