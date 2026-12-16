// Package config loads runtime configuration from PROVOST_* environment variables.
package config

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL          string
	Addr                 string
	Role                 string // all | api | worker
	LogLevel             string
	DBMaxConns           int32
	DBMinConns           int32
	RequestTimeout       time.Duration
	MaxBodyBytes         int64
	RateLimitRPS         float64 // per API token; 0 disables
	RateLimitBurst       int
	WorkerConcurrency    int
	AllowPrivateWebhooks bool
	MCPEnabled           bool
	OAuthConsentURL      string   // where /oauth/authorize sends the browser (default <public>/oauth/consent)
	Licence              string   // signed enterprise licence (PROVOST_LICENCE or PROVOST_LICENCE_FILE)
	LicenceVendorKey     string   // overrides the compiled-in vendor key (tests)
	PublicURL            string   // external base URL; required for SSO redirects
	SecretKey            string   // encrypts stored secrets (SSO client secrets)
	SecretKeyPrevious    []string // still-readable old keys during a rotation
	AuditRetentionDays   int      // drop audit partitions wholly older than this (0 = keep forever)
	SMTPHost             string   // outbound email; empty disables email notifications
	SMTPPort             int
	SMTPUsername         string
	SMTPPassword         string
	SMTPFrom             string // From address, e.g. "Provost <support@example.com>"
	SMTPSecurity         string // starttls (default) | tls | none
	InboundAddress       string // address people reply to (Reply-To); also used to spot our own mail
	TicketURLTemplate    string // e.g. https://app.example.com/tickets/{ref}
	MaxAttachmentBytes   int64
	SSOReturnURLs        []string
	SessionTTL           time.Duration
	TrustProxy           bool          // honour X-Forwarded-For (one trusted proxy)
	ClientIPHeader       string        // header a platform proxy always sets to the client address (e.g. Fly-Client-IP); wins over TrustProxy
	MaxTokenDays         int           // cap on API token lifetime (0 = unlimited)
	DefaultTokenDays     int           // lifetime when the caller gives none
	AssertionTTL         time.Duration // lifetime of tokens issued for key-pair logins
	MCPAllowedOrigins    []string      // browser origins allowed to call /mcp (non-browser clients send none)
	AIProvider           string        // portal assistant: anthropic (default) | openai (any OpenAI-compatible endpoint)
	AIAPIKey             string        // the operator's own key; the assistant stays rule-based without it
	AIModel              string        // required for openai; anthropic has a default
	AIBaseURL            string        // override the provider's address
}

func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:          os.Getenv("PROVOST_DATABASE_URL"),
		Addr:                 str("PROVOST_ADDR", ":8080"),
		Role:                 str("PROVOST_ROLE", "all"),
		LogLevel:             str("PROVOST_LOG_LEVEL", "info"),
		DBMaxConns:           int32(num("PROVOST_DB_MAX_CONNS", max(10, 4*runtime.NumCPU()))),
		DBMinConns:           int32(num("PROVOST_DB_MIN_CONNS", 2)),
		RequestTimeout:       dur("PROVOST_REQUEST_TIMEOUT", 15*time.Second),
		MaxBodyBytes:         int64(num("PROVOST_MAX_BODY_BYTES", 1<<20)),
		RateLimitRPS:         float("PROVOST_RATE_LIMIT_RPS", 100),
		RateLimitBurst:       num("PROVOST_RATE_LIMIT_BURST", 200),
		WorkerConcurrency:    num("PROVOST_WORKER_CONCURRENCY", 8),
		AllowPrivateWebhooks: strings.EqualFold(os.Getenv("PROVOST_ALLOW_PRIVATE_WEBHOOKS"), "true"),
		PublicURL:            strings.TrimRight(os.Getenv("PROVOST_PUBLIC_URL"), "/"),
		OAuthConsentURL:      os.Getenv("PROVOST_OAUTH_CONSENT_URL"),
		Licence:              readLicence(),
		SecretKey:            os.Getenv("PROVOST_SECRET_KEY"),
		SecretKeyPrevious:    splitList(os.Getenv("PROVOST_SECRET_KEY_PREVIOUS")),
		AuditRetentionDays:   num("PROVOST_AUDIT_RETENTION_DAYS", 0),
		SMTPHost:             os.Getenv("PROVOST_SMTP_HOST"),
		SMTPPort:             num("PROVOST_SMTP_PORT", 587),
		SMTPUsername:         os.Getenv("PROVOST_SMTP_USERNAME"),
		SMTPPassword:         os.Getenv("PROVOST_SMTP_PASSWORD"),
		SMTPFrom:             os.Getenv("PROVOST_SMTP_FROM"),
		SMTPSecurity:         strings.ToLower(str("PROVOST_SMTP_SECURITY", "starttls")),
		InboundAddress:       os.Getenv("PROVOST_INBOUND_ADDRESS"),
		TicketURLTemplate:    os.Getenv("PROVOST_TICKET_URL_TEMPLATE"),
		MaxAttachmentBytes:   int64(num("PROVOST_MAX_ATTACHMENT_BYTES", 10<<20)),
		SSOReturnURLs:        splitList(os.Getenv("PROVOST_SSO_RETURN_URLS")),
		SessionTTL:           dur("PROVOST_SESSION_TTL", 8*time.Hour),
		TrustProxy:           strings.EqualFold(os.Getenv("PROVOST_TRUST_PROXY"), "true"),
		ClientIPHeader:       strings.TrimSpace(os.Getenv("PROVOST_CLIENT_IP_HEADER")),
		MaxTokenDays:         num("PROVOST_MAX_TOKEN_DAYS", 365),
		DefaultTokenDays:     num("PROVOST_DEFAULT_TOKEN_DAYS", 90),
		AssertionTTL:         dur("PROVOST_ASSERTION_TOKEN_TTL", 15*time.Minute),
		MCPEnabled:           !strings.EqualFold(os.Getenv("PROVOST_MCP_ENABLED"), "false"),
		MCPAllowedOrigins:    splitList(os.Getenv("PROVOST_MCP_ALLOWED_ORIGINS")),
		AIProvider:           strings.ToLower(str("PROVOST_AI_PROVIDER", "anthropic")),
		AIAPIKey:             os.Getenv("PROVOST_AI_API_KEY"),
		AIModel:              os.Getenv("PROVOST_AI_MODEL"),
		AIBaseURL:            os.Getenv("PROVOST_AI_BASE_URL"),
	}
	if c.AIProvider != "anthropic" && c.AIProvider != "openai" {
		return nil, fmt.Errorf("PROVOST_AI_PROVIDER must be anthropic or openai (got %q)", c.AIProvider)
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("PROVOST_DATABASE_URL is required")
	}
	if c.SMTPHost != "" && c.SMTPFrom == "" {
		return nil, fmt.Errorf("PROVOST_SMTP_FROM is required when PROVOST_SMTP_HOST is set")
	}
	switch c.SMTPSecurity {
	case "starttls", "tls", "none":
	default:
		return nil, fmt.Errorf("PROVOST_SMTP_SECURITY must be starttls, tls or none (got %q)", c.SMTPSecurity)
	}
	switch c.Role {
	case "all", "api", "worker":
	default:
		return nil, fmt.Errorf("PROVOST_ROLE must be all, api or worker (got %q)", c.Role)
	}
	return c, nil
}

func str(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func num(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func float(k string, def float64) float64 {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
	}
	return def
}

func dur(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func readLicence() string {
	if v := os.Getenv("PROVOST_LICENCE"); v != "" {
		return v
	}
	if f := os.Getenv("PROVOST_LICENCE_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return string(b)
		}
	}
	return ""
}
