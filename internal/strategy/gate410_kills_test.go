package strategy

// Mutation-gate kill tests (PR #410): each test pins the exact
// boundary behaviour a surviving mutant flipped in deciding run
// 50366871742 (rate 73.07% vs baseline 74.73).

import (
	"math/rand"
	"testing"
)

// rng returns the caller's source itself, and a fresh non-nil
// source when given nil — never nil, never shared. Kills
// orderings.go:91 CONDITIONALS_NEGATION (rnd != nil flipped
// returns nil for nil and a fresh source for a given one).
func TestRngReturnsGivenOrFreshSource(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	if got := rng(r); got != r {
		t.Fatalf("rng(r) = %p, want r itself (%p)", got, r)
	}
	a := rng(nil)
	if a == nil {
		t.Fatalf("rng(nil) = nil, want a fresh source")
	}
	if b := rng(nil); b == a {
		t.Fatalf("rng(nil) twice returned the same source %p, want fresh per call", a)
	}
	// The given source is the one consumed: a shuffle driven by
	// rng(r) must match the same shuffle driven by r directly.
	targets := []OrderingTarget{
		{Provider: "a", Model: "m"}, {Provider: "b", Model: "m"},
		{Provider: "c", Model: "m"}, {Provider: "d", Model: "m"},
	}
	want := ShuffleTargets(targets, rand.New(rand.NewSource(7)))
	got := ShuffleTargets(targets, rng(rand.New(rand.NewSource(7))))
	for i := range want {
		if got[i].Key() != want[i].Key() {
			t.Fatalf("shuffle via rng(r) = %v, want %v (the given source drives it)", got, want)
		}
	}
}
