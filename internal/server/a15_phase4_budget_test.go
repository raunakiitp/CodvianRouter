package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// A15 Phase 4 — the per-request budget cap's degrade path.
//
// A NON-strict per-request budget whose priced prompt estimate
// exceeds the cap does NOT refuse the request: the engine degrades it
// to the globally cheapest candidate whose own priced prompt estimate
// fits the cap (internal/router/budgetdegrade.go). The STRICT mode
// still refuses with 402 — the strict default is unchanged, and the
// gateway's own fail-closed budget is untouched.

// budgetCountingEngine counts the chat calls it served.
type budgetCountingEngine struct {
	fakeEngine
	mu    sync.Mutex
	chats int
}

func (e *budgetCountingEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	e.mu.Lock()
	e.chats++
	e.mu.Unlock()
	return e.fakeEngine.Chat(ctx, req)
}

func (e *budgetCountingEngine) chatCalls() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.chats
}

// budgetPhase4Chat sends one chat request with the given budget
// headers and returns the recorder.
func budgetPhase4Chat(t *testing.T, srv *Server, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	long := strings.Repeat("hello world ", 100)
	body, err := json.Marshal(map[string]any{
		"model":    "model-a",
		"messages": []map[string]string{{"role": "user", "content": long}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer test-key-123")
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// The pre-send refusal is UNCHANGED by the A15 Phase 4 degrade path:
// the priced prompt estimate alone over the cap is a lower-bound
// guarantee, so the request is refused with 402 before any provider is
// dialled — in BOTH modes. The degrade lives in the engine's
// mid-chain gate (internal/router/budgetdegrade.go).
func TestRequestBudgetPreSendRefusalUnchangedInBothModes(t *testing.T) {
	for _, strict := range []string{"", "true"} {
		eng := &budgetCountingEngine{}
		srv := newTestServer(t, eng, WithPriceBook(testPriceBook()))
		headers := map[string]string{"X-Codvian-Budget": "0.00001"}
		if strict != "" {
			headers["X-Codvian-Budget-Strict"] = strict
		}
		rec := budgetPhase4Chat(t, srv, headers)
		if rec.Code != http.StatusPaymentRequired {
			t.Fatalf("strict=%q: status = %d, want 402 (body %s)", strict, rec.Code, rec.Body.String())
		}
		if n := eng.chatCalls(); n != 0 {
			t.Fatalf("strict=%q: engine chat calls = %d, want 0 (refused pre-send)", strict, n)
		}
	}
}

// The strict per-request budget over the cap still refuses with 402
// before any provider is dialled.
func TestRequestBudgetStrictStillRefusesPreSend(t *testing.T) {
	eng := &budgetCountingEngine{}
	srv := newTestServer(t, eng, WithPriceBook(testPriceBook()))
	rec := budgetPhase4Chat(t, srv, map[string]string{
		"X-Codvian-Budget":        "0.00001",
		"X-Codvian-Budget-Strict": "true",
	})
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 (body %s)", rec.Code, rec.Body.String())
	}
	if n := eng.chatCalls(); n != 0 {
		t.Fatalf("engine chat calls = %d, want 0 (the strict budget refuses before dialling)", n)
	}
}
