package router

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Property tests for routing (G39 nightly-property).
//
// Invariants over generated fallback chains, at least 100 cases:
//
//  1. The engine never serves from outside the configured chain: every
//     trace attempt and the served response come from chain members.
//  2. The first healthy member of the chain serves the request: every
//     unhealthy member ahead of it fails (its attempts carry the
//     injected error), and the healthy member's response is returned.
//  3. Routing is deterministic for identical inputs: a fresh engine
//     with the same chain and clients produces the same trace of
//     providers, every time.
//
// Faults are injected through errClient (a failing provider.Client),
// the same mechanism the pinned failover tests use — no network, no
// real providers.

// TestPropertyRoutingServesFirstHealthyChainMember runs the generated
// chain/fault matrix and asserts all three invariants per case.
//
// The fault count is kept at 0 or 1 because Config.MaxAttempts caps
// the TOTAL provider calls per request at the default 5 (pinned by
// TestB2FaultInjectFailoverToFallback: one failing member burns 4
// attempts, the healthy member serves with the 5th) — two failing
// members exhaust the budget by documented design. The exhausted
// budget is its own property, asserted in
// TestPropertyRoutingAllFailingChainErrors.
func TestPropertyRoutingServesFirstHealthyChainMember(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6a39c))
	const cases = 100
	ctx := context.Background()
	for i := 0; i < cases; i++ {
		// A chain of 2..5 members; the first 0 or 1 fail, the
		// rest are healthy (so the request is always served).
		n := 2 + rng.Intn(4)
		k := rng.Intn(2) // number of failing members ahead
		clients := map[string]provider.Client{}
		var chain []Attempt
		contents := map[string]string{}
		for j := 0; j < n; j++ {
			prov := fmt.Sprintf("prop-%d-p%d", i, j)
			content := fmt.Sprintf("content-%d-%d", i, j)
			if j < k {
				clients[prov] = errClient(fmt.Errorf("property case %d: provider %d down", i, j))
			} else {
				clients[prov] = okClient(content)
				contents[prov] = content
			}
			chain = append(chain, Attempt{ProviderID: prov, Model: "m"})
		}
		want := fmt.Sprintf("content-%d-%d", i, k) // first healthy member

		eng := NewEngine(clients, nil, Config{HedgeDelay: -1})
		resp, trace, err := eng.ChatWithChain(ctx, chain, coolReq("m"))

		if err != nil || resp == nil {
			t.Fatalf("case %d (n=%d k=%d): ChatWithChain = %v, %v — a chain with a healthy member must be served", i, n, k, resp, err)
		}
		if resp.Content != want {
			t.Fatalf("case %d (n=%d k=%d): served content = %q, want %q (first healthy chain member)", i, n, k, resp.Content, want)
		}
		if len(trace.Attempts) == 0 {
			t.Fatalf("case %d: empty trace — every served request leaves attempts", i)
		}
		inChain := map[string]bool{}
		for _, a := range chain {
			inChain[a.ProviderID] = true
		}
		for j, at := range trace.Attempts {
			if !inChain[at.Provider] {
				t.Fatalf("case %d: attempt %d served from %q, which is NOT in the configured chain", i, j, at.Provider)
			}
		}
		if last := trace.Attempts[len(trace.Attempts)-1]; last.Provider != fmt.Sprintf("prop-%d-p%d", i, k) || last.Error != "" {
			t.Fatalf("case %d: final attempt = provider %q error %q, want the first healthy member with no error", i, last.Provider, last.Error)
		}
		// Invariant 3: identical inputs, identical trace.
		eng2 := NewEngine(clients, nil, Config{HedgeDelay: -1})
		resp2, trace2, err2 := eng2.ChatWithChain(ctx, chain, coolReq("m"))
		if err2 != nil || resp2 == nil || resp2.Content != resp.Content {
			t.Fatalf("case %d: repeat run diverged: %v, %v vs %v, %v", i, resp2, err2, resp, err)
		}
		if len(trace2.Attempts) != len(trace.Attempts) {
			t.Fatalf("case %d: repeat run produced %d attempts, first run %d — routing is not deterministic", i, len(trace2.Attempts), len(trace.Attempts))
		}
		for j := range trace2.Attempts {
			if trace2.Attempts[j].Provider != trace.Attempts[j].Provider {
				t.Fatalf("case %d: attempt %d provider diverged between identical runs: %q vs %q", i, j, trace2.Attempts[j].Provider, trace.Attempts[j].Provider)
			}
		}
	}
}

// TestPropertyRoutingAllFailingChainErrors: when every chain member
// fails, the engine must return an error (never a nil response with
// nil error), and every attempt must carry an error — no silent
// partial service.
func TestPropertyRoutingAllFailingChainErrors(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6a39d))
	const cases = 100
	ctx := context.Background()
	for i := 0; i < cases; i++ {
		n := 1 + rng.Intn(3)
		clients := map[string]provider.Client{}
		var chain []Attempt
		for j := 0; j < n; j++ {
			prov := fmt.Sprintf("propdead-%d-p%d", i, j)
			clients[prov] = errClient(errors.New("property case: all down"))
			chain = append(chain, Attempt{ProviderID: prov, Model: "m"})
		}
		eng := NewEngine(clients, nil, Config{HedgeDelay: -1})
		resp, trace, err := eng.ChatWithChain(ctx, chain, coolReq("m"))
		if err == nil {
			t.Fatalf("case %d: all-failing chain returned err=nil (resp=%v) — must surface an error", i, resp)
		}
		if resp != nil {
			t.Fatalf("case %d: all-failing chain returned a response %v", i, resp)
		}
		if len(trace.Attempts) == 0 {
			t.Fatalf("case %d: all-failing chain left no attempts in the trace", i)
		}
		if len(trace.Attempts) > 5 {
			t.Fatalf("case %d: trace holds %d attempts, over the documented MaxAttempts cap of 5", i, len(trace.Attempts))
		}
		for j, at := range trace.Attempts {
			if at.Error == "" {
				t.Fatalf("case %d: attempt %d from %q carries no error though the provider failed", i, j, at.Provider)
			}
		}
	}
}
