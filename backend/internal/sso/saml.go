package sso

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vizentro-labs/provost/internal/httpx"
)

// SAML 2.0 Web Browser SSO, SP-initiated only (IdP-initiated responses are
// refused: they cannot be bound to a request we issued, which is what blocks
// replay and login CSRF). Responses/assertions must carry a valid XML signature
// from the certificate in the IdP metadata; verification, audience,
// destination, time-window and InResponseTo checks are done by crewjam/saml.

func (s *Service) samlBase(id uuid.UUID) string {
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/api/v1/auth/saml/" + id.String()
}

// ParseIdPMetadata validates IdP metadata XML and returns the descriptor.
func ParseIdPMetadata(xml []byte) (*saml.EntityDescriptor, error) {
	ed, err := samlsp.ParseMetadata(xml)
	if err != nil {
		return nil, fmt.Errorf("not valid SAML metadata: %w", err)
	}
	if len(ed.IDPSSODescriptors) == 0 {
		return nil, errors.New("metadata has no IDPSSODescriptor")
	}
	idp := ed.IDPSSODescriptors[0]
	hasSigning := false
	for _, k := range idp.KeyDescriptors {
		if k.Use == "" || k.Use == "signing" {
			hasSigning = true
		}
	}
	if !hasSigning {
		return nil, errors.New("metadata has no signing certificate")
	}
	redirect := false
	for _, ss := range idp.SingleSignOnServices {
		if ss.Binding == saml.HTTPRedirectBinding {
			redirect = true
		}
	}
	if !redirect {
		return nil, errors.New("the IdP must offer a SingleSignOnService with the HTTP-Redirect binding")
	}
	return ed, nil
}

// FetchIdPMetadata downloads metadata through the SSRF-safe client.
func (s *Service) FetchIdPMetadata(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(s.cfg.AllowInsecure && u.Scheme == "http")) {
		return nil, errors.New("metadata_url must be an https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("metadata endpoint returned %d", res.StatusCode)
	}
	buf := make([]byte, 0, 64<<10)
	tmp := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if len(buf) > 1<<20 {
			return nil, errors.New("metadata is larger than 1 MiB")
		}
		if err != nil {
			break
		}
	}
	return buf, nil
}

func (s *Service) serviceProvider(p *Provider) (*saml.ServiceProvider, error) {
	ed, err := ParseIdPMetadata([]byte(p.SAMLMetadata))
	if err != nil {
		return nil, err
	}
	base := s.samlBase(p.ID)
	meta, _ := url.Parse(base + "/metadata")
	acs, _ := url.Parse(base + "/acs")
	return &saml.ServiceProvider{
		EntityID: meta.String(), MetadataURL: *meta, AcsURL: *acs, IDPMetadata: ed,
		AuthnNameIDFormat: saml.UnspecifiedNameIDFormat, AllowIDPInitiated: false,
	}, nil
}

// SAMLMetadataXML returns this SP's metadata, to hand to the IdP admin.
func (s *Service) SAMLMetadataXML(ctx context.Context, providerID uuid.UUID) ([]byte, error) {
	var p Provider
	if err := p.Scan(s.pool.QueryRow(ctx, `SELECT `+ProviderCols+` FROM sso_providers WHERE id=$1 AND active AND type='saml'`, providerID)); err != nil {
		if err == pgx.ErrNoRows {
			return nil, httpx.NotFound("sso provider")
		}
		return nil, err
	}
	sp, err := s.serviceProvider(&p)
	if err != nil {
		return nil, err
	}
	return xmlMarshal(sp.Metadata())
}

func (s *Service) startSAML(ctx context.Context, p *Provider, returnTo string) (string, string, error) {
	sp, err := s.serviceProvider(p)
	if err != nil {
		return "", "", httpx.NewError(502, "idp_misconfigured", "the SAML provider is misconfigured")
	}
	loc := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	if loc == "" {
		return "", "", httpx.NewError(502, "idp_misconfigured", "the SAML provider has no redirect endpoint")
	}
	authnReq, err := sp.MakeAuthenticationRequest(loc, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", "", err
	}
	state := randomString(32)
	if _, err := s.pool.Exec(ctx, `INSERT INTO sso_states (state_hash, provider_id, nonce, verifier, return_to, expires_at)
		VALUES ($1,$2,$3,'',$4, now() + $5::interval)`, hash(state), p.ID, authnReq.ID, returnTo, fmt.Sprintf("%d seconds", int(stateTTL.Seconds()))); err != nil {
		return "", "", err
	}
	u, err := authnReq.Redirect(state, sp)
	if err != nil {
		return "", "", err
	}
	return u.String(), state, nil
}

var samlEmailAttrs = []string{"email", "mail", "emailaddress",
	"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "urn:oid:0.9.2342.19200300.100.1.3",
	"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/upn"}
var samlNameAttrs = []string{"displayName", "name", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name",
	"http://schemas.microsoft.com/identity/claims/displayname", "urn:oid:2.16.840.1.113730.3.1.241"}

func attrValues(a *saml.Assertion) map[string][]string {
	out := map[string][]string{}
	for _, st := range a.AttributeStatements {
		for _, at := range st.Attributes {
			for _, v := range at.Values {
				if v.Value != "" {
					out[at.Name] = append(out[at.Name], v.Value)
					if at.FriendlyName != "" {
						out[at.FriendlyName] = append(out[at.FriendlyName], v.Value)
					}
				}
			}
		}
	}
	return out
}

func firstAttr(attrs map[string][]string, names ...string) string {
	for _, n := range names {
		if n == "" {
			continue
		}
		for k, v := range attrs {
			if strings.EqualFold(k, n) && len(v) > 0 {
				return v[0]
			}
		}
	}
	return ""
}

// SAMLCallback consumes the POSTed SAMLResponse at the ACS URL.
func (s *Service) SAMLCallback(ctx context.Context, providerID uuid.UUID, r *http.Request, cookie, ip, requestID string) (*Result, error) {
	if err := r.ParseForm(); err != nil {
		return nil, denied("malformed response", err)
	}
	state := r.PostForm.Get("RelayState")
	if state == "" || cookie == "" || !constantEq(state, cookie) {
		return nil, denied("login session expired or was not started in this browser", errors.New("relay state / cookie mismatch"))
	}
	var pid uuid.UUID
	var reqID, returnTo string
	err := s.pool.QueryRow(ctx, `DELETE FROM sso_states WHERE state_hash=$1 AND expires_at > now() RETURNING provider_id, nonce, return_to`, hash(state)).
		Scan(&pid, &reqID, &returnTo)
	if err == pgx.ErrNoRows || (err == nil && pid != providerID) {
		return nil, denied("login session expired; please try again", errors.New("unknown, reused or mismatched state"))
	}
	if err != nil {
		return nil, err
	}
	var p Provider
	if err := p.Scan(s.pool.QueryRow(ctx, `SELECT `+ProviderCols+` FROM sso_providers WHERE id=$1 AND active AND type='saml'`, pid)); err != nil {
		return nil, denied("this sign-in method is no longer available", err)
	}
	sp, err := s.serviceProvider(&p)
	if err != nil {
		return nil, denied("the SAML provider is misconfigured", err)
	}
	a, err := sp.ParseResponse(r, []string{reqID})
	if err != nil {
		var ire *saml.InvalidResponseError
		if errors.As(err, &ire) {
			err = ire.PrivateErr
		}
		return nil, denied("the identity provider's response was rejected", err)
	}
	attrs := attrValues(a)
	nameID := ""
	if a.Subject != nil && a.Subject.NameID != nil {
		nameID = strings.TrimSpace(a.Subject.NameID.Value)
	}
	m := p.AttrMappings
	email := strings.ToLower(firstAttr(attrs, append([]string{m["email"]}, samlEmailAttrs...)...))
	if email == "" && strings.Contains(nameID, "@") {
		email = strings.ToLower(nameID)
	}
	subject := firstAttr(attrs, m["subject"])
	if subject == "" {
		subject = nameID
	}
	if subject == "" {
		return nil, denied("the assertion has no subject", errors.New("empty NameID"))
	}
	name := firstAttr(attrs, append([]string{m["name"]}, samlNameAttrs...)...)
	claimsMap := map[string]any{}
	for k, v := range attrs {
		vs := make([]any, len(v))
		for i := range v {
			vs[i] = v[i]
		}
		claimsMap[k] = vs
	}
	// The assertion is signed by the IdP we pinned the certificate of, so its
	// email is as trustworthy as that IdP; the domain allowlist still applies.
	return s.complete(ctx, &p, Identity{Subject: subject, Email: strings.TrimSpace(email), Name: name, EmailVerified: true, Claims: claimsMap}, returnTo, ip, requestID)
}
