// Package ui serves the embedded admin / agent web console. It is a static single-page app (React, built from /frontend into ./static) that talks to the public REST API with the signed-in user's own token, so it
// has no privileges of its own. It also hosts the OAuth consent screen MCP clients are sent to.
package ui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed static
var assets embed.FS

// pages are the app's own top-level paths (see frontend/src/main.tsx; add new ones here). They are listed rather than
// caught by a "/" fallback so that unknown API paths and wrong methods still get 404 and 405.
var pages = []string{"login", "oauth/consent", "home", "explore", "team", "new-ticket", "approvals",
	"admin", "settings", "portal", "queue", "tickets", "ticket", "knowledge", "cmdb"}

// Mount serves the console at the root of mux, and redirects links from when it lived under /ui/.
func Mount(mux *http.ServeMux) {
	h := handler()
	for _, p := range []string{"/{$}", "/assets/", "/favicon.svg", "/logo.svg"} {
		mux.Handle("GET "+p, h)
	}
	for _, p := range pages {
		mux.Handle("GET /"+p, h)
		if p != "oauth/consent" {
			mux.Handle("GET /"+p+"/", h)
		}
	}
	mux.HandleFunc("GET /ui/", func(w http.ResponseWriter, r *http.Request) {
		// Trimming every leading slash keeps the target on this host.
		to := "/" + strings.TrimLeft(strings.TrimPrefix(r.URL.EscapedPath(), "/ui/"), "/")
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusFound)
	})
}

// handler serves the embedded files. Every page path gets index.html and the app routes it.
func handler() http.Handler {
	sub, _ := fs.Sub(assets, "static")
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		if p := r.URL.Path; !strings.HasPrefix(p, "/assets/") && p != "/favicon.svg" && p != "/logo.svg" {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}
