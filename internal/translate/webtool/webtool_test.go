package webtool

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func TestSystemPromptEmpty(t *testing.T) {
	shim := New(nil)
	if got := shim.SystemPrompt(); got != "" {
		t.Errorf("SystemPrompt() with no tools = %q, want empty", got)
	}
	shim = New([]wire.ToolDefinition{})
	if got := shim.SystemPrompt(); got != "" {
		t.Errorf("SystemPrompt() with empty tools = %q, want empty", got)
	}
}

func TestSystemPromptSingleTool(t *testing.T) {
	shim := New([]wire.ToolDefinition{
		{
			Function: struct {
				Name        string          `json:"name"`
				Description string          `json:"description,omitempty"`
				Parameters  json.RawMessage `json:"parameters,omitempty"`
			}{
				Name:        "get_weather",
				Description: "Get the current weather for a city",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
			},
		},
	})
	prompt := shim.SystemPrompt()
	if !strings.Contains(prompt, `<tool name="get_weather"`) {
		t.Errorf("SystemPrompt() missing tool name: %q", prompt)
	}
	if !strings.Contains(prompt, `description="Get the current weather for a city"`) {
		t.Errorf("SystemPrompt() missing description: %q", prompt)
	}
	if !strings.Contains(prompt, "</tools>") {
		t.Errorf("SystemPrompt() missing closing tag: %q", prompt)
	}
}

func TestSerializeTools(t *testing.T) {
	tools := []wire.ToolDefinition{
		{
			Function: struct {
				Name        string          `json:"name"`
				Description string          `json:"description,omitempty"`
				Parameters  json.RawMessage `json:"parameters,omitempty"`
			}{
				Name:        "search",
				Description: "Search the web",
				Parameters:  json.RawMessage(`{"type":"object"}`),
			},
		},
	}
	out := SerializeTools(tools)
	if !strings.Contains(out, `<tool name="search"`) {
		t.Errorf("SerializeTools missing tool name: %q", out)
	}
	if !strings.Contains(out, `description="Search the web"`) {
		t.Errorf("SerializeTools missing description: %q", out)
	}
}

func TestParseToolCalls(t *testing.T) {
	text := `Here is the weather:
<tool-call name="get_weather">{"city":"Pune"}</tool-call>
And that is all.`
	calls, err := ParseToolCalls(text)
	if err != nil {
		t.Fatalf("ParseToolCalls() error: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("ParseToolCalls() returned %d calls, want 1", len(calls))
	}
	if calls[0].ID != "get_weather" {
		t.Errorf("ParseToolCalls() ID = %q, want %q", calls[0].ID, "get_weather")
	}
	if calls[0].Type != "function" {
		t.Errorf("ParseToolCalls() Type = %q, want %q", calls[0].Type, "function")
	}
	if calls[0].Function.Name != "get_weather" {
		t.Errorf("ParseToolCalls() Function.Name = %q, want %q", calls[0].Function.Name, "get_weather")
	}
	if string(calls[0].Function.Arguments) != `{"city":"Pune"}` {
		t.Errorf("ParseToolCalls() Function.Arguments = %q, want %q", string(calls[0].Function.Arguments), `{"city":"Pune"}`)
	}
}

func TestParseToolCallsMultiple(t *testing.T) {
	text := `<tool-call name="search">{"q":"golang"}</tool-call>
Some text between.
<tool-call name="get_weather">{"city":"Mumbai"}</tool-call>`
	calls, err := ParseToolCalls(text)
	if err != nil {
		t.Fatalf("ParseToolCalls() error: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("ParseToolCalls() returned %d calls, want 2", len(calls))
	}
	if calls[0].Function.Name != "search" {
		t.Errorf("call 0 name = %q, want %q", calls[0].Function.Name, "search")
	}
	if calls[1].Function.Name != "get_weather" {
		t.Errorf("call 1 name = %q, want %q", calls[1].Function.Name, "get_weather")
	}
}

func TestParseToolCallsSelfClosing(t *testing.T) {
	text := `<tool-call name="noop" />`
	calls, err := ParseToolCalls(text)
	if err != nil {
		t.Fatalf("ParseToolCalls() error: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("ParseToolCalls() returned %d calls, want 1", len(calls))
	}
	if calls[0].Function.Name != "noop" {
		t.Errorf("call name = %q, want %q", calls[0].Function.Name, "noop")
	}
}

func TestParseToolCallsEmpty(t *testing.T) {
	calls, err := ParseToolCalls("No tool calls here.")
	if err != nil {
		t.Fatalf("ParseToolCalls() error: %v", err)
	}
	if len(calls) != 0 {
		t.Errorf("ParseToolCalls() returned %d calls, want 0", len(calls))
	}
}

func TestRoundTrip(t *testing.T) {
	tools := []wire.ToolDefinition{
		{
			Function: struct {
				Name        string          `json:"name"`
				Description string          `json:"description,omitempty"`
				Parameters  json.RawMessage `json:"parameters,omitempty"`
			}{
				Name:        "get_weather",
				Description: "Get the current weather",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
			},
		},
	}
	shim := New(tools)
	prompt := shim.SystemPrompt()
	if prompt == "" {
		t.Fatal("SystemPrompt() returned empty")
	}

	// Simulate model generating a tool call in response to the prompt
	modelResponse := `The weather in Pune is sunny.<tool-call name="get_weather">{"city":"Pune"}</tool-call>`
	calls, err := ParseToolCalls(modelResponse)
	if err != nil {
		t.Fatalf("ParseToolCalls() error: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("Round-trip: got %d calls, want 1", len(calls))
	}
	if calls[0].Function.Name != "get_weather" {
		t.Errorf("Round-trip: name = %q, want %q", calls[0].Function.Name, "get_weather")
	}
	if string(calls[0].Function.Arguments) != `{"city":"Pune"}` {
		t.Errorf("Round-trip: arguments = %q, want %q", string(calls[0].Function.Arguments), `{"city":"Pune"}`)
	}
}

func TestEscapeAttr(t *testing.T) {
	if got := escapeAttr(`he said "hello"`); got != `he said &quot;hello&quot;` {
		t.Errorf(`escapeAttr("he said \"hello\"") = %q, want %q`, got, `he said &quot;hello&quot;`)
	}
	if got := escapeAttr("a<b&c>d"); got != "a&lt;b&amp;c&gt;d" {
		t.Errorf(`escapeAttr("a<b&c>d") = %q, want %q`, got, "a&lt;b&amp;c&gt;d")
	}
}
