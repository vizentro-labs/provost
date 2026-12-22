// Package api is the HTTP layer: routing, middleware and handlers.
package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
	"github.com/vizentro-labs/provost/internal/mcp"
	"github.com/vizentro-labs/provost/internal/notify"
	"github.com/vizentro-labs/provost/internal/secrets"
	"github.com/vizentro-labs/provost/internal/sso"
	"github.com/vizentro-labs/provost/internal/ticket"
	"github.com/vizentro-labs/provost/internal/ui"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
)

type Server struct {
	lic     *licence.Manager
	cfg     *config.Config
	pool    *pgxpool.Pool
	log     *slog.Logger
	auth    *auth.Store
	tickets *ticket.Service
	cmdb    *cmdb.Service
	metrics *Metrics
	monitor *Monitor
	limiter *Limiter
	stats   *ttlCache
	sso     *sso.Service
	notify  *notify.Service
	box     *secrets.Box
	ssoRate *Limiter
	// password sign-in: per address and account, and per address
	loginRate, loginIPRate *Limiter
	aiRate                 *Limiter     // model calls, per person
	outbound               *http.Client // calls to addresses an admin entered: public ones only
	aiHTTP                 *http.Client // calls to a model endpoint: public addresses only, longer timeout than webhooks
	mux                    *http.ServeMux
	agents                 *agentState // agent policies, limits and activity
	exporting              sync.Mutex  // one full export at a time
}

func NewServer(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) *Server {
	s := &Server{
		cfg: cfg, pool: pool, log: log,
		auth: auth.NewStore(pool), tickets: ticket.NewService(pool), cmdb: cmdb.NewService(pool),
		metrics: NewMetrics(), monitor: newMonitor(), limiter: NewLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst), stats: newTTLCache(),
		mux: http.NewServeMux(),
	}
	var box *secrets.Box
	if cfg.SecretKey != "" {
		var err error
		if box, err = secrets.New(cfg.SecretKey, cfg.SecretKeyPrevious...); err != nil {
			log.Error("secret key rejected; SSO disabled", "err", err)
		}
	}
	s.box = box
	s.lic = newLicence(cfg, pool, log)
	s.notify = NewNotifier(cfg, pool, box, log, s.lic)
	returnURLs := cfg.SSOReturnURLs
	if cfg.PublicURL != "" { // the bundled console is always an allowed return target
		returnURLs = append(slices.Clone(returnURLs), cfg.PublicURL+"/login")
	}
	s.sso = sso.New(pool, sso.Config{PublicURL: cfg.PublicURL, ReturnURLs: returnURLs, SessionTTL: cfg.SessionTTL,
		Box: box, Client: events.SafeHTTPClient(cfg.AllowPrivateWebhooks), AllowInsecure: cfg.AllowPrivateWebhooks})
	s.ssoRate = NewLimiter(0, 1)
	s.aiRate = NewLimiter(0.2, 10)
	s.loginRate, s.loginIPRate = NewLimiter(0.1, 10), NewLimiter(1, 100)
	ai := *events.SafeHTTPClient(cfg.AllowPrivateWebhooks)
	ai.Timeout = 28 * time.Second // the longest an admin may allow; each call also carries its own deadline
	s.aiHTTP = &ai
	if cfg.RateLimitRPS > 0 { // per client IP on the unauthenticated sign-in endpoints
		s.ssoRate = NewLimiter(5, 20)
	}
	if !s.lic.Enforced() {
		log.Info("licence: community build, enterprise features are not gated")
	} else if st := s.lic.Status(); !st.Valid {
		log.Warn("licence: enterprise features are disabled", "reason", st.Message)
	}
	s.agents = newAgentState()
	s.outbound = events.SafeHTTPClient(cfg.AllowPrivateWebhooks)
	s.startAgentLog()
	s.routes()
	ui.Mount(s.mux)
	if cfg.MCPEnabled {
		s.mountMCP()
	}
	return s
}

// gate refuses a handler with 402 unless the licence includes the feature.
func (s *Server) gate(feature string, h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if !s.lic.Allows(feature) {
			return httpx.NewError(http.StatusPaymentRequired, "licence_required", "this feature ("+feature+") needs an enterprise licence that includes it")
		}
		return h(w, r, p)
	}
}

// handler is a handler that reports failure by returning an error.
type handler func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error

// returnsSecret lists POST routes whose response carries a one-time secret (a
// token or private key). Their responses must never be memoised for Idempotency-Key
// replays, which would persist the secret in plaintext.
var returnsSecret = map[string]bool{
	"POST /api/v1/tokens":                     true,
	"POST /api/v1/tokens/{id}/rotate":         true,
	"POST /api/v1/service-accounts/{id}/keys": true,
	"POST /api/v1/webhooks":                   true, // the signing secret
	"POST /api/v1/oauth/authorize":            true, // the authorization code
}

type routeInfo struct{ pattern string }
type routeKey struct{}

// route registers pattern. scope "" means any authenticated principal; "-"
// means public. Idempotency-Key is honoured on POST routes.
func (s *Server) route(pattern, scope string, h handler) {
	public := scope == "-"
	isPost := strings.HasPrefix(pattern, "POST ")
	s.agents.known[pattern] = scope
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if ri, ok := r.Context().Value(routeKey{}).(*routeInfo); ok {
			ri.pattern = pattern
		}
		var p *auth.Principal
		if !public {
			// An approved agent action runs with the principal rebuilt from its record. The context
			// key is private to this package, so no request from outside can set it.
			approved, held := r.Context().Value(approvedKey{}).(*auth.Principal)
			if held {
				p = approved
			} else {
				var err error
				if p, err = s.auth.Authenticate(r.Context(), r.Header.Get("Authorization")); err != nil {
					httpx.WriteError(w, r, err)
					return
				}
				p.RequestID = httpx.RequestID(r.Context())
				p.IP = s.clientIP(r)
				if !p.AllowsIP(p.IP) {
					httpx.WriteError(w, r, httpx.Forbidden("this token may not be used from "+p.IP))
					return
				}
			}
			if scope != "" && !p.Has(scope) {
				httpx.WriteError(w, r, httpx.Forbidden("token lacks required scope: "+scope))
				return
			}
			if ok, retry := s.limiter.Allow(p.TokenID); !ok && !held {
				w.Header().Set("Retry-After", retry)
				httpx.WriteError(w, r, httpx.NewError(429, "rate_limited", "too many requests"))
				return
			}
			if p.Governed() && !held {
				sw := &statusWriter{ResponseWriter: w}
				w = sw
				done, ok := s.governAgent(sw, r, p, pattern, scope)
				defer done()
				if !ok {
					return
				}
			}
			r = r.WithContext(auth.With(r.Context(), p))
		}
		run := func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r, p); err != nil {
				httpx.WriteError(w, r, err)
			}
		}
		if isPost && !public && r.Header.Get("Idempotency-Key") != "" {
			if returnsSecret[pattern] {
				httpx.WriteError(w, r, httpx.BadRequest("Idempotency-Key is not supported here: this endpoint returns a secret, and a stored replay would keep it in the database"))
				return
			}
			s.idempotent(w, r, p, run)
			return
		}
		run(w, r)
	})
}

// clientIP is the caller's address. With PROVOST_CLIENT_IP_HEADER set, it is that
// header's value: for platforms whose proxy always overwrites it (Fly-Client-IP on
// Fly.io), so a client can't forge it. Otherwise X-Forwarded-For is honoured only
// when PROVOST_TRUST_PROXY=true (exactly one trusted proxy in front, which appends
// the address it saw as the LAST entry; earlier entries are client-supplied and
// forgeable). Token IP allowlists depend on this being right.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.ClientIPHeader != "" {
		if v := strings.TrimSpace(r.Header.Get(s.cfg.ClientIPHeader)); net.ParseIP(v) != nil {
			return v
		}
	}
	if s.cfg.TrustProxy {
		// A proxy may append its entry as a header line of its own, after the client's.
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// Handler returns the fully wrapped http.Handler.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = s.withTimeout(h)
	h = s.withMetricsAndLog(h)
	h = s.withRecover(h)
	h = s.withHSTS(h)
	return h
}

// withHSTS tells browsers to use HTTPS only, when the server is published over HTTPS.
// Plain-HTTP installs (local trials) never send it: it would lock browsers out.
func (s *Server) withHSTS(next http.Handler) http.Handler {
	if !strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://") {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler { // a stream that must not end as if it were complete
					panic(rec)
				}
				s.log.Error("panic", "panic", rec, "path", r.URL.Path)
				httpx.WriteError(w, r, httpx.NewError(500, "internal", "internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == exportPath { // it sets its own deadlines as it goes
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()
		limit := s.cfg.MaxBodyBytes
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/attachments") || strings.HasSuffix(r.URL.Path, "/import") || strings.HasSuffix(r.URL.Path, "/uploads")) {
			limit = s.cfg.MaxAttachmentBytes + 64<<10 // file plus multipart framing
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	n      int
}

func (w *statusWriter) WriteHeader(c int) {
	if w.status == 0 {
		w.status = c
	}
	w.ResponseWriter.WriteHeader(c)
}

// Unwrap lets http.ResponseController reach the connection, to extend a deadline.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.n += n
	return n, err
}

func (s *Server) withMetricsAndLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-ID")
		if id == "" || len(id) > 100 {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", id)
		ri := &routeInfo{pattern: "unmatched"}
		ctx := context.WithValue(httpx.WithRequestID(r.Context(), id), routeKey{}, ri)
		// Continue the caller's W3C trace if it sent one. With no exporter
		// configured the tracer is a no-op and this costs almost nothing.
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(r.Header))
		if sc := oteltrace.SpanContextFromContext(propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier(r.Header))); sc.IsValid() {
			ctx = context.WithValue(ctx, callerSpanKey{}, sc) // for agent traces, which go to the customer's backend and not the operator's
		}
		ctx, span := otel.Tracer("provost").Start(ctx, r.Method, oteltrace.WithSpanKind(oteltrace.SpanKindServer))
		defer span.End()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(ctx))
		if sw.status == 0 {
			sw.status = 200
		}
		d := time.Since(start)
		span.SetName(ri.pattern)
		span.SetAttributes(attribute.String("http.request.method", r.Method), attribute.String("http.route", ri.pattern),
			attribute.Int("http.response.status_code", sw.status), attribute.String("provost.request_id", id))
		if sw.status >= 500 {
			span.SetStatus(codes.Error, "server error")
		}
		s.metrics.Observe(ri.pattern, sw.status, d)
		lvl := slog.LevelInfo
		if sw.status >= 500 {
			lvl = slog.LevelError
		} else if ri.pattern == "GET /healthz" || ri.pattern == "GET /readyz" || ri.pattern == "GET /metrics" {
			lvl = slog.LevelDebug
		}
		attrs := []any{"method", r.Method, "path", r.URL.Path, "route", ri.pattern,
			"status", sw.status, "bytes", sw.n, "ms", float64(d.Microseconds()) / 1000, "request_id", id}
		if sc := span.SpanContext(); sc.IsValid() {
			attrs = append(attrs, "trace_id", sc.TraceID().String())
		}
		s.log.Log(ctx, lvl, "request", attrs...)
	})
}

// mountMCP serves the Model Context Protocol endpoint at /mcp. Tool calls are
// dispatched back through the full REST handler chain (see package mcp).
func (s *Server) mountMCP() {
	m := mcp.New(s.Handler(), func(r *http.Request) (*mcp.Identity, error) {
		p, err := s.auth.Authenticate(r.Context(), r.Header.Get("Authorization"))
		if err != nil {
			return nil, err
		}
		if !p.AllowsIP(s.clientIP(r)) {
			return nil, mcp.ErrForbidden
		}
		if (p.Governed() && p.AgentsPaused) || (p.MCPAgentsOnly && !p.Governed()) {
			return nil, mcp.ErrForbidden
		}
		id := &mcp.Identity{Scopes: p.Scopes}
		if p.Governed() {
			pol, err := s.agentPolicy(r.Context(), p)
			if err != nil {
				return nil, err
			}
			id.Denied = func(t *mcp.Tool) bool {
				return pol != nil && pol.deniedAlways(agentAction(t.Method+" "+t.Path, t.Scope))
			}
		}
		return id, nil
	}, s.cfg.MCPAllowedOrigins, "1")
	m.ResourceMetadata = func(r *http.Request) string { return s.baseURL(r) + "/.well-known/oauth-protected-resource/mcp" }
	m.ClientIPHeader = s.cfg.ClientIPHeader
	s.mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if ri, ok := r.Context().Value(routeKey{}).(*routeInfo); ok {
			ri.pattern = "POST /mcp"
		}
		m.ServeHTTP(w, r)
	})
}
