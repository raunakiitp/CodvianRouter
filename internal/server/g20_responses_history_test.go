package server

import (
	"net/http"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// The continuation of a Responses conversation restores the TOOL
// history: the assistant turn that carried a tool call is part of the
// resumed transcript, so the model still sees which tool it called.
func TestResponsesContinuationRestoresToolHistory(t *testing.T) {
	eng := &captureEngine{resp: provider.ChatResponse{
		Content: "looking it up",
		Model:   "m",
		ToolCalls: []provider.ToolCall{{
			ID:       "call_1",
			Type:     "function",
			Function: wire.ToolCallFunction{Name: "web_search", Arguments: `{"query":"weather"}`},
		}},
		Usage: provider.Usage{PromptTokens: 2, CompletionTokens: 2, TotalTokens: 4},
	}}
	srv := newTestServer(t, eng)
	rec := doReq(t, srv, http.MethodPost, "/v1/responses", `{"model":"m","input":"weather in Delhi?"}`, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	first := decodeResponsesBody(t, rec)
	eng.resp = provider.ChatResponse{Content: "sunny", Model: "m"}
	// The client replays the tool result: the resumed transcript must
	// carry the assistant tool-call turn AND its result, so the model
	// still sees which tool it called.
	rec2 := doReq(t, srv, http.MethodPost, "/v1/responses",
		`{"model":"m","input":[{"type":"function_call_output","call_id":"call_1","output":"sunny"}],"previous_response_id":"`+first.ID+`"}`,
		"test-key-123")
	if rec2.Code != http.StatusOK {
		t.Fatalf("continuation: status = %d, want 200 (body %s)", rec2.Code, rec2.Body.String())
	}
	got := eng.lastReq()
	var restoredCall, restoredResult bool
	for _, m := range got.Messages {
		for _, call := range m.ToolCalls {
			restoredCall = true
			if call.Function.Name != "web_search" {
				t.Errorf("the restored tool call = %+v, want web_search", call)
			}
		}
		if m.Role == "tool" && m.ToolCallID == "call_1" {
			restoredResult = true
		}
	}
	if !restoredCall || !restoredResult {
		t.Fatalf("the tool history was not restored into the continuation (call=%v result=%v): %+v", restoredCall, restoredResult, got.Messages)
	}
}
