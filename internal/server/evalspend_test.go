// Eval spend in the ledger (a12-s2).
//
// A scheduled evaluation runs real provider cases, so it spends real
// credits. Those credits must land in the ledger as EVAL spend (marked,
// separable from user traffic) and be visible in the analytics cost
// endpoints, not vanish into thin air. This test runs a scheduled eval
// against a PRICED fake engine (a fake that returns a real, known token
// split for a model with a configured price), then reads the ledger and
// the /api/analytics/costs endpoint and shows the eval dollars there.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// pricedEvalEngine is a fake evaluation engine that returns a real,
// known token split for every case, so a scheduled eval costs real
// (priced) credits that must land in the ledger as eval spend.
type pricedEvalEngine struct{}

func (pricedEvalEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	// Content contains every permanent-case expected substring so all
	// cases pass and the run completes (the harness scores substrings
	// only - see the eval package doc).
	return &provider.ChatResponse{
		Content: "role content org/team/gpt-5-mini reasoning prompt_tokens total_tokens fallback strategy request_id",
		Model:   req.Model,
		Usage: provider.Usage{
			PromptTokens:     100,
			CompletionTokens: 50,
			TotalTokens:      150,
		},
	}, nil
}

// ChatStream is required by server.Engine but never used by the eval
// scheduler (which only needs Chat); it mirrors Chat so the fake
// satisfies the interface.
func (pricedEvalEngine) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	return pricedEvalEngine{}.Chat(ctx, req)
}

// evalPricedPrices returns the model-level ledger price book for the
// three permanent-case models, at real per-token prices (prompt $2/1M,
// completion $10/1M), so every case in a scheduled run is priced.
func evalPricedPrices() ledger.Prices {
	return ledger.Prices{
		ledger.PriceKey{Model: "gpt-4o"}:              {PromptPerToken: 2.0 / 1e6, CompletionPerToken: 10.0 / 1e6},
		ledger.PriceKey{Model: "org/team/gpt-5-mini"}: {PromptPerToken: 2.0 / 1e6, CompletionPerToken: 10.0 / 1e6},
		ledger.PriceKey{Model: "deepseek-reasoner"}:   {PromptPerToken: 2.0 / 1e6, CompletionPerToken: 10.0 / 1e6},
	}
}

func TestScheduledEvalSpendLandsInLedgerAndAnalytics(t *testing.T) {
	cfg := config.DefaultConfig(t.TempDir())
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })
	book := config.NewPriceBook()
	for _, m := range []string{"gpt-4o", "org/team/gpt-5-mini", "deepseek-reasoner"} {
		book.Entries[m] = config.ModelPrice{InputUSDPer1M: usdPer1M(2), OutputUSDPer1M: usdPer1M(10)}
	}
	prices := evalPricedPrices()
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithLedger(led), WithPriceBook(book),
		WithLedgerPrices(prices), WithEvalEngine(pricedEvalEngine{}))

	// A due, enabled schedule on the permanent suite. UseRealEngine opts
	// in on purpose: this test deliberately exercises a PRICED engine so
	// real dollars land in the ledger. A default schedule is mock-backed
	// (a12 §3) and never spends, so it would record zero tokens here.
	sch := &eval.Schedule{ID: "spend-check", Suite: "permanent", Every: time.Hour, Enabled: true, UseRealEngine: true}
	if err := srv.evalState.store.Upsert(sch); err != nil {
		t.Fatalf("upsert schedule: %v", err)
	}

	// Drive the scheduler loop with a short tick so the due schedule
	// starts promptly. (startEvalScheduler already started a 15s loop;
	// the shared in-flight map keeps the two loops from double-running
	// the same schedule.)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.evalState.scheduler.Run(ctx, 10*time.Millisecond)

	// Wait for a completed run.
	var run eval.Run
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		h := srv.evalState.store.History("spend-check", 5)
		if len(h) > 0 && h[0].Status != "running" {
			run = h[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if run.ID == "" {
		t.Fatal("scheduled eval never completed")
	}

	// The persisted run must carry real spend: priced, non-zero cost,
	// and known token totals.
	if !run.CostKnown {
		t.Errorf("run.CostKnown = false, want true (every model priced)")
	}
	if run.CostUSD == nil {
		t.Errorf("run.CostUSD = nil, want a priced total (every model priced)")
	} else if *run.CostUSD <= 0 {
		t.Errorf("run.CostUSD = %v, want > 0", *run.CostUSD)
	}
	if run.PromptTokens <= 0 || run.CompletionTokens <= 0 || run.TotalTokens <= 0 {
		t.Errorf("run token totals = %d/%d/%d, want all > 0", run.PromptTokens, run.CompletionTokens, run.TotalTokens)
	}

	// The ledger must show the eval rows: kind = "eval", priced cost.
	ev, err := led.EvalSpend(ctx, run.StartedAt.Add(-time.Minute), time.Now())
	if err != nil {
		t.Fatalf("ledger eval spend: %v", err)
	}
	if ev.Requests == 0 {
		t.Fatalf("ledger has no eval rows; want at least one")
	}
	if ev.CostUSD <= 0 {
		t.Errorf("ledger eval cost = %v, want > 0", ev.CostUSD)
	}
	if ev.PromptTokens <= 0 || ev.CompletionTokens <= 0 || ev.TotalTokens <= 0 {
		t.Errorf("ledger eval tokens = %d/%d/%d, want all > 0", ev.PromptTokens, ev.CompletionTokens, ev.TotalTokens)
	}

	// Every eval row must be marked kind = "eval", carry a known split,
	// and land under the eval gateway key (separable from user traffic).
	events, err := led.RecentEvents(ctx, 200, ledger.LogAll)
	if err != nil {
		t.Fatalf("recent events: %v", err)
	}
	evalRows := 0
	for _, e := range events {
		if e.Kind != ledger.KindEval {
			continue
		}
		evalRows++
		if e.GatewayKeyID != "eval" {
			t.Errorf("eval row gateway key = %q, want %q", e.GatewayKeyID, "eval")
		}
		if !e.SplitKnown {
			t.Errorf("eval row %d split unknown, want known", e.ID)
		}
	}
	if evalRows != ev.Requests {
		t.Errorf("recent eval rows = %d, want %d", evalRows, ev.Requests)
	}

	// The analytics costs endpoint must show the eval dollars.
	req := httptest.NewRequest(http.MethodGet, "/api/analytics/costs?window=day", nil)
	rec := httptest.NewRecorder()
	srv.handleAnalyticsCosts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("analytics/costs status = %d: %s", rec.Code, rec.Body.String())
	}
	var costsResp analyticsCostsResponse
	if err := json.NewDecoder(rec.Body).Decode(&costsResp); err != nil {
		t.Fatalf("decode costs response: %v", err)
	}
	if costsResp.EvalRequests == 0 {
		t.Errorf("analytics eval_requests = 0, want > 0")
	}
	if costsResp.EvalCostUSD <= 0 {
		t.Errorf("analytics eval_cost_usd = %v, want > 0", costsResp.EvalCostUSD)
	}
	if costsResp.PricedCostUSD <= 0 {
		t.Errorf("analytics priced_cost_usd = %v, want > 0 (includes eval spend)", costsResp.PricedCostUSD)
	}

	// The eval model must appear in the by-model roll-up with cost.
	var modelResp analyticsByModelResponse
	rec2 := httptest.NewRecorder()
	srv.handleAnalyticsByModel(rec2, httptest.NewRequest(http.MethodGet, "/api/analytics/by-model?window=day", nil))
	if err := json.NewDecoder(rec2.Body).Decode(&modelResp); err != nil {
		t.Fatalf("decode by-model: %v", err)
	}
	foundModel := false
	for _, m := range modelResp.Models {
		if m.Model == "gpt-4o" && m.TotalTokens > 0 && m.PricedCostUSD > 0 {
			foundModel = true
		}
	}
	if !foundModel {
		t.Errorf("by-model has no gpt-4o eval row with cost; models = %+v", modelResp.Models)
	}
}
