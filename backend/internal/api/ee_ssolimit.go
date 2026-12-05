// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

// requireMultiSSO lets a workspace have one sign-in provider (OIDC, Azure, Okta, Google or SAML)
// for free; adding a second needs a licence that includes multi_sso.
func (s *Server) requireMultiSSO(ctx context.Context, ws uuid.UUID) error {
	if s.lic.Allows(licence.MultiSSO) {
		return nil
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM sso_providers WHERE workspace_id=$1`, ws).Scan(&n); err != nil {
		return err
	}
	if n >= 1 {
		return httpx.NewError(http.StatusPaymentRequired, "licence_required",
			"One sign-in provider is included. Adding more needs an enterprise licence that includes multi_sso")
	}
	return nil
}
