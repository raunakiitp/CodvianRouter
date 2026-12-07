package router

import (
	"context"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// A15 continuation-2, lane 1B: the audit's measurement, kept as a
// characterisation test so any future change to the count lifecycle is
// deliberate.
//
// What it records: a priced request carrying a per-request budget is
// counted by the pre-send budget gate AND by the post-response
// reconcileUsage, and that costs TWO prompt computations - identically
// whether or not the caller attached a per-request memo. The memo itself
// does share per key (see TestScratchShareBetweenWireAndCalibrated's
// finding, recorded in A15-STATE.md: the wire API and the calibrated API
// reuse one memo), so the two computations are for different keys: a
// phase that counts different content legitimately recounts under the
// memo's key guard (model, wire, message count, tool count).
//
// Consequence for the lane: attaching the memo earlier does NOT reduce the
// number (measured), and no safe skip exists - the count feeds the ledger's
// recorded local estimate, the estimate-vs-reported divergence and the
// fallback for usage-less upstreams, so skipping it would change what the
// ledger records, not just how long it takes. The lane's deliverable is
// therefore this audit, not a change.
func TestPromptCountPerRequestCharacterisation(t *testing.T) {
	run := func(attachMemo bool) int64 {
		fc := okClient("live-answer")
		cfg := testConfig()
		cfg.ChainFor = func(model string) []Attempt {
			return []Attempt{{ProviderID: "a", Model: model}}
		}
		cfg.PriceFunc = func(providerID, model string, promptTokens, completionTokens int) float64 {
			return float64(promptTokens) * 0.000001
		}
		eng := NewEngine(map[string]provider.Client{"a": fc}, nil, cfg)
		budget := 1.0
		req := provider.ChatRequest{Model: "m", CallerID: "t", BudgetUSD: &budget,
			Messages: []provider.Message{{Role: "user", Content: "count me"}}}
		if attachMemo {
			req.SetTokenCountMemo(tokencount.NewRequestMemo())
		}
		before := tokencount.PromptWireComputes()
		if _, err := eng.Chat(context.Background(), req); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		return tokencount.PromptWireComputes() - before
	}
	bare := run(false)
	withmemo := run(true)
	t.Logf("prompt computations per request: bare engine=%d, caller-attached memo=%d", bare, withmemo)
	// ONE count per request: the pre-routing site (no provider, empty
	// wire) and the post-routing site (resolved wire) now share one memo
	// entry because countWireLabel folds the empty wire onto the OpenAI
	// label the framing rule already used. Before that fold this measured
	// 2 for both shapes (recorded in A15-STATE.md); a regression back to
	// 2 fails here.
	if bare != 1 || withmemo != 1 {
		t.Errorf("prompt computations per request = (bare %d, memo %d), want (1, 1): the empty wire and the resolved OpenAI wire must share one count", bare, withmemo)
	}
}
