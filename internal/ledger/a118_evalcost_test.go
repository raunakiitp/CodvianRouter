// A11 §8 — eval spend attribution to a team (§A11.8): a ledger.Usage row
// carrying an explicit TeamID (stamped by an eval schedule bound to that
// team) must land on usage_events.team_id instead of being resolved from
// the key binding, and EvalCostForTeam must sum exactly those rows — the
// team/org analytics breakdown line. The counter-proof: a non-eval row
// under the same team does NOT count, and an eval row for a different
// team does not leak into this team's total.
package ledger

import (
	"context"
	"testing"
	"time"
)

// a118Prices prices eval-model at $0.01 per prompt token, so 100 tokens
// cost $0.001 and 200 tokens cost $0.002 — distinct, assertable sums.
var a118Prices = Prices{
	PriceKey{Model: "eval-model"}: ModelPrice{PromptPerToken: 0.01, CompletionPerToken: 0.02},
}

func TestA118EvalCostForTeam(t *testing.T) {
	ctx := context.Background()
	l := openTestLedger(t)

	// Eval row attributed to t1 via the explicit TeamID override
	// (no key binding exists — the override must be what lands).
	cost, err := l.RecordUsage(ctx, Usage{
		GatewayKeyID: "eval-gw", Model: "eval-model",
		PromptTokens: 100, CompletionTokens: 0, TotalTokens: 100,
		SplitKnown: true, OK: true, LatencyMS: 50,
		Kind: KindEval, TeamID: "t1",
	}, a118Prices)
	if err != nil {
		t.Fatalf("RecordUsage eval: %v", err)
	}
	if cost <= 0 {
		t.Fatalf("eval cost = %v, want > 0", cost)
	}

	// Ordinary (non-eval) row under the same team — must not count.
	if _, err := l.RecordUsage(ctx, Usage{
		GatewayKeyID: "gw-1", Model: "eval-model",
		PromptTokens: 200, CompletionTokens: 0, TotalTokens: 200,
		SplitKnown: true, OK: true, LatencyMS: 50,
		TeamID: "t1",
	}, a118Prices); err != nil {
		t.Fatalf("RecordUsage plain: %v", err)
	}

	// Eval row under a DIFFERENT team — must not leak into t1.
	if _, err := l.RecordUsage(ctx, Usage{
		GatewayKeyID: "eval-gw", Model: "eval-model",
		PromptTokens: 200, CompletionTokens: 0, TotalTokens: 200,
		SplitKnown: true, OK: true, LatencyMS: 50,
		Kind: KindEval, TeamID: "t2",
	}, a118Prices); err != nil {
		t.Fatalf("RecordUsage eval t2: %v", err)
	}

	now := time.Now()
	got, err := l.EvalCostForTeam(ctx, "t1", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("EvalCostForTeam: %v", err)
	}
	want := cost // only the t1 eval row
	if got != want {
		t.Fatalf("EvalCostForTeam(t1) = %v, want %v (only t1 eval rows)", got, want)
	}
	got2, err := l.EvalCostForTeam(ctx, "t2", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("EvalCostForTeam(t2): %v", err)
	}
	if got2 <= got {
		t.Fatalf("EvalCostForTeam(t2) = %v, want > t1 (%v)", got2, got)
	}
	// A team with no rows at all: 0, not an error.
	got3, err := l.EvalCostForTeam(ctx, "t3", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("EvalCostForTeam(t3): %v", err)
	}
	if got3 != 0 {
		t.Fatalf("EvalCostForTeam(t3) = %v, want 0", got3)
	}
}
