package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

const jwtBearerGrant = "urn:ietf:params:oauth:grant-type:jwt-bearer"

var assertionAlgs = []jose.SignatureAlgorithm{jose.EdDSA, jose.ES256, jose.ES384, jose.RS256, jose.PS256}

// tokenAudience is the audience a client must put in its assertion.
func (s *Server) tokenAudience(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL + "/api/v1/auth/token"
	}
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	return scheme + "://" + r.Host + "/api/v1/auth/token"
}

type tokenRequest struct {
	GrantType string `json:"grant_type"`
	Assertion string `json:"assertion"`
	Scope     string `json:"scope"`
}

// keyLogin implements the OAuth 2.0 JWT-bearer grant (RFC 7523) for service
// accounts: the client signs a short assertion with its private key and gets a
// short-lived access token. No shared secret ever crosses the wire.
//
//	header: {"alg":"EdDSA","kid":"<key id>"}
//	claims: iss = key id, sub = service account id, aud = <this endpoint>,
//	        iat, exp (<= 5 minutes after iat), jti (unique per assertion)
func (s *Server) keyLogin(w http.ResponseWriter, r *http.Request, _ *auth.Principal) error {
	if !s.ssoThrottle(w, r) {
		return nil
	}
	var in tokenRequest
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			return httpx.BadRequest("malformed form body")
		}
		in = tokenRequest{GrantType: r.PostForm.Get("grant_type"), Assertion: r.PostForm.Get("assertion"), Scope: r.PostForm.Get("scope")}
	} else if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.GrantType != jwtBearerGrant {
		return httpx.BadRequest("grant_type must be " + jwtBearerGrant)
	}
	reject := func(reason string) error {
		s.log.Warn("key-pair login rejected", "reason", reason, "ip", s.clientIP(r))
		return httpx.Unauthorized("the assertion was rejected")
	}
	if in.Assertion == "" || len(in.Assertion) > 8192 {
		return reject("missing or oversized assertion")
	}
	parsed, err := jwt.ParseSigned(in.Assertion, assertionAlgs)
	if err != nil || len(parsed.Headers) != 1 {
		return reject("unparseable assertion")
	}
	kid, err := uuid.Parse(parsed.Headers[0].KeyID)
	if err != nil {
		return reject("kid is not a key id")
	}
	var (
		ws, user          uuid.UUID
		jwkRaw            []byte
		alg, keyName      string
		keyExpires        *time.Time
		active            bool
		ukind, role, mail string
		custom            []string
	)
	var rejectKnown func(reason string) error
	err = s.pool.QueryRow(r.Context(), `
		SELECT k.workspace_id, k.user_id, k.public_jwk, k.algorithm, k.name, k.expires_at, u.active, u.kind, u.role, u.email,
		       (SELECT cr.scopes FROM custom_roles cr WHERE cr.id = u.custom_role_id)
		FROM user_keys k JOIN users u ON u.id = k.user_id
		WHERE k.id = $1 AND k.revoked_at IS NULL`, kid).Scan(&ws, &user, &jwkRaw, &alg, &keyName, &keyExpires, &active, &ukind, &role, &mail, &custom)
	if err == pgx.ErrNoRows {
		return reject("unknown or revoked key")
	}
	if err != nil {
		return err
	}
	// From here the key is known, so failures are recorded in the audit log
	// (not just the server log) where an admin or SIEM will see them.
	rejectKnown = func(reason string) error {
		actor := &auth.Principal{UserID: user, WorkspaceID: ws, RequestID: httpx.RequestID(r.Context()), IP: s.clientIP(r)}
		_ = audit.Record(r.Context(), s.pool, ws, actor, audit.Entry{Action: "auth.key_pair_failed", EntityType: "user", EntityID: &user,
			Data: map[string]any{"key_id": kid, "reason": reason}})
		return reject(reason)
	}
	if !active || ukind == "human" || (keyExpires != nil && keyExpires.Before(time.Now())) {
		return rejectKnown("account inactive or key expired")
	}
	// The key's algorithm is fixed at registration: never trust the token's `alg` choice.
	if string(parsed.Headers[0].Algorithm) != alg {
		return rejectKnown("algorithm does not match the registered key")
	}
	var jwk jose.JSONWebKey
	if err := json.Unmarshal(jwkRaw, &jwk); err != nil {
		return err
	}
	var c jwt.Claims
	if err := parsed.Claims(jwk.Key, &c); err != nil {
		return rejectKnown("bad signature")
	}
	now := time.Now()
	if err := c.ValidateWithLeeway(jwt.Expected{Issuer: kid.String(), Subject: user.String(),
		AnyAudience: jwt.Audience{s.tokenAudience(r)}, Time: now}, 60*time.Second); err != nil {
		return rejectKnown("claims invalid: " + err.Error())
	}
	if c.Expiry == nil || c.IssuedAt == nil || c.Expiry.Time().Sub(c.IssuedAt.Time()) > 5*time.Minute {
		return rejectKnown("assertion lifetime must be at most 5 minutes")
	}
	if c.ID == "" || len(c.ID) > 128 {
		return rejectKnown("jti is required")
	}
	allowed := auth.ScopesFor(role, custom, nil)
	scopes := allowed
	if fields := strings.Fields(in.Scope); len(fields) > 0 {
		scopes = []string{}
		for _, sc := range fields {
			if !auth.ValidScope(sc) || !(slices.Contains(allowed, "admin") || slices.Contains(allowed, sc)) {
				return httpx.Invalid(map[string]string{"scope": "not permitted for this account: " + sc})
			}
			scopes = append(scopes, sc)
		}
	}
	plain, hash, prefix := auth.NewToken()
	expires := now.Add(s.cfg.AssertionTTL)
	actor := &auth.Principal{UserID: user, WorkspaceID: ws, RequestID: httpx.RequestID(r.Context()), IP: s.clientIP(r)}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		// jti replay protection: an assertion is accepted exactly once.
		tag, err := tx.Exec(r.Context(), `INSERT INTO assertion_jtis (key_id, jti, expires_at) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			kid, c.ID, c.Expiry.Time().Add(2*time.Minute))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errReplay
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'assertion',$3)`, uuid.Must(uuid.NewV7()), ws, user, "key-pair: "+keyName, prefix, hash, scopes, expires); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE user_keys SET last_used_at = now() WHERE id = $1`, kid); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, ws, actor, audit.Entry{Action: "auth.key_pair_login", EntityType: "user", EntityID: &user,
			Data: map[string]any{"key_id": kid, "key": keyName, "scopes": scopes}})
	})
	if errors.Is(err, errReplay) {
		return rejectKnown("assertion replayed")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 200, map[string]any{"access_token": plain, "token_type": "Bearer",
		"expires_in": int(s.cfg.AssertionTTL.Seconds()), "scope": strings.Join(scopes, " ")})
	return nil
}

var errReplay = errors.New("replay")
