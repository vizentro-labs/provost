// Package assistant talks to the language model behind the portal assistant, using the workspace's own key
// (set by an admin) or the operator's (PROVOST_AI_*). It only ever proposes a ticket; the person sends it with their own access.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	Anthropic = "anthropic"
	OpenAI    = "openai" // any OpenAI-compatible chat completions endpoint

	defaultClaude = "claude-opus-5-5"
	maxTokens     = 8000
	toolName      = "propose_ticket"
	toolAbout     = "Show the person a ticket draft to review and send. Nothing is sent until they confirm. Call it once you know what is wrong or what they need."
)

type Config struct {
	Provider, APIKey, Model, BaseURL string
	HTTP                             *http.Client  // optional; set to an SSRF-safe client when the address comes from an admin
	Timeout                          time.Duration // how long to wait for the model; 0 means the caller's default
}

// Enabled reports whether there is enough to make a call. A self-hosted OpenAI-compatible server may need no key.
func (c Config) Enabled() bool {
	switch c.Provider {
	case Anthropic:
		return c.APIKey != ""
	case OpenAI:
		return c.Model != "" && (c.APIKey != "" || c.BaseURL != "")
	}
	return false
}

// ModelName is the model that will be asked.
func (c Config) ModelName() string {
	if c.Model == "" && c.Provider == Anthropic {
		return defaultClaude
	}
	return c.Model
}

type Message struct {
	Role    string `json:"role"` // user | assistant
	Content string `json:"content"`
}

type Proposal struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Description string `json:"description"`
	FormSlug    string `json:"form_slug,omitempty"`
}

type Reply struct {
	Text   string    `json:"reply"`
	Ticket *Proposal `json:"ticket,omitempty"`
}

func toolProperties() map[string]any {
	return map[string]any{
		"kind":        map[string]any{"type": "string", "enum": []string{"incident", "request"}, "description": "incident: something is broken. request: something is needed."},
		"title":       map[string]any{"type": "string", "description": "One line summary"},
		"description": map[string]any{"type": "string", "description": "What the person said, in their own terms. Do not invent details."},
		"form_slug":   map[string]any{"type": "string", "description": "Slug of the listed form that fits, if one does"},
	}
}

var toolRequired = []string{"kind", "title", "description"}

// Chat sends the conversation and returns the model's answer.
func Chat(ctx context.Context, c Config, system string, history []Message) (*Reply, error) {
	var (
		r   *Reply
		err error
	)
	if c.Provider == Anthropic {
		r, err = claude(ctx, c, system, history)
	} else {
		r, err = openAI(ctx, c, system, history)
	}
	if err != nil {
		return nil, err
	}
	r.Text = strings.TrimSpace(r.Text)
	if t := r.Ticket; t != nil { // models can return anything: keep only a usable draft
		t.Title = strings.TrimSpace(t.Title)
		if t.Title == "" || (t.Kind != "incident" && t.Kind != "request") {
			r.Ticket = nil
		} else if len([]rune(t.Title)) > 200 {
			t.Title = string([]rune(t.Title)[:200])
		}
	}
	if r.Text == "" && r.Ticket != nil {
		r.Text = "Here is a draft. Check it, then send it."
	}
	if r.Text == "" {
		return nil, errors.New("the model returned no answer")
	}
	return r, nil
}

func claude(ctx context.Context, c Config, system string, history []Message) (*Reply, error) {
	opts := []option.RequestOption{option.WithAPIKey(c.APIKey), option.WithMaxRetries(1)}
	if c.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(c.BaseURL))
	}
	if c.HTTP != nil {
		opts = append(opts, option.WithHTTPClient(c.HTTP))
	}
	client := anthropic.NewClient(opts...)

	msgs := make([]anthropic.BetaMessageParam, 0, len(history))
	for _, m := range history {
		if m.Role == "assistant" {
			msgs = append(msgs, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(m.Content)}}})
		} else {
			msgs = append(msgs, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.Content)))
		}
	}
	p := anthropic.BetaMessageNewParams{
		Model:     c.ModelName(),
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages:  msgs,
		Tools: []anthropic.BetaToolUnionParam{{OfTool: &anthropic.BetaToolParam{
			Name:        toolName,
			Description: anthropic.String(toolAbout),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: toolProperties(), Required: toolRequired},
		}}},
	}
	// Tuned for the default model only: another model or a proxy may reject these fields.
	if c.ModelName() == defaultClaude {
		p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortLow}
		if c.BaseURL == "" { // a declined request is retried on another model by the API itself
			p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
			p.Betas = []anthropic.AnthropicBeta{"server-side-fallback-2026-07-01"}
		}
	}
	res, err := client.Beta.Messages.New(ctx, p)
	if err != nil {
		return nil, err
	}
	if res.StopReason == anthropic.BetaStopReasonRefusal {
		return &Reply{Text: "I cannot help with that here. You can still raise it with the service desk using “Or choose an item”."}, nil
	}
	out := &Reply{}
	for _, block := range res.Content {
		switch b := block.AsAny().(type) {
		case anthropic.BetaTextBlock:
			out.Text += b.Text
		case anthropic.BetaToolUseBlock:
			var t Proposal
			if b.Name == toolName && res.StopReason != anthropic.BetaStopReasonMaxTokens && json.Unmarshal([]byte(b.JSON.Input.Raw()), &t) == nil {
				out.Ticket = &t
			}
		}
	}
	return out, nil
}

func openAI(ctx context.Context, c Config, system string, history []Message) (*Reply, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	body, err := json.Marshal(map[string]any{
		"model":    c.Model,
		"messages": append([]Message{{Role: "system", Content: system}}, history...),
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{
			"name": toolName, "description": toolAbout,
			"parameters": map[string]any{"type": "object", "properties": toolProperties(), "required": toolRequired},
		}}},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model endpoint returned %d: %.300s", res.StatusCode, raw)
	}
	var v struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Choices) == 0 {
		return nil, errors.New("model endpoint returned an unexpected response")
	}
	m := v.Choices[0].Message
	out := &Reply{Text: m.Content}
	for _, call := range m.ToolCalls {
		var t Proposal
		if call.Function.Name == toolName && json.Unmarshal([]byte(call.Function.Arguments), &t) == nil {
			out.Ticket = &t
		}
	}
	return out, nil
}
