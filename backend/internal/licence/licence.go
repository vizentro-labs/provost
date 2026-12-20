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
	"sync"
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

	AgentGovernance = "agent_governance" // policies, approvals, limits, activity and traces; pausing agents is free
	Branding        = "branding"
	DataExport      = "data_export" // scheduled exports; downloading your own data is free
	AssetSync       = "asset_sync"
)

var AllFeatures = []string{CustomRoles, MultiSSO, SCIM, AuditExport, AgentGovernance, Branding, DataExport, AssetSync}

// Grace is how long features keep working after expiry, so a late renewal does not cause an outage.
const Grace = 14 * 24 * time.Hour

type Payload struct {
	Customer  string    `json:"customer"`
	Features  []string  `json:"features"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	MaxUsers  int       `json:"max_users,omitempty"` // 0 = unlimited; informational, not enforced here
}

// Where the installed licence came from.
const (
	SourceEnv     = "environment" // PROVOST_LICENCE or PROVOST_LICENCE_FILE: the console cannot change it
	SourceConsole = "console"     // installed by an admin and stored in the database
)

// Manager answers "is this feature licensed right now?". It is safe for concurrent use: a
// licence installed from the console replaces the current one without a restart.
type Manager struct {
	enforced  bool
	vendorKey string
	now       func() time.Time

	mu      sync.RWMutex
	raw     string
	source  string
	payload *Payload
	loadErr error
}

// New builds a Manager. vendorKey "" means an unrestricted community build. A non-empty licence
// here comes from the environment and takes precedence over one installed from the console.
func New(vendorKey, licence string) *Manager {
	m := &Manager{now: time.Now, vendorKey: vendorKey}
	if vendorKey == "" {
		return m
	}
	m.enforced = true
	if strings.TrimSpace(licence) != "" {
		m.set(licence, SourceEnv)
	}
	return m
}

// FromEnvironment reports whether the licence is set on the server, so the console cannot change it.
func (m *Manager) FromEnvironment() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.source == SourceEnv
}

// Install replaces a console-installed licence ("" removes it). It does nothing to a licence set
// in the environment or on a community build. Call Verify first to reject a bad key.
func (m *Manager) Install(licence string) {
	if !m.enforced || m.FromEnvironment() {
		return
	}
	licence = strings.TrimSpace(licence)
	m.mu.RLock()
	same := licence == m.raw
	m.mu.RUnlock()
	if same {
		return
	}
	if licence == "" {
		m.mu.Lock()
		m.raw, m.source, m.payload, m.loadErr = "", "", nil, nil
		m.mu.Unlock()
		return
	}
	m.set(licence, SourceConsole)
}

func (m *Manager) set(licence, source string) {
	p, err := Verify(m.vendorKey, licence)
	m.mu.Lock()
	m.raw, m.source, m.payload, m.loadErr = strings.TrimSpace(licence), source, p, err
	m.mu.Unlock()
}

// Check verifies a licence against this build's vendor key and refuses one past its grace period.
func (m *Manager) Check(licence string) (*Payload, error) {
	p, err := Verify(m.vendorKey, licence)
	if err != nil {
		return nil, err
	}
	if !m.now().Before(p.ExpiresAt.Add(Grace)) {
		return nil, errors.New("this licence expired on " + p.ExpiresAt.Format("2006-01-02"))
	}
	return p, nil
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
	m.mu.RLock()
	defer m.mu.RUnlock()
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
	Source    string     `json:"source,omitempty"` // environment or console; empty when none is installed
}

func (m *Manager) Status() Status {
	s := Status{Enforced: m.enforced, Features: []string{}}
	m.mu.RLock()
	defer m.mu.RUnlock()
	s.Source = m.source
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
