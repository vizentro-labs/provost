// Package auth implements API-token authentication and scope-based authorization.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/httpx"
)

const TokenPrefix = "pvt_"

// PasswordSession names the sessions made by password sign-in, which SSO enforcement treats like personal
// access tokens.
const PasswordSession = "Password session"

// AllScopes is the closed set of scope names a token may carry.
var AllScopes = []string{
	"tickets:read", "tickets:write", "cmdb:read", "cmdb:write",
	"users:read", "teams:read", "sla:read", "kb:read", "kb:write", "tickets:all", "reports:read", "reports:write",
	"scim", "inbound", "admin",
}

// Roles grant a default scope set. "admin" implies every scope.
var roleScopes = map[string][]string{
	"admin":     {"admin"},
	"agent":     {"tickets:read", "tickets:write", "cmdb:read", "cmdb:write", "users:read", "teams:read", "sla:read", "kb:read", "kb:write", "tickets:all", "reports:read", "reports:write"},
	"requester": {"tickets:read", "tickets:write", "kb:read"},
}

type Principal struct {
	UserID      uuid.UUID
	WorkspaceID uuid.UUID
	TokenID     uuid.UUID
	Role        string
	Kind        string
	Email       string
	Scopes      []string
	TokenKind   string         // pat | service | session | assertion | oauth
	AllowedNets []netip.Prefix // source-address allowlist (empty = any)

	OAuthClient   string // client id of the connected app acting for the person ("" otherwise)
	AgentsPaused  bool   // an admin paused every agent in the workspace
	MCPAgentsOnly bool   // people's own tokens are refused on /mcp

	// Per-request metadata, stamped by the HTTP layer for the audit log.
	RequestID string
	IP        string
}

func (p *Principal) Has(scope string) bool {
	return slices.Contains(p.Scopes, "admin") || slices.Contains(p.Scopes, scope)
}

// AllowsIP reports whether the token may be used from ip (true when no allowlist is set).
func (p *Principal) AllowsIP(ip string) bool {
	if len(p.AllowedNets) == 0 {
		return true
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, n := range p.AllowedNets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// Narrower reports whether every range in nets lies inside p's own source-address allowlist, so that a
// token made with p works from nowhere p does not. No ranges means "any address".
func (p *Principal) Narrower(nets []netip.Prefix) bool {
	if len(p.AllowedNets) == 0 {
		return true
	}
	for _, n := range nets {
		if !slices.ContainsFunc(p.AllowedNets, func(own netip.Prefix) bool { return own.Bits() <= n.Bits() && own.Contains(n.Addr()) }) {
			return false
		}
	}
	return len(nets) > 0
}

func (p *Principal) IsAdmin() bool     { return slices.Contains(p.Scopes, "admin") }
func (p *Principal) IsRequester() bool { return p.Role == "requester" }

// ViaApp reports whether an app connected over OAuth (such as an AI client) is acting
// for the person, rather than the person directly.
func (p *Principal) ViaApp() bool { return p.TokenKind == "oauth" }

// Governed reports whether agent governance applies: an AI agent's own account, or an app acting
// for a person. A person's own API token looks the same whatever tool holds it, so it is not covered.
func (p *Principal) Governed() bool { return p.Kind == "agent" || p.ViaApp() }

type ctxKey struct{}

func With(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}
func From(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// NewToken returns a fresh plaintext token, its SHA-256 and a display prefix.
func NewToken() (plain string, hash []byte, prefix string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	plain = TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(plain))
	return plain, sum[:], plain[:len(TokenPrefix)+6]
}

func Hash(plain string) []byte {
	sum := sha256.Sum256([]byte(plain))
	return sum[:]
}

// EffectiveScopes intersects the requested token scopes with what the role
// allows. Empty request means "everything the role allows".
func EffectiveScopes(role string, requested []string) []string {
	return ScopesFor(role, nil, requested)
}

// CustomRoleScopes are the scopes a custom role may contain, per base role.
// Admin, scim and inbound are deliberately absent: a custom role must not be a
// way to gain administrative power.
func CustomRoleScopes(base string) []string {
	if base == "requester" {
		return []string{"tickets:read", "tickets:write", "kb:read"}
	}
	return []string{"tickets:read", "tickets:write", "cmdb:read", "cmdb:write", "users:read", "teams:read", "sla:read", "kb:read", "kb:write", "tickets:all", "reports:read", "reports:write"}
}

// ScopesFor is EffectiveScopes for a user who may hold a custom role: when custom
// is non-nil it replaces the built-in role's scope set.
func ScopesFor(role string, custom, requested []string) []string {
	allowed := roleScopes[role]
	if custom != nil {
		allowed = custom
	}
	if len(requested) == 0 {
		return slices.Clone(allowed)
	}
	var out []string
	for _, s := range requested {
		if slices.Contains(allowed, "admin") || slices.Contains(allowed, s) {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func ValidScope(s string) bool { return slices.Contains(AllScopes, s) }

// Store authenticates tokens, caching successful lookups briefly so the hot
// path usually costs zero database round trips. Revocation is therefore
// eventually consistent by at most cacheTTL (and instant on this replica).
type Store struct {
	pool *pgxpool.Pool

	mu       sync.Mutex
	cache    map[[32]byte]cached
	lastSeen map[uuid.UUID]time.Time
}

type cached struct {
	p       Principal
	expires time.Time
}

const (
	cacheTTL = 15 * time.Second
	cacheMax = 20000
)

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, cache: map[[32]byte]cached{}, lastSeen: map[uuid.UUID]time.Time{}}
}

// InvalidateAll drops every cached principal (called on revoke / deactivate).
func (s *Store) InvalidateAll() {
	s.mu.Lock()
	s.cache = map[[32]byte]cached{}
	s.mu.Unlock()
}

func (s *Store) Authenticate(ctx context.Context, header string) (*Principal, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !strings.HasPrefix(token, TokenPrefix) {
		return nil, httpx.Unauthorized("a Bearer API token is required")
	}
	h := sha256.Sum256([]byte(token))

	s.mu.Lock()
	c, hit := s.cache[h]
	s.mu.Unlock()
	if hit && time.Now().Before(c.expires) {
		p := c.p
		return &p, nil
	}

	l, err := scanToken(s.pool.QueryRow(ctx, tokenSQL+`WHERE t.token_hash = $1 AND t.revoked_at IS NULL`, h[:]))
	p, expires, enforce, name := l.p, l.expires, l.enforce, l.name
	if err == pgx.ErrNoRows {
		return nil, httpx.Unauthorized("invalid or revoked token")
	}
	if err != nil {
		return nil, err
	}
	if !l.active {
		return nil, httpx.Unauthorized("user is deactivated")
	}
	if expires != nil && expires.Before(time.Now()) {
		return nil, httpx.Unauthorized("token expired")
	}
	if p.TokenKind == "pat" && PATBlocked(enforce, p.Kind, p.Role) {
		return nil, httpx.Forbidden("this workspace requires SSO sign-in; personal access tokens are disabled for your account")
	}
	// Checked here as well as when enforcement changes: a person's role can change afterwards.
	if p.TokenKind == "session" && name == PasswordSession && PATBlocked(enforce, p.Kind, p.Role) {
		return nil, httpx.Forbidden("this workspace requires SSO sign-in; password sign-in is disabled for your account")
	}

	exp := time.Now().Add(cacheTTL)
	if expires != nil && expires.Before(exp) {
		exp = *expires
	}
	s.mu.Lock()
	if len(s.cache) >= cacheMax {
		s.cache = map[[32]byte]cached{}
	}
	s.cache[h] = cached{p: p, expires: exp}
	s.mu.Unlock()
	s.touch(p.TokenID)
	return &p, nil
}

const tokenSQL = `
	SELECT t.id, t.user_id, t.workspace_id, t.scopes, t.expires_at, t.kind, t.allowed_cidrs,
	       u.role, u.kind, u.email, u.active, w.sso_enforcement, t.name,
	       (SELECT cr.scopes FROM custom_roles cr WHERE cr.id = u.custom_role_id),
	       coalesce(t.oauth_client, ''), w.agents_paused_at IS NOT NULL, w.mcp_agents_only, t.revoked_at IS NOT NULL, t.oauth_family
	FROM api_tokens t JOIN users u ON u.id = t.user_id JOIN workspaces w ON w.id = t.workspace_id `

type loaded struct {
	p             Principal
	expires       *time.Time
	active        bool
	enforce, name string
	revoked       bool
	family        *uuid.UUID
}

func scanToken(r pgx.Row) (loaded, error) {
	var l loaded
	var scopes, custom []string
	err := r.Scan(&l.p.TokenID, &l.p.UserID, &l.p.WorkspaceID, &scopes, &l.expires, &l.p.TokenKind, &l.p.AllowedNets, &l.p.Role, &l.p.Kind, &l.p.Email,
		&l.active, &l.enforce, &l.name, &custom, &l.p.OAuthClient, &l.p.AgentsPaused, &l.p.MCPAgentsOnly, &l.revoked, &l.family)
	l.p.Scopes = ScopesFor(l.p.Role, custom, scopes)
	return l, err
}

// ForApprovedAction rebuilds the principal behind a request that was held for approval, from
// its token's id. It never reads the cache. The access must still stand: the account active and
// the token not revoked. A short-lived access token (OAuth, key pair) may have run out or been
// refreshed while the request waited; what counts then is that the grant behind it is still alive.
func (s *Store) ForApprovedAction(ctx context.Context, tokenID uuid.UUID) (*Principal, error) {
	l, err := scanToken(s.pool.QueryRow(ctx, tokenSQL+`WHERE t.id = $1`, tokenID))
	if err == pgx.ErrNoRows {
		return nil, httpx.Forbidden("the agent's token no longer exists")
	}
	if err != nil {
		return nil, err
	}
	alive := !l.revoked
	switch {
	case l.p.ViaApp() && l.family != nil:
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM api_tokens WHERE oauth_family=$1 AND revoked_at IS NULL)
			OR EXISTS (SELECT 1 FROM oauth_refresh_tokens WHERE family_id=$1 AND used_at IS NULL AND expires_at > now())`, *l.family).Scan(&alive); err != nil {
			return nil, err
		}
	case l.p.TokenKind == "pat" || l.p.TokenKind == "service":
		alive = alive && (l.expires == nil || l.expires.After(time.Now()))
	}
	if !l.active || !alive {
		return nil, httpx.Forbidden("the agent's access was removed or has expired")
	}
	return &l.p, nil
}

// PATBlocked reports whether a workspace's SSO enforcement level forbids a
// user from holding personal access tokens. Non-humans are never blocked, and
// under "members" admins keep PATs as break-glass access.
func PATBlocked(enforcement, userKind, role string) bool {
	if userKind != "human" {
		return false
	}
	return enforcement == "all" || (enforcement == "members" && role != "admin")
}

// touch records last_used_at at most once a minute per token, off the request path.
func (s *Store) touch(id uuid.UUID) {
	s.mu.Lock()
	last := s.lastSeen[id]
	if time.Since(last) < time.Minute {
		s.mu.Unlock()
		return
	}
	if len(s.lastSeen) > cacheMax {
		s.lastSeen = map[uuid.UUID]time.Time{}
	}
	s.lastSeen[id] = time.Now()
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, id)
	}()
}
