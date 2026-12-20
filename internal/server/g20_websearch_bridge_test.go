package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// A Claude client that asks for the server-side web-search tool gets
// the search run BY THE ROUTER: the router owns the call, the client
// never reaches a search engine, and the answer carries the tool_use
// block, the tool_result block and a text answer.
func TestMessagesWebSearchIsBridgedByTheRouter(t *testing.T) {
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><a class="result__a" href="https://example.com/a">Title A</a><a class="result__snippet">Snippet A</a></body></html>`))
	}))
	defer search.Close()
	t.Setenv("WEB_SEARCH_API_BASE", search.URL)

	eng := &captureEngine{resp: provider.ChatResponse{Content: "the engine answer", Model: "m"}}
	srv := newTestServer(t, eng)
	body := `{"model":"m","max_tokens":100,"messages":[{"role":"user","content":[{"type":"text","text":"who won the match"}]}],` +
		`"tools":[{"type":"web_search_20250305","name":"web_search"}],"tool_choice":{"type":"web_search_20250305"}}`
	rec := doReq(t, srv, http.MethodPost, "/v1/messages", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var resp wire.AnthropicResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode the response: %v (%s)", err, rec.Body.String())
	}
	var toolUse, toolResult, text bool
	for _, block := range resp.Content {
		switch block.Type {
		case "tool_use":
			toolUse = true
			if block.Name != "web_search" {
				t.Errorf("tool_use name = %q, want web_search", block.Name)
			}
		case "tool_result":
			toolResult = true
			payload, _ := block.Content.(string)
			if !strings.Contains(payload, "https://example.com/a") {
				t.Errorf("tool_result carries no hit: %v", block.Content)
			}
		case "text":
			text = true
		}
	}
	if !toolUse || !toolResult || !text {
		t.Fatalf("the bridged response is incomplete (tool_use=%v tool_result=%v text=%v): %s", toolUse, toolResult, text, rec.Body.String())
	}
	if resp.StopReason == nil || *resp.StopReason != "end_turn" {
		t.Fatalf("stop reason = %v, want end_turn", resp.StopReason)
	}
}
