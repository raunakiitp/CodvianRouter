package translate

import (
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func checkOpenAIError(t *testing.T, got error, wantStatus int, wantType, wantCode, wantMsg string) {
	t.Helper()
	var oe *OpenAIError
	if !errors.As(got, &oe) {
		t.Fatalf("got %T (%v), want *OpenAIError", got, got)
	}
	if oe.StatusCode != wantStatus {
		t.Errorf("status = %d, want %d", oe.StatusCode, wantStatus)
	}
	if oe.Type != wantType {
		t.Errorf("type = %q, want %q", oe.Type, wantType)
	}
	if oe.Code != wantCode {
		t.Errorf("code = %q, want %q", oe.Code, wantCode)
	}
	if oe.Message != wantMsg {
		t.Errorf("message = %q, want %q", oe.Message, wantMsg)
	}
	if oe.Provider == nil {
		t.Error("provider error not wrapped in mapped error")
	}
	s := got.Error()
	if wantMsg != "" && !strings.Contains(s, wantMsg) {
		t.Errorf("error string %q does not contain provider message %q", s, wantMsg)
	}
	if wantCode != "" && !strings.Contains(s, wantCode) {
		t.Errorf("error string %q does not contain provider code %q", s, wantCode)
	}
}

// TestMapErrorPreservesProviderShapePerPair exercises every pair's MapError:
// the mapped error must keep the provider's status, code/type and message,
// and wrap the provider error so errors.As recovers it after translation.
func TestMapErrorPreservesProviderShapePerPair(t *testing.T) {
	tests := []struct {
		name            string
		from, to        Format
		err             error
		check           func(t *testing.T, got error)
		wantPassthrough bool
	}{
		{
			name: "openai <- clova: HTTP 400 bad request",
			from: FormatOpenAI, to: FormatClova,
			err: &ClovaError{StatusCode: 400, Status: ClovaStatus{Code: "1001", Message: "model not found"}},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 400, "invalid_request_error", "1001", "model not found")
				var ce *ClovaError
				if !errors.As(got, &ce) || ce.Status.Code != "1001" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- clova: stream error, no HTTP status",
			from: FormatOpenAI, to: FormatClova,
			err: &ClovaError{Status: ClovaStatus{Code: "20001", Message: "stream interrupted"}},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 0, "invalid_request_error", "20001", "stream interrupted")
				var ce *ClovaError
				if !errors.As(got, &ce) || ce.Status.Code != "20001" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- clova: 429 rate limit",
			from: FormatOpenAI, to: FormatClova,
			err: &ClovaError{StatusCode: 429, Status: ClovaStatus{Code: "rate_limit", Message: "too many requests"}},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 429, "rate_limit_error", "rate_limit", "too many requests")
			},
		},
		{
			name: "openai <- cursor: error event",
			from: FormatOpenAI, to: FormatCursor,
			err: &CursorError{Code: "run_status", Message: "run status is ERROR, not FINISHED"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 0, "invalid_request_error", "run_status", "run status is ERROR, not FINISHED")
				var ce *CursorError
				if !errors.As(got, &ce) || ce.Code != "run_status" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- kiro: error event",
			from: FormatOpenAI, to: FormatKiro,
			err: &KiroError{Message: "context limit exceeded"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 0, "invalid_request_error", "", "context limit exceeded")
				var ke *KiroError
				if !errors.As(got, &ke) || ke.Message != "context limit exceeded" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- antigravity: 429 resource exhausted",
			from: FormatOpenAI, to: FormatAntigravity,
			err: &wire.GeminiError{StatusCode: 429, Status: "RESOURCE_EXHAUSTED", Message: "Resource exhausted", Retryable: true},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 429, "rate_limit_error", "RESOURCE_EXHAUSTED", "Resource exhausted")
				var ge *wire.GeminiError
				if !errors.As(got, &ge) || ge.Status != "RESOURCE_EXHAUSTED" {
					t.Errorf("provider shape lost: %v", got)
				}
				if !wire.IsRetryable(got) {
					t.Error("retryability lost")
				}
			},
		},
		{
			name: "openai <- responses: failed event",
			from: FormatOpenAI, to: FormatOpenAIResponses,
			err: &ResponsesError{Message: "invalid prompt"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 0, "invalid_request_error", "", "invalid prompt")
				var re *ResponsesError
				if !errors.As(got, &re) || re.Message != "invalid prompt" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- claude: authentication error",
			from: FormatOpenAI, to: FormatClaude,
			err: &wire.AnthropicError{StatusCode: 401, Type: "authentication_error", Message: "bad key"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 401, "authentication_error", "authentication_error", "bad key")
				var ae *wire.AnthropicError
				if !errors.As(got, &ae) || ae.Type != "authentication_error" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- claude: 529 overloaded maps to server_error",
			from: FormatOpenAI, to: FormatClaude,
			err: &wire.AnthropicError{StatusCode: 529, Type: "overloaded_error", Message: "overloaded"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 529, "server_error", "overloaded_error", "overloaded")
			},
		},
		{
			name: "openai <- claude: not found",
			from: FormatOpenAI, to: FormatClaude,
			err: &wire.AnthropicError{StatusCode: 404, Type: "not_found_error", Message: "model: claude-x not found"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 404, "not_found_error", "not_found_error", "model: claude-x not found")
			},
		},
		{
			name: "openai <- gemini: invalid argument",
			from: FormatOpenAI, to: FormatGemini,
			err: &wire.GeminiError{StatusCode: 400, Status: "INVALID_ARGUMENT", Message: "bad prompt"},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 400, "invalid_request_error", "INVALID_ARGUMENT", "bad prompt")
				var ge *wire.GeminiError
				if !errors.As(got, &ge) || ge.Status != "INVALID_ARGUMENT" {
					t.Errorf("provider shape lost: %v", got)
				}
			},
		},
		{
			name: "openai <- gemini: resource exhausted",
			from: FormatOpenAI, to: FormatGemini,
			err: &wire.GeminiError{StatusCode: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exhausted", Retryable: true},
			check: func(t *testing.T, got error) {
				checkOpenAIError(t, got, 429, "rate_limit_error", "RESOURCE_EXHAUSTED", "quota exhausted")
			},
		},
		{
			name: "claude <- gemini: resource exhausted maps to rate_limit_error",
			from: FormatClaude, to: FormatGemini,
			err: &wire.GeminiError{StatusCode: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exhausted", Retryable: true},
			check: func(t *testing.T, got error) {
				var ae *wire.AnthropicError
				if !errors.As(got, &ae) {
					t.Fatalf("got %T (%v), want *wire.AnthropicError", got, got)
				}
				if ae.Type != "rate_limit_error" {
					t.Errorf("type = %q, want %q", ae.Type, "rate_limit_error")
				}
				if ae.StatusCode != 429 {
					t.Errorf("status = %d, want 429", ae.StatusCode)
				}
				if ae.Message != "quota exhausted" {
					t.Errorf("message = %q, want %q", ae.Message, "quota exhausted")
				}
				if !ae.Retryable {
					t.Error("retryable not preserved")
				}
			},
		},
		{
			name: "claude <- gemini: internal error maps to overloaded_error",
			from: FormatClaude, to: FormatGemini,
			err: &wire.GeminiError{StatusCode: 500, Status: "INTERNAL", Message: "backend error"},
			check: func(t *testing.T, got error) {
				var ae *wire.AnthropicError
				if !errors.As(got, &ae) || ae.Type != "overloaded_error" || ae.StatusCode != 500 || ae.Message != "backend error" {
					t.Errorf("got %+v", got)
				}
			},
		},
		{
			name: "gemini <- claude: not found maps to NOT_FOUND",
			from: FormatGemini, to: FormatClaude,
			err: &wire.AnthropicError{StatusCode: 404, Type: "not_found_error", Message: "no such model"},
			check: func(t *testing.T, got error) {
				var ge *wire.GeminiError
				if !errors.As(got, &ge) || ge.Status != "NOT_FOUND" || ge.StatusCode != 404 || ge.Message != "no such model" {
					t.Errorf("got %+v", got)
				}
			},
		},
		{
			name: "gemini <- claude: overloaded maps to UNAVAILABLE",
			from: FormatGemini, to: FormatClaude,
			err: &wire.AnthropicError{StatusCode: 529, Type: "overloaded_error", Message: "overloaded"},
			check: func(t *testing.T, got error) {
				var ge *wire.GeminiError
				if !errors.As(got, &ge) || ge.Status != "UNAVAILABLE" || ge.StatusCode != 529 {
					t.Errorf("got %+v", got)
				}
			},
		},
		{
			name: "non-provider error passes through unchanged",
			from: FormatOpenAI, to: FormatClova,
			err: errors.New("boom"),
			check: func(t *testing.T, got error) {
				if got != nil && got.Error() != "boom" {
					t.Errorf("passthrough broken: %v", got)
				}
			},
			wantPassthrough: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := PairForOf(tc.from, tc.to)
			if !ok {
				t.Fatalf("no pair %s -> %s", tc.from, tc.to)
			}
			if p.MapError == nil && !tc.wantPassthrough {
				t.Fatalf("no MapError on %s -> %s", tc.from, tc.to)
			}
			var got error
			if p.MapError != nil {
				got = p.MapError(tc.err)
			} else {
				got = tc.err
			}
			tc.check(t, got)
			// the hub dispatch must agree with the pair's own MapError
			hub := MapError(tc.from, tc.to, tc.err)
			if (got == nil) != (hub == nil) {
				t.Errorf("hub.MapError = %v, pair result = %v", hub, got)
			}
			if got != nil && hub != nil && got.Error() != hub.Error() {
				t.Errorf("hub.MapError = %v, pair.MapError = %v", hub, got)
			}
		})
	}

	t.Run("antigravity pair leaves non-provider errors unchanged", func(t *testing.T) {
		orig := errors.New("antigravity stream reset")
		got := MapError(FormatOpenAI, FormatAntigravity, orig)
		if got != orig {
			t.Errorf("got %v, want the same error %v", got, orig)
		}
	})

	t.Run("unknown pair passes errors through unchanged", func(t *testing.T) {
		orig := errors.New("no such pair")
		got := MapError(FormatClova, FormatCursor, orig)
		if got != orig {
			t.Errorf("got %v, want the same error %v", got, orig)
		}
	})

	t.Run("nil error stays nil", func(t *testing.T) {
		if got := MapError(FormatOpenAI, FormatClova, nil); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})
}
