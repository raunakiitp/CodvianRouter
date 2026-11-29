package translate

// Request-path error mapping tests (A6-R3): translateRequest must route a
// provider error through the pair MapError, so the client sees the provider
// status/code/type/message in the client error shape. Swapping the registered
// pair Request converter is the test seam: the hub resolves pairs from the
// process-wide registry, so these tests exercise the real call site. Keep
// them serial (no t.Parallel) because the registry is shared.

import (
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func newRequestErrorReq() wire.ChatCompletionRequest {
	return wire.ChatCompletionRequest{
		Model:    "gpt-4o",
		Messages: []wire.ChatMessage{{Role: "user", Content: mustJSON("hi")}},
	}
}

func stubPairRequest(t *testing.T, from, to Format, err error) {
	t.Helper()
	p, ok := PairForOf(from, to)
	if !ok {
		t.Fatalf("no registered pair %s -> %s", from, to)
	}
	if p.Request == nil {
		t.Fatalf("pair %s -> %s has no request converter", from, to)
	}
	orig := p.Request
	p.Request = func(any) (any, error) { return nil, err }
	t.Cleanup(func() { p.Request = orig })
}

type requestErrorCase struct {
	name          string
	from, to      Format
	req           any
	provider      error
	wantStatus    int
	wantType      string
	wantCode      string
	wantMessage   string
	wantRetryable bool
}

// TestTranslateRequestMapsProviderErrorsPerPair drives a provider error
// through translateRequest for every registered pair and asserts the error
// reaches the client in the client shape, with the provider status, type,
// code and message preserved and retryability carried (never invented).
func TestTranslateRequestMapsProviderErrorsPerPair(t *testing.T) {
	oReq := newRequestErrorReq()
	tests := []requestErrorCase{

		{
			name: "openai -> claude: 429 rate limit",
			from: FormatOpenAI, to: FormatClaude,
			req:        oReq,
			provider:   &wire.AnthropicError{StatusCode: 429, Type: "rate_limit_error", Message: "slow down", Retryable: true},
			wantStatus: 429, wantType: "rate_limit_error", wantCode: "rate_limit_error",
			wantMessage: "slow down", wantRetryable: true,
		},

		{
			name: "openai -> gemini: 429 resource exhausted",
			from: FormatOpenAI, to: FormatGemini,
			req:        oReq,
			provider:   &wire.GeminiError{StatusCode: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exhausted", Retryable: true},
			wantStatus: 429, wantType: "rate_limit_error", wantCode: "RESOURCE_EXHAUSTED",
			wantMessage: "quota exhausted", wantRetryable: true,
		},
		{
			name: "claude -> gemini: 503 unavailable",
			from: FormatClaude, to: FormatGemini,
			req:        &wire.AnthropicRequest{Model: "claude-x"},
			provider:   &wire.GeminiError{StatusCode: 503, Status: "UNAVAILABLE", Message: "backend down", Retryable: true},
			wantStatus: 503, wantType: "overloaded_error", wantCode: "",
			wantMessage: "backend down", wantRetryable: true,
		},

		{
			name: "gemini -> claude: 400 bad image",
			from: FormatGemini, to: FormatClaude,
			req:        &wire.GeminiRequest{},
			provider:   &wire.AnthropicError{StatusCode: 400, Type: "invalid_request_error", Message: "bad image", Retryable: false},
			wantStatus: 400, wantType: "INVALID_ARGUMENT", wantCode: "",
			wantMessage: "bad image", wantRetryable: false,
		},
		{
			name: "openai -> clova: 400 model not found",
			from: FormatOpenAI, to: FormatClova,
			req:        oReq,
			provider:   &ClovaError{StatusCode: 400, Status: ClovaStatus{Code: "1001", Message: "model not found"}},
			wantStatus: 400, wantType: "invalid_request_error", wantCode: "1001",
			wantMessage: "model not found", wantRetryable: false,
		},

		{
			name: "openai -> kiro: context limit",
			from: FormatOpenAI, to: FormatKiro,
			req:        oReq,
			provider:   &KiroError{Message: "context limit exceeded"},
			wantStatus: 0, wantType: "invalid_request_error", wantCode: "",
			wantMessage: "context limit exceeded", wantRetryable: false,
		},
		{
			name: "openai -> cursor: run failed",
			from: FormatOpenAI, to: FormatCursor,
			req:        oReq,
			provider:   &CursorError{Code: "run_status", Message: "run failed"},
			wantStatus: 0, wantType: "invalid_request_error", wantCode: "run_status",
			wantMessage: "run failed", wantRetryable: false,
		},

		{
			name: "openai -> antigravity: 429 resource exhausted",
			from: FormatOpenAI, to: FormatAntigravity,
			req:        oReq,
			provider:   &wire.GeminiError{StatusCode: 429, Status: "RESOURCE_EXHAUSTED", Message: "Resource exhausted", Retryable: true},
			wantStatus: 429, wantType: "rate_limit_error", wantCode: "RESOURCE_EXHAUSTED",
			wantMessage: "Resource exhausted", wantRetryable: true,
		},
		{
			name: "openai -> openai-responses: failed event",
			from: FormatOpenAI, to: FormatOpenAIResponses,
			req:        oReq,
			provider:   &ResponsesError{Message: "invalid prompt"},
			wantStatus: 0, wantType: "invalid_request_error", wantCode: "",
			wantMessage: "invalid prompt", wantRetryable: false,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			stubPairRequest(t, tc.from, tc.to, tc.provider)
			out, err := translateRequest(tc.from, tc.to, tc.req)
			if out != nil {
				t.Errorf("out = %#v, want nil on error", out)
			}
			if err == nil {
				t.Fatalf("translateRequest returned nil error, want the provider error")
			}
			if IsUnrepresentable(err) {
				t.Fatalf("provider error remapped as a translation refusal: %v", err)
			}
			if got := wire.IsRetryable(err); got != tc.wantRetryable {
				t.Errorf("wire.IsRetryable = %v, want %v (%v)", got, tc.wantRetryable, err)
			}
			switch tc.from {
			case FormatOpenAI:
				checkOpenAIError(t, err, tc.wantStatus, tc.wantType, tc.wantCode, tc.wantMessage)
				if got := errors.Unwrap(err); got != tc.provider {
					t.Errorf("errors.Unwrap = %v, want the provider error %v", got, tc.provider)
				}
			case FormatClaude:
				var ae *wire.AnthropicError
				if !errors.As(err, &ae) {
					t.Fatalf("got %T (%v), want *wire.AnthropicError", err, err)
				}
				if ae.StatusCode != tc.wantStatus || ae.Type != tc.wantType || ae.Message != tc.wantMessage || ae.Retryable != tc.wantRetryable {
					t.Errorf("mapped = %+v", ae)
				}
			case FormatGemini:
				var ge *wire.GeminiError
				if !errors.As(err, &ge) {
					t.Fatalf("got %T (%v), want *wire.GeminiError", err, err)
				}
				if ge.StatusCode != tc.wantStatus || ge.Status != tc.wantType || ge.Message != tc.wantMessage || ge.Retryable != tc.wantRetryable {
					t.Errorf("mapped = %+v", ge)
				}
			default:
				t.Fatalf("unexpected from format %s", tc.from)
			}
		})
	}
}

func TestTranslateRequestRefusalsKeepClassificationPerPair(t *testing.T) {
	oReq := newRequestErrorReq()
	pairs := []struct{ from, to Format }{
		{FormatOpenAI, FormatClaude},
		{FormatOpenAI, FormatGemini},
		{FormatClaude, FormatGemini},
		{FormatGemini, FormatClaude},
		{FormatOpenAI, FormatClova},
		{FormatOpenAI, FormatKiro},
		{FormatOpenAI, FormatCursor},
		{FormatOpenAI, FormatAntigravity},
		{FormatOpenAI, FormatOpenAIResponses},
	}
	for _, pair := range pairs {
		req := any(oReq)
		if pair.from == FormatClaude {
			req = &wire.AnthropicRequest{Model: "claude-x"}
		}
		if pair.from == FormatGemini {
			req = &wire.GeminiRequest{}
		}
		refusal := unrep("synthetic refusal")
		stubPairRequest(t, pair.from, pair.to, refusal)
		out, err := translateRequest(pair.from, pair.to, req)
		if out != nil {
			t.Errorf("%s -> %s: out = %v, want nil", pair.from, pair.to, out)
		}
		if err != refusal {
			t.Errorf("%s -> %s: err = %v, want the refusal back unchanged", pair.from, pair.to, err)
		}
		if !IsUnrepresentable(err) {
			t.Errorf("%s -> %s: refusal lost its Unrepresentable classification", pair.from, pair.to)
		}
		var oe *OpenAIError
		if errors.As(err, &oe) {
			t.Errorf("%s -> %s: refusal wrapped as *OpenAIError", pair.from, pair.to)
		}
	}
}

// TestEveryRegisteredPairHasMapError pins the registry contract this slice
// completes: every directional pair declares its own error mapper, so no
// pair leaks a bare provider error to the client on the request path.
func TestEveryRegisteredPairHasMapError(t *testing.T) {
	pairs := [][2]Format{
		{FormatOpenAI, FormatClaude},
		{FormatOpenAI, FormatGemini},
		{FormatClaude, FormatGemini},
		{FormatGemini, FormatClaude},
		{FormatOpenAI, FormatClova},
		{FormatOpenAI, FormatKiro},
		{FormatOpenAI, FormatCursor},
		{FormatOpenAI, FormatAntigravity},
		{FormatOpenAI, FormatOpenAIResponses},
	}
	for _, p := range pairs {
		pair, ok := PairForOf(p[0], p[1])
		if !ok {
			t.Fatalf("no registered pair %s -> %s", p[0], p[1])
		}
		if pair.MapError == nil {
			t.Errorf("pair %s -> %s has no MapError", p[0], p[1])
		}
	}
}

func TestMapAntigravityToOpenAIPreservesProviderShape(t *testing.T) {
	prov := &wire.GeminiError{
		StatusCode: 429,
		Status:     "RESOURCE_EXHAUSTED",
		Message:    "Resource exhausted",
		Retryable:  true,
	}
	got := MapAntigravityToOpenAI(prov)
	var oe *OpenAIError
	if !errors.As(got, &oe) {
		t.Fatalf("got %T (%v), want *OpenAIError", got, got)
	}
	if oe.StatusCode != 429 || oe.Type != "rate_limit_error" || oe.Code != "RESOURCE_EXHAUSTED" || oe.Message != "Resource exhausted" {
		t.Errorf("mapped = %+v", oe)
	}
	if oe.Provider != prov {
		t.Errorf("mapped provider = %v, want %v", oe.Provider, prov)
	}
	if errors.Unwrap(got) != prov || !errors.Is(got, prov) {
		t.Errorf("provider error not recoverable: unwrap = %v, is = %v", errors.Unwrap(got), errors.Is(got, prov))
	}
	if !wire.IsRetryable(got) {
		t.Error("retryability of the provider error was not carried")
	}
	if !strings.Contains(got.Error(), "Resource exhausted") {
		t.Errorf("error text lost the provider message: %v", got)
	}

	bad := &wire.GeminiError{StatusCode: 400, Status: "INVALID_ARGUMENT", Message: "bad prompt"}
	mappedBad := MapAntigravityToOpenAI(bad)
	var oeBad *OpenAIError
	if !errors.As(mappedBad, &oeBad) || oeBad.StatusCode != 400 || oeBad.Type != "invalid_request_error" || oeBad.Code != "INVALID_ARGUMENT" || oeBad.Message != "bad prompt" {
		t.Errorf("400 mapped = %+v", mappedBad)
	}
	if wire.IsRetryable(mappedBad) {
		t.Error("400 INVALID_ARGUMENT reported retryable")
	}
	if MapAntigravityToOpenAI(nil) != nil {
		t.Error("nil error must stay nil")
	}
	plain := errors.New("plain transport failure")
	if got := MapAntigravityToOpenAI(plain); got != plain {
		t.Errorf("non-provider error changed: %v, want %v", got, plain)
	}
}

// TestTranslateRequestAntigravityRefusalNotRemapped runs the real antigravity
// request converter: an unrepresentable request must still fail as a refusal,
// not as an *OpenAIError, even though the pair now has a MapError.
func TestTranslateRequestAntigravityRefusalNotRemapped(t *testing.T) {
	req := newRequestErrorReq()
	req.Model = ""
	if _, err := translateRequest(FormatOpenAI, FormatAntigravity, req); !IsUnrepresentable(err) {
		t.Fatalf("err = %v, want *UnrepresentableError", err)
	}
}
