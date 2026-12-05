package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The assistant must refuse every message until an admin has connected a model key, never show that key
// back, and stop again when the admin removes it.
func TestAssistantNeedsAdminKey(t *testing.T) {
	tn := newTenant(t)
	chat := map[string]any{"messages": []map[string]string{{"role": "user", "content": "my laptop will not start"}}}

	var st struct {
		Enabled      bool `json:"enabled"`
		CanConfigure bool `json:"can_configure"`
	}
	do("GET", "/api/v1/assistant", tn.token, nil).into(&st)
	if st.Enabled || !st.CanConfigure {
		t.Fatalf("no key yet, admin: %+v", st)
	}
	expect(t, do("POST", "/api/v1/assistant/chat", tn.token, chat), 503, "not_configured")

	// only admins can see or change the setting
	_, rtok := tn.newUser("requester", "Rita")
	expect(t, do("GET", "/api/v1/settings/ai", rtok, nil), 403, "forbidden")
	expect(t, do("PUT", "/api/v1/settings/ai", rtok, map[string]any{"provider": "openai", "model": "m", "api_key": "k"}), 403, "forbidden")
	do("GET", "/api/v1/assistant", rtok, nil).into(&st)
	if st.Enabled || st.CanConfigure {
		t.Fatalf("requester view: %+v", st)
	}

	// validation
	expect(t, do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "anthropic"}), 422, "validation_failed") // no key
	expect(t, do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "nope", "api_key": "k"}), 422, "validation_failed")
	expect(t, do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "openai", "api_key": "k"}), 422, "validation_failed")                                      // no model
	expect(t, do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "openai", "model": "m", "api_key": "k", "timeout_seconds": 60}), 422, "validation_failed") // past the server's 30 s limit

	// a stand-in model that answers with a plain reply
	var gotAuth string
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = io.Copy(io.Discard, r.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "Have you tried holding the power button?"}}}})
	}))
	defer model.Close()
	r := do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "openai", "model": "test-model", "base_url": model.URL, "api_key": "sk-secret-1234", "timeout_seconds": 12})
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), `"timeout_seconds":12`) {
		t.Fatalf("timeout not saved: %s", r.Body)
	}
	if strings.Contains(string(r.Body), "sk-secret") || !strings.Contains(string(r.Body), `"key_set":true`) || !strings.Contains(string(r.Body), "1234") {
		t.Fatalf("the key must never come back, only that it is set and its last characters: %s", r.Body)
	}
	if g := do("GET", "/api/v1/settings/ai", tn.token, nil); strings.Contains(string(g.Body), "sk-secret") {
		t.Fatalf("leaked: %s", g.Body)
	}
	do("GET", "/api/v1/assistant", rtok, nil).into(&st)
	if !st.Enabled {
		t.Fatal("everyone can use the assistant once an admin connects a key")
	}
	expect(t, do("POST", "/api/v1/settings/ai/test", tn.token, nil), 200, "")
	var rep struct{ Reply string }
	expect(t, do("POST", "/api/v1/assistant/chat", rtok, chat), 200, "")
	do("POST", "/api/v1/assistant/chat", rtok, chat).into(&rep)
	if !strings.Contains(rep.Reply, "power button") || gotAuth != "Bearer sk-secret-1234" {
		t.Fatalf("reply %q, auth %q", rep.Reply, gotAuth)
	}
	// saving again without a key keeps the stored one
	expect(t, do("PUT", "/api/v1/settings/ai", tn.token, map[string]any{"provider": "openai", "model": "other", "base_url": model.URL}), 200, "")
	expect(t, do("POST", "/api/v1/assistant/chat", rtok, chat), 200, "")

	// removing the key stops it again
	expect(t, do("DELETE", "/api/v1/settings/ai", tn.token, nil), 200, "")
	expect(t, do("POST", "/api/v1/assistant/chat", rtok, chat), 503, "not_configured")
}
