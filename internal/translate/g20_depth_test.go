package translate

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/responses"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// g20DepthTool builds a wire.ToolDefinition (anonymous Function struct:
// fields are promoted, not directly settable in a composite literal).
func g20DepthTool(name string, params json.RawMessage) wire.ToolDefinition {
	var td wire.ToolDefinition
	td.Type = "function"
	td.Function.Name = name
	td.Function.Description = "g20 test tool"
	td.Function.Parameters = params
	return td
}

// ========================================================================
// 1. Claude server-side web-search bridging
// ========================================================================

func TestTranslatorDepthHelpersWebSearchBridgeReturnsClaudeShape(t *testing.T) {
	req := &wire.AnthropicRequest{
		Model:     "claude-3-5-sonnet",
		MaxTokens: 1024,
		Messages: []wire.AnthropicMessage{
			{Role: "user", Content: []wire.AnthropicBlock{{Type: "text", Text: "weather in Pune"}}},
		},
		ToolChoice: &wire.AnthropicToolChoice{Type: "web_search_20250305"},
	}
	var got QueryCapture
	resp, err := BridgeClaudeWebSearch(req, func(call WebSearchCall) ([]WebSearchResult, error) {
		got.Query = call.Query
		return []WebSearchResult{
			{Title: "Pune weather", URL: "https://example.com/pune", Snippet: "22 C and sunny"},
		}, nil
	})
	if err != nil {
		t.Fatalf("BridgeClaudeWebSearch: %v", err)
	}
	if resp == nil || resp.Role != "assistant" {
		t.Fatalf("expected Claude-shaped assistant response, got %+v", resp)
	}
	if len(resp.Content) < 3 {
		t.Fatalf("expected tool_use + tool_result + text blocks, got %d", len(resp.Content))
	}
	tu := resp.Content[0]
	if tu.Type != "tool_use" || tu.Name != "web_search" || tu.ID == "" {
		t.Errorf("first block not a web_search tool_use: %+v", tu)
	}
	var input map[string]string
	if err := json.Unmarshal(tu.Input, &input); err != nil || input["query"] != "weather in Pune" {
		t.Errorf("tool_use input does not carry the query: %s", tu.Input)
	}
	tr := resp.Content[1]
	if tr.Type != "tool_result" || tr.ToolUseID != tu.ID {
		t.Errorf("second block not a matching tool_result: %+v", tr)
	}
	text := resp.Content[2].Text
	if !strings.Contains(text, "weather in Pune") || !strings.Contains(text, "22 C and sunny") {
		t.Errorf("text answer does not reflect the search results: %q", text)
	}
	if got.Query != "weather in Pune" {
		t.Errorf("server-side search called with %q, want the client query", got.Query)
	}
}

type QueryCapture struct {
	Query string
}

func TestTranslatorDepthHelpersWebSearchBridgeSearchFailsTyped(t *testing.T) {
	req := &wire.AnthropicRequest{
		Model: "claude-3-5-sonnet",
		Messages: []wire.AnthropicMessage{
			{Role: "user", Content: []wire.AnthropicBlock{{Type: "text", Text: "weather in Pune"}}},
		},
		ToolChoice: &wire.AnthropicToolChoice{Type: "web_search_20250305"},
	}
	_, err := BridgeClaudeWebSearch(req, func(call WebSearchCall) ([]WebSearchResult, error) {
		return nil, errors.New("search engine down")
	})
	if err == nil || !errors.Is(err, ErrWebSearchUnavailable) {
		t.Fatalf("expected typed ErrWebSearchUnavailable, got %v", err)
	}
}

// ========================================================================
// 2. Tool-schema budget
// ========================================================================

func TestTranslatorDepthHelpersSchemaBudgetWithinLimit(t *testing.T) {
	tools := []wire.ToolDefinition{
		g20DepthTool("get_weather", json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`)),
		g20DepthTool("get_time", json.RawMessage(`{"type":"object"}`)),
	}
	if err := (SchemaBudget{MaxBytes: 4096}).Enforce(tools); err != nil {
		t.Fatalf("SchemaBudget.Enforce: %v", err)
	}
	// Zero budget means unlimited.
	if err := (SchemaBudget{}).Enforce(tools); err != nil {
		t.Fatalf("zero budget should be unlimited: %v", err)
	}
}

func TestTranslatorDepthHelpersSchemaBudgetExceededTyped(t *testing.T) {
	tools := []wire.ToolDefinition{
		g20DepthTool("big", json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"},"c":{"type":"string"}}}`)),
	}
	err := (SchemaBudget{MaxBytes: 64}).Enforce(tools)
	if err == nil {
		t.Fatal("expected SchemaBudget.Error to be returned")
	}
	var budgetErr *SchemaBudgetError
	if !errors.As(err, &budgetErr) {
		t.Fatalf("expected *SchemaBudgetError, got %T %v", err, err)
	}
	if !errors.Is(err, ErrSchemaBudgetExceeded) {
		t.Errorf("err does not wrap ErrSchemaBudgetExceeded: %v", err)
	}
	if budgetErr.Got <= budgetErr.Budget {
		t.Errorf("budget error got=%d budget=%d, want got > budget", budgetErr.Got, budgetErr.Budget)
	}
}

// ========================================================================
// 3. Tool-call shim/strictness
// ========================================================================

func TestTranslatorDepthHelpersStrictToolCallsNormalizeLoose(t *testing.T) {
	calls := []wire.ToolCall{
		{ID: "", Type: "", Function: wire.ToolCallFunction{Name: "get_weather", Arguments: ""}},
	}
	out, err := StrictToolCalls(calls)
	if err != nil {
		t.Fatalf("StrictToolCalls: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 normalized call, got %d", len(out))
	}
	if out[0].Type != "function" || out[0].ID == "" || !strings.HasPrefix(out[0].ID, "tc_") {
		t.Errorf("call not strict: %+v", out[0])
	}
	if out[0].Function.Arguments != "{}" {
		t.Errorf("empty arguments should become {}, got %q", out[0].Function.Arguments)
	}
	// Same logical call mints the same id.
	out2, _ := StrictToolCalls([]wire.ToolCall{{Function: wire.ToolCallFunction{Name: "get_weather", Arguments: "{}"}}})
	if out[0].ID != out2[0].ID {
		t.Errorf("same call should get the same id: %q vs %q", out[0].ID, out2[0].ID)
	}
}

func TestTranslatorDepthHelpersStrictToolCallsRejectMalformed(t *testing.T) {
	calls := []wire.ToolCall{
		{ID: "call_1", Type: "function", Function: wire.ToolCallFunction{Name: "", Arguments: "not json"}},
	}
	_, err := StrictToolCalls(calls)
	if err == nil {
		t.Fatal("expected malformed tool call to be rejected")
	}
	var shimErr *ShimError
	if !errors.As(err, &shimErr) {
		t.Fatalf("expected *ShimError, got %T %v", err, err)
	}
	if shimErr.Index != 0 {
		t.Errorf("shim error index = %d, want 0", shimErr.Index)
	}
}

// ========================================================================
// 4. Responses tool-history restore
// ========================================================================

func TestTranslatorDepthHelpersResponsesToolHistoryRestored(t *testing.T) {
	store := responses.New()
	transcript, _ := json.Marshal([]wire.ChatMessage{
		{Role: "user", Content: json.RawMessage(`"hi"`)},
		{Role: "assistant", Content: json.RawMessage(`"checking"`), ToolCalls: []wire.ToolCall{
			{ID: "call_1", Type: "function", Function: wire.ToolCallFunction{Name: "f", Arguments: "{}"}},
		}},
		{Role: "tool", ToolCallID: "call_1", Content: json.RawMessage(`"22 C"`)},
	})
	store.Put(responses.Record{
		ID:             "resp_hist",
		Model:          "gpt-4o",
		ProviderID:     "prov_1",
		Status:         responses.StatusCompleted,
		PreviousID:     "",
		TranscriptJSON: transcript,
		ResponseJSON:   json.RawMessage(`{"id":"resp_hist"}`),
		Owner:          "key_1",
	})
	msgs, err := RestoreToolHistory(store, "resp_hist", "key_1")
	if err != nil {
		t.Fatalf("RestoreToolHistory: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 restored messages, got %d", len(msgs))
	}
	if msgs[0].Role != "user" {
		t.Errorf("first message role = %q, want user", msgs[0].Role)
	}
	if len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].ID != "call_1" || msgs[1].ToolCalls[0].Function.Name != "f" {
		t.Errorf("assistant tool call not restored: %+v", msgs[1].ToolCalls)
	}
	if msgs[2].Role != "tool" || msgs[2].ToolCallID != "call_1" {
		t.Errorf("tool result not restored: %+v", msgs[2])
	}
}

func TestTranslatorDepthHelpersResponsesToolHistoryNotFoundTyped(t *testing.T) {
	store := responses.New()
	_, err := RestoreToolHistory(store, "resp_nope", "key_1")
	if err == nil {
		t.Fatal("expected not-found error for unknown previous_response_id")
	}
	var notFound *ErrResponseNotFound
	if !errors.As(err, &notFound) {
		t.Fatalf("expected *ErrResponseNotFound, got %T %v", err, err)
	}
	if notFound.ID != "resp_nope" || notFound.Owner != "key_1" {
		t.Errorf("not-found error lost id/owner: %+v", notFound)
	}
}

// ========================================================================
// 5. DeepSeek web-tool prompt binding
// ========================================================================

func TestTranslatorDepthHelpersDeepSeekWebToolBinding(t *testing.T) {
	bound, err := BindDeepSeekWebTools("You are a coding assistant.", []wire.ToolDefinition{
		g20DepthTool("get_weather", json.RawMessage(`{"type":"object"}`)),
	})
	if err != nil {
		t.Fatalf("BindDeepSeekWebTools: %v", err)
	}
	if !strings.HasPrefix(bound, "You are a coding assistant.") {
		t.Errorf("bound prompt lost the system prompt: %q", bound)
	}
	for _, want := range []string{"<tools>", "get_weather", "</tools>"} {
		if !strings.Contains(bound, want) {
			t.Errorf("bound prompt missing %q: %q", want, bound)
		}
	}
}

func TestTranslatorDepthHelpersDeepSeekWebToolBindingRejectsUnnamed(t *testing.T) {
	var unnamed wire.ToolDefinition
	unnamed.Type = "function"
	_, err := BindDeepSeekWebTools("prompt", []wire.ToolDefinition{unnamed})
	if err == nil {
		t.Fatal("expected binding a nameless tool to be rejected")
	}
	var bindingErr *ErrWebToolBinding
	if !errors.As(err, &bindingErr) {
		t.Fatalf("expected *ErrWebToolBinding, got %T %v", err, err)
	}
}

// ========================================================================
// 6. Video-part conversion to Gemini video-part shape
// ========================================================================

func TestTranslatorDepthHelpersGeminiVideoPartConversion(t *testing.T) {
	p := wire.ContentPart{
		Type:     "video",
		VideoURL: &wire.ImageURLPart{URL: "data:video/mp4;base64,AAAA"},
	}
	part, err := ConvertVideoPartToGemini(p)
	if err != nil {
		t.Fatalf("ConvertVideoPartToGemini: %v", err)
	}
	if part.VideoData == nil {
		t.Fatalf("expected a Gemini video part, got %+v", part)
	}
	if part.VideoData.MimeType != "video/mp4" || part.VideoData.Data != "AAAA" {
		t.Errorf("video payload = %+v, want mime video/mp4 data AAAA", part.VideoData)
	}
}

func TestTranslatorDepthHelpersGeminiVideoPartRejectsUnsupported(t *testing.T) {
	p := wire.ContentPart{
		Type:     "video",
		VideoURL: &wire.ImageURLPart{URL: "https://example.com/video.mp4"},
	}
	_, err := ConvertVideoPartToGemini(p)
	if err == nil {
		t.Fatal("expected an http(s) video url to be unrepresentable")
	}
	var unrepresentable *wire.UnrepresentableError
	if !errors.As(err, &unrepresentable) {
		t.Fatalf("expected *wire.UnrepresentableError, got %T %v", err, err)
	}
}
