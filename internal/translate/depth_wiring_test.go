package translate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/reasoning"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

func depthTool(name, params string) wire.ToolDefinition {
	var td wire.ToolDefinition
	td.Type = "function"
	td.Function.Name = name
	td.Function.Description = "test tool"
	td.Function.Parameters = json.RawMessage(params)
	return td
}
func TestDepthCursorRequestCarriesXMLTools(t *testing.T) {
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{{Role: "user", Content: jsonString("hi")}}, Tools: []wire.ToolDefinition{depthTool("get_weather", "{\"type\":\"object\"}")}}
	out, err := translateRequest(FormatOpenAI, FormatCursor, req)
	if err != nil {
		t.Fatalf("translateRequest: %v", err)
	}
	cr, ok := out.(*CursorAgentCreateRequest)
	if !ok {
		t.Fatalf("out = %T, want *CursorAgentCreateRequest", out)
	}
	for _, want := range []string{"<tools>", "get_weather", "<tool-call"} {
		if !strings.Contains(cr.Prompt.Text, want) {
			t.Errorf("prompt missing %q: %s", want, cr.Prompt.Text)
		}
	}
}
func TestDepthCursorToolResultFoldedIntoText(t *testing.T) {
	var call wire.ToolCall
	call.ID = "call_1"
	call.Type = "function"
	call.Function.Name = "get_weather"
	call.Function.Arguments = "{\"city\":\"Pune\"}"
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{
		{Role: "user", Content: jsonString("weather?")},
		{Role: "assistant", Content: jsonString("checking"), ToolCalls: []wire.ToolCall{call}},
		{Role: "tool", ToolCallID: "call_1", Content: jsonString("22C")},
	}, Tools: []wire.ToolDefinition{depthTool("get_weather", "{\"type\":\"object\"}")}}
	out, err := translateRequest(FormatOpenAI, FormatCursor, req)
	if err != nil {
		t.Fatalf("translateRequest: %v", err)
	}
	text := out.(*CursorAgentCreateRequest).Prompt.Text
	for _, want := range []string{"Tool result from get_weather", "22C", "tool-call"} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt missing %q: %s", want, text)
		}
	}
}
func TestDepthCursorResponseRecoversToolCall(t *testing.T) {
	res := &CursorResultEvent{Status: "FINISHED", Text: "Sure.\n<tool-call name=\"get_weather\">{\"city\":\"Pune\"}</tool-call>"}
	out, err := translateResponse(FormatOpenAI, FormatCursor, res)
	if err != nil {
		t.Fatalf("translateResponse: %v", err)
	}
	cr := out.(*wire.ChatCompletionResponse)
	if len(cr.Choices) != 1 || len(cr.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v, want 1", cr.Choices)
	}
	tc := cr.Choices[0].Message.ToolCalls[0]
	if tc.Function.Name != "get_weather" || tc.Function.Arguments != "{\"city\":\"Pune\"}" || tc.ID == "" {
		t.Errorf("call = %+v", tc)
	}
	if cr.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("finish = %q, want tool_calls", cr.Choices[0].FinishReason)
	}
	if strings.Contains(contentText(cr.Choices[0].Message.Content), "<tool-call") {
		t.Errorf("content still carries XML: %s", contentText(cr.Choices[0].Message.Content))
	}
}
func TestDepthHoistRefusesRequiredWithoutTools(t *testing.T) {
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{{Role: "user", Content: jsonString("hi")}}, ToolChoice: "required"}
	_, err := translateRequest(FormatOpenAI, FormatCursor, req)
	if err == nil || !strings.Contains(err.Error(), "tool_choice") {
		t.Fatalf("err = %v, want tool_choice refusal", err)
	}
}

func TestDepthStrictSystemOrderingRefusedForClaude(t *testing.T) {
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{
		{Role: "user", Content: jsonString("hi")},
		{Role: "system", Content: jsonString("late rule")},
	}}
	_, err := translateRequest(FormatOpenAI, FormatClaude, req)
	if err == nil || !strings.Contains(err.Error(), "system prompt must lead") {
		t.Fatalf("err = %v, want strict system ordering refusal", err)
	}
}
func TestDepthToolCallIDNormalizedForClaude(t *testing.T) {
	var call wire.ToolCall
	call.Function.Name = "f"
	call.Function.Arguments = "{\"a\":1}"
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{
		{Role: "user", Content: jsonString("go")},
		{Role: "assistant", Content: jsonString("ok"), ToolCalls: []wire.ToolCall{call}},
	}}
	out, err := translateRequest(FormatOpenAI, FormatClaude, req)
	if err != nil {
		t.Fatalf("translateRequest: %v", err)
	}
	ar := out.(*wire.AnthropicRequest)
	found := false
	for _, m := range ar.Messages {
		for _, b := range m.Content {
			if b.Type == "tool_use" {
				found = true
				if !strings.HasPrefix(b.ID, "tc_") {
					t.Errorf("tool_use id = %q, want tc_ prefix", b.ID)
				}
			}
		}
	}
	if !found {
		t.Fatal("no tool_use block in the converted request")
	}
}
func TestDepthSchemaCoercedForGemini(t *testing.T) {
	params := "{\"properties\":{\"a\":{\"type\":\"string\"}},\"additionalProperties\":false}"
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{{Role: "user", Content: jsonString("hi")}}, Tools: []wire.ToolDefinition{depthTool("get_weather", params)}}
	out, err := translateRequest(FormatOpenAI, FormatGemini, req)
	if err != nil {
		t.Fatalf("translateRequest: %v", err)
	}
	gr := out.(*wire.GeminiRequest)
	got := string(gr.Tools[0].FunctionDeclarations[0].Parameters)
	if strings.Contains(got, "additionalProperties") {
		t.Errorf("gemini schema still carries additionalProperties: %s", got)
	}
	if !strings.Contains(got, "object") {
		t.Errorf("gemini schema missing the object type: %s", got)
	}
}
func TestDepthReasoningRefusedOnWireWithoutSlot(t *testing.T) {
	st := &reasoning.State{Blocks: []reasoning.Block{{Kind: reasoning.KindThought, Text: "think"}}}
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{
		{Role: "assistant", Content: jsonString("ok"), Reasoning: st},
	}}
	_, err := translateRequest(FormatOpenAI, FormatClova, req)
	if err == nil || !strings.Contains(err.Error(), "no reasoning slot") {
		t.Fatalf("err = %v, want reasoning-slot refusal", err)
	}
}
