package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/assistant"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/events"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// The assistant only works with a model key. An admin brings their own (stored encrypted, never shown again);
// a self-hosting operator may instead set PROVOST_AI_API_KEY. With neither, nobody can send the assistant a message.

const notConfiguredAI = "The assistant is not set up. An admin needs to connect an AI key under Admin, AI assistant."

// aiConfigFor returns the model settings in force for a workspace and where they came from:
// "workspace" (an admin's own key), "server" (the operator's environment) or "" (none).
func (s *Server) aiConfigFor(ctx context.Context, ws uuid.UUID) (assistant.Config, string, error) {
	var provider, model, base string
	var enc []byte
	var timeout int
	err := s.pool.QueryRow(ctx, `SELECT provider, model, base_url, api_key_enc, timeout_s FROM workspace_ai WHERE workspace_id=$1`, ws).Scan(&provider, &model, &base, &enc, &timeout)
	if err == nil {
		c := assistant.Config{Provider: provider, Model: model, BaseURL: base, HTTP: s.aiHTTP, Timeout: time.Duration(timeout) * time.Second}
		if len(enc) > 0 {
			if s.box == nil {
				return assistant.Config{}, "", nil // cannot decrypt without the secret key: treat as not configured
			}
			key, err := s.box.Open(enc, ws[:])
			if err != nil {
				s.log.Warn("assistant: cannot decrypt the workspace AI key (was PROVOST_SECRET_KEY changed?)", "workspace", ws)
				return assistant.Config{}, "", nil
			}
			c.APIKey = string(key)
		}
		if c.Enabled() {
			return c, "workspace", nil
		}
		return assistant.Config{}, "", nil
	}
	if err != pgx.ErrNoRows {
		return assistant.Config{}, "", err
	}
	c := s.aiConfig()
	c.HTTP = s.aiHTTP
	if c.Enabled() {
		return c, "server", nil
	}
	return assistant.Config{}, "", nil
}

type aiSettingsDTO struct {
	Provider   string     `json:"provider"`
	Model      string     `json:"model"`
	BaseURL    string     `json:"base_url"`
	KeySet     bool       `json:"key_set"`
	KeyHint    string     `json:"key_hint"`
	Source     string     `json:"source"` // workspace | server | none
	Enabled    bool       `json:"enabled"`
	CanStore   bool       `json:"can_store_key"` // false until PROVOST_SECRET_KEY is set
	UpdatedAt  *time.Time `json:"updated_at"`
	TimeoutSec int        `json:"timeout_seconds"`
}

func (s *Server) loadAISettings(ctx context.Context, ws uuid.UUID) (*aiSettingsDTO, error) {
	d := &aiSettingsDTO{Provider: "anthropic", Source: "none", CanStore: s.box != nil, TimeoutSec: int(assistantTimeout / time.Second)}
	var hasKey bool
	err := s.pool.QueryRow(ctx, `SELECT provider, model, base_url, api_key_enc IS NOT NULL, key_hint, updated_at, timeout_s FROM workspace_ai WHERE workspace_id=$1`, ws).
		Scan(&d.Provider, &d.Model, &d.BaseURL, &hasKey, &d.KeyHint, &d.UpdatedAt, &d.TimeoutSec)
	if err != nil && err != pgx.ErrNoRows {
		return nil, err
	}
	d.KeySet = hasKey
	_, src, err := s.aiConfigFor(ctx, ws)
	if err != nil {
		return nil, err
	}
	if src != "" {
		d.Source, d.Enabled = src, true
	}
	return d, nil
}

func (s *Server) getAISettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	d, err := s.loadAISettings(r.Context(), p.WorkspaceID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, d)
	return nil
}

func (s *Server) putAISettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Provider string  `json:"provider"`
		Model    string  `json:"model"`
		BaseURL  string  `json:"base_url"`
		APIKey   *string `json:"api_key"`         // omitted or empty: keep the stored key
		Timeout  *int    `json:"timeout_seconds"` // omitted: keep the current one (25 for a new setup)
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	in.Provider, in.Model, in.BaseURL = strings.ToLower(strings.TrimSpace(in.Provider)), strings.TrimSpace(in.Model), strings.TrimSpace(in.BaseURL)
	newKey := ""
	if in.APIKey != nil {
		newKey = strings.TrimSpace(*in.APIKey)
	}
	var hasKey bool
	var curProvider, curURL string
	if err := s.pool.QueryRow(r.Context(), `SELECT api_key_enc IS NOT NULL, provider, base_url FROM workspace_ai WHERE workspace_id=$1`, p.WorkspaceID).
		Scan(&hasKey, &curProvider, &curURL); err != nil && err != pgx.ErrNoRows {
		return err
	}

	f := map[string]string{}
	if in.Provider != assistant.Anthropic && in.Provider != assistant.OpenAI {
		f["provider"] = "must be anthropic or openai (any OpenAI-compatible endpoint)"
	}
	if len(in.Model) > 200 {
		f["model"] = "at most 200 characters"
	}
	if in.Provider == assistant.OpenAI && in.Model == "" {
		f["model"] = "required for an OpenAI-compatible endpoint"
	}
	if in.BaseURL != "" {
		if len(in.BaseURL) > 500 {
			f["base_url"] = "at most 500 characters"
		} else if err := events.ValidateWebhookURL(in.BaseURL, s.cfg.AllowPrivateWebhooks); err != nil {
			f["base_url"] = err.Error()
		}
	}
	if len(newKey) > 500 || strings.ContainsAny(newKey, "\r\n ") {
		f["api_key"] = "paste the key without spaces or line breaks (at most 500 characters)"
	}
	if in.Timeout != nil && (*in.Timeout < 5 || *in.Timeout > 28) {
		f["timeout_seconds"] = "between 5 and 28 seconds (the server stops every request at 30)"
	}
	if newKey == "" && !hasKey && !(in.Provider == assistant.OpenAI && in.BaseURL != "") {
		f["api_key"] = "required"
	}
	// The stored key is never shown again, so it must not follow a change of address either.
	if newKey == "" && hasKey && (in.Provider != curProvider || (in.BaseURL != curURL && !sameHost(in.BaseURL, curURL))) {
		f["api_key"] = "enter it again: the provider or address changed"
	}
	if len(f) > 0 {
		return httpx.Invalid(f)
	}
	if newKey != "" && s.box == nil {
		return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY so the key can be stored encrypted")
	}
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var enc []byte
		hint := ""
		if newKey != "" {
			enc = s.box.Seal([]byte(newKey), p.WorkspaceID[:])
			hint = "…" + newKey[max(0, len(newKey)-4):]
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO workspace_ai (workspace_id, provider, model, base_url, api_key_enc, key_hint, updated_by, timeout_s)
			VALUES ($1,$2,$3,$4,$5,$6,$7, COALESCE($8::smallint, 25))
			ON CONFLICT (workspace_id) DO UPDATE SET provider=$2, model=$3, base_url=$4,
			    api_key_enc = COALESCE($5, workspace_ai.api_key_enc),
			    key_hint = CASE WHEN $5::bytea IS NULL THEN workspace_ai.key_hint ELSE $6 END,
			    timeout_s = COALESCE($8::smallint, workspace_ai.timeout_s),
			    updated_by=$7, updated_at=now()`, p.WorkspaceID, in.Provider, in.Model, in.BaseURL, enc, hint, p.UserID, in.Timeout); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "ai_settings.updated", EntityType: "workspace",
			EntityID: &p.WorkspaceID, Data: map[string]any{"provider": in.Provider, "model": in.Model, "base_url": in.BaseURL, "key_changed": newKey != "", "timeout_seconds": in.Timeout}})
	})
	if err != nil {
		return err
	}
	return s.getAISettings(w, r, p)
}

func (s *Server) deleteAISettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM workspace_ai WHERE workspace_id=$1`, p.WorkspaceID); err != nil {
			return err
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "ai_settings.removed", EntityType: "workspace", EntityID: &p.WorkspaceID})
	})
	if err != nil {
		return err
	}
	return s.getAISettings(w, r, p)
}

// testAISettings makes one tiny model call so an admin can confirm the key works before anyone relies on it.
func (s *Server) testAISettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	c, _, err := s.aiConfigFor(r.Context(), p.WorkspaceID)
	if err != nil {
		return err
	}
	if !c.Enabled() {
		return httpx.NewError(503, "not_configured", notConfiguredAI)
	}
	if ok, retry := s.aiRate.Allow(p.UserID); !ok {
		w.Header().Set("Retry-After", retry)
		return httpx.NewError(429, "rate_limited", "wait a moment before testing again")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), aiTimeout(c))
	defer cancel()
	if _, err := assistant.Chat(ctx, c, "Reply with the single word OK.", []assistant.Message{{Role: "user", Content: "Test"}}); err != nil {
		s.log.Warn("assistant: key test failed", "provider", c.Provider, "model", c.ModelName(), "err", err)
		return httpx.NewError(502, "assistant_unavailable", "the model did not accept the key or settings: "+clip(err.Error(), 200))
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

// aiTimeout is how long to wait for the model: the workspace's setting, or the default.
func aiTimeout(c assistant.Config) time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return assistantTimeout
}
