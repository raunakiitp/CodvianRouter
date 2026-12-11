package scoring

import (
	"math/rand"
	"sort"
	"testing"
)

// Property tests for the scorer (G39 nightly-property).
//
// These assert invariants over generated inputs, not fixed cases: the
// scorer is documented as pure and deterministic (see the package
// comment on scoring.go), and the property tests hold it to that over
// hundreds of randomly generated candidate sets and signal tables.

// propertySignals generates a random, well-formed Signals value: only
// measured-shape signals (latency in ms, rates in [0,1], non-negative
// cost), never the "unknown" sentinels — those have their own pinned
// tests. The generator is deterministic (fixed seed) so a failure is
// reproducible from the printed case index.
func propertySignals(rng *rand.Rand) Signals {
	return Signals{
		LatencyMs:    10 + rng.Float64()*2000,
		LatencyP95Ms: 10 + rng.Float64()*3000,
		SuccessRate:  rng.Float64(),
		CostUSDPer1M: rng.Float64() * 50,
		QualityScore: rng.Float64(),
		QuotaHint:    rng.Intn(1000),
	}
}

func propertyCandidates(rng *rand.Rand, n int) []Candidate {
	cands := make([]Candidate, n)
	for i := range cands {
		cands[i] = Candidate{
			ProviderID: "prov-" + string(rune('a'+rng.Intn(6))) + "-" + string(rune('0'+i)),
			Model:      "model-" + string(rune('0'+rng.Intn(4))),
			Effort:     "",
		}
	}
	return cands
}

func propertyRankSignals(cands []Candidate, rng *rand.Rand) map[Candidate]Signals {
	sig := make(map[Candidate]Signals, len(cands))
	for _, c := range cands {
		sig[c] = propertySignals(rng)
	}
	return sig
}

func propertySorted(cands []Candidate) []Candidate {
	out := make([]Candidate, len(cands))
	copy(out, cands)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ProviderID != b.ProviderID {
			return a.ProviderID < b.ProviderID
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.Effort < b.Effort
	})
	return out
}

func sameCandidateOrder(a, b []Candidate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestPropertyScoringRankDeterministic: for identical inputs (same
// candidates, same signals, same mode) Rank must return the exact same
// order, every time, over at least 100 generated cases per mode. A
// scorer that shuffles between calls cannot be trusted to hold a
// fallback chain steady.
func TestPropertyScoringRankDeterministic(t *testing.T) {
	modes := []Mode{ModeBalanced, ModeFast, ModeCheap, ModeQuality, ModeReliable, ModeLatencyAware}
	const casesPerMode = 100
	rng := rand.New(rand.NewSource(0x6a39))
	for _, mode := range modes {
		for i := 0; i < casesPerMode; i++ {
			cands := propertyCandidates(rng, 1+rng.Intn(8))
			sig := propertyRankSignals(cands, rng)
			first := Rank(cands, sig, mode)
			second := Rank(cands, sig, mode)
			if !sameCandidateOrder(first, second) {
				t.Fatalf("case %d mode %q: Rank not deterministic — two calls on identical inputs returned different orders\nfirst:  %v\nsecond: %v", i, mode, first, second)
			}
			// A third call through the weights entry point must
			// agree with the mode entry point: Rank delegates to
			// RankWithWeights with the mode's weight pack.
			if !sameCandidateOrder(first, RankWithWeights(cands, sig, Modes[mode])) {
				t.Fatalf("case %d mode %q: Rank and RankWithWeights disagree on identical inputs", i, mode)
			}
			// Rank returns a permutation of the input, never a
			// loss or a duplication of candidates.
			got := propertySorted(first)
			want := propertySorted(cands)
			if !sameCandidateOrder(got, want) {
				t.Fatalf("case %d mode %q: Rank output is not a permutation of the input candidates", i, mode)
			}
		}
	}
}

// TestPropertyScoringModeWeightsStable: the mode weight pack for a
// given mode is a pure lookup — repeated reads return identical
// weights, so two routing decisions taken milliseconds apart on the
// same signals can never diverge because the pack changed.
func TestPropertyScoringModeWeightsStable(t *testing.T) {
	modes := []Mode{ModeBalanced, ModeFast, ModeCheap, ModeQuality, ModeReliable, ModeLatencyAware}
	rng := rand.New(rand.NewSource(0x6a3a))
	for i := 0; i < 100; i++ {
		mode := modes[rng.Intn(len(modes))]
		w1 := Modes[mode]
		w2 := Modes[mode]
		if w1 != w2 {
			t.Fatalf("case %d mode %q: modeWeights not stable — %+v vs %+v", i, mode, w1, w2)
		}
	}
}
