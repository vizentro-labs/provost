// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"context"
	"encoding/base64"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

const maxLogo = 200 << 10

type brandingDTO struct {
	Name   string `json:"name"`   // empty: Provost
	Accent string `json:"accent"` // #rrggbb; empty: the standard blue
	Logo   string `json:"logo"`   // data URL; empty: none
}

// getBranding is public, because the sign-in page shows it. A visitor who is not signed in gets
// it only on a server with one workspace: with several, it would tell strangers who is there.
func (s *Server) getBranding(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	w.Header().Set("Cache-Control", "no-store")
	var d brandingDTO
	if !s.lic.Allows(licence.Branding) {
		httpx.WriteJSON(w, 200, d)
		return nil
	}
	var ws *uuid.UUID
	if h := r.Header.Get("Authorization"); h != "" {
		if p, err := s.auth.Authenticate(r.Context(), h); err == nil && p.AllowsIP(s.clientIP(r)) {
			ws = &p.WorkspaceID
		}
	}
	var logo []byte
	var typ string
	err := s.pool.QueryRow(r.Context(), `SELECT name, accent, logo, logo_type FROM workspace_branding
		WHERE workspace_id = coalesce($1, (SELECT min(id::text)::uuid FROM workspaces HAVING count(*) = 1))`, ws).Scan(&d.Name, &d.Accent, &logo, &typ)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if len(logo) > 0 {
		d.Logo = "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(logo)
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

var accentRE = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// contrastOnWhite is the WCAG contrast ratio of white text on the colour, and the reverse.
func contrastOnWhite(hex string) float64 {
	n, _ := strconv.ParseUint(hex[1:], 16, 32)
	lin := func(v uint64) float64 {
		c := float64(v&0xff) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 1.05 / (0.2126*lin(n>>16) + 0.7152*lin(n>>8) + 0.0722*lin(n) + 0.05)
}

func (s *Server) putBranding(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name   string  `json:"name"`
		Accent string  `json:"accent"`
		Logo   *string `json:"logo"` // a data URL; "" removes it; left out, it stays
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	in.Name, in.Accent = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Accent))
	if len(in.Name) > 60 || strings.ContainsFunc(in.Name, func(c rune) bool { return c < 32 }) {
		f["name"] = "at most 60 characters, on one line"
	}
	if in.Accent != "" && !accentRE.MatchString(in.Accent) {
		f["accent"] = "must be a colour such as #1f4fd1"
	} else if in.Accent != "" && contrastOnWhite(in.Accent) < 4.5 {
		f["accent"] = "too light: white text on it would be hard to read; choose a darker colour"
	}
	var logo []byte
	typ := ""
	if in.Logo != nil && *in.Logo != "" {
		_, b64, ok := strings.Cut(*in.Logo, ";base64,")
		var err error
		if logo, err = base64.StdEncoding.DecodeString(b64); !ok || err != nil || len(logo) > maxLogo {
			f["logo"] = "must be a PNG, JPEG or WebP image of at most 200 KB"
		} else if typ = http.DetectContentType(logo); !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, typ) {
			f["logo"] = "must be a PNG, JPEG or WebP image of at most 200 KB"
		}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `INSERT INTO workspace_branding (workspace_id, name, accent, logo, logo_type) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (workspace_id) DO UPDATE SET name=$2, accent=$3, logo = CASE WHEN $6 THEN $4 ELSE workspace_branding.logo END,
			logo_type = CASE WHEN $6 THEN $5 ELSE workspace_branding.logo_type END, updated_at=now()`, p.WorkspaceID, in.Name, in.Accent, logo, typ, in.Logo != nil); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "branding.updated", EntityType: "workspace", EntityID: &p.WorkspaceID,
			Data: map[string]any{"name": in.Name, "accent": in.Accent, "logo_changed": in.Logo != nil}})
	})
	if err != nil {
		return err
	}
	return s.getBranding(w, r, p)
}

func (s *Server) deleteBranding(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM workspace_branding WHERE workspace_id=$1`, p.WorkspaceID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "branding.removed", EntityType: "workspace", EntityID: &p.WorkspaceID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// brandName returns the name a workspace sends email under, when it is licensed to set one.
func brandName(pool *pgxpool.Pool, lic *licence.Manager, log *slog.Logger) func(context.Context, uuid.UUID) string {
	return func(ctx context.Context, ws uuid.UUID) (name string) {
		if lic == nil || !lic.Allows(licence.Branding) {
			return ""
		}
		if err := pool.QueryRow(ctx, `SELECT name FROM workspace_branding WHERE workspace_id=$1`, ws).Scan(&name); err != nil && err != pgx.ErrNoRows {
			log.Warn("branding: sending under the default name", "err", err)
		}
		return name
	}
}
