package api

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/automation"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Service accounts and agents are non-human users (kind "service" for
// automation, "agent" for AI agents). They have an accountable human owner,
// never sign in through SSO, authenticate with scoped API tokens or key pairs,
// and appear in the audit log like anyone else.

type serviceAccount struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Kind        string     `json:"kind"`
	Role        string     `json:"role"`
	Active      bool       `json:"active"`
	OwnerID     *uuid.UUID `json:"owner_id"`
	CreatedAt   time.Time  `json:"created_at"`
}

const saCols = `id, name, description, kind, role, active, owner_id, created_at`

func scanSA(r pgx.Row) (*serviceAccount, error) {
	var a serviceAccount
	err := r.Scan(&a.ID, &a.Name, &a.Description, &a.Kind, &a.Role, &a.Active, &a.OwnerID, &a.CreatedAt)
	return &a, err
}

func (s *Server) listServiceAccounts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	// The built-in automation actor is left out: it stays inactive, so nobody signs in or holds tokens as it.
	rows, err := s.pool.Query(r.Context(), `SELECT `+saCols+` FROM users WHERE workspace_id=$1 AND kind <> 'human' AND email <> $2 ORDER BY created_at DESC LIMIT 500`, p.WorkspaceID, automation.ActorEmail)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*serviceAccount{}
	for rows.Next() {
		a, err := scanSA(rows)
		if err != nil {
			return err
		}
		out = append(out, a)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) getServiceAccount(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	a, err := scanSA(s.pool.QueryRow(r.Context(), `SELECT `+saCols+` FROM users WHERE workspace_id=$1 AND id=$2 AND kind <> 'human'`, p.WorkspaceID, id))
	if err == pgx.ErrNoRows {
		return httpx.NotFound("service account")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, a)
	return nil
}

func (s *Server) checkOwner(r *http.Request, tx pgx.Tx, ws uuid.UUID, owner *uuid.UUID, f map[string]string) error {
	if owner == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE workspace_id=$1 AND id=$2 AND active AND kind='human')`, ws, *owner).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		f["owner_id"] = "must be an active human user"
	}
	return nil
}

func (s *Server) createServiceAccount(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Kind        string     `json:"kind"`
		Role        string     `json:"role"`
		OwnerID     *uuid.UUID `json:"owner_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 200 {
		f["name"] = "required, at most 200 characters"
	}
	if len(in.Description) > 500 {
		f["description"] = "at most 500 characters"
	}
	if in.Kind == "" {
		in.Kind = "service"
	}
	if in.Kind != "service" && in.Kind != "agent" {
		f["kind"] = "must be service (automation) or agent (AI agent)"
	}
	if in.Role == "" {
		in.Role = "agent"
	}
	if !slices.Contains(roles, in.Role) {
		f["role"] = "must be admin, agent or requester"
	}
	if in.OwnerID == nil {
		in.OwnerID = &p.UserID // accountable human by default
	}
	var a *serviceAccount
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if err := s.checkOwner(r, tx, p.WorkspaceID, in.OwnerID, f); err != nil {
			return err
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		id := uuid.Must(uuid.NewV7())
		var err error
		a, err = scanSA(tx.QueryRow(r.Context(), `
			INSERT INTO users (id, workspace_id, email, name, kind, role, description, owner_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+saCols,
			id, p.WorkspaceID, "sa-"+strings.ReplaceAll(id.String(), "-", "")[:16]+"@service-accounts.invalid", in.Name, in.Kind, in.Role, in.Description, in.OwnerID))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "service_account.created", EntityType: "user", EntityID: &a.ID,
			Data: map[string]any{"name": a.Name, "kind": a.Kind, "role": a.Role, "owner_id": a.OwnerID}})
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, a)
	return nil
}

func (s *Server) patchServiceAccount(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name        *string              `json:"name"`
		Description *string              `json:"description"`
		Role        *string              `json:"role"`
		Active      *bool                `json:"active"`
		OwnerID     httpx.Opt[uuid.UUID] `json:"owner_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name != nil && (strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 200) {
		f["name"] = "required, at most 200 characters"
	}
	if in.Description != nil && len(*in.Description) > 500 {
		f["description"] = "at most 500 characters"
	}
	if in.Role != nil && !slices.Contains(roles, *in.Role) {
		f["role"] = "must be admin, agent or requester"
	}
	var a *serviceAccount
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		cur, err := scanSA(tx.QueryRow(r.Context(), `SELECT `+saCols+` FROM users WHERE workspace_id=$1 AND id=$2 AND kind <> 'human' FOR UPDATE`, p.WorkspaceID, id))
		if err == pgx.ErrNoRows {
			return httpx.NotFound("service account")
		}
		if err != nil {
			return err
		}
		if in.OwnerID.Set {
			cur.OwnerID = in.OwnerID.Val
			if err := s.checkOwner(r, tx, p.WorkspaceID, cur.OwnerID, f); err != nil {
				return err
			}
		}
		if len(f) > 0 {
			return httpx.Invalid(f)
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
		}
		if in.Description != nil {
			cur.Description = *in.Description
		}
		if in.Role != nil {
			cur.Role = *in.Role
		}
		if in.Active != nil {
			cur.Active = *in.Active
		}
		a, err = scanSA(tx.QueryRow(r.Context(), `UPDATE users SET name=$3, description=$4, role=$5, active=$6, owner_id=$7, updated_at=now(),
			custom_role_id = CASE WHEN $8 THEN NULL ELSE custom_role_id END
			WHERE workspace_id=$1 AND id=$2 RETURNING `+saCols, p.WorkspaceID, id, cur.Name, cur.Description, cur.Role, cur.Active, cur.OwnerID, in.Role != nil))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "service_account.updated", EntityType: "user", EntityID: &id,
			Data: map[string]any{"name": a.Name, "role": a.Role, "active": a.Active, "owner_id": a.OwnerID}})
	})
	if err != nil {
		return err
	}
	s.auth.InvalidateAll()
	httpx.WriteJSON(w, 200, a)
	return nil
}

// --------------------------------------------------------------- key pairs

type keyDTO struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Algorithm   string     `json:"algorithm"`
	Fingerprint string     `json:"fingerprint"`
	ExpiresAt   *time.Time `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

const keyCols = `id, name, algorithm, fingerprint, expires_at, last_used_at, created_at`

func scanKey(r pgx.Row) (*keyDTO, error) {
	var k keyDTO
	err := r.Scan(&k.ID, &k.Name, &k.Algorithm, &k.Fingerprint, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedAt)
	return &k, err
}

// parsePublicKey accepts a PKIX PEM public key and returns the key, the JWS
// algorithm to use with it, and its fingerprint. Weak keys are rejected.
func parsePublicKey(pemText, wantAlg string) (crypto.PublicKey, string, string, error) {
	blk, _ := pem.Decode([]byte(pemText))
	if blk == nil || blk.Type != "PUBLIC KEY" {
		return nil, "", "", errors.New(`provide a PEM "PUBLIC KEY" (PKIX / SubjectPublicKeyInfo) block`)
	}
	pub, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, "", "", errors.New("not a valid public key")
	}
	var alg string
	switch k := pub.(type) {
	case ed25519.PublicKey:
		alg = "EdDSA"
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			alg = "ES256"
		case elliptic.P384():
			alg = "ES384"
		default:
			return nil, "", "", errors.New("only P-256 and P-384 EC keys are supported")
		}
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return nil, "", "", errors.New("RSA keys must be at least 2048 bits")
		}
		alg = "RS256"
		if wantAlg == "PS256" {
			alg = "PS256"
		}
	default:
		return nil, "", "", errors.New("unsupported key type")
	}
	if wantAlg != "" && wantAlg != alg {
		return nil, "", "", fmt.Errorf("algorithm %s does not match this key (%s)", wantAlg, alg)
	}
	sum := sha256.Sum256(blk.Bytes)
	return pub, alg, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name          string `json:"name"`
		PublicKey     string `json:"public_key"`
		Algorithm     string `json:"algorithm"`
		Generate      bool   `json:"generate"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	f := map[string]string{}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 100 {
		f["name"] = "required, at most 100 characters"
	}
	var expires *time.Time
	if in.ExpiresInDays != nil {
		if *in.ExpiresInDays < 1 || *in.ExpiresInDays > 3650 {
			f["expires_in_days"] = "must be between 1 and 3650"
		} else {
			t := time.Now().AddDate(0, 0, *in.ExpiresInDays)
			expires = &t
		}
	}
	var privatePEM string
	if in.Generate {
		if in.PublicKey != "" {
			f["generate"] = "either generate a key pair or supply public_key"
		}
		var priv crypto.PrivateKey
		var pub crypto.PublicKey
		switch in.Algorithm {
		case "", "EdDSA":
			pub, priv, err = ed25519.GenerateKey(rand.Reader)
		case "ES256":
			k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			pub, priv, err = &k.PublicKey, k, e
		case "RS256", "PS256":
			k, e := rsa.GenerateKey(rand.Reader, 3072)
			pub, priv, err = &k.PublicKey, k, e
		default:
			f["algorithm"] = "must be EdDSA, ES256, RS256 or PS256"
		}
		if err != nil {
			return err
		}
		if priv != nil {
			der, e := x509.MarshalPKCS8PrivateKey(priv)
			if e != nil {
				return e
			}
			privatePEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
			pubDER, _ := x509.MarshalPKIXPublicKey(pub)
			in.PublicKey = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
		}
	}
	var pub crypto.PublicKey
	var alg, fp string
	if len(f) == 0 {
		if pub, alg, fp, err = parsePublicKey(in.PublicKey, in.Algorithm); err != nil {
			f["public_key"] = err.Error()
		}
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	jwk, err := json.Marshal(jose.JSONWebKey{Key: pub, Algorithm: alg, Use: "sig"})
	if err != nil {
		return err
	}
	var k *keyDTO
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var kind string
		if err := tx.QueryRow(r.Context(), `SELECT kind FROM users WHERE workspace_id=$1 AND id=$2 AND active`, p.WorkspaceID, id).Scan(&kind); err != nil {
			if err == pgx.ErrNoRows {
				return httpx.NotFound("service account")
			}
			return err
		}
		if kind == "human" {
			return httpx.Invalid(map[string]string{"id": "key-pair authentication is for service accounts and agents; people use SSO or personal access tokens"})
		}
		kid := uuid.Must(uuid.NewV7())
		k, err = scanKey(tx.QueryRow(r.Context(), `
			INSERT INTO user_keys (id, workspace_id, user_id, name, algorithm, public_jwk, fingerprint, expires_at, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+keyCols, kid, p.WorkspaceID, id, in.Name, alg, jwk, fp, expires, p.UserID))
		if err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "key.created", EntityType: "key", EntityID: &k.ID,
			Data: map[string]any{"user_id": id, "name": in.Name, "algorithm": alg, "fingerprint": fp, "generated": in.Generate}})
	})
	if err != nil {
		return err
	}
	out := map[string]any{"key": k}
	if privatePEM != "" {
		out["private_key"] = privatePEM // returned once; Provost keeps only the public half
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 201, out)
	return nil
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+keyCols+` FROM user_keys WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL ORDER BY created_at DESC`, p.WorkspaceID, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*keyDTO{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return err
		}
		out = append(out, k)
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return rows.Err()
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	kid, err := pathUUID(r, "key_id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE user_keys SET revoked_at=now() WHERE workspace_id=$1 AND user_id=$2 AND id=$3 AND revoked_at IS NULL`, p.WorkspaceID, id, kid)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("key")
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "key.revoked", EntityType: "key", EntityID: &kid, Data: map[string]any{"user_id": id}})
	})
	if err != nil {
		return err
	}
	// Sessions minted from this key keep working until they expire (<= PROVOST_ASSERTION_TOKEN_TTL).
	w.WriteHeader(204)
	return nil
}
