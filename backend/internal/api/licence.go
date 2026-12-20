package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/config"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/licence"
)

// licenceReloadEvery is how soon other replicas pick up a licence installed from the console.
const licenceReloadEvery = time.Minute

// loadLicence reads the console-installed licence from the database. A licence set in the
// environment wins, and a community build has nothing to load.
func loadLicence(ctx context.Context, lic *licence.Manager, pool *pgxpool.Pool, log *slog.Logger) {
	if !lic.Enforced() || lic.FromEnvironment() {
		return
	}
	var raw string
	err := pool.QueryRow(ctx, `SELECT licence FROM instance_licence`).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		log.Warn("licence: could not read the installed licence", "err", err)
		return
	}
	lic.Install(raw)
}

// newLicence builds the licence manager and loads what is installed.
func newLicence(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) *licence.Manager {
	key := cfg.LicenceVendorKey
	if key == "" {
		key = licence.VendorKey
	}
	lic := licence.New(key, cfg.Licence)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	loadLicence(ctx, lic, pool, log)
	return lic
}

func (s *Server) getLicence(w http.ResponseWriter, _ *http.Request, _ *auth.Principal) error {
	httpx.WriteJSON(w, 200, s.lic.Status())
	return nil
}

// licenceChangeable refuses changes the console cannot make.
func (s *Server) licenceChangeable() error {
	if !s.lic.Enforced() {
		return httpx.NewError(http.StatusConflict, "community_build", "this is a community build: every feature is already available and there is no licence to install")
	}
	if s.lic.FromEnvironment() {
		return httpx.NewError(http.StatusConflict, "managed_by_environment", "the licence is set on the server with PROVOST_LICENCE or PROVOST_LICENCE_FILE; change it there")
	}
	return nil
}

func (s *Server) putLicence(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := s.licenceChangeable(); err != nil {
		return err
	}
	var in struct {
		Licence string `json:"licence"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	in.Licence = strings.Join(strings.Fields(in.Licence), "") // pasted keys often wrap across lines
	if in.Licence == "" || len(in.Licence) > 8192 {
		return httpx.Invalid(map[string]string{"licence": "paste the licence key you received"})
	}
	pl, err := s.lic.Check(in.Licence)
	if err != nil {
		return httpx.Invalid(map[string]string{"licence": err.Error()})
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO instance_licence (id, licence, installed_by) VALUES (true, $1, $2)
			ON CONFLICT (id) DO UPDATE SET licence=$1, installed_by=$2, installed_at=now()`, in.Licence, p.UserID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "licence.installed", EntityType: "licence",
			Data: map[string]any{"customer": pl.Customer, "features": pl.Features, "expires_at": pl.ExpiresAt}})
	})
	if err != nil {
		return err
	}
	s.lic.Install(in.Licence)
	return s.getLicence(w, r, p)
}

func (s *Server) deleteLicence(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := s.licenceChangeable(); err != nil {
		return err
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM instance_licence`); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "licence.removed", EntityType: "licence"})
	})
	if err != nil {
		return err
	}
	s.lic.Install("")
	return s.getLicence(w, r, p)
}
