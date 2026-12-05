// Package licence verifies signed enterprise licences (the "ee" tier).
//
// A licence is base64url(JSON payload) "." base64url(Ed25519 signature), issued with the vendor's
// private key by cmd/provost-licence. The matching public key is compiled into official builds:
//
//	go build -ldflags "-X github.com/vizentro-labs/provost/internal/licence.VendorKey=<base64 public key>"
//
// With no vendor key compiled in (a plain source build) nothing is gated and the server says so
// at startup. This is a licence-compliance mechanism, not copy protection: the code is open and a
// rebuilt binary can bypass it, which the ee/ licence terms, not this package, forbid.
package licence

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// VendorKey is the base64 (std) Ed25519 public key, set at link time.
var VendorKey string

// Features that require a licence.
const (
	CustomRoles = "custom_roles"
	MultiSSO    = "multi_sso" // more than one sign-in provider (one is free)
	SCIM        = "scim"
	AuditExport = "audit_export"
)

var AllFeatures = []string{CustomRoles, MultiSSO, SCIM, AuditExport}

// Grace is how long features keep working after expiry, so a late renewal does not cause an outage.
const Grace = 14 * 24 * time.Hour

type Payload struct {
	Customer  string    `json:"customer"`
	Features  []string  `json:"features"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	MaxUsers  int       `json:"max_users,omitempty"` // 0 = unlimited; informational, not enforced here
}

// Manager answers "is this feature licensed right now?".
type Manager struct {
	enforced bool
	payload  *Payload
	loadErr  error
	now      func() time.Time
}

// New builds a Manager. vendorKey "" means an unrestricted community build.
func New(vendorKey, licence string) *Manager {
	m := &Manager{now: time.Now}
	if vendorKey == "" {
		return m
	}
	m.enforced = true
	if strings.TrimSpace(licence) == "" {
		return m
	}
	m.payload, m.loadErr = Verify(vendorKey, licence)
	return m
}

func Verify(vendorKey, licence string) (*Payload, error) {
	pub, err := base64.StdEncoding.DecodeString(vendorKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid vendor public key")
	}
	body, sig, ok := strings.Cut(strings.TrimSpace(licence), ".")
	if !ok {
		return nil, errors.New("malformed licence")
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(body)
	sg, err2 := base64.RawURLEncoding.DecodeString(sig)
	if err1 != nil || err2 != nil || !ed25519.Verify(pub, raw, sg) {
		return nil, errors.New("licence signature is not valid")
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("malformed licence payload")
	}
	return &p, nil
}

// Sign produces a licence string (vendor tooling).
func Sign(priv ed25519.PrivateKey, p Payload) string {
	raw, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, raw))
}

func (m *Manager) Enforced() bool { return m.enforced }

// Allows reports whether the feature may be used now.
func (m *Manager) Allows(feature string) bool {
	if !m.enforced {
		return true
	}
	if m.payload == nil || !slices.Contains(m.payload.Features, feature) {
		return false
	}
	return m.now().Before(m.payload.ExpiresAt.Add(Grace))
}

type Status struct {
	Enforced  bool       `json:"enforced"`
	Valid     bool       `json:"valid"`
	Customer  string     `json:"customer,omitempty"`
	Features  []string   `json:"features"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	InGrace   bool       `json:"in_grace"`
	Expired   bool       `json:"expired"`
	Message   string     `json:"message"`
}

func (m *Manager) Status() Status {
	s := Status{Enforced: m.enforced, Features: []string{}}
	switch {
	case !m.enforced:
		s.Valid, s.Features, s.Message = true, slices.Clone(AllFeatures), "community build: no licence key compiled in, all features available"
	case m.loadErr != nil:
		s.Message = m.loadErr.Error()
	case m.payload == nil:
		s.Message = "no licence installed"
	default:
		now := m.now()
		exp := m.payload.ExpiresAt
		s.Customer, s.ExpiresAt, s.Expired = m.payload.Customer, &exp, now.After(exp)
		s.InGrace = s.Expired && now.Before(exp.Add(Grace))
		s.Valid = !s.Expired || s.InGrace
		if s.Valid {
			s.Features = slices.Clone(m.payload.Features)
		}
		switch {
		case s.InGrace:
			s.Message = "licence expired; features stay on until " + exp.Add(Grace).Format("2006-01-02")
		case s.Expired:
			s.Message = "licence expired"
		default:
			s.Message = "licensed"
		}
	}
	return s
}
