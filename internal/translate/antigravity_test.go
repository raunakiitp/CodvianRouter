package translate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// TestConvertAntigravityRequestRoundTrip translates an OpenAI request
// through the Antigravity envelope (reusing the Gemini wire for the
// inner body), re-encodes it through JSON, unwraps a Gemini response
// that answers the request, and maps it back to OpenAI, asserting the
// assistant turn round-trips semantically.
func TestConvertAntigravityRequestRoundTrip(t *testing.T) {
	req := wire.ChatCompletionRequest{
		Model: "gemini-3.1-pro-low",
		Messages: []wire.ChatMessage{
			{Role: "system", Content: mustJSON("be brief")},
			{Role: "user", Content: mustJSON("hello")},
		},
	}
	env, err := ConvertAntigravityRequest(req, "proj-1")
	if err != nil {
		t.Fatalf("ConvertAntigravityRequest: %v", err)
	}

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded AntigravityEnvelope
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v\nbody: %s", err, raw)
	}
	if decoded.Project != "proj-1" || decoded.Model != "gemini-3.1-pro-low" {
		t.Errorf("project/model = %q/%q", decoded.Project, decoded.Model)
	}
	if decoded.RequestType != "agent" || decoded.UserAgent != "antigravity" {
		t.Errorf("requestType/userAgent = %q/%q", decoded.RequestType, decoded.UserAgent)
	}
	if !strings.HasPrefix(decoded.RequestID, "agent-") || len(decoded.RequestID) != len("agent-")+32 {
		t.Errorf("requestId = %q", decoded.RequestID)
	}
	if decoded.Request == nil {
		t.Fatalf("inner Gemini request is nil")
	}
	// The inner body is the native Gemini shape: system instruction
	// and user content translated by the reused wire logic.
	if decoded.Request.SystemInstruction == nil || len(decoded.Request.SystemInstruction.Parts) != 1 ||
		decoded.Request.SystemInstruction.Parts[0].Text != "be brief" {
		t.Errorf("systemInstruction = %+v", decoded.Request.SystemInstruction)
	}
	if len(decoded.Request.Contents) != 1 || decoded.Request.Contents[0].Role != "user" ||
		decoded.Request.Contents[0].Parts[0].Text != "hello" {
		t.Errorf("contents = %+v", decoded.Request.Contents)
	}

	// The provider answers with a wrapped Gemini response.
	resp := &AntigravityResponse{Response: &wire.GeminiResponse{
		ModelVersion: "gemini-3.1-pro-low",
		Candidates: []wire.GeminiCandidate{{
			Content:      &wire.GeminiContent{Role: "model", Parts: []wire.GeminiPart{{Text: "hello!"}}},
			FinishReason: "STOP",
		}},
		UsageMetadata: &wire.GeminiUsageMetadata{
			PromptTokenCount: 5, CandidatesTokenCount: 2, TotalTokenCount: 7,
		},
	}}
	back, err := ConvertAntigravityResponse(resp)
	if err != nil {
		t.Fatalf("ConvertAntigravityResponse: %v", err)
	}
	var reply string
	if err := json.Unmarshal(back.Choices[0].Message.Content, &reply); err != nil || reply != "hello!" {
		t.Errorf("reply = %s (err %v)", back.Choices[0].Message.Content, err)
	}
	if back.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q", back.Choices[0].FinishReason)
	}
	if back.Usage.PromptTokens != 5 || back.Usage.CompletionTokens != 2 || back.Usage.TotalTokens != 7 {
		t.Errorf("usage = %+v", back.Usage)
	}
	if back.Object != "chat.completion" {
		t.Errorf("object = %q", back.Object)
	}
}

func TestConvertAntigravityRequestRefusals(t *testing.T) {
	// Empty model.
	if _, err := ConvertAntigravityRequest(wire.ChatCompletionRequest{
		Model:    "",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}},
	}, "p"); !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable", err)
	}
	// The inner conversion refuses what the Gemini wire refuses
	// (e.g. more than five stop sequences).
	req := wire.ChatCompletionRequest{
		Model:    "gemini-3.1-pro-low",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}},
		Stop:     []string{"a", "b", "c", "d", "e", "f"},
	}
	if _, err := ConvertAntigravityRequest(req, "p"); !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable", err)
	}
	// An envelope without an inner response.
	if _, err := ConvertAntigravityResponse(&AntigravityResponse{}); !IsUnrepresentable(err) {
		t.Errorf("err = %v, want unrepresentable", err)
	}
}

// TestTranslateAntigravityStream feeds wrapped Gemini SSE payloads and
// asserts the delegated stream translation reassembles, including a
// bare (unwrapped) payload tolerated mid-stream.
func TestTranslateAntigravityStream(t *testing.T) {
	stream := "data: {\"response\": {\"candidates\": [{\"content\": {\"role\": \"model\", \"parts\": [{\"text\": \"Hel\"}]}}]}}\n\n" +
		"data: {\"response\": {\"candidates\": [{\"content\": {\"role\": \"model\", \"parts\": [{\"text\": \"lo!\"}]}}]}}\n\n" +
		"data: {\"candidates\": [{\"finishReason\": \"STOP\", \"content\": {\"role\": \"model\", \"parts\": [{\"text\": \"\"}]}}], " +
		"\"usageMetadata\": {\"promptTokenCount\": 4, \"candidatesTokenCount\": 4, \"totalTokenCount\": 8}}\n\n"

	var chunks []wire.ChatChunk
	res, err := TranslateAntigravityStream(strings.NewReader(stream), func(c wire.ChatChunk) error {
		chunks = append(chunks, c)
		return nil
	})
	if err != nil {
		t.Fatalf("TranslateAntigravityStream: %v", err)
	}
	if res.Content != "Hello!" || res.FinishReason != "stop" {
		t.Fatalf("content/finish = %q/%q", res.Content, res.FinishReason)
	}
	if res.Usage.PromptTokens != 4 || res.Usage.CompletionTokens != 4 || res.Usage.TotalTokens != 8 {
		t.Errorf("usage = %+v", res.Usage)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	if chunks[0].Choices[0].Delta.Content != "Hel" || chunks[1].Choices[0].Delta.Content != "lo!" {
		t.Errorf("deltas = %q, %q", chunks[0].Choices[0].Delta.Content, chunks[1].Choices[0].Delta.Content)
	}
}

func TestTranslateAntigravityStreamEmpty(t *testing.T) {
	if _, err := TranslateAntigravityStream(strings.NewReader(""), nil); err == nil {
		t.Errorf("empty stream returned no error")
	}
}

func TestTranslateAntigravityStreamError(t *testing.T) {
	// A Gemini-shaped error envelope passes through to the wire's
	// Gemini stream error mapping.
	stream := "data: {\"response\": {\"error\": {\"code\": 429, \"message\": \"Resource exhausted\", \"status\": \"RESOURCE_EXHAUSTED\"}}}\n\n"
	_, err := TranslateAntigravityStream(strings.NewReader(stream), nil)
	if err == nil {
		t.Fatalf("error envelope returned no error")
	}
	var ge *wire.GeminiError
	if !asGeminiError(err, &ge) || ge.StatusCode != 429 {
		t.Fatalf("err = %v, want *wire.GeminiError 429", err)
	}
}

func asGeminiError(err error, target **wire.GeminiError) bool {
	for err != nil {
		if ge, ok := err.(*wire.GeminiError); ok {
			*target = ge
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TestAntigravityClientIntake proves the server-edge intake direction:
// an Antigravity-format (Cloud Code Assist) client request translates to
// the canonical OpenAI chat-completions shape — messages, tool calls,
// tool choice, generation parameters — and its SSE stream translates to
// canonical OpenAI chat-completion chunks, the same edge-normalization
// shape as the other openai<->provider pairs.
func TestAntigravityClientIntake(t *testing.T) {
	t.Run("translates messages from the Antigravity envelope", func(t *testing.T) {
		env := &AntigravityEnvelope{
			Model:   "gemini-3.1-pro-low",
			Request: &wire.GeminiRequest{},
		}
		env.Request.SystemInstruction = &wire.GeminiContent{Parts: []wire.GeminiPart{{Text: "be brief"}}}
		env.Request.Contents = []wire.GeminiContent{
			{Role: "user", Parts: []wire.GeminiPart{{Text: "hello"}}},
			{Role: "model", Parts: []wire.GeminiPart{{Text: "hi there"}}},
		}
		req, err := ConvertAntigravityToOpenAIRequest(env)
		if err != nil {
			t.Fatalf("ConvertAntigravityToOpenAIRequest: %v", err)
		}
		if req.Model != "gemini-3.1-pro-low" {
			t.Errorf("model = %q, want %q", req.Model, "gemini-3.1-pro-low")
		}
		if len(req.Messages) != 3 {
			t.Fatalf("messages = %d, want 3", len(req.Messages))
		}
		if got := string(req.Messages[0].Content); got != `"be brief"` || req.Messages[0].Role != "system" {
			t.Errorf("message[0] = %+v, want system \"be brief\"", req.Messages[0])
		}
		if got := string(req.Messages[1].Content); got != `"hello"` || req.Messages[1].Role != "user" {
			t.Errorf("message[1] = %+v, want user \"hello\"", req.Messages[1])
		}
		if got := string(req.Messages[2].Content); got != `"hi there"` || req.Messages[2].Role != "assistant" {
			t.Errorf("message[2] = %+v, want assistant \"hi there\"", req.Messages[2])
		}
	})

	t.Run("translates tool calls and tool results", func(t *testing.T) {
		env := &AntigravityEnvelope{
			Model: "gemini-3.1-pro-low",
			Request: &wire.GeminiRequest{
				Contents: []wire.GeminiContent{
					{Role: "user", Parts: []wire.GeminiPart{{Text: "what is the weather in Paris?"}}},
					{Role: "model", Parts: []wire.GeminiPart{
						{Text: "I'll check."},
						{FunctionCall: &wire.GeminiFunctionCall{Name: "get_weather", Args: json.RawMessage(`{"city":"Paris"}`)}},
					}},
					{Role: "function", Parts: []wire.GeminiPart{
						{FunctionResponse: &wire.GeminiFunctionResponse{Name: "get_weather", Response: json.RawMessage(`{"temp":"19C"}`)}},
					}},
				},
			},
		}
		req, err := ConvertAntigravityToOpenAIRequest(env)
		if err != nil {
			t.Fatalf("ConvertAntigravityToOpenAIRequest: %v", err)
		}
		if len(req.Messages) != 3 {
			t.Fatalf("messages = %d, want 3", len(req.Messages))
		}
		assistant := req.Messages[1]
		if assistant.Role != "assistant" || string(assistant.Content) != `"I'll check."` {
			t.Errorf("assistant message = %+v", assistant)
		}
		if len(assistant.ToolCalls) != 1 {
			t.Fatalf("tool_calls = %d, want 1", len(assistant.ToolCalls))
		}
		tc := assistant.ToolCalls[0]
		if tc.ID != "call-antigravity-1" || tc.Type != "function" || tc.Function.Name != "get_weather" || tc.Function.Arguments != `{"city":"Paris"}` {
			t.Errorf("tool_call = %+v", tc)
		}
		tool := req.Messages[2]
		if tool.Role != "tool" || tool.Name != "get_weather" || tool.ToolCallID != "call-antigravity-1" || string(tool.Content) != `{"temp":"19C"}` {
			t.Errorf("tool message = %+v", tool)
		}
	})

	t.Run("translates tools, tool_choice and generation params", func(t *testing.T) {
		env := &AntigravityEnvelope{
			Model: "gemini-3.1-pro-low",
			Request: &wire.GeminiRequest{
				Contents: []wire.GeminiContent{{Role: "user", Parts: []wire.GeminiPart{{Text: "hi"}}}},
				Tools: []wire.GeminiTool{{FunctionDeclarations: []wire.GeminiFunctionDeclaration{{
					Name:        "get_weather",
					Description: "weather lookup",
					Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`),
				}}}},
				ToolConfig: &wire.GeminiToolConfig{FunctionCallingConfig: wire.GeminiFunctionCallingConfig{Mode: "ANY", AllowedFunctionNames: []string{"get_weather"}}},
				GenerationConfig: &wire.GeminiGenerationConfig{
					Temperature:     ptr(0.7),
					TopP:            ptr(0.9),
					MaxOutputTokens: ptr(100),
					StopSequences:   []string{"STOP"},
				},
			},
		}
		req, err := ConvertAntigravityToOpenAIRequest(env)
		if err != nil {
			t.Fatalf("ConvertAntigravityToOpenAIRequest: %v", err)
		}
		if len(req.Tools) != 1 || req.Tools[0].Type != "function" || req.Tools[0].Function.Name != "get_weather" {
			t.Errorf("tools = %+v", req.Tools)
		}
		tc, ok := req.ToolChoice.(map[string]any)
		if !ok {
			t.Fatalf("tool_choice = %T, want named-function map", req.ToolChoice)
		}
		fn, _ := tc["function"].(map[string]any)
		if fn["name"] != "get_weather" {
			t.Errorf("tool_choice function name = %v, want get_weather", fn["name"])
		}
		if req.Temperature == nil || *req.Temperature != 0.7 || req.TopP == nil || *req.TopP != 0.9 {
			t.Errorf("temperature/top_p = %v/%v", req.Temperature, req.TopP)
		}
		if req.MaxTokens != 100 {
			t.Errorf("max_tokens = %d, want 100", req.MaxTokens)
		}
		if len(req.Stop) != 1 || req.Stop[0] != "STOP" {
			t.Errorf("stop = %v, want [STOP]", req.Stop)
		}
	})

	t.Run("translates streaming Antigravity SSE to OpenAI chunks", func(t *testing.T) {
		mk := func(parts ...any) string {
			cand := map[string]any{"content": map[string]any{"role": "model", "parts": parts}}
			env, err := json.Marshal(map[string]any{"response": map[string]any{"candidates": []any{cand}}})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			return "data: " + string(env) + "\n\n"
		}
		final, err := json.Marshal(map[string]any{"response": map[string]any{"candidates": []any{
			map[string]any{"finishReason": "STOP", "content": map[string]any{"role": "model", "parts": []any{}}},
		}, "usageMetadata": map[string]any{"promptTokenCount": 4, "candidatesTokenCount": 4, "totalTokenCount": 8}}})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		stream := mk(map[string]any{"text": "Hel"},
			map[string]any{"functionCall": map[string]any{"name": "get_weather", "args": `{"city":"Paris"}`}}) +
			mk(map[string]any{"text": "lo!"}) + "data: " + string(final) + "\n\n"

		var chunks []wire.ChatChunk
		res, err := TranslateAntigravityStream(strings.NewReader(stream), func(c wire.ChatChunk) error {
			chunks = append(chunks, c)
			return nil
		})
		if err != nil {
			t.Fatalf("TranslateAntigravityStream: %v", err)
		}
		if res.Content != "Hello!" || res.FinishReason != "stop" {
			t.Fatalf("content/finish = %q/%q", res.Content, res.FinishReason)
		}
		if res.Usage.PromptTokens != 4 || res.Usage.CompletionTokens != 4 || res.Usage.TotalTokens != 8 {
			t.Errorf("usage = %+v", res.Usage)
		}
		if len(res.ToolCalls) != 1 {
			t.Fatalf("tool_calls = %d, want 1", len(res.ToolCalls))
		}
		tc := res.ToolCalls[0]
		if tc.ID != "call_0" || tc.Type != "function" || tc.Function.Name != "get_weather" {
			t.Errorf("streamed tool_call = %+v", tc)
		}
		args := argsObject(t, tc.Function.Arguments)
		if got, _ := args["city"].(string); got != "Paris" {
			t.Errorf("streamed tool_call args city = %q, want Paris", got)
		}
		if len(chunks) != 5 {
			t.Fatalf("chunks = %d, want 5 (text, tool init, text, args, final)", len(chunks))
		}
		if chunks[0].Choices[0].Delta.Content != "Hel" {
			t.Errorf("chunk0 delta = %q", chunks[0].Choices[0].Delta.Content)
		}
		if got := chunks[1].Choices[0].Delta.ToolCalls[0]; got.ID != "call_0" || got.Function.Name != "get_weather" {
			t.Errorf("chunk1 tool call = %+v", got)
		}
		chunkArgs := argsObject(t, chunks[2].Choices[0].Delta.ToolCalls[0].Function.Arguments)
		if got, _ := chunkArgs["city"].(string); got != "Paris" {
			t.Errorf("chunk2 args city = %q, want Paris", got)
		}
		if chunks[3].Choices[0].Delta.Content != "lo!" {
			t.Errorf("chunk3 delta = %q", chunks[3].Choices[0].Delta.Content)
		}
		if chunks[4].Choices[0].FinishReason == nil || *chunks[4].Choices[0].FinishReason != "stop" {
			t.Errorf("final chunk finish_reason = %v, want stop", chunks[4].Choices[0].FinishReason)
		}
	})

	t.Run("refuses unrepresentable intake requests", func(t *testing.T) {
		if _, err := ConvertAntigravityToOpenAIRequest(nil); !IsUnrepresentable(err) {
			t.Errorf("nil envelope: err = %v, want unrepresentable", err)
		}
		if _, err := ConvertAntigravityToOpenAIRequest(&AntigravityEnvelope{Request: &wire.GeminiRequest{}}); !IsUnrepresentable(err) {
			t.Errorf("empty model: err = %v, want unrepresentable", err)
		}
		if _, err := ConvertAntigravityToOpenAIRequest(&AntigravityEnvelope{Model: "m"}); !IsUnrepresentable(err) {
			t.Errorf("nil request: err = %v, want unrepresentable", err)
		}
		if _, err := ConvertAntigravityToOpenAIRequest(&AntigravityEnvelope{Model: "m", Request: &wire.GeminiRequest{}}); !IsUnrepresentable(err) {
			t.Errorf("empty contents: err = %v, want unrepresentable", err)
		}
		if _, err := ConvertAntigravityToOpenAIRequest(&AntigravityEnvelope{
			Model: "m", Request: &wire.GeminiRequest{Contents: []wire.GeminiContent{{Role: "system", Parts: []wire.GeminiPart{{Text: "no"}}}}},
		}); !IsUnrepresentable(err) {
			t.Errorf("system role in contents: err = %v, want unrepresentable", err)
		}
		if _, err := ConvertAntigravityToOpenAIRequest(&AntigravityEnvelope{
			Model: "m", Request: &wire.GeminiRequest{
				Contents:   []wire.GeminiContent{{Role: "user", Parts: []wire.GeminiPart{{Text: "hi"}}}},
				ToolConfig: &wire.GeminiToolConfig{FunctionCallingConfig: wire.GeminiFunctionCallingConfig{Mode: "FOO"}},
			},
		}); !IsUnrepresentable(err) {
			t.Errorf("unknown tool_config mode: err = %v, want unrepresentable", err)
		}
	})
}

// argsObject decodes a tool-call arguments payload: the wire delivers
// arguments either as a raw JSON object or (via the SSE path) as a
// JSON string wrapping one, so accept both and return the object.
func argsObject(t *testing.T, s string) map[string]any {
	t.Helper()
	var raw any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		t.Fatalf("tool_call args are not JSON: %v", err)
	}
	switch m := raw.(type) {
	case map[string]any:
		return m
	case string:
		var mm map[string]any
		if err := json.Unmarshal([]byte(m), &mm); err != nil {
			t.Fatalf("tool_call args string is not a JSON object: %v", err)
		}
		return mm
	default:
		t.Fatalf("tool_call args are %T, want object", raw)
		return nil
	}
}

// ptr returns a pointer to v, for building test fixtures.
func ptr[T any](v T) *T { return &v }
