// Package sso implements OpenID Connect single sign-on (authorization-code flow
// with PKCE) for Microsoft Entra ID / Azure AD, Okta, Google Workspace and any
// other OIDC provider.
//
// Security properties: single-use state + nonce + PKCE; the state is also bound
// to the browser with a cookie (login CSRF); ID tokens are verified (signature,
// issuer, audience, expiry, nonce) by go-oidc; accounts are keyed by the IdP's
// immutable subject, never by email; first-login linking to an existing account
// by email requires a verified email; only the IdP-vouched role mapping can
// grant admin; open-redirect protection on return_to; client secrets are
// encrypted at rest; outbound calls use the SSRF-safe client.
package sso

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/secrets"
)

const (
	CallbackPath = "/api/v1/auth/sso/callback"
	StateCookie  = "provost_sso"
	stateTTL     = 10 * time.Minute
	codeTTL      = 60 * time.Second
)

// ErrLogin is returned for any login failure; Public is safe to show a user.
type ErrLogin struct {
	Public string
	Cause  error
}

func (e *ErrLogin) Error() string { return e.Public + ": " + fmt.Sprint(e.Cause) }

func denied(public string, cause error) error { return &ErrLogin{Public: public, Cause: cause} }

type Config struct {
	PublicURL     string   // external base URL, e.g. https://provost.example.com
	ReturnURLs    []string // front-end URLs allowed as return_to
	SessionTTL    time.Duration
	Box           *secrets.Box
	Client        *http.Client
	AllowInsecure bool // permit http issuers (tests / trusted networks)
}

type Service struct {
	pool *pgxpool.Pool
	cfg  Config

	mu    sync.Mutex
	cache map[uuid.UUID]*cachedProvider
}

type cachedProvider struct {
	op      *oidc.Provider
	issuer  string
	expires time.Time
}

func New(pool *pgxpool.Pool, cfg Config) *Service {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 8 * time.Hour
	}
	return &Service{pool: pool, cfg: cfg, cache: map[uuid.UUID]*cachedProvider{}}
}

// Enabled reports whether SSO can be used at all (needs a public URL and a secret key).
func (s *Service) Enabled() bool { return s.cfg.PublicURL != "" && s.cfg.Box != nil }

// Provider is the stored configuration (the client secret is never exposed).
type Provider struct {
	ID             uuid.UUID         `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Issuer         string            `json:"issuer"`
	ClientID       string            `json:"client_id"`
	Scopes         []string          `json:"scopes"`
	AllowedDomains []string          `json:"allowed_domains"`
	AutoProvision  bool              `json:"auto_provision"`
	DefaultRole    string            `json:"default_role"`
	GroupClaim     string            `json:"group_claim"`
	RoleMappings   map[string]string `json:"role_mappings"`
	SyncRole       bool              `json:"sync_role"`
	AttrMappings   map[string]string `json:"attribute_mappings"`
	Active         bool              `json:"active"`
	CreatedAt      time.Time         `json:"created_at"`
	workspaceID    uuid.UUID
	secretEnc      []byte
	SAMLMetadata   string `json:"-"`
}

const ProviderCols = `id, name, type, issuer, client_id, scopes, allowed_domains, auto_provision, default_role,
	group_claim, role_mappings, sync_role, active, created_at, workspace_id, client_secret_enc, saml_metadata, attr_mappings`

func (p *Provider) Scan(row interface{ Scan(...any) error }) error {
	var mappings, attrs []byte
	if err := row.Scan(&p.ID, &p.Name, &p.Type, &p.Issuer, &p.ClientID, &p.Scopes, &p.AllowedDomains, &p.AutoProvision,
		&p.DefaultRole, &p.GroupClaim, &mappings, &p.SyncRole, &p.Active, &p.CreatedAt, &p.workspaceID, &p.secretEnc,
		&p.SAMLMetadata, &attrs); err != nil {
		return err
	}
	p.RoleMappings, p.AttrMappings = map[string]string{}, map[string]string{}
	if err := json.Unmarshal(attrs, &p.AttrMappings); err != nil {
		return err
	}
	return json.Unmarshal(mappings, &p.RoleMappings)
}

func (p *Provider) WorkspaceID() uuid.UUID { return p.workspaceID }

// ------------------------------------------------------------------ discovery

// Discover validates an issuer by fetching its discovery document.
func (s *Service) Discover(ctx context.Context, issuer string) (*oidc.Provider, error) {
	if !s.cfg.AllowInsecure && !strings.HasPrefix(issuer, "https://") {
		return nil, errors.New("issuer must use https")
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, s.cfg.Client), 10*time.Second)
	defer cancel()
	return oidc.NewProvider(ctx, issuer)
}

// provider returns the (cached) discovery result. The key set it holds fetches
// JWKS lazily, so it must be built with a long-lived context carrying our client.
func (s *Service) provider(ctx context.Context, p *Provider) (*oidc.Provider, error) {
	s.mu.Lock()
	c := s.cache[p.ID]
	s.mu.Unlock()
	if c != nil && c.issuer == p.Issuer && time.Now().Before(c.expires) {
		return c.op, nil
	}
	if !s.cfg.AllowInsecure && !strings.HasPrefix(p.Issuer, "https://") {
		return nil, errors.New("issuer must use https")
	}
	// Long-lived context: the provider's key set keeps using it to refresh JWKS.
	op, err := oidc.NewProvider(oidc.ClientContext(context.Background(), s.cfg.Client), p.Issuer)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[p.ID] = &cachedProvider{op: op, issuer: p.Issuer, expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	return op, nil
}

// Forget drops a cached provider after it is edited or deleted.
func (s *Service) Forget(id uuid.UUID) {
	s.mu.Lock()
	delete(s.cache, id)
	s.mu.Unlock()
}

func (s *Service) oauth(p *Provider, op *oidc.Provider) (*oauth2.Config, error) {
	secret, err := s.cfg.Box.Open(p.secretEnc, p.ID[:])
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt client secret (was PROVOST_SECRET_KEY changed?): %w", err)
	}
	return &oauth2.Config{
		ClientID: p.ClientID, ClientSecret: string(secret), Endpoint: op.Endpoint(),
		RedirectURL: strings.TrimRight(s.cfg.PublicURL, "/") + CallbackPath, Scopes: p.Scopes,
	}, nil
}

// SealSecret encrypts a client secret for storage, bound to the provider id.
func (s *Service) SealSecret(id uuid.UUID, secret string) []byte {
	return s.cfg.Box.Seal([]byte(secret), id[:])
}

// ---------------------------------------------------------------------- login

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

// ReturnAllowed reports whether url may be used as a post-login redirect: its
// origin must equal an allowed entry's and its path must sit under that entry's.
func (s *Service) ReturnAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	for _, a := range s.cfg.ReturnURLs {
		au, err := url.Parse(a)
		if err != nil || au.Host == "" {
			continue
		}
		base := strings.TrimRight(au.Path, "/")
		if u.Scheme == au.Scheme && u.Host == au.Host && (base == "" || u.Path == base || strings.HasPrefix(u.Path, base+"/")) {
			return true
		}
	}
	return false
}

// Start begins a login. It returns the IdP authorization URL and the state
// value to store in the browser cookie.
func (s *Service) Start(ctx context.Context, providerID uuid.UUID, returnTo string) (authURL, state string, err error) {
	var p Provider
	if err := p.Scan(s.pool.QueryRow(ctx, `SELECT `+ProviderCols+` FROM sso_providers WHERE id=$1 AND active`, providerID)); err != nil {
		if err == pgx.ErrNoRows {
			return "", "", httpx.NotFound("sso provider")
		}
		return "", "", err
	}
	if returnTo != "" && !s.ReturnAllowed(returnTo) {
		return "", "", httpx.BadRequest("return_to is not an allowed return URL")
	}
	if p.Type == "saml" {
		return s.startSAML(ctx, &p, returnTo)
	}
	op, err := s.provider(ctx, &p)
	if err != nil {
		return "", "", httpx.NewError(502, "idp_unreachable", "the identity provider could not be reached")
	}
	oc, err := s.oauth(&p, op)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := randomString(32), randomString(24), oauth2.GenerateVerifier()
	if _, err := s.pool.Exec(ctx, `INSERT INTO sso_states (state_hash, provider_id, nonce, verifier, return_to, expires_at)
		VALUES ($1,$2,$3,$4,$5, now() + $6::interval)`,
		hash(state), p.ID, nonce, verifier, returnTo, fmt.Sprintf("%d seconds", int(stateTTL.Seconds()))); err != nil {
		return "", "", err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)}
	if p.Type == "google" && len(p.AllowedDomains) == 1 {
		opts = append(opts, oauth2.SetAuthURLParam("hd", p.AllowedDomains[0]))
	}
	return oc.AuthCodeURL(state, opts...), state, nil
}

// Result of a completed callback.
type Result struct {
	Code     string // one-time code to exchange for a session token
	ReturnTo string
	UserID   uuid.UUID
}

type claims struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified *bool  `json:"email_verified"`
	Name          string `json:"name"`
	Username      string `json:"preferred_username"`
	UPN           string `json:"upn"`
	TenantID      string `json:"tid"`
}

var rolePower = map[string]int{"requester": 1, "agent": 2, "admin": 3}

// Callback completes a login. cookie is the browser's state cookie.
func (s *Service) Callback(ctx context.Context, q url.Values, cookie, ip, requestID string) (*Result, error) {
	state := q.Get("state")
	if state == "" || cookie == "" || subtle.ConstantTimeCompare([]byte(state), []byte(cookie)) != 1 {
		return nil, denied("login session expired or was not started in this browser", errors.New("state/cookie mismatch"))
	}
	var (
		providerID                uuid.UUID
		nonce, verifier, returnTo string
	)
	err := s.pool.QueryRow(ctx, `DELETE FROM sso_states WHERE state_hash=$1 AND expires_at > now()
		RETURNING provider_id, nonce, verifier, return_to`, hash(state)).Scan(&providerID, &nonce, &verifier, &returnTo)
	if err == pgx.ErrNoRows {
		return nil, denied("login session expired; please try again", errors.New("unknown or reused state"))
	}
	if err != nil {
		return nil, err
	}
	if e := q.Get("error"); e != "" {
		return nil, denied("the identity provider refused the login", errors.New(e+": "+q.Get("error_description")))
	}
	var p Provider
	if err := p.Scan(s.pool.QueryRow(ctx, `SELECT `+ProviderCols+` FROM sso_providers WHERE id=$1 AND active`, providerID)); err != nil {
		return nil, denied("this sign-in method is no longer available", err)
	}
	op, err := s.provider(ctx, &p)
	if err != nil {
		return nil, denied("the identity provider could not be reached", err)
	}
	oc, err := s.oauth(&p, op)
	if err != nil {
		return nil, err
	}
	tctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, s.cfg.Client), 15*time.Second)
	defer cancel()
	tok, err := oc.Exchange(tctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, denied("the identity provider rejected the login", err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return nil, denied("the identity provider returned no ID token", errors.New("missing id_token"))
	}
	idt, err := op.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(tctx, rawID)
	if err != nil {
		return nil, denied("the ID token could not be verified", err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		return nil, denied("the ID token could not be verified", errors.New("nonce mismatch"))
	}
	var c claims
	var raw map[string]any
	if err := idt.Claims(&c); err != nil || idt.Claims(&raw) != nil || c.Subject == "" {
		return nil, denied("the ID token is malformed", err)
	}
	email := strings.ToLower(strings.TrimSpace(c.Email))
	if email == "" && p.Type == "azure" { // Entra often omits `email`; the UPN is the sign-in address
		for _, cand := range []string{c.UPN, c.Username} {
			if strings.Contains(cand, "@") {
				email = strings.ToLower(strings.TrimSpace(cand))
				break
			}
		}
	}
	if p.Type == "google" && !googleManages(email, raw) {
		return nil, denied("sign in with your organisation's Google account", errors.New("no hd claim: not a Google Workspace account"))
	}
	// Email must be vouched for by the IdP. Entra tenants (we pin a single
	// tenant issuer) administer their own addresses; others must say so.
	verified := (c.EmailVerified != nil && *c.EmailVerified) || (p.Type == "azure" && c.EmailVerified == nil)
	return s.complete(ctx, &p, Identity{Subject: c.Subject, Email: email, Name: c.Name, EmailVerified: verified, Claims: raw}, returnTo, ip, requestID)
}

// googleManages reports whether Google is the authority for the address: a Gmail address, or an account that
// belongs to a Google Workspace organisation (the hd claim). Anyone can open a personal Google account under a
// work address they could once receive mail at, and it stays theirs after they leave.
func googleManages(email string, claims map[string]any) bool {
	if strings.HasSuffix(email, "@gmail.com") || strings.HasSuffix(email, "@googlemail.com") {
		return true
	}
	hd, _ := claims["hd"].(string)
	return hd != ""
}

// Identity is what a login protocol (OIDC or SAML) established about the person.
type Identity struct {
	Subject       string
	Email         string
	Name          string
	EmailVerified bool
	Claims        map[string]any // attributes / claims, used for group -> role mapping
}

// complete applies the protocol-independent policy: email and domain rules,
// role mapping, account resolution / provisioning, one-time code and audit.
func (s *Service) complete(ctx context.Context, p *Provider, id Identity, returnTo, ip, requestID string) (*Result, error) {
	c := claims{Subject: id.Subject, Name: id.Name}
	email := id.Email
	raw := id.Claims
	if email == "" || !strings.Contains(email, "@") || len(email) > 254 {
		return nil, denied("your account has no email address the application can use", errors.New("no email claim"))
	}
	if !id.EmailVerified {
		return nil, denied("your email address is not verified by the identity provider", errors.New("email not verified"))
	}
	if len(p.AllowedDomains) > 0 {
		domain := email[strings.LastIndex(email, "@")+1:]
		if !slices.Contains(p.AllowedDomains, domain) {
			return nil, denied("your email domain is not permitted for this workspace", errors.New("domain "+domain))
		}
	}
	role, mapped := mapRole(p, raw)

	var res *Result
	err := db.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		userID, created, err := s.resolveUser(ctx, tx, p, c, email, role, mapped)
		if err != nil {
			return err
		}
		code := randomString(32)
		if _, err := tx.Exec(ctx, `INSERT INTO sso_codes (code_hash, workspace_id, user_id, provider_id, expires_at)
			VALUES ($1,$2,$3,$4, now() + $5::interval)`, hash(code), p.workspaceID, userID, p.ID, fmt.Sprintf("%d seconds", int(codeTTL.Seconds()))); err != nil {
			return err
		}
		actor := &auth.Principal{UserID: userID, WorkspaceID: p.workspaceID, RequestID: requestID, IP: ip}
		act := "auth.sso_login"
		if created {
			act = "auth.sso_user_provisioned"
		}
		if err := audit.Record(ctx, tx, p.workspaceID, actor, audit.Entry{Action: act, EntityType: "user", EntityID: &userID,
			Data: map[string]any{"provider": p.Name, "type": p.Type, "email": email}}); err != nil {
			return err
		}
		res = &Result{Code: code, ReturnTo: returnTo, UserID: userID}
		return nil
	})
	return res, err
}

// mapRole picks the most privileged role the IdP's group/role claim maps to.
func mapRole(p *Provider, raw map[string]any) (role string, mapped bool) {
	if p.GroupClaim == "" || len(p.RoleMappings) == 0 {
		return p.DefaultRole, false
	}
	var vals []string
	switch v := raw[p.GroupClaim].(type) {
	case string:
		vals = []string{v}
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				vals = append(vals, s)
			}
		}
	}
	best := ""
	for _, g := range vals {
		if r, ok := p.RoleMappings[g]; ok && rolePower[r] > rolePower[best] {
			best = r
		}
	}
	if best == "" {
		return p.DefaultRole, true // mappings exist but none matched: least privilege
	}
	return best, true
}

func (s *Service) resolveUser(ctx context.Context, tx pgx.Tx, p *Provider, c claims, email, role string, mapped bool) (uuid.UUID, bool, error) {
	var userID uuid.UUID
	var active bool
	var curRole string
	err := tx.QueryRow(ctx, `SELECT u.id, u.active, u.role FROM user_identities i JOIN users u ON u.id = i.user_id
		WHERE i.provider_id=$1 AND i.subject=$2`, p.ID, c.Subject).Scan(&userID, &active, &curRole)
	created := false
	switch {
	case err == nil:
	case err == pgx.ErrNoRows:
		// First login through this provider: link an existing account by (verified) email, else provision.
		err = tx.QueryRow(ctx, `SELECT id, active, role FROM users WHERE workspace_id=$1 AND email=$2 AND kind='human' FOR UPDATE`, p.workspaceID, email).
			Scan(&userID, &active, &curRole)
		if err == pgx.ErrNoRows {
			if !p.AutoProvision {
				return uuid.Nil, false, denied("you do not have an account; ask an administrator to invite you", errors.New("auto-provisioning disabled"))
			}
			name := strings.TrimSpace(c.Name)
			if name == "" {
				name = email[:strings.Index(email, "@")]
			}
			userID, active, curRole, created = uuid.Must(uuid.NewV7()), true, role, true
			if _, err := tx.Exec(ctx, `INSERT INTO users (id, workspace_id, email, name, kind, role) VALUES ($1,$2,$3,$4,'human',$5)`,
				userID, p.workspaceID, email, name, role); err != nil {
				return uuid.Nil, false, err
			}
		} else if err != nil {
			return uuid.Nil, false, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_identities (provider_id, subject, workspace_id, user_id, email) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (provider_id, subject) DO NOTHING`, p.ID, c.Subject, p.workspaceID, userID, email); err != nil {
			return uuid.Nil, false, err
		}
	default:
		return uuid.Nil, false, err
	}
	if !active {
		return uuid.Nil, false, denied("your account is deactivated", errors.New("user inactive"))
	}
	if _, err := tx.Exec(ctx, `UPDATE user_identities SET last_login_at=now(), email=$3 WHERE provider_id=$1 AND subject=$2`, p.ID, c.Subject, email); err != nil {
		return uuid.Nil, false, err
	}
	if !created && p.SyncRole && mapped && role != curRole {
		if _, err := tx.Exec(ctx, `UPDATE users SET role=$3, custom_role_id=NULL, updated_at=now() WHERE workspace_id=$1 AND id=$2`, p.workspaceID, userID, role); err != nil {
			return uuid.Nil, false, err
		}
	}
	return userID, created, nil
}

// ExchangeCode trades a one-time code for a short-lived session token.
func (s *Service) ExchangeCode(ctx context.Context, code, ip string) (token string, expires time.Time, err error) {
	var ws, user, provider uuid.UUID
	var providerName string
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `DELETE FROM sso_codes c USING sso_providers p WHERE c.code_hash=$1 AND c.expires_at > now() AND p.id = c.provider_id
		RETURNING c.workspace_id, c.user_id, c.provider_id, p.name`, hash(code)).Scan(&ws, &user, &provider, &providerName)
	if err == pgx.ErrNoRows {
		return "", time.Time{}, httpx.Unauthorized("the login code is invalid, expired or already used")
	}
	if err != nil {
		return "", time.Time{}, err
	}
	plain, h, prefix := auth.NewToken()
	expires = time.Now().Add(s.cfg.SessionTTL)
	if _, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash, scopes, expires_at, kind)
		VALUES ($1,$2,$3,$4,$5,$6,'{}',$7,'session')`, uuid.Must(uuid.NewV7()), ws, user, "SSO session ("+providerName+")", prefix, h, expires); err != nil {
		return "", time.Time{}, err
	}
	return plain, expires, tx.Commit(ctx)
}
