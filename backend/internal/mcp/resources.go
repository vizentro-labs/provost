package mcp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
)

// Resources are read-only views addressed by URI. They reuse the REST routes exactly like tools,
// so visibility and scopes are those of the caller.
type resourceKind struct {
	Scheme, Title, Description, Path, Scope string
}

var resourceKinds = []resourceKind{
	{"ticket", "Ticket", "A ticket by number or id: provost://ticket/INC-000123", "/api/v1/tickets/", "tickets:read"},
	{"ci", "Configuration item", "A CMDB item by id: provost://ci/<uuid>", "/api/v1/cis/", "cmdb:read"},
	{"kb", "Knowledge article", "A published article by slug: provost://kb/reset-your-vpn-password", "/api/v1/kb/articles/", "kb:read"},
}

func resourceTemplates(id *Identity) []map[string]any {
	out := []map[string]any{}
	for _, k := range resourceKinds {
		if id.has(k.Scope) {
			out = append(out, map[string]any{"uriTemplate": "provost://" + k.Scheme + "/{id}", "name": k.Scheme, "title": k.Title,
				"description": k.Description, "mimeType": "application/json"})
		}
	}
	return out
}

func (s *Server) readResource(r *http.Request, id *Identity, uri string) (map[string]any, string) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "provost" || u.Host == "" {
		return nil, "unsupported resource URI"
	}
	ref := strings.TrimPrefix(u.Path, "/")
	if ref == "" || strings.Contains(ref, "/") {
		return nil, "resource URI needs a single identifier"
	}
	for _, k := range resourceKinds {
		if k.Scheme != u.Host {
			continue
		}
		if !id.has(k.Scope) {
			return nil, "resource not available to this token"
		}
		inner, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://provost.internal"+k.Path+url.PathEscape(ref), nil)
		inner.Header.Set("Authorization", r.Header.Get("Authorization"))
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			inner.Header["X-Forwarded-For"] = xff
		}
		s.forwardClientIP(r, inner)
		inner.RemoteAddr = r.RemoteAddr
		rec := httptest.NewRecorder()
		s.Inner.ServeHTTP(rec, inner)
		if rec.Code == http.StatusNotFound {
			return nil, "resource not found"
		}
		if rec.Code >= 400 {
			return nil, "resource not readable"
		}
		body := rec.Body.Bytes()
		if len(body) > maxResultBytes {
			body = body[:maxResultBytes]
		}
		return map[string]any{"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(body)}}}, ""
	}
	return nil, "unknown resource type"
}
