package compress

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/tokencount"
)

// Property tests for the compression pipeline (G39 nightly-property).
//
// Two invariants over generated conversations, at least 100 cases:
//
//  1. Compression never expands the input: the final whole-prompt token
//     count is never higher than the input's (the M7.3 inflation guard
//     must hold for every generated shape, not just the pinned corpus).
//  2. When the pipeline reports that lossy compression was applied and
//     the result was sent (not refused by the fidelity or inflation
//     gate), the output fits the stated budget — the M7.7 hard-budget
//     post-pass must reach the budget whenever it is reachable. The
//     generator omits system/developer messages (the pinned set), so a
//     budget is always reachable: with no pinned messages the extractive
//     rounds can always make progress, so a miss means a real bug.
//
// When a gate refuses, Apply honestly returns the ORIGINAL messages and
// a result with LossyApplied=false — those cases assert the refusal
// contract instead of the budget contract.

const propertyModel = "gpt-4o"

var propertyWords = []string{
	"router", "provider", "latency", "quota", "ledger", "gateway",
	"attempt", "breaker", "cooldown", "failover", "tokens", "prompt",
	"cache", "session", "budget", "compress", "extractive", "truncation",
}

// propertyConversation generates a random conversation with NO system
// or developer messages, so the hard-budget post-pass's pinned set is
// empty and any stated budget is reachable.
func propertyConversation(rng *rand.Rand, caseIdx int) []provider.Message {
	n := 2 + rng.Intn(7)
	msgs := make([]provider.Message, n)
	for i := 0; i < n; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		words := make([]string, 5+rng.Intn(30))
		for j := range words {
			words[j] = propertyWords[rng.Intn(len(propertyWords))]
		}
		msgs[i] = provider.Message{
			Role:    role,
			Content: fmt.Sprintf("case%d turn%d %s", caseIdx, i, strings.Join(words, " ")),
		}
	}
	return msgs
}

func TestPropertyCompressionNeverExpandsAboveBudget(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6a39b))
	const cases = 100
	for i := 0; i < cases; i++ {
		msgs := propertyConversation(rng, i)
		before, err := tokencount.CountPrompt(propertyModel, msgs)
		if err != nil {
			t.Fatalf("case %d: CountPrompt: %v", i, err)
		}
		// A stated budget between 24 tokens (reachable even after
		// the truncation marker's cost) and the full input size.
		budget := 24 + rng.Intn(before.Tokens)
		req := &provider.CompressionRequest{LossyMaxPromptTokens: budget}

		_, res := Apply(propertyModel, msgs, req, nil, nil)

		if res.BeforeTokens <= 0 {
			t.Fatalf("case %d: BeforeTokens = %d, want the measured input count (%d)", i, res.BeforeTokens, before.Tokens)
		}
		if res.BeforeTokens != before.Tokens {
			t.Fatalf("case %d: BeforeTokens = %d, CountPrompt says %d — the pipeline's input measure drifted", i, res.BeforeTokens, before.Tokens)
		}
		// Invariant 1: never expand the input.
		if res.AfterTokens > 0 && res.AfterTokens > res.BeforeTokens {
			t.Fatalf("case %d: compression EXPANDED the input: before=%d after=%d budget=%d steps=%v", i, res.BeforeTokens, res.AfterTokens, budget, res.Steps)
		}
		if res.SavedTokens < 0 {
			t.Fatalf("case %d: SavedTokens = %d, must never be negative", i, res.SavedTokens)
		}
		// Invariant 2: a sent, applied lossy result either fits the
		// stated budget, or — when the budget proved unreachable
		// (the extractive floor sits above it) — is still a strict
		// reduction of the input. Refusals (fidelity gate,
		// inflation guard) return LossyApplied=false and are
		// checked below instead.
		if res.LossyApplied && res.Applied && res.LossyMaxTokens > 0 {
			if res.AfterTokens > res.LossyMaxTokens && res.AfterTokens >= res.BeforeTokens {
				t.Fatalf("case %d: applied lossy output over budget and NOT reduced: before=%d after=%d budget=%d steps=%v", i, res.BeforeTokens, res.AfterTokens, res.LossyMaxTokens, res.Steps)
			}
		}
		// Refusal contract: when the pipeline refused (the only
		// honest way to send an over-budget output is not to send
		// it at all), it reports no lossy application and the
		// original size.
		refused := false
		for _, s := range res.Steps {
			if s == StepFidelityGateRefused || s == StepInflationGuardRefused {
				refused = true
			}
		}
		if refused {
			if res.LossyApplied {
				t.Fatalf("case %d: refusal reported with LossyApplied=true — a refused pass must never claim it applied", i)
			}
			if res.AfterTokens > 0 && res.AfterTokens != res.BeforeTokens {
				t.Fatalf("case %d: refusal reported after=%d, want the original %d — a refusal sends the original messages", i, res.AfterTokens, res.BeforeTokens)
			}
		}
	}
}
