package assistant

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChat(t *testing.T) {
	args := `{"kind":"incident","title":"VPN down","description":"Cannot connect"}`
	for _, tc := range []struct{ provider, path, answer string }{
		{Anthropic, "/v1/messages",
			`{"id":"m","type":"message","role":"assistant","model":"x","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"text","text":"Drafted."},{"type":"tool_use","id":"t","name":"propose_ticket","input":` + args + `}]}`},
		{OpenAI, "/chat/completions",
			`{"choices":[{"message":{"content":"Drafted.","tool_calls":[{"function":{"name":"propose_ticket","arguments":"{\"kind\":\"incident\",\"title\":\"VPN down\",\"description\":\"Cannot connect\"}"}}]}}]}`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(r.URL.Path, tc.path) || !strings.Contains(r.Header.Get("Authorization")+r.Header.Get("X-Api-Key"), "k3y") ||
				!strings.Contains(string(body), "my-system") || !strings.Contains(string(body), "vpn is down") {
				t.Errorf("%s: unexpected request %s %s", tc.provider, r.URL.Path, body)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, tc.answer)
		}))
		got, err := Chat(context.Background(), Config{Provider: tc.provider, APIKey: "k3y", Model: "m", BaseURL: srv.URL}, "my-system", []Message{{Role: "user", Content: "vpn is down"}})
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", tc.provider, err)
		}
		if got.Text != "Drafted." || got.Ticket == nil || got.Ticket.Title != "VPN down" {
			t.Fatalf("%s: %+v", tc.provider, got)
		}
	}
}

func TestEnabled(t *testing.T) {
	for c, want := range map[Config]bool{
		{Provider: Anthropic}:                                 false,
		{Provider: Anthropic, APIKey: "k"}:                    true,
		{Provider: OpenAI, APIKey: "k"}:                       false, // no model
		{Provider: OpenAI, Model: "m", BaseURL: "http://llm"}: true,
		{Provider: "other", APIKey: "k", Model: "m"}:          false,
	} {
		if c.Enabled() != want {
			t.Errorf("%+v: want %v", c, want)
		}
	}
}
