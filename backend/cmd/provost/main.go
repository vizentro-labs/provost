// Command provost runs the Provost server and its admin tasks.
//
//	provost serve      run the API and/or workers (PROVOST_ROLE=all|api|worker)
//	provost migrate    apply database migrations and exit; `migrate down --steps N --yes` reverts (destroys data)
//	provost bootstrap  create a workspace + admin user and print an API token
//	provost rekey      re-encrypt stored secrets under PROVOST_SECRET_KEY (after a key rotation)
//	provost seed-demo  fill an empty workspace with a made-up company's data, for demos and trying things out
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/api"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/demo"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/secrets"
	"github.com/vizentro-labs/provost/internal/telemetry"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: provost <serve|migrate|bootstrap|rekey|seed-demo> [flags]")
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	log := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "serve":
		shutdown, terr := telemetry.Setup(ctx, "dev")
		if terr != nil {
			log.Error("tracing disabled", "err", terr)
			shutdown = func(context.Context) error { return nil }
		}
		err = serve(ctx, cfg, log)
		fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = shutdown(fctx)
		cancel()
	case "migrate":
		err = migrate(ctx, cfg, log, os.Args[2:])
	case "bootstrap":
		err = bootstrap(ctx, cfg, os.Args[2:])
	case "set-password":
		err = setPassword(ctx, cfg, os.Args[2:])
	case "rekey":
		err = rekey(ctx, cfg, log)
	case "seed-demo":
		err = seedDemo(ctx, cfg, os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

func migrate(ctx context.Context, cfg *config.Config, log *slog.Logger, args []string) error {
	if len(args) > 0 && args[0] == "down" {
		fs := flag.NewFlagSet("migrate down", flag.ExitOnError)
		steps := fs.Int("steps", 1, "how many of the newest migrations to revert")
		yes := fs.Bool("yes", false, "confirm that reverting drops tables and columns (take a backup first)")
		_ = fs.Parse(args[1:])
		if !*yes {
			return errors.New("migrate down drops tables and columns: back up first (see docs/OPERATIONS.md) and pass --yes")
		}
		pool, err := db.Open(ctx, cfg.DatabaseURL, 2, 1)
		if err != nil {
			return err
		}
		defer pool.Close()
		done, err := db.MigrateDown(ctx, pool, *steps)
		log.Info("migrations reverted", "versions", done)
		return err
	} else if len(args) > 0 {
		return fmt.Errorf("unknown migrate argument %q (only \"down\" is supported)", args[0])
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	done, err := db.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	log.Info("migrations applied", "count", len(done), "versions", done)
	return nil
}

// workerHealth is all a worker serves: the two probes an orchestrator needs, with the API's answers.
func workerHealth(ping func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := ping(ctx); err != nil {
			httpx.WriteError(w, r, httpx.NewError(503, "not_ready", "database unavailable"))
			return
		}
		httpx.WriteJSON(w, 200, map[string]string{"status": "ready"})
	})
	return mux
}

func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.DBMinConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	if os.Getenv("PROVOST_AUTO_MIGRATE") != "false" {
		done, err := db.Migrate(ctx, pool)
		if err != nil {
			return err
		}
		if len(done) > 0 {
			log.Info("migrations applied", "versions", done)
		}
	}
	if _, err := pool.Exec(ctx, `SELECT provost_ensure_audit_partitions(3)`); err != nil {
		return fmt.Errorf("audit partitions: %w", err)
	}

	workersDone := make(chan struct{})
	if cfg.Role == "all" || cfg.Role == "worker" {
		go func() { defer close(workersDone); api.RunWorkers(ctx, cfg, pool, log) }()
	} else {
		close(workersDone)
	}

	var srvErr error
	httpDone := make(chan struct{})
	var empty bool
	if err := pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM workspaces)`).Scan(&empty); err == nil && empty {
		log.Warn("this server is not set up yet: the first person to open it creates the admin account, so finish setup before others can reach it")
	}
	handler := workerHealth(pool.Ping)
	if cfg.Role != "worker" {
		apiServer := api.NewServer(cfg, pool, log)
		go apiServer.RunMonitor(ctx)
		defer apiServer.Close()
		handler = apiServer.Handler()
	}
	srv := &http.Server{
		Addr: cfg.Addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second,
	}
	go func() {
		defer close(httpDone)
		log.Info("listening", "addr", cfg.Addr, "role", cfg.Role)
		err := srv.ListenAndServe()
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			return
		}
		if cfg.Role == "worker" { // an API on the same host may hold the port; the jobs do not need it
			log.Warn("health endpoints are not available, background jobs keep running", "error", err)
			return
		}
		srvErr = err
	}()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	<-httpDone
	if srvErr != nil {
		return srvErr
	}
	<-ctx.Done()
	<-workersDone
	log.Info("shutdown complete")
	return nil
}

func bootstrap(ctx context.Context, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ExitOnError)
	slug := fs.String("workspace", "default", "workspace slug")
	wsName := fs.String("workspace-name", "Default", "workspace display name")
	email := fs.String("email", "", "admin email (required)")
	name := fs.String("name", "Admin", "admin display name")
	tokenName := fs.String("token-name", "bootstrap", "name for the generated API token")
	ifEmpty := fs.Bool("if-empty", false, "do nothing when an admin already exists (safe to run on every deploy)")
	tokenEnv := fs.String("token-env", "", "read the admin token from this environment variable instead of generating one (nothing is printed)")
	_ = fs.Parse(args)
	if *email == "" {
		*email = os.Getenv("PROVOST_BOOTSTRAP_EMAIL")
	}
	if *email == "" {
		return errors.New("--email (or PROVOST_BOOTSTRAP_EMAIL) is required")
	}
	supplied := ""
	if *tokenEnv != "" {
		supplied = os.Getenv(*tokenEnv)
		if err := checkSuppliedToken(supplied); err != nil {
			return fmt.Errorf("%s: %w", *tokenEnv, err)
		}
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	if *ifEmpty {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin' AND kind = 'human')`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			fmt.Println("bootstrap: an admin already exists, nothing to do")
			return nil
		}
	}
	return bootstrapAdmin(ctx, pool, *slug, *wsName, *email, *name, *tokenName, supplied)
}

// checkSuppliedToken makes sure an operator-provided token has the shape and entropy of a generated one.
func checkSuppliedToken(t string) error {
	if !strings.HasPrefix(t, auth.TokenPrefix) {
		return fmt.Errorf("must start with %q", auth.TokenPrefix)
	}
	if len(t) < len(auth.TokenPrefix)+43 {
		return errors.New("too short: use at least 43 random characters after the prefix (e.g. the output of `provost-token` style generators)")
	}
	return nil
}

func bootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, slug, wsName, email, name, tokenName, supplied string) error {
	plain, hash, prefix := auth.NewToken()
	if supplied != "" {
		plain, hash, prefix = supplied, auth.Hash(supplied), supplied[:len(auth.TokenPrefix)+6]
	}
	err := db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		wsID := uuid.Must(uuid.NewV7())
		if err := tx.QueryRow(ctx, `
			INSERT INTO workspaces (id, slug, name) VALUES ($1,$2,$3)
			ON CONFLICT (slug) DO UPDATE SET slug = EXCLUDED.slug RETURNING id`, wsID, slug, wsName).Scan(&wsID); err != nil {
			return err
		}
		// Every workspace starts with a "Service Desk" team that catches anything no rule routes elsewhere.
		deskID := uuid.Must(uuid.NewV7())
		if err := tx.QueryRow(ctx, `
			INSERT INTO teams (id, workspace_id, name) VALUES ($1,$2,'Service Desk')
			ON CONFLICT (workspace_id, name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, deskID, wsID).Scan(&deskID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET default_team_id = $2 WHERE id = $1 AND default_team_id IS NULL`, wsID, deskID); err != nil {
			return err
		}
		userID := uuid.Must(uuid.NewV7())
		if err := tx.QueryRow(ctx, `
			INSERT INTO users (id, workspace_id, email, name, kind, role) VALUES ($1,$2,$3,$4,'human','admin')
			ON CONFLICT (workspace_id, email) DO UPDATE SET role = 'admin', active = true RETURNING id`,
			userID, wsID, email, name).Scan(&userID); err != nil {
			return err
		}
		tokenID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, workspace_id, user_id, name, prefix, token_hash)
			VALUES ($1,$2,$3,$4,$5,$6)`, tokenID, wsID, userID, tokenName, prefix, hash); err != nil {
			return err
		}
		return audit.Record(ctx, tx, wsID, nil, audit.Entry{Action: "bootstrap", EntityType: "user", EntityID: &userID,
			Data: map[string]any{"email": email, "token_id": tokenID}})
	})
	if err != nil {
		return err
	}
	if supplied != "" {
		fmt.Printf("workspace: %s\nadmin:     %s\ntoken:     (the one you supplied)\n", slug, email)
		return nil
	}
	fmt.Printf("workspace: %s\nadmin:     %s\ntoken:     %s\n\nStore this token now; it cannot be shown again.\n", slug, email, plain)
	return nil
}

// setPassword gives a person a password from the server itself: for a forgotten password, or for an
// install made before passwords existed. The password is read from PROVOST_NEW_PASSWORD or standard input.
func setPassword(ctx context.Context, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("set-password", flag.ExitOnError)
	email := fs.String("email", "", "the person's email (required)")
	_ = fs.Parse(args)
	password := os.Getenv("PROVOST_NEW_PASSWORD")
	if password == "" {
		fmt.Fprint(os.Stderr, "New password (it is shown as you type): ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no password given")
		}
		password = strings.TrimRight(line, "\r\n")
	}
	if *email == "" {
		return errors.New("--email is required")
	}
	if why := auth.CheckPasswordRules(password); why != "" {
		return errors.New("password: " + why)
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	tag, err := pool.Exec(ctx, `UPDATE users SET password_hash=$2, updated_at=now() WHERE email=$1 AND kind='human'`, *email, auth.HashPassword(password))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("no person with email %q", *email)
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens t SET revoked_at=now() FROM users u
		WHERE u.id=t.user_id AND u.email=$1 AND t.kind='session' AND t.revoked_at IS NULL`, *email); err != nil {
		return err
	}
	fmt.Println("password set for", *email)
	return nil
}

// seedDemo fills an empty workspace with demo data. It never touches a workspace that already has any.
func seedDemo(ctx context.Context, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("seed-demo", flag.ExitOnError)
	o := demo.Options{}
	fs.StringVar(&o.Workspace, "workspace", "default", "workspace slug (bootstrap it first)")
	fs.IntVar(&o.Tickets, "tickets", 700, "how many incidents and requests to create")
	fs.IntVar(&o.Days, "days", 120, "how far back the history goes")
	ifEmpty := fs.Bool("if-empty", false, "succeed quietly when the demo data is already there (safe to run on every start)")
	leadEnv := fs.String("lead-token-env", "", "environment variable holding a sign-in token to give the demo team lead")
	agentEnv := fs.String("agent-token-env", "", "environment variable holding a sign-in token to give the demo agent")
	passwordEnv := fs.String("password-env", "", "environment variable holding a password to give the people who got a demo token, and the admin")
	userEnv := fs.String("user-token-env", "", "environment variable holding a sign-in token to give the demo end user")
	_ = fs.Parse(args)
	for _, t := range []struct {
		env string
		to  *string
	}{{*leadEnv, &o.LeadToken}, {*agentEnv, &o.AgentToken}, {*userEnv, &o.UserToken}} {
		if t.env == "" {
			continue
		}
		*t.to = os.Getenv(t.env)
		if err := checkSuppliedToken(*t.to); err != nil {
			return fmt.Errorf("%s: %w", t.env, err)
		}
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, 8, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `SELECT provost_ensure_audit_partitions(3)`); err != nil {
		return err
	}
	started := time.Now()
	// Demo only: the people you can look through get a password for the normal sign-in screen.
	setDemoPasswords := func() error {
		password := os.Getenv(*passwordEnv)
		if *passwordEnv == "" || password == "" {
			return nil
		}
		_, err := pool.Exec(ctx, `UPDATE users u SET password_hash=$1 FROM workspaces w
			WHERE w.id=u.workspace_id AND w.slug=$2 AND u.password_hash IS NULL AND u.kind='human'
			AND (u.role='admin' OR u.email = ANY($3))`, auth.HashPassword(password), o.Workspace, []string{demo.LeadEmail, demo.AgentEmail, demo.UserEmail})
		return err
	}
	switch err := demo.Run(ctx, cfg, pool, o); {
	case errors.Is(err, demo.ErrSeeded) && *ifEmpty:
		if err := setDemoPasswords(); err != nil {
			return err
		}
		fmt.Println("seed-demo: the demo data is already there, nothing to do")
		return nil
	case err != nil:
		return err
	}
	if err := setDemoPasswords(); err != nil {
		return err
	}
	fmt.Printf("seed-demo: done in %s. People to look through: %s (lead), %s (agent), %s (end user)\n",
		time.Since(started).Round(time.Second), demo.LeadEmail, demo.AgentEmail, demo.UserEmail)
	return nil
}

// rekey re-encrypts every stored secret under PROVOST_SECRET_KEY. Rotation:
//  1. set PROVOST_SECRET_KEY=<new> and PROVOST_SECRET_KEY_PREVIOUS=<old>, restart
//  2. run `provost rekey`
//  3. drop PROVOST_SECRET_KEY_PREVIOUS once it reports 0 failures.
func rekey(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	if cfg.SecretKey == "" {
		return errors.New("PROVOST_SECRET_KEY is not set")
	}
	box, err := secrets.New(cfg.SecretKey, cfg.SecretKeyPrevious...)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	changed, failed := 0, 0
	// every column sealed with the secret key: table, id column, sealed column. The id is the AAD.
	targets := []struct{ table, id, col string }{
		{"sso_providers", "id", "client_secret_enc"},
		{"notification_channels", "id", "url_enc"},
		{"workspace_ai", "workspace_id", "api_key_enc"},
		{"workspace_traces", "workspace_id", "headers_enc"},
		{"audit_streams", "id", "secret_enc"},
		{"data_exports", "id", "secret_enc"},
		{"asset_sources", "id", "secret_enc"},
	}
	err = db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		for _, t := range targets {
			rows, err := tx.Query(ctx, `SELECT `+t.id+`, `+t.col+` FROM `+t.table+` WHERE `+t.col+` IS NOT NULL FOR UPDATE`)
			if err != nil {
				return err
			}
			type row struct {
				id  uuid.UUID
				enc []byte
			}
			var all []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.enc); err != nil {
					return err
				}
				all = append(all, r)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for _, r := range all {
				enc, did, err := box.Rekey(r.enc, r.id[:])
				if err != nil {
					failed++
					log.Error("cannot decrypt secret with any configured key", "table", t.table, "id", r.id)
					continue
				}
				if did {
					if _, err := tx.Exec(ctx, `UPDATE `+t.table+` SET `+t.col+`=$2 WHERE `+t.id+`=$1`, r.id, enc); err != nil {
						return err
					}
					changed++
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	log.Info("rekey finished", "re_encrypted", changed, "failures", failed)
	if failed > 0 {
		return fmt.Errorf("%d secret(s) could not be decrypted; add the key that encrypted them to PROVOST_SECRET_KEY_PREVIOUS", failed)
	}
	return nil
}
