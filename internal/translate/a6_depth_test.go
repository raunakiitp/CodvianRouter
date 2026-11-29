package translate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/reasoning"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// testTool builds a wire.ToolDefinition using the anonymous Function
// struct carried by ToolDefinition (its fields are promoted, not
// directly settable in a composite literal).
func testTool(name, desc string, params json.RawMessage) wire.ToolDefinition {
	return wire.ToolDefinition{
		Type: "function",
		Function: struct {
			Name        string          `json:"name"`
			Description string          `json:"description,omitempty"`
			Parameters  json.RawMessage `json:"parameters,omitempty"`
		}{Name: name, Description: desc, Parameters: params},
	}
}

func TestCoerceSchemaGeminiDropsForbiddenKeywords(t *testing.T) {
	out, err := CoerceSchema(json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"additionalProperties":false,"$ref":"#/defs/X","$schema":"http://x"}`), DialectGemini)
	if err != nil {
		t.Fatalf("CoerceSchema failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("output not valid JSON: %v", err)
	}
	for _, k := range []string{"additionalProperties", "$ref", "$schema"} {
		if _, ok := m[k]; ok {
			t.Errorf("%q should be dropped for gemini, still present: %s", k, out)
		}
	}
}

func TestCoerceSchemaAnthropicDropsRef(t *testing.T) {
	out, err := CoerceSchema(json.RawMessage(`{"type":"object","$ref":"#/defs/X"}`), DialectAnthropic)
	if err != nil {
		t.Fatalf("CoerceSchema failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("output not valid JSON: %v", err)
	}
	if _, ok := m["$ref"]; ok {
		t.Error("$ref should be dropped for anthropic")
	}
}

func TestCoerceSchemaOpenAIKeepsValidSchema(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`)
	out, err := CoerceSchema(schema, DialectOpenAI)
	if err != nil {
		t.Fatalf("CoerceSchema failed: %v", err)
	}
	out2, err := CoerceSchema(out, DialectOpenAI)
	if err != nil {
		t.Fatalf("second coerce failed: %v", err)
	}
	if string(out) != string(out2) {
		t.Errorf("coercion not idempotent: %s vs %s", out, out2)
	}
}

func TestCoerceSchemaAddsMissingType(t *testing.T) {
	out, err := CoerceSchema(json.RawMessage(`{"properties":{"city":{"type":"string"}}}`), DialectGemini)
	if err != nil {
		t.Fatalf("CoerceSchema failed: %v", err)
	}
	if !strings.Contains(string(out), `"type":"object"`) {
		t.Errorf("expected type object to be added: %s", out)
	}
}

func TestCoerceSchemaEmptyDefaultsToObject(t *testing.T) {
	out, err := CoerceSchema(nil, DialectOpenAI)
	if err != nil {
		t.Fatalf("CoerceSchema failed: %v", err)
	}
	if string(out) != `{"type":"object"}` {
		t.Errorf("expected default object schema, got %s", out)
	}
}

func TestCoerceSchemaUnknownDialectErrors(t *testing.T) {
	if _, err := CoerceSchema(json.RawMessage(`{}`), Dialect("bogus")); err == nil {
		t.Error("unknown dialect should error")
	}
}

func TestReasoningReplayClaudeUnsignedThinkingUnrepresentable(t *testing.T) {
	st := &reasoning.State{Blocks: []reasoning.Block{{Kind: reasoning.KindThinking, Text: "thoughts"}}}
	status, _, err := ReasoningReplayForFormat(FormatClaude, st)
	if err == nil || status != reasoning.StatusUnrepresentable {
		t.Fatalf("expected unrepresentable error for unsigned thinking to claude, got status=%v err=%v", status, err)
	}
}

func TestReasoningReplayGeminiThoughtTranslated(t *testing.T) {
	st := &reasoning.State{Blocks: []reasoning.Block{{Kind: reasoning.KindThought, Text: "thoughts"}}}
	status, _, err := ReasoningReplayForFormat(FormatGemini, st)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if status != reasoning.StatusTranslated {
		t.Fatalf("expected translated, got %v", status)
	}
}

func TestReasoningReplayOpenAIThinkingNonReplayModelUnrepresentable(t *testing.T) {
	st := &reasoning.State{Blocks: []reasoning.Block{{Kind: reasoning.KindThought, Text: "thoughts"}}}
	status, _, err := ReasoningReplayForFormat(FormatOpenAI, st)
	if err == nil || status != reasoning.StatusUnrepresentable {
		t.Fatalf("expected unrepresentable for non-replay openai model, got status=%v err=%v", status, err)
	}
}

func TestReasoningReplayEmptyStateNone(t *testing.T) {
	status, _, err := ReasoningReplayForFormat(FormatClaude, nil)
	if err != nil || status != reasoning.StatusNone {
		t.Fatalf("expected none, got status=%v err=%v", status, err)
	}
}

func TestHoistDeferredToolsNilChoiceWithToolsBecomesAuto(t *testing.T) {
	tools := []wire.ToolDefinition{testTool("get_weather", "", nil)}
	out, choice, err := HoistDeferredTools(tools, nil)
	if err != nil {
		t.Fatalf("HoistDeferredTools failed: %v", err)
	}
	if choice != "auto" {
		t.Errorf("expected auto for deferred choice with tools, got %v", choice)
	}
	if len(out) != 1 {
		t.Errorf("expected 1 tool hoisted, got %d", len(out))
	}
}

func TestHoistDeferredToolsRequiredNoToolsErrors(t *testing.T) {
	if _, _, err := HoistDeferredTools(nil, "required"); err == nil {
		t.Error("required with no tools should error")
	}
}

func TestHoistDeferredToolsRequiredWithToolsUnchanged(t *testing.T) {
	tools := []wire.ToolDefinition{testTool("f", "", nil)}
	out, choice, err := HoistDeferredTools(tools, "required")
	if err != nil {
		t.Fatalf("HoistDeferredTools failed: %v", err)
	}
	if choice != "required" || len(out) != 1 {
		t.Errorf("expected unchanged required+tools, got choice=%v ntools=%d", choice, len(out))
	}
}

func TestHoistDeferredToolsNoneDropsTools(t *testing.T) {
	tools := []wire.ToolDefinition{testTool("f", "", nil)}
	out, choice, err := HoistDeferredTools(tools, "none")
	if err != nil {
		t.Fatalf("HoistDeferredTools failed: %v", err)
	}
	if choice != "none" || len(out) != 0 {
		t.Errorf("expected none with tools dropped, got choice=%v ntools=%d", choice, len(out))
	}
}

func TestStrictSystemHoistLeadingSystem(t *testing.T) {
	msgs := []wire.ChatMessage{{Role: "system", Content: mustJSON("You are helpful")}, {Role: "user", Content: mustJSON("hi")}}
	text, err := StrictSystemHoist(msgs)
	if err != nil {
		t.Fatalf("StrictSystemHoist failed: %v", err)
	}
	if text != "You are helpful" {
		t.Errorf("got %q", text)
	}
}

func TestStrictSystemHoistSystemAndDeveloper(t *testing.T) {
	msgs := []wire.ChatMessage{{Role: "developer", Content: mustJSON("dev instructions")}, {Role: "system", Content: mustJSON("system instructions")}, {Role: "user", Content: mustJSON("hi")}}
	text, err := StrictSystemHoist(msgs)
	if err != nil {
		t.Fatalf("StrictSystemHoist failed: %v", err)
	}
	if text != "dev instructions\n\nsystem instructions" {
		t.Errorf("got %q", text)
	}
}

func TestStrictSystemHoistNonLeadingSystemErrors(t *testing.T) {
	msgs := []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}, {Role: "system", Content: mustJSON("sys")}}
	if _, err := StrictSystemHoist(msgs); err == nil {
		t.Error("non-leading system message should error")
	}
}

func TestStrictSystemHoistNoSystem(t *testing.T) {
	msgs := []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}}
	text, err := StrictSystemHoist(msgs)
	if err != nil {
		t.Fatalf("StrictSystemHoist failed: %v", err)
	}
	if text != "" {
		t.Errorf("expected empty, got %q", text)
	}
}

func TestMarshalToolsXML(t *testing.T) {
	tools := []wire.ToolDefinition{testTool("get_weather", "Get the weather.", json.RawMessage(`{"type":"object"}`))}
	out := MarshalToolsXML(tools)
	if !strings.Contains(out, `<tools>`) || !strings.Contains(out, `name="get_weather"`) || !strings.Contains(out, `Get the weather.`) || !strings.HasSuffix(out, `</tools>`) {
		t.Errorf("bad marshal: %s", out)
	}
}

func TestParseXMLToolCallsPaired(t *testing.T) {
	calls, err := ParseXMLToolCalls(`use <tool-call name="get_weather">{"city":"Pune"}</tool-call> now`)
	if err != nil {
		t.Fatalf("ParseXMLToolCalls failed: %v", err)
	}
	if len(calls) != 1 || calls[0].Function.Name != "get_weather" || calls[0].Function.Arguments != `{"city":"Pune"}` || calls[0].ID == "" {
		t.Errorf("bad parse: %+v", calls)
	}
}

func TestParseXMLToolCallsInvalidJSONErrors(t *testing.T) {
	if _, err := ParseXMLToolCalls(`<tool-call name="f">not json</tool-call>`); err == nil {
		t.Error("invalid json arguments should error")
	}
}

func TestParseXMLToolCallsStableIDs(t *testing.T) {
	a, _ := ParseXMLToolCalls(`<tool-call name="get_weather">{"city":"Pune"}</tool-call>`)
	b, _ := ParseXMLToolCalls(`<tool-call name="get_weather">{"city":"Pune"}</tool-call>`)
	if a[0].ID != b[0].ID {
		t.Error("same call should get the same id")
	}
}

func TestMarshalParseRoundTrip(t *testing.T) {
	tools := []wire.ToolDefinition{testTool("get_weather", "d", json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}`))}
	xml := MarshalToolsXML(tools)
	if !strings.Contains(xml, `<tool name="get_weather"`) {
		t.Errorf("missing tool block: %s", xml)
	}
	if !strings.Contains(xml, `<parameter-schema>`) {
		t.Errorf("missing parameter schema: %s", xml)
	}
	calls, err := ParseXMLToolCalls(`<tool-call name="get_weather">{"city":"Pune"}</tool-call>`)
	if err != nil || len(calls) != 1 || calls[0].Function.Name != "get_weather" || calls[0].Function.Arguments != `{"city":"Pune"}` {
		t.Errorf("round trip failed: %v, %+v", err, calls)
	}
}

func TestNormalizeToolCallIDStable(t *testing.T) {
	if NormalizeToolCallID("get_weather", `{"city":"Pune"}`) != NormalizeToolCallID("get_weather", `{"city":"Pune"}`) {
		t.Error("same call should get the same id across wires")
	}
}

func TestNormalizeToolCallIDDifferentArgsDifferentID(t *testing.T) {
	if NormalizeToolCallID("get_weather", `{"city":"Pune"}`) == NormalizeToolCallID("get_weather", `{"city":"Delhi"}`) {
		t.Error("different arguments should get different ids")
	}
}

func TestNormalizeToolCallsMintsMissingIDs(t *testing.T) {
	out := NormalizeToolCalls([]wire.ToolCall{{Function: wire.ToolCallFunction{Name: "f", Arguments: "{}"}}})
	if len(out) != 1 || out[0].ID == "" {
		t.Error("missing id should be minted")
	}
}

func TestNormalizeToolCallsDedups(t *testing.T) {
	out := NormalizeToolCalls([]wire.ToolCall{{ID: "a", Function: wire.ToolCallFunction{Name: "f", Arguments: "{}"}}, {ID: "a", Function: wire.ToolCallFunction{Name: "f", Arguments: "{}"}}})
	if len(out) != 1 {
		t.Errorf("expected 1 unique call, got %d", len(out))
	}
}
