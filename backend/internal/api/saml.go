package api

import (
	"net/http"

	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/sso"
)

// samlMetadata serves this service provider's metadata for the IdP administrator.
func (s *Server) samlMetadata(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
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
	b, err := s.sso.SAMLMetadataXML(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = w.Write(b)
	return nil
}

// samlACS is the assertion consumer service: the IdP POSTs the signed response here.
func (s *Server) samlACS(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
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
	var cookie string
	if c, err := r.Cookie(sso.StateCookie); err == nil {
		cookie = c.Value
	}
	http.SetCookie(w, s.stateCookie("", -1))
	w.Header().Set("Cache-Control", "no-store")
	res, err := s.sso.SAMLCallback(r.Context(), id, r, cookie, s.clientIP(r), httpx.RequestID(r.Context()))
	return s.finishLogin(w, r, res, err)
}
