package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// g20ToolDefinition builds one OpenAI function tool definition.
func g20ToolDefinition(name, description string) wire.ToolDefinition {
	tool := wire.ToolDefinition{Type: "function"}
	tool.Function.Name = name
	tool.Function.Description = description
	return tool
}

// g20RoundTripper serves a canned response for every request.
type g20RoundTripper func(*http.Request) (*http.Response, error)

func (f g20RoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A provider whose chat surface cannot execute tools (the DeepSeek
// quirk) receives the tool definitions inside the system prompt and
// its <tool-call> answer comes back as a tool call. The quirk is
// resolved from the base URL, so the test dials api.deepseek.com
// through an injected transport.
func TestDeepSeekClientBindsWebToolsIntoThePrompt(t *testing.T) {
	var sent []byte
	hc := &http.Client{Transport: g20RoundTripper(func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		sent = b
		payload := `{"model":"deepseek-chat","choices":[{"message":{"role":"assistant","content":"<tool-call name=\"web_search\">{\"query\":\"weather\"}</tool-call>"},"finish_reason":"stop"}]}`
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	c, err := NewClient("https://api.deepseek.com", "sk-test", WithHTTPClient(hc))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := c.Chat(context.Background(), ChatRequest{
		Model:    "deepseek-chat",
		Messages: []Message{{Role: "user", Content: "weather?"}},
		Tools: []wire.ToolDefinition{
			g20ToolDefinition("web_search", "search the web"),
			g20ToolDefinition("get_weather", "the weather"),
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(sent, &body); err != nil {
		t.Fatalf("decode the request: %v (%s)", err, sent)
	}
	sentTools, _ := body["tools"].([]any)
	if len(sentTools) != 1 {
		t.Fatalf("the web tool was not taken out of the tools array: %s", sent)
	}
	only, _ := sentTools[0].(map[string]any)
	fn, _ := only["function"].(map[string]any)
	if fn["name"] != "get_weather" {
		t.Fatalf("the tools array lost the native function tool: %s", sent)
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		t.Fatalf("no messages were sent: %s", sent)
	}
	first, _ := msgs[0].(map[string]any)
	content, _ := first["content"].(string)
	if !strings.Contains(content, "web_search") {
		t.Fatalf("the web tool is not bound into the prompt: %s", sent)
	}
	if strings.Contains(content, "get_weather") {
		t.Fatalf("a native function tool was bound into the prompt: %s", sent)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v, want exactly one", resp.ToolCalls)
	}
	if resp.ToolCalls[0].Function.Name != "web_search" {
		t.Fatalf("tool call = %+v, want web_search", resp.ToolCalls[0])
	}
	if resp.ToolCalls[0].ID == "" {
		t.Fatal("the parsed tool call carries no id")
	}
}
