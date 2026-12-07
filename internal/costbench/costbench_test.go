package costbench

import (
	"context"
	"testing"
)

// Requests is the FIXED request count of the benchmark: 1,000.
const Requests = 1000

// TestCostPer1000Requests is the A15 Phase 4 cost benchmark: a fixed
// 1,000-request mix through the REAL router, priced by the operator's
// price book and read back from the ledger's receipts.
//
// The two arms differ ONLY in the routing default:
//
//   - the declared-order arm: the operator configured the "priority"
//     strategy, so the declared chain order stands;
//   - the cheapest-first arm: nothing is configured, so the auto
//     path's A15 Phase 4 default orders the chain cheapest-first.
//
// The providers, the model, the prompt and the billed token counts are
// identical in both arms, so the measured difference is attributable
// to the routing alone.
func TestCostPer1000Requests(t *testing.T) {
	ctx := context.Background()
	f := DefaultFixture()

	declared, err := Run(ctx, t.TempDir(), f, Requests, "priority")
	if err != nil {
		t.Fatalf("declared-order arm: %v", err)
	}
	cheapest, err := Run(ctx, t.TempDir(), f, Requests, "")
	if err != nil {
		t.Fatalf("cheapest-first arm: %v", err)
	}

	t.Logf("cost benchmark (%d requests, model %s, prices: %s):", Requests, f.Model, FixtureSource)
	t.Logf("  declared-order  : strategy=%s $%.6f per 1,000 requests (served by %v)", declared.Strategy, declared.CostPer1000USD, declared.ServedBy)
	t.Logf("  cheapest-first  : strategy=%s $%.6f per 1,000 requests (served by %v)", cheapest.Strategy, cheapest.CostPer1000USD, cheapest.ServedBy)

	if declared.CostUSD <= 0 {
		t.Fatalf("declared-order cost = %v, want a positive priced cost (the receipts must carry the price)", declared.CostUSD)
	}
	if cheapest.CostUSD <= 0 {
		t.Fatalf("cheapest-first cost = %v, want a positive priced cost", cheapest.CostUSD)
	}
	if cheapest.CostUSD > declared.CostUSD {
		t.Fatalf("cheapest-first cost %v is HIGHER than the declared-order cost %v: the cheapest-first default must never cost more", cheapest.CostUSD, declared.CostUSD)
	}
	// The cheapest-first arm must actually serve the cheapest provider
	// of the fixture (opencode, $0.14/$0.28 per 1M).
	if cheapest.ServedBy["opencode"] != Requests {
		t.Fatalf("cheapest-first served by %v, want every request served by the cheapest provider (opencode)", cheapest.ServedBy)
	}
	// The declared-order arm must serve the declared head (deepseek).
	if declared.ServedBy["deepseek"] != Requests {
		t.Fatalf("declared-order served by %v, want every request served by the declared head (deepseek)", declared.ServedBy)
	}
}
