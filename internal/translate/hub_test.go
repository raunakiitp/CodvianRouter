package translate

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func ptrString(v string) *string { return &v }

// assertChatContent decodes an OpenAI message's RawMessage content as a
// plain string and returns it.
func assertChatContent(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("message content is not a JSON string: %v", err)
	}
	if s != want {
		t.Errorf("content = %q, want %q", s, want)
	}
}

func TestHubOpenAIClaudeRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatClaude, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> claude) failed: %v", err)
	}
	ar, ok := out.(*wire.AnthropicRequest)
	if !ok {
		t.Fatalf("got %T, want *wire.AnthropicRequest", out)
	}
	if ar.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q", ar.Model, "gpt-4o")
	}
	if ar.System != "You are a helpful assistant." {
		t.Errorf("system = %q, want %q", ar.System, "You are a helpful assistant.")
	}
	if len(ar.Messages) != 1 || ar.Messages[0].Role != "user" {
		t.Errorf("messages = %+v, want one user message", ar.Messages)
	}
	var text string
	for _, b := range ar.Messages[0].Content {
		if b.Type == "text" {
			text = b.Text
		}
	}
	if text != "What is the weather in Tokyo?" {
		t.Errorf("user text = %q, want %q", text, "What is the weather in Tokyo?")
	}
	if len(ar.Tools) != 1 || ar.Tools[0].Name != "get_weather" {
		t.Errorf("tools = %+v, want one get_weather tool", ar.Tools)
	}
	if ar.MaxTokens == 0 {
		t.Error("max_tokens must be set on the Anthropic request")
	}

	resp := &wire.AnthropicResponse{
		Role:       "assistant",
		Content:    []wire.AnthropicBlock{{Type: "text", Text: "It is sunny in Tokyo."}},
		Model:      "claude-3-opus",
		StopReason: ptrString("stop"),
		Usage:      wire.AnthropicUsage{InputTokens: 20, OutputTokens: 13},
	}
	back, err := translateResponse(FormatOpenAI, FormatClaude, resp)
	if err != nil {
		t.Fatalf("translateResponse(openai <- claude) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	if len(ocr.Choices) != 1 {
		t.Fatalf("choices = %+v, want exactly one", ocr.Choices)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "It is sunny in Tokyo.")
	if ocr.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want %q", ocr.Choices[0].FinishReason, "stop")
	}
	if ocr.Choices[0].Message.Role != "assistant" {
		t.Errorf("role = %q, want %q", ocr.Choices[0].Message.Role, "assistant")
	}
	if ocr.Usage.PromptTokens != 20 || ocr.Usage.CompletionTokens != 13 || ocr.Usage.TotalTokens != 33 {
		t.Errorf("usage = %+v, want {20, 13, 33}", ocr.Usage)
	}
}

func TestHubOpenAIGeminiRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatGemini, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> gemini) failed: %v", err)
	}
	gr, ok := out.(*wire.GeminiRequest)
	if !ok {
		t.Fatalf("got %T, want *wire.GeminiRequest", out)
	}
	if len(gr.Contents) != 1 || gr.Contents[0].Role != "user" {
		t.Errorf("contents = %+v, want one user content", gr.Contents)
	}
	if len(gr.Contents[0].Parts) != 1 || gr.Contents[0].Parts[0].Text != "What is the weather in Tokyo?" {
		t.Errorf("parts = %+v, want the user text", gr.Contents[0].Parts)
	}
	if gr.SystemInstruction == nil || gr.SystemInstruction.Parts[0].Text != "You are a helpful assistant." {
		t.Errorf("systemInstruction = %+v, want the system text", gr.SystemInstruction)
	}

	resp := &wire.GeminiResponse{
		ModelVersion: "gemini-2.5-pro",
		Candidates: []wire.GeminiCandidate{{
			Index:        0,
			Content:      &wire.GeminiContent{Role: "model", Parts: []wire.GeminiPart{{Text: "It is sunny in Tokyo."}}},
			FinishReason: "STOP",
		}},
		UsageMetadata: &wire.GeminiUsageMetadata{PromptTokenCount: 20, CandidatesTokenCount: 13, TotalTokenCount: 33},
	}
	back, err := translateResponse(FormatOpenAI, FormatGemini, resp)
	if err != nil {
		t.Fatalf("translateResponse(openai <- gemini) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "It is sunny in Tokyo.")
	if ocr.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want %q", ocr.Choices[0].FinishReason, "stop")
	}
	if ocr.Usage.PromptTokens != 20 || ocr.Usage.CompletionTokens != 13 || ocr.Usage.TotalTokens != 33 {
		t.Errorf("usage = %+v, want {20, 13, 33}", ocr.Usage)
	}
}

func TestHubClaudeGeminiRoundTrip(t *testing.T) {
	// claude -> gemini request, gemini -> claude response.
	anthropicReq := &wire.AnthropicRequest{
		Model:     "claude-3-opus",
		MaxTokens: 1024,
		System:    "system instructions",
		Messages: []wire.AnthropicMessage{{
			Role:    "user",
			Content: []wire.AnthropicBlock{{Type: "text", Text: "What is the weather in Tokyo?"}},
		}},
	}
	out, err := translateRequest(FormatClaude, FormatGemini, anthropicReq)
	if err != nil {
		t.Fatalf("translateRequest(claude -> gemini) failed: %v", err)
	}
	gr, ok := out.(*wire.GeminiRequest)
	if !ok {
		t.Fatalf("got %T, want *wire.GeminiRequest", out)
	}
	if gr.SystemInstruction == nil || gr.SystemInstruction.Parts[0].Text != "system instructions" {
		t.Errorf("systemInstruction = %+v", gr.SystemInstruction)
	}
	if len(gr.Contents) != 1 || gr.Contents[0].Parts[0].Text != "What is the weather in Tokyo?" {
		t.Errorf("contents = %+v", gr.Contents)
	}

	geminiResp := &wire.GeminiResponse{
		ModelVersion: "gemini-2.5-pro",
		Candidates: []wire.GeminiCandidate{{
			Index:        0,
			Content:      &wire.GeminiContent{Role: "model", Parts: []wire.GeminiPart{{Text: "It is sunny in Tokyo."}}},
			FinishReason: "STOP",
		}},
		UsageMetadata: &wire.GeminiUsageMetadata{PromptTokenCount: 7, CandidatesTokenCount: 9, TotalTokenCount: 16},
	}
	back, err := translateResponse(FormatClaude, FormatGemini, geminiResp)
	if err != nil {
		t.Fatalf("translateResponse(claude <- gemini) failed: %v", err)
	}
	ar, ok := back.(*wire.AnthropicResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.AnthropicResponse", back)
	}
	if len(ar.Content) != 1 || ar.Content[0].Type != "text" || ar.Content[0].Text != "It is sunny in Tokyo." {
		t.Errorf("content = %+v", ar.Content)
	}
	if ar.StopReason == nil || *ar.StopReason != "stop" {
		t.Errorf("stop_reason = %v, want stop", ar.StopReason)
	}
	if ar.Model != "gemini-2.5-pro" {
		t.Errorf("model = %q, want %q", ar.Model, "gemini-2.5-pro")
	}
	if ar.Usage.InputTokens != 7 || ar.Usage.OutputTokens != 9 {
		t.Errorf("usage = %+v", ar.Usage)
	}
}

func TestHubGeminiClaudeRoundTrip(t *testing.T) {
	geminiReq := &wire.GeminiRequest{
		Contents: []wire.GeminiContent{{
			Role:  "user",
			Parts: []wire.GeminiPart{{Text: "What is the weather in Tokyo?"}},
		}},
	}
	out, err := translateRequest(FormatGemini, FormatClaude, geminiReq)
	if err != nil {
		t.Fatalf("translateRequest(gemini -> claude) failed: %v", err)
	}
	ar, ok := out.(*wire.AnthropicRequest)
	if !ok {
		t.Fatalf("got %T, want *wire.AnthropicRequest", out)
	}
	if len(ar.Messages) != 1 || ar.Messages[0].Role != "user" {
		t.Errorf("messages = %+v", ar.Messages)
	}

	anthropicResp := &wire.AnthropicResponse{
		Role:       "assistant",
		Content:    []wire.AnthropicBlock{{Type: "text", Text: "It is sunny in Tokyo."}},
		Model:      "claude-3-opus",
		StopReason: ptrString("stop"),
		Usage:      wire.AnthropicUsage{InputTokens: 5, OutputTokens: 8},
	}
	back, err := translateResponse(FormatGemini, FormatClaude, anthropicResp)
	if err != nil {
		t.Fatalf("translateResponse(gemini <- claude) failed: %v", err)
	}
	gr, ok := back.(*wire.GeminiResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.GeminiResponse", back)
	}
	if len(gr.Candidates) != 1 || len(gr.Candidates[0].Content.Parts) != 1 {
		t.Fatalf("candidates = %+v", gr.Candidates)
	}
	if gr.Candidates[0].Content.Parts[0].Text != "It is sunny in Tokyo." {
		t.Errorf("text = %q", gr.Candidates[0].Content.Parts[0].Text)
	}
	if gr.Candidates[0].FinishReason != "STOP" {
		t.Errorf("finish_reason = %q, want STOP", gr.Candidates[0].FinishReason)
	}
}

func TestHubCrossFormatClaudeClientServedGeminiAndViceVersa(t *testing.T) {
	// A Claude-native client served a Gemini model, and vice versa:
	// neither direction may fall back to a generic passthrough or fail.

	anthropicReq := &wire.AnthropicRequest{
		Model:     "claude-3-opus",
		MaxTokens: 1024,
		Messages: []wire.AnthropicMessage{{
			Role:    "user",
			Content: []wire.AnthropicBlock{{Type: "text", Text: "hello"}},
		}},
	}
	geminiReq, err := translateRequest(FormatClaude, FormatGemini, anthropicReq)
	if err != nil {
		t.Fatalf("claude client -> gemini model: translateRequest failed: %v", err)
	}
	if _, ok := geminiReq.(*wire.GeminiRequest); !ok {
		t.Fatalf("claude client -> gemini model: got %T, want *wire.GeminiRequest", geminiReq)
	}

	geminiReq2 := &wire.GeminiRequest{
		Contents: []wire.GeminiContent{{Role: "user", Parts: []wire.GeminiPart{{Text: "hello"}}}},
	}
	anthropicReq2, err := translateRequest(FormatGemini, FormatClaude, geminiReq2)
	if err != nil {
		t.Fatalf("gemini client -> claude model: translateRequest failed: %v", err)
	}
	if _, ok := anthropicReq2.(*wire.AnthropicRequest); !ok {
		t.Fatalf("gemini client -> claude model: got %T, want *wire.AnthropicRequest", anthropicReq2)
	}
}

func TestHubOpenAIClovaRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatClova, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> clova) failed: %v", err)
	}
	if _, ok := out.(*ClovaRequest); !ok {
		t.Fatalf("got %T, want *ClovaRequest", out)
	}
	resp := &ClovaResponse{
		Status: ClovaStatus{Code: "20000"},
		Result: ClovaResult{
			Message:      ClovaResultMessage{Role: "assistant", Content: "Hello from clova."},
			Usage:        ClovaUsage{PromptTokens: 5, CompletionTokens: 8, TotalTokens: 13},
			FinishReason: "stop",
		},
	}
	back, err := translateResponse(FormatOpenAI, FormatClova, resp)
	if err != nil {
		t.Fatalf("translateResponse(openai <- clova) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "Hello from clova.")
	if ocr.Choices[0].FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want %q", ocr.Choices[0].FinishReason, "stop")
	}
}

func TestHubOpenAIKiroRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatKiro, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> kiro) failed: %v", err)
	}
	kr, ok := out.(*KiroRequest)
	if !ok {
		t.Fatalf("got %T, want *KiroRequest", out)
	}
	if kr.ConversationState.ConversationID == "" {
		t.Error("kiro request must mint a conversationId")
	}
	msg := &KiroAssistantResponseMessage{
		Content: []KiroAssistantContentBlock{{Text: "kiro says hello"}},
	}
	back, err := translateResponse(FormatOpenAI, FormatKiro, msg)
	if err != nil {
		t.Fatalf("translateResponse(openai <- kiro) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "kiro says hello")
	if ocr.Model != "" {
		t.Errorf("model = %q, want empty (kiro carries no model echo)", ocr.Model)
	}
}

func TestHubOpenAICursorRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatCursor, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> cursor) failed: %v", err)
	}
	cr, ok := out.(*CursorAgentCreateRequest)
	if !ok {
		t.Fatalf("got %T, want *CursorAgentCreateRequest", out)
	}
	if !strings.Contains(cr.Prompt.Text, "What is the weather in Tokyo?") {
		t.Errorf("prompt does not carry the user turn: %q", cr.Prompt.Text)
	}
	if cr.Model == nil || cr.Model.ID != "gpt-4o" {
		t.Errorf("model = %+v, want {ID: gpt-4o}", cr.Model)
	}
	result := &CursorResultEvent{RunID: "run_abc", Status: "FINISHED", Text: "cursor says hello"}
	back, err := translateResponse(FormatOpenAI, FormatCursor, result)
	if err != nil {
		t.Fatalf("translateResponse(openai <- cursor) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	if ocr.ID != "run_abc" {
		t.Errorf("id = %q, want %q", ocr.ID, "run_abc")
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "cursor says hello")
}

func TestHubOpenAIAntigravityRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	out, err := translateRequest(FormatOpenAI, FormatAntigravity, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> antigravity) failed: %v", err)
	}
	env, ok := out.(*AntigravityEnvelope)
	if !ok {
		t.Fatalf("got %T, want *AntigravityEnvelope", out)
	}
	if env.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q", env.Model, "gpt-4o")
	}
	if env.RequestType != AntigravityRequestType || env.UserAgent != AntigravityUserAgent {
		t.Errorf("requestType=%q userAgent=%q", env.RequestType, env.UserAgent)
	}
	if !strings.HasPrefix(env.RequestID, "agent-") {
		t.Errorf("requestId = %q, want agent- prefix", env.RequestID)
	}
	if env.Request == nil {
		t.Fatal("antigravity envelope must carry the inner Gemini request")
	}
	geminiResp := &wire.GeminiResponse{
		ModelVersion: "antigravity-model",
		Candidates: []wire.GeminiCandidate{{
			Index:        0,
			Content:      &wire.GeminiContent{Role: "model", Parts: []wire.GeminiPart{{Text: "antigravity replies"}}},
			FinishReason: "STOP",
		}},
	}
	resp := &AntigravityResponse{Response: geminiResp}
	back, err := translateResponse(FormatOpenAI, FormatAntigravity, resp)
	if err != nil {
		t.Fatalf("translateResponse(openai <- antigravity) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "antigravity replies")
}

func TestHubOpenAIResponsesRoundTrip(t *testing.T) {
	req := testOpenAIRequest()
	req.Stop = nil // stop is dropped by the responses strip config; the surface has no stop-sequences parameter
	out, err := translateRequest(FormatOpenAI, FormatOpenAIResponses, req)
	if err != nil {
		t.Fatalf("translateRequest(openai -> openai-responses) failed: %v", err)
	}
	rr, ok := out.(*ResponsesRequest)
	if !ok {
		t.Fatalf("got %T, want *ResponsesRequest", out)
	}
	if rr.Instructions != "You are a helpful assistant." {
		t.Errorf("instructions = %q, want %q", rr.Instructions, "You are a helpful assistant.")
	}
	if rr.Model != "gpt-4o" {
		t.Errorf("model = %q, want %q", rr.Model, "gpt-4o")
	}
	resp := &ResponsesResponse{
		ID:     "resp_1",
		Object: "response",
		Status: "completed",
		Model:  "gpt-4o",
		Output: []ResponsesOutputItem{{
			Type: "message",
			Role: "assistant",
			Content: []struct {
				Type    string `json:"type"`
				Text    string `json:"text,omitempty"`
				Refusal string `json:"refusal,omitempty"`
			}{{Type: "output_text", Text: "responses reply"}},
		}},
		Usage: &ResponsesUsage{InputTokens: 4, OutputTokens: 6, TotalTokens: 10},
	}
	back, err := translateResponse(FormatOpenAI, FormatOpenAIResponses, resp)
	if err != nil {
		t.Fatalf("translateResponse(openai <- openai-responses) failed: %v", err)
	}
	ocr, ok := back.(*wire.ChatCompletionResponse)
	if !ok {
		t.Fatalf("got %T, want *wire.ChatCompletionResponse", back)
	}
	assertChatContent(t, ocr.Choices[0].Message.Content, "responses reply")
	if ocr.ID != "resp_1" {
		t.Errorf("id = %q, want %q", ocr.ID, "resp_1")
	}
}

func TestHubUnknownPairsFail(t *testing.T) {
	req := wire.ChatCompletionRequest{Model: "m", Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}}}
	if _, err := translateRequest(FormatOpenAI, FormatCodex, req); err == nil {
		t.Fatal("openai -> codex must fail (codex is patterns-only, no translator)")
	}
	if _, err := translateRequest("bogus", FormatClaude, req); err == nil {
		t.Fatal("unknown source format must fail")
	}
	if _, err := translateRequest(FormatClaude, "bogus", req); err == nil {
		t.Fatal("unknown target format must fail")
	}
	resp := &wire.AnthropicResponse{Role: "assistant", Content: []wire.AnthropicBlock{{Type: "text", Text: "hi"}}}
	if _, err := translateResponse(FormatClaude, FormatCodex, resp); err == nil {
		t.Fatal("claude -> codex response must fail")
	}
	if _, err := translateResponse(FormatOpenAI, FormatOpenAIResponse, resp); err == nil {
		t.Fatal("openai-response has no response converter")
	}
}

func TestGateThreadUnsupported(t *testing.T) {
	err := GateThread(FormatOpenAI, FormatClaude, "thread-1")
	if err == nil {
		t.Fatal("GateThread(openai -> claude, thread-1) must fail")
	}
	var te *threadUnsupportedError
	if !errors.As(err, &te) {
		t.Fatalf("err = %v, want a thread-unsupported error", err)
	}
	if te.Code() != "thread_unsupported_request" {
		t.Fatalf("thread code = %q, want thread_unsupported_request", te.Code())
	}
	if !strings.Contains(err.Error(), "thread-1") || !strings.Contains(err.Error(), "openai -> claude") {
		t.Errorf("message = %q, want the thread id and direction", err.Error())
	}
}

func TestGateThreadEmptyPasses(t *testing.T) {
	if err := GateThread(FormatOpenAI, FormatClaude, ""); err != nil {
		t.Fatalf("empty thread must pass: %v", err)
	}
	if err := GateThread(FormatOpenAI, FormatOpenAI, ""); err != nil {
		t.Fatalf("empty thread on the same format must pass: %v", err)
	}
}

func TestGateThreadRefusesEveryThreadAtBaseline(t *testing.T) {
	// Baseline: no target format supports threads, so any non-empty
	// thread is refused on every direction.
	for _, from := range AllFormats {
		for _, to := range AllFormats {
			if err := GateThread(from, to, "thread-1"); err == nil {
				t.Errorf("GateThread(%s -> %s, thread-1) must fail at baseline", from, to)
			}
		}
	}
}
