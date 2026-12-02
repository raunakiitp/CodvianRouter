// GAP-budget-completion: the pre-call budget gate must reserve for the
// COMPLETION leg too, not just the prompt. A request whose prompt fits a
// fail-closed cap but whose prompt + completion estimate does not must be
// refused 402 BEFORE any provider is dialled — otherwise a request that
// passes a prompt-only gate can overspend the cap on its completion.
package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/ledger"
)

func TestPreSendBudgetReservesCompletionLeg(t *testing.T) {
	s := newKeyBudgetSetup(t)
	// A fail-closed ledger is what turns an over-estimate into a hard 402
	// (CheckBudgetForEstimate only refuses when FailClosed is on), exactly
	// like the sibling pre-send budget tests.
	s.led.FailClosed = true
	srv := s.server(t)
	ctx := context.Background()

	// priced-model prices $10/1M input and $30/1M output. "hello" is a
	// few prompt tokens (~$0.0001); max_tokens=300 prices a completion leg
	// at 300*$30/1M = $0.009. A $0.004 cap sits BETWEEN the two, so a
	// prompt-only gate would wrongly let this request through.
	body := `{"model":"priced-model","max_tokens":300,"messages":[{"role":"user","content":"hello"}]}`
	if err := s.led.SetKeyBudget(ctx, s.id, 0.004, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("SetKeyBudget: %v", err)
	}
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, s.raw)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 (prompt fits but prompt+completion does not): %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "completion") {
		t.Errorf("402 body must name the completion leg, got: %s", rec.Body.String())
	}
	if s.eng.chatCalls.Load() != 0 {
		t.Fatalf("engine Chat calls = %d, want 0 — the request must be refused before any provider is dialled", s.eng.chatCalls.Load())
	}

	// The heuristic path (no max_tokens): 500 completion tokens at
	// $30/1M = $0.015, also above the $0.004 cap, also refused pre-send.
	heuristicBody := `{"model":"priced-model","messages":[{"role":"user","content":"hello"}]}`
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", heuristicBody, s.raw)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("heuristic completion: status = %d, want 402: %s", rec.Code, rec.Body.String())
	}
	if s.eng.chatCalls.Load() != 0 {
		t.Fatalf("heuristic completion: engine Chat calls = %d, want 0", s.eng.chatCalls.Load())
	}

	// A cap above BOTH legs lets the identical request through, proving
	// the completion estimate (not the prompt alone) was the deciding
	// amount: with the completion leg ignored, the $0.004 cap would have
	// already let this request reach the engine.
	if err := s.led.SetKeyBudget(ctx, s.id, 1.0, ledger.UnpricedFailClosed); err != nil {
		t.Fatalf("SetKeyBudget: %v", err)
	}
	rec = doReq(t, srv, http.MethodPost, "/v1/chat/completions", body, s.raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with a cap that covers both legs: %s", rec.Code, rec.Body.String())
	}
	if s.eng.chatCalls.Load() != 1 {
		t.Fatalf("engine Chat calls = %d, want 1", s.eng.chatCalls.Load())
	}
}
