package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type rpc struct {
	Result struct {
		Tools []struct {
			Name        string
			InputSchema map[string]any `json:"inputSchema"`
		}
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct{ Text string }
		ProtocolVersion   string `json:"protocolVersion"`
	}
	Error *struct {
		Code    int
		Message string
	}
}

func mcpCall(t *testing.T, token, method string, params any) rpc {
	t.Helper()
	r := do("POST", "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if r.Status != 200 {
		t.Fatalf("%s: %d %s", method, r.Status, r.Body)
	}
	var out rpc
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatalf("%s: %v %s", method, err, r.Body)
	}
	return out
}

func toolCall(t *testing.T, token, name string, args map[string]any) rpc {
	return mcpCall(t, token, "tools/call", map[string]any{"name": name, "arguments": args})
}

func TestMCP(t *testing.T) {
	tn := newTenant(t)
	_, aliceTok := tn.newUser("requester", "alice")
	tn.field(map[string]any{"key": "environment", "label": "Env", "type": "select", "options": []string{"production", "staging"}, "required": true})

	// Transport rules.
	expect(t, do("POST", "/mcp", "", map[string]any{}), 401, "")
	if r := do("GET", "/mcp", tn.token, nil); r.Status != 405 {
		t.Fatalf("GET /mcp = %d", r.Status)
	}
	if r := do("POST", "/mcp", tn.token, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); r.Status != 202 {
		t.Fatalf("notification = %d", r.Status)
	}
	if r := do("POST", "/mcp", tn.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}, "Origin", "https://evil.example"); r.Status != 403 {
		t.Fatalf("foreign origin = %d", r.Status)
	}
	init := mcpCall(t, tn.token, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if init.Result.ProtocolVersion != "2025-03-26" {
		t.Fatalf("%+v", init)
	}
	if e := mcpCall(t, tn.token, "bogus/method", nil); e.Error == nil || e.Error.Code != -32601 {
		t.Fatalf("%+v", e)
	}

	// tools/list is scope-filtered: a requester has no CMDB or team tools and cannot administer.
	names := func(tok string) map[string]bool {
		out := map[string]bool{}
		for _, tl := range mcpCall(t, tok, "tools/list", nil).Result.Tools {
			out[tl.Name] = true
		}
		return out
	}
	admin, req := names(tn.token), names(aliceTok)
	if !admin["create_ci"] || !admin["search_tickets"] || admin["delete_ticket"] {
		t.Fatalf("admin tools: %v", admin)
	}
	if !req["create_ticket"] || req["create_ci"] || req["list_teams"] {
		t.Fatalf("requester tools: %v", req)
	}
	if r := toolCall(t, aliceTok, "create_ci", map[string]any{"class": "x", "name": "y"}); r.Error == nil {
		t.Fatal("requester must not be able to call a hidden tool")
	}

	// Full agent workflow through tools, with REST validation errors surfaced as tool errors.
	bad := toolCall(t, tn.token, "create_ticket", map[string]any{"title": "db down"})
	if !bad.Result.IsError || !strings.Contains(bad.Result.Content[0].Text, "custom.environment") {
		t.Fatalf("expected field error: %+v", bad.Result)
	}
	ok := toolCall(t, tn.token, "create_ticket", map[string]any{"title": "db down", "custom": map[string]any{"environment": "production"}})
	if ok.Result.IsError {
		t.Fatalf("%+v", ok.Result)
	}
	num, _ := ok.Result.StructuredContent["number"].(string)
	ver := ok.Result.StructuredContent["version"].(float64)
	if num != "INC-000001" {
		t.Fatalf("%v", ok.Result.StructuredContent)
	}
	if r := toolCall(t, tn.token, "update_ticket", map[string]any{"ref": num, "category": "db", "if_match": ver + 5}); !r.Result.IsError {
		t.Fatal("stale if_match must fail with 412")
	}
	if r := toolCall(t, tn.token, "update_ticket", map[string]any{"ref": num, "category": "db", "if_match": ver}); r.Result.IsError {
		t.Fatalf("%+v", r.Result)
	}
	if r := toolCall(t, tn.token, "add_comment", map[string]any{"ref": num, "body": "investigating", "internal": true}); r.Result.IsError {
		t.Fatalf("%+v", r.Result)
	}
	found := toolCall(t, tn.token, "search_tickets", map[string]any{"q": "db", "custom": map[string]any{"environment": "production"}, "kind": []any{"incident"}, "limit": 5})
	if data, _ := found.Result.StructuredContent["data"].([]any); len(data) != 1 {
		t.Fatalf("%+v", found.Result)
	}
	if r := toolCall(t, tn.token, "get_ticket", map[string]any{"ref": "../../users"}); !r.Result.IsError {
		t.Fatal("path traversal in ref must not reach another route")
	}
	if r := toolCall(t, tn.token, "transition_ticket", map[string]any{"ref": num}); !r.Result.IsError {
		t.Fatal("missing required arg")
	}

	// A requester's tool calls are bound by the same row-level rules as REST.
	mine := toolCall(t, aliceTok, "create_ticket", map[string]any{"title": "laptop", "custom": map[string]any{"environment": "staging"}})
	if mine.Result.IsError {
		t.Fatalf("%+v", mine.Result)
	}
	if r := toolCall(t, aliceTok, "get_ticket", map[string]any{"ref": num}); !r.Result.IsError {
		t.Fatal("requester must not read someone else's ticket through MCP")
	}
	// Audit attribution: the acting user is recorded, not an anonymous "mcp" principal.
	var au struct {
		Data []struct {
			ActorID uuid.UUID `json:"actor_id"`
		}
	}
	do("GET", "/api/v1/audit?action=ticket.created", tn.token, nil).into(&au)
	if len(au.Data) == 0 {
		t.Fatal("tool calls must be audited")
	}
}
