package api

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/sso"
)

var (
	tenantRe = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}|[a-zA-Z0-9][a-zA-Z0-9.-]{0,251}\.[a-zA-Z]{2,})$`)
	hostRe   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)
)

type ssoInput struct {
	Name           *string            `json:"name"`
	Type           string             `json:"type"`
	Issuer         *string            `json:"issuer"`    // generic OIDC / custom Okta auth server
	TenantID       *string            `json:"tenant_id"` // Azure
	Domain         *string            `json:"domain"`    // Okta org domain, e.g. acme.okta.com
	ClientID       *string            `json:"client_id"`
	ClientSecret   *string            `json:"client_secret"`
	Scopes         *[]string          `json:"scopes"`
	AllowedDomains *[]string          `json:"allowed_domains"`
	AutoProvision  *bool              `json:"auto_provision"`
	DefaultRole    *string            `json:"default_role"`
	GroupClaim     *string            `json:"group_claim"`
	RoleMappings   *map[string]string `json:"role_mappings"`
	SyncRole       *bool              `json:"sync_role"`
	Active         *bool              `json:"active"`
	MetadataURL    *string            `json:"metadata_url"` // SAML: IdP metadata location
	MetadataXML    *string            `json:"metadata_xml"` // SAML: or the XML itself
	AttrMappings   *map[string]string `json:"attribute_mappings"`
}

func (s *Server) requireSSO() error {
	if !s.sso.Enabled() {
		return httpx.NewError(501, "sso_not_configured", "SSO needs PROVOST_PUBLIC_URL and PROVOST_SECRET_KEY to be set on the server")
	}
	return nil
}

func (s *Server) listSSOProviders(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+sso.ProviderCols+` FROM sso_providers WHERE workspace_id=$1 ORDER BY name`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []sso.Provider{}
	for rows.Next() {
		var x sso.Provider
		if err := x.Scan(rows); err != nil {
			return err
		}
		out = append(out, x)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out, "callback_url": strings.TrimRight(s.cfg.PublicURL, "/") + sso.CallbackPath,
		"saml_metadata_url_template": strings.TrimRight(s.cfg.PublicURL, "/") + "/api/v1/auth/saml/{id}/metadata"})
	return rows.Err()
}

func (s *Server) createSSOProvider(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.saveSSOProvider(w, r, p, nil)
}

func (s *Server) patchSSOProvider(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	return s.saveSSOProvider(w, r, p, &id)
}

// saveSSOProvider creates (id == nil) or edits a provider. Presets turn
// tenant_id / domain into the right issuer and sensible claim defaults.
func (s *Server) saveSSOProvider(w http.ResponseWriter, r *http.Request, p *auth.Principal, id *uuid.UUID) error {
	if err := s.requireSSO(); err != nil {
		return err
	}
	var in ssoInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var cur sso.Provider
	creating := id == nil
	f := map[string]string{}
	if creating {
		if err := s.requireMultiSSO(r.Context(), p.WorkspaceID); err != nil {
			return err
		}
	}
	if creating {
		cur = sso.Provider{ID: uuid.Must(uuid.NewV7()), Type: in.Type, AutoProvision: true, DefaultRole: "requester", Active: true,
			Scopes: []string{"openid", "profile", "email"}, AllowedDomains: []string{}, RoleMappings: map[string]string{}, AttrMappings: map[string]string{}}
		if !slices.Contains([]string{"azure", "okta", "google", "oidc", "saml"}, in.Type) {
			f["type"] = "must be azure, okta, google, oidc or saml (immutable once created)"
		}
	} else if in.Type != "" {
		f["type"] = "cannot be changed"
	}
	var secretEnc []byte
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if !creating {
			if err := cur.Scan(tx.QueryRow(r.Context(), `SELECT `+sso.ProviderCols+` FROM sso_providers WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, *id)); err != nil {
				if err == pgx.ErrNoRows {
					return httpx.NotFound("sso provider")
				}
				return err
			}
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
		}
		if n := len(cur.Name); n == 0 || n > 100 {
			f["name"] = "required, at most 100 characters"
		}
		if in.ClientID != nil {
			cur.ClientID = strings.TrimSpace(*in.ClientID)
		}
		isSAML := cur.Type == "saml"
		if !isSAML && (cur.ClientID == "" || len(cur.ClientID) > 300) {
			f["client_id"] = "required"
		}
		if !isSAML && creating && (in.ClientSecret == nil || *in.ClientSecret == "") {
			f["client_secret"] = "required"
		}
		if in.ClientSecret != nil && (len(*in.ClientSecret) == 0 || len(*in.ClientSecret) > 2000) {
			f["client_secret"] = "must be 1-2000 characters"
		}
		// Presets.
		issuer := cur.Issuer
		switch cur.Type {
		case "azure":
			if in.TenantID != nil {
				t := strings.TrimSpace(*in.TenantID)
				if !tenantRe.MatchString(t) || slices.Contains([]string{"common", "organizations", "consumers"}, strings.ToLower(t)) {
					f["tenant_id"] = "must be your directory (tenant) GUID or domain; multi-tenant endpoints (common, organizations, consumers) are not allowed"
				}
				issuer = "https://login.microsoftonline.com/" + t + "/v2.0"
			} else if creating {
				f["tenant_id"] = "required for Azure"
			}
			if creating && in.GroupClaim == nil {
				cur.GroupClaim = "groups"
			}
		case "okta":
			if in.Domain != nil {
				d := strings.TrimSpace(*in.Domain)
				if !hostRe.MatchString(d) || strings.Contains(d, "/") {
					f["domain"] = "must be a bare host such as acme.okta.com"
				}
				issuer = "https://" + d
			} else if in.Issuer != nil { // custom authorization server, e.g. https://acme.okta.com/oauth2/default
				issuer = strings.TrimRight(strings.TrimSpace(*in.Issuer), "/")
			} else if creating {
				f["domain"] = "required for Okta (or provide issuer for a custom authorization server)"
			}
			if creating {
				if in.Scopes == nil {
					cur.Scopes = []string{"openid", "profile", "email", "groups"}
				}
				if in.GroupClaim == nil {
					cur.GroupClaim = "groups"
				}
			}
		case "google":
			issuer = "https://accounts.google.com"
		case "saml":
			var xmlText string
			switch {
			case in.MetadataXML != nil:
				xmlText = *in.MetadataXML
			case in.MetadataURL != nil:
				b, err := s.sso.FetchIdPMetadata(r.Context(), *in.MetadataURL)
				if err != nil {
					f["metadata_url"] = "could not fetch metadata: " + shorten(err.Error())
				}
				xmlText = string(b)
			case creating:
				f["metadata_url"] = "provide metadata_url or metadata_xml from your identity provider"
			}
			if xmlText != "" && f["metadata_url"] == "" {
				ed, err := sso.ParseIdPMetadata([]byte(xmlText))
				if err != nil {
					f["metadata_xml"] = shorten(err.Error())
				} else {
					cur.SAMLMetadata, issuer = xmlText, ed.EntityID
				}
			}
			if in.AttrMappings != nil {
				cur.AttrMappings = map[string]string{}
				for k, v := range *in.AttrMappings {
					if !slices.Contains([]string{"email", "name", "subject"}, k) || v == "" || len(v) > 300 {
						f["attribute_mappings"] = "keys may be email, name, subject; values are SAML attribute names"
					}
					cur.AttrMappings[k] = v
				}
			}
			cur.Scopes = []string{"openid"} // unused for SAML; keeps the shared validation happy
		case "oidc":
			if in.Issuer != nil {
				issuer = strings.TrimRight(strings.TrimSpace(*in.Issuer), "/")
			} else if creating {
				f["issuer"] = "required"
			}
		}
		if in.Scopes != nil {
			cur.Scopes = *in.Scopes
		}
		if !slices.Contains(cur.Scopes, "openid") || len(cur.Scopes) > 20 {
			f["scopes"] = "must include openid (at most 20 scopes)"
		}
		if in.AllowedDomains != nil {
			cur.AllowedDomains = []string{}
			for _, d := range *in.AllowedDomains {
				d = strings.ToLower(strings.TrimSpace(d))
				if !hostRe.MatchString(d) || !strings.Contains(d, ".") {
					f["allowed_domains"] = "must be email domains such as example.com"
				}
				cur.AllowedDomains = append(cur.AllowedDomains, d)
			}
		}
		if cur.Type == "google" && len(cur.AllowedDomains) == 0 {
			f["allowed_domains"] = "required for Google: otherwise any Google account could sign in"
		}
		if in.AutoProvision != nil {
			cur.AutoProvision = *in.AutoProvision
		}
		if in.DefaultRole != nil {
			cur.DefaultRole = *in.DefaultRole
		}
		if cur.DefaultRole != "requester" && cur.DefaultRole != "agent" {
			f["default_role"] = "must be requester or agent (admins come only from role_mappings)"
		}
		if in.GroupClaim != nil {
			cur.GroupClaim = strings.TrimSpace(*in.GroupClaim)
		}
		if in.RoleMappings != nil {
			cur.RoleMappings = *in.RoleMappings
		}
		if cur.RoleMappings == nil {
			cur.RoleMappings = map[string]string{}
		}
		for g, role := range cur.RoleMappings {
			if g == "" || len(g) > 300 || !slices.Contains([]string{"admin", "agent", "requester"}, role) {
				f["role_mappings"] = "maps a group or role value to admin, agent or requester"
			}
		}
		if len(cur.RoleMappings) > 0 && cur.GroupClaim == "" {
			f["group_claim"] = "required when role_mappings are set"
		}
		if in.SyncRole != nil {
			cur.SyncRole = *in.SyncRole
		}
		if in.Active != nil {
			cur.Active = *in.Active
		}
		if !creating && !isSAML && in.ClientSecret == nil && issuer != cur.Issuer && !sameHost(issuer, cur.Issuer) {
			f["client_secret"] = "enter it again: the identity provider's address changed"
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if issuer != cur.Issuer && cur.Type != "saml" {
			if _, err := s.sso.Discover(r.Context(), issuer); err != nil {
				return httpx.Invalid(map[string]string{"issuer": "OIDC discovery failed for " + issuer + ": " + shorten(err.Error())})
			}
			cur.Issuer = issuer
		} else if cur.Type == "saml" && issuer != "" {
			cur.Issuer = issuer
		}
		if in.ClientSecret != nil && cur.Type != "saml" {
			secretEnc = s.sso.SealSecret(cur.ID, *in.ClientSecret)
		}
		if creating {
			if secretEnc == nil {
				secretEnc = []byte{} // SAML has no client secret
			}
			mp := cur.RoleMappings
			if err := cur.Scan(tx.QueryRow(r.Context(), `
				INSERT INTO sso_providers (id, workspace_id, name, type, issuer, client_id, client_secret_enc, scopes, allowed_domains,
					auto_provision, default_role, group_claim, role_mappings, sync_role, active, saml_metadata, attr_mappings)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING `+sso.ProviderCols,
				cur.ID, p.WorkspaceID, cur.Name, cur.Type, cur.Issuer, cur.ClientID, secretEnc, cur.Scopes, cur.AllowedDomains,
				cur.AutoProvision, cur.DefaultRole, cur.GroupClaim, mp, cur.SyncRole, cur.Active, cur.SAMLMetadata, cur.AttrMappings)); err != nil {
				return err
			}
		} else {
			if err := cur.Scan(tx.QueryRow(r.Context(), `
				UPDATE sso_providers SET name=$3, issuer=$4, client_id=$5, client_secret_enc = COALESCE($6, client_secret_enc), scopes=$7,
					allowed_domains=$8, auto_provision=$9, default_role=$10, group_claim=$11, role_mappings=$12, sync_role=$13,
					active=$14, saml_metadata=$15, attr_mappings=$16, updated_at=now()
				WHERE workspace_id=$1 AND id=$2 RETURNING `+sso.ProviderCols,
				p.WorkspaceID, cur.ID, cur.Name, cur.Issuer, cur.ClientID, secretEnc, cur.Scopes, cur.AllowedDomains,
				cur.AutoProvision, cur.DefaultRole, cur.GroupClaim, cur.RoleMappings, cur.SyncRole, cur.Active, cur.SAMLMetadata, cur.AttrMappings)); err != nil {
				return err
			}
		}
		act := "sso_provider.updated"
		if creating {
			act = "sso_provider.created"
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: act, EntityType: "sso_provider", EntityID: &cur.ID,
			Data: map[string]any{"name": cur.Name, "type": cur.Type, "issuer": cur.Issuer, "active": cur.Active, "secret_changed": in.ClientSecret != nil}})
	})
	if err != nil {
		return err
	}
	s.sso.Forget(cur.ID)
	status := 200
	if creating {
		status = 201
	}
	httpx.WriteJSON(w, status, cur)
	return nil
}

func shorten(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

func (s *Server) deleteSSOProvider(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if id, err := pathUUID(r, "id"); err == nil {
		s.sso.Forget(id)
	}
	return s.deleteByID(w, r, p, "sso_providers", "sso_provider.deleted", "sso_provider")
}

// ----------------------------------------------------------- public endpoints

func (s *Server) ssoThrottle(w http.ResponseWriter, r *http.Request) bool {
	ok, retry := s.ssoRate.Allow(uuid.NewSHA1(uuid.NameSpaceURL, []byte(s.clientIP(r))))
	if !ok {
		w.Header().Set("Retry-After", retry)
		httpx.WriteError(w, r, httpx.NewError(429, "rate_limited", "too many sign-in attempts"))
	}
	return ok
}

// ssoLoginOptions lists a workspace's sign-in buttons: GET ...?workspace=<slug>.
func (s *Server) ssoLoginOptions(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	rows, err := s.pool.Query(r.Context(), `SELECT p.id, p.name, p.type FROM sso_providers p JOIN workspaces w ON w.id = p.workspace_id
		WHERE w.slug = $1 AND p.active ORDER BY p.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		return err
	}
	defer rows.Close()
	type opt struct {
		ID       uuid.UUID `json:"id"`
		Name     string    `json:"name"`
		Type     string    `json:"type"`
		LoginURL string    `json:"login_url"`
	}
	out := []opt{}
	for rows.Next() {
		var o opt
		if err := rows.Scan(&o.ID, &o.Name, &o.Type); err != nil {
			return err
		}
		o.LoginURL = "/api/v1/auth/sso/" + o.ID.String() + "/login"
		out = append(out, o)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) cookieSecure() bool { return strings.HasPrefix(s.cfg.PublicURL, "https://") }

// stateCookie binds a login attempt to the browser that started it. SAML's
// response arrives as a cross-site POST, which SameSite=Lax cookies are not
// sent on, so behind HTTPS (the only supported production setup) it is None+Secure.
func (s *Server) stateCookie(value string, maxAge int) *http.Cookie {
	c := &http.Cookie{Name: sso.StateCookie, Value: value, Path: "/api/v1/auth", MaxAge: maxAge, HttpOnly: true, Secure: s.cookieSecure(), SameSite: http.SameSiteLaxMode}
	if s.cookieSecure() {
		c.SameSite = http.SameSiteNoneMode
	}
	return c
}

func (s *Server) ssoLogin(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	if err := s.requireSSO(); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	authURL, state, err := s.sso.Start(r.Context(), id, r.URL.Query().Get("return_to"))
	if err != nil {
		return err
	}
	http.SetCookie(w, s.stateCookie(state, 600))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authURL, http.StatusFound)
	return nil
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	if err := s.requireSSO(); err != nil {
		return err
	}
	var cookie string
	if c, err := r.Cookie(sso.StateCookie); err == nil {
		cookie = c.Value
	}
	http.SetCookie(w, s.stateCookie("", -1))
	w.Header().Set("Cache-Control", "no-store")
	res, err := s.sso.Callback(r.Context(), r.URL.Query(), cookie, s.clientIP(r), httpx.RequestID(r.Context()))
	return s.finishLogin(w, r, res, err)
}

// finishLogin turns a completed (or failed) login into the HTTP response.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, res *sso.Result, err error) error {
	if err != nil {
		var le *sso.ErrLogin
		if errors.As(err, &le) {
			s.log.Warn("sso login denied", "reason", le.Cause, "ip", s.clientIP(r))
			return httpx.NewError(403, "sso_denied", le.Public)
		}
		return err
	}
	if res.ReturnTo == "" { // no front end: hand back a token directly (CLI / development)
		tok, exp, err := s.sso.ExchangeCode(r.Context(), res.Code, s.clientIP(r))
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, 200, map[string]any{"token": tok, "expires_at": exp})
		return nil
	}
	u, err := url.Parse(res.ReturnTo)
	if err != nil {
		return httpx.BadRequest("invalid return_to")
	}
	q := u.Query()
	q.Set("code", res.Code)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
	return nil
}

// ssoToken exchanges the one-time code from the redirect for a session token.
func (s *Server) ssoToken(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	tok, exp, err := s.sso.ExchangeCode(r.Context(), in.Code, s.clientIP(r))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 200, map[string]any{"token": tok, "expires_at": exp})
	return nil
}
