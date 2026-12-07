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
	// The cheapest-first arm must serve the cheapest provider of the
	// fixture (opencode, $0.14/$0.28 per 1M) for at least 99% of the
	// requests.
	//
	// The remaining fraction is the A15 Phase 3 quality loop's epsilon
	// exploration: it deliberately tries a candidate that has NO
	// measured history, so a provider the router has never used is not
	// starved forever. That is a deliberate, small cost (4 requests of
	// 1,000 in this run) and it is why the assertion is a share and
	// not "every request" - the cost comparison above is the
	// meaningful one, and the cheapest-first arm must never cost MORE
	// than the declared-order arm.
	const cheapestShareFloor = 0.99
	if float64(cheapest.ServedBy["opencode"]) < cheapestShareFloor*Requests {
		t.Fatalf("cheapest-first served by %v, want at least %.0f%% of the %d requests served by the cheapest provider (opencode); the rest may be the quality loop's epsilon exploration",
			cheapest.ServedBy, cheapestShareFloor*100, Requests)
	}
	// The declared-order arm must serve the declared head (deepseek).
	if declared.ServedBy["deepseek"] != Requests {
		t.Fatalf("declared-order served by %v, want every request served by the declared head (deepseek)", declared.ServedBy)
	}
}
