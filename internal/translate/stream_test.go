package translate

import (
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// collectChunks drains a stream translator into chunks and a result.
func collectChunks(t *testing.T, from, to Format, sse string) ([]wire.ChatChunk, wire.StreamResult, error) {
	t.Helper()
	var chunks []wire.ChatChunk
	res, err := translateStream(from, to, strings.NewReader(sse), func(c wire.ChatChunk) error {
		chunks = append(chunks, c)
		return nil
	})
	return chunks, res, err
}

// anthropicOK is a complete Anthropic SSE stream: two text deltas, then
// end_turn with usage.
const anthropicOK = "event: message_start\n" +
	"data: {\"message\":{\"id\":\"msg_1\",\"model\":\"claude-3-opus\",\"usage\":{\"input_tokens\":5,\"output_tokens\":0}}}\n\n" +
	"event: content_block_start\n" +
	"data: {\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\n" +
	"event: content_block_delta\n" +
	"data: {\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hel\"}}\n\n" +
	"event: content_block_delta\n" +
	"data: {\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"lo!\"}}\n\n" +
	"event: message_delta\n" +
	"data: {\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":7}}\n\n" +
	"event: message_stop\n" +
	"data: {}\n\n"

// anthropicRateLimit is an Anthropic SSE error event (rate_limit_error).
const anthropicRateLimit = "event: error\n" +
	"data: {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\",\"message\":\"rate limited\"}}\n\n"

// geminiOK is a complete Gemini SSE stream: two text deltas, then STOP
// with usageMetadata.
const geminiOK = "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hel\"}]}}]}\n\n" +
	"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"lo!\"}]}}]}\n\n" +
	"data: {\"candidates\":[{\"finishReason\":\"STOP\",\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"\"}]}}],\"usageMetadata\":{\"promptTokenCount\":7,\"candidatesTokenCount\":5,\"totalTokenCount\":12}}\n\n"

// geminiRateLimit is a Gemini SSE error payload.
const geminiRateLimit = "data: {\"error\":{\"code\":429,\"message\":\"Resource exhausted\",\"status\":\"RESOURCE_EXHAUSTED\"}}\n\n"

// clovaOK is a CLOVA Studio v3 stream: a token event, then the result.
// The result event carries the authoritative full text; it is not
// re-emitted as a delta, so the emitted deltas are just the token text.
const clovaOK = "event: token\n" +
	"data: {\"message\":{\"content\":\"Hel\"},\"usage\":{\"promptTokens\":1,\"completionTokens\":1,\"totalTokens\":2}}\n\n" +
	"event: result\n" +
	"data: {\"message\":{\"content\":\"Hello!\"},\"finishReason\":\"stop\",\"usage\":{\"promptTokens\":1,\"completionTokens\":1,\"totalTokens\":2}}\n\n"

// clovaError is a CLOVA SSE error event.
const clovaError = "event: error\n" +
	"data: {\"status\":{\"code\":\"20001\",\"message\":\"stream interrupted\"}}\n\n"

// kiroOK is a Kiro assistantResponseEvent stream.
const kiroOK = "data: {\"assistantResponseEvent\":{\"content\":\"Hel\"}}\n\n" +
	"data: {\"assistantResponseEvent\":{\"content\":\"lo!\"}}\n\n"

// kiroError is a Kiro SSE error payload.
const kiroError = "data: {\"error\":{\"message\":\"context limit exceeded\"}}\n\n"

// cursorOK is a Cursor run stream: assistant deltas, then a FINISHED
// result, then done.
const cursorOK = "event: assistant\n" +
	"data: {\"text\":\"Hel\"}\n\n" +
	"event: assistant\n" +
	"data: {\"text\":\"lo!\"}\n\n" +
	"event: result\n" +
	"data: {\"runId\":\"run_1\",\"status\":\"FINISHED\",\"text\":\"Hello!\"}\n\n" +
	"event: done\n" +
	"data: {}\n\n"

// cursorError is a Cursor SSE error event.
const cursorError = "event: error\n" +
	"data: {\"code\":\"run_status\",\"message\":\"run is broken\"}\n\n"

// antigravityOK is an Antigravity SSE stream: Gemini responses wrapped
// in {"response": ...} envelopes.
const antigravityOK = "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hel\"}]}}]}}\n\n" +
	"data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"lo!\"}]}}]}}\n\n" +
	"data: {\"response\":{\"candidates\":[{\"finishReason\":\"STOP\",\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"\"}]}}],\"usageMetadata\":{\"promptTokenCount\":7,\"candidatesTokenCount\":5,\"totalTokenCount\":12}}}\n\n"

// antigravityRateLimit is an Antigravity envelope carrying a Gemini
// error payload.
const antigravityRateLimit = "data: {\"response\":{\"error\":{\"code\":429,\"message\":\"Resource exhausted\",\"status\":\"RESOURCE_EXHAUSTED\"}}}\n\n"

// responsesOK is an OpenAI Responses semantic-event stream.
const responsesOK = "event: response.created\n" +
	"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-4o\",\"status\":\"in_progress\"}}\n\n" +
	"event: response.output_text.delta\n" +
	"data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hel\"}\n\n" +
	"event: response.output_text.delta\n" +
	"data: {\"type\":\"response.output_text.delta\",\"delta\":\"lo!\"}\n\n" +
	"event: response.completed\n" +
	"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":{\"input_tokens\":4,\"output_tokens\":6,\"total_tokens\":10}}}\n\n"

// responsesError is a Responses SSE error event.
const responsesError = "event: error\n" +
	"data: {\"type\":\"error\",\"message\":\"invalid prompt\"}\n\n"

func TestHubStreamRoundTripPerPair(t *testing.T) {
	tests := []struct {
		name        string
		from, to    Format
		sse         string
		wantContent string
		wantFinish  string
		wantUsage   wire.Usage
		wantID      string
		wantDeltas  string
	}{
		{"openai -> claude", FormatOpenAI, FormatClaude, anthropicOK, "Hello!", "stop", wire.Usage{PromptTokens: 5, CompletionTokens: 7, TotalTokens: 12}, "", "Hello!"},
		{"gemini -> claude", FormatGemini, FormatClaude, anthropicOK, "Hello!", "stop", wire.Usage{PromptTokens: 5, CompletionTokens: 7, TotalTokens: 12}, "", "Hello!"},
		{"openai -> gemini", FormatOpenAI, FormatGemini, geminiOK, "Hello!", "stop", wire.Usage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12}, "", "Hello!"},
		{"claude -> gemini", FormatClaude, FormatGemini, geminiOK, "Hello!", "stop", wire.Usage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12}, "", "Hello!"},
		{"openai -> clova", FormatOpenAI, FormatClova, clovaOK, "Hello!", "stop", wire.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}, "", "Hel"},
		{"openai -> kiro", FormatOpenAI, FormatKiro, kiroOK, "Hello!", "stop", wire.Usage{}, "", "Hello!"},
		{"openai -> cursor", FormatOpenAI, FormatCursor, cursorOK, "Hello!", "stop", wire.Usage{}, "run_1", "Hello!"},
		{"openai -> antigravity", FormatOpenAI, FormatAntigravity, antigravityOK, "Hello!", "stop", wire.Usage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12}, "", "Hello!"},
		{"openai -> openai-responses", FormatOpenAI, FormatOpenAIResponses, responsesOK, "Hello!", "stop", wire.Usage{PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10}, "resp_1", "Hello!"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chunks, res, err := collectChunks(t, tc.from, tc.to, tc.sse)
			if err != nil {
				t.Fatalf("translateStream(%s -> %s): %v", tc.from, tc.to, err)
			}
			if res.Content != tc.wantContent {
				t.Errorf("content = %q, want %q", res.Content, tc.wantContent)
			}
			if res.FinishReason != tc.wantFinish {
				t.Errorf("finish = %q, want %q", res.FinishReason, tc.wantFinish)
			}
			if res.Usage != tc.wantUsage {
				t.Errorf("usage = %+v, want %+v", res.Usage, tc.wantUsage)
			}
			if tc.wantID != "" && res.ID != tc.wantID {
				t.Errorf("id = %q, want %q", res.ID, tc.wantID)
			}
			if len(chunks) == 0 {
				t.Fatal("no chunks emitted")
			}
			var deltas strings.Builder
			for _, c := range chunks {
				if len(c.Choices) == 0 {
					continue
				}
				deltas.WriteString(c.Choices[0].Delta.Content)
			}
			wantDeltas := tc.wantDeltas
			if wantDeltas == "" {
				wantDeltas = tc.wantContent
			}
			if deltas.String() != wantDeltas {
				t.Errorf("emitted deltas = %q, want %q", deltas.String(), wantDeltas)
			}
		})
	}
}

func TestHubStreamEmptyPerPair(t *testing.T) {
	pairs := [][2]Format{
		{FormatOpenAI, FormatClaude}, {FormatOpenAI, FormatGemini},
		{FormatClaude, FormatGemini}, {FormatGemini, FormatClaude},
		{FormatOpenAI, FormatClova}, {FormatOpenAI, FormatKiro},
		{FormatOpenAI, FormatCursor}, {FormatOpenAI, FormatAntigravity},
		{FormatOpenAI, FormatOpenAIResponses},
	}
	for _, p := range pairs {
		t.Run(string(p[0])+" -> "+string(p[1]), func(t *testing.T) {
			if _, err := translateStream(p[0], p[1], strings.NewReader(""), nil); err == nil {
				t.Errorf("translateStream(%s -> %s, empty): got no error, want one", p[0], p[1])
			}
		})
	}
}

func assertStreamError(t *testing.T, from, to Format, sse string, check func(t *testing.T, err error)) {
	t.Helper()
	_, err := translateStream(from, to, strings.NewReader(sse), nil)
	if err == nil {
		t.Fatalf("translateStream(%s -> %s): got no error, want one", from, to)
	}
	check(t, err)
}

func TestHubStreamErrorMappingPerPair(t *testing.T) {
	t.Run("openai -> claude: Anthropic rate_limit_error maps to 429 *OpenAIError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatClaude, anthropicRateLimit, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 429 || oe.Type != "rate_limit_error" || oe.Code != "rate_limit_error" || oe.Message != "rate limited" {
				t.Errorf("mapped = %+v", oe)
			}
			var ae *wire.AnthropicError
			if !errors.As(err, &ae) || ae.Type != "rate_limit_error" || ae.StatusCode != 429 || !ae.Retryable {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})

	t.Run("gemini -> claude: Anthropic rate_limit_error maps to Gemini RESOURCE_EXHAUSTED", func(t *testing.T) {
		assertStreamError(t, FormatGemini, FormatClaude, anthropicRateLimit, func(t *testing.T, err error) {
			var ge *wire.GeminiError
			if !errors.As(err, &ge) {
				t.Fatalf("got %T (%v), want *wire.GeminiError", err, err)
			}
			if ge.StatusCode != 429 || ge.Status != "RESOURCE_EXHAUSTED" || ge.Message != "rate limited" || !ge.Retryable {
				t.Errorf("mapped = %+v", ge)
			}
		})
	})

	t.Run("openai -> gemini: Gemini RESOURCE_EXHAUSTED maps to 429 *OpenAIError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatGemini, geminiRateLimit, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 429 || oe.Type != "rate_limit_error" || oe.Code != "RESOURCE_EXHAUSTED" || oe.Message != "Resource exhausted" {
				t.Errorf("mapped = %+v", oe)
			}
			var ge *wire.GeminiError
			if !errors.As(err, &ge) || ge.Status != "RESOURCE_EXHAUSTED" {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})

	t.Run("claude -> gemini: Gemini RESOURCE_EXHAUSTED maps to Anthropic rate_limit_error", func(t *testing.T) {
		assertStreamError(t, FormatClaude, FormatGemini, geminiRateLimit, func(t *testing.T, err error) {
			var ae *wire.AnthropicError
			if !errors.As(err, &ae) {
				t.Fatalf("got %T (%v), want *wire.AnthropicError", err, err)
			}
			if ae.StatusCode != 429 || ae.Type != "rate_limit_error" || ae.Message != "Resource exhausted" || !ae.Retryable {
				t.Errorf("mapped = %+v", ae)
			}
		})
	})

	t.Run("openai -> clova: CLOVA stream error maps to *OpenAIError wrapping *ClovaError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatClova, clovaError, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 0 || oe.Type != "invalid_request_error" || oe.Code != "20001" || oe.Message != "stream interrupted" {
				t.Errorf("mapped = %+v", oe)
			}
			var ce *ClovaError
			if !errors.As(err, &ce) || ce.Status.Code != "20001" {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})

	t.Run("openai -> cursor: Cursor error event maps to *OpenAIError wrapping *CursorError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatCursor, cursorError, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 0 || oe.Type != "invalid_request_error" || oe.Code != "run_status" || oe.Message != "run is broken" {
				t.Errorf("mapped = %+v", oe)
			}
			var ce *CursorError
			if !errors.As(err, &ce) || ce.Code != "run_status" {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})

	t.Run("openai -> kiro: Kiro error payload maps to *OpenAIError wrapping *KiroError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatKiro, kiroError, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 0 || oe.Type != "invalid_request_error" || oe.Code != "" || oe.Message != "context limit exceeded" {
				t.Errorf("mapped = %+v", oe)
			}
			var ke *KiroError
			if !errors.As(err, &ke) || ke.Message != "context limit exceeded" {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})

	t.Run("openai -> antigravity: Gemini error maps to *OpenAIError wrapping *wire.GeminiError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatAntigravity, antigravityRateLimit, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 429 || oe.Type != "rate_limit_error" || oe.Code != "RESOURCE_EXHAUSTED" || oe.Message != "Resource exhausted" {
				t.Errorf("mapped = %+v", oe)
			}
			var ge *wire.GeminiError
			if !errors.As(err, &ge) || ge.StatusCode != 429 {
				t.Errorf("provider shape lost: %v", err)
			}
			if !wire.IsRetryable(err) {
				t.Error("retryability lost")
			}
		})
	})

	t.Run("openai -> openai-responses: Responses error event maps to *OpenAIError wrapping *ResponsesError", func(t *testing.T) {
		assertStreamError(t, FormatOpenAI, FormatOpenAIResponses, responsesError, func(t *testing.T, err error) {
			var oe *OpenAIError
			if !errors.As(err, &oe) {
				t.Fatalf("got %T (%v), want *OpenAIError", err, err)
			}
			if oe.StatusCode != 0 || oe.Type != "invalid_request_error" || oe.Code != "" || oe.Message != "invalid prompt" {
				t.Errorf("mapped = %+v", oe)
			}
			var re *ResponsesError
			if !errors.As(err, &re) || re.Message != "invalid prompt" {
				t.Errorf("provider shape lost: %v", err)
			}
		})
	})
}

func TestHubStreamUnknownPairFails(t *testing.T) {
	if _, err := translateStream(FormatOpenAI, FormatCodex, strings.NewReader(anthropicOK), nil); !IsUnrepresentable(err) {
		t.Errorf("openai -> codex stream: err = %v, want unrepresentable", err)
	}
	if _, err := translateStream(FormatClaude, FormatCodex, strings.NewReader(anthropicOK), nil); !IsUnrepresentable(err) {
		t.Errorf("claude -> codex stream: err = %v, want unrepresentable", err)
	}
	if _, err := translateStream(FormatOpenAI, FormatOpenAIResponse, strings.NewReader(anthropicOK), nil); !IsUnrepresentable(err) {
		t.Errorf("openai -> openai-response stream: err = %v, want unrepresentable", err)
	}
}
