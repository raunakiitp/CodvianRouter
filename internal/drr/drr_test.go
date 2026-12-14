package drr

import (
	"math"
	"testing"
)

// TestDRRSingleImplementationGuard pins the single canonical DRR algorithm:
// deterministic winner order, exact long-run share ratio, return-to-zero
// invariant, unweighted even sharing, and explicit-zero disable. Any
// reintroduced duplicate inline DRR body that drr.Round is changed away from
// would diverge from these pinned behaviors.
func TestDRRSingleImplementationGuard(t *testing.T) {
	// Reference 2:1 sequence A,B,A,A,B,A with deficits returning to zero.
	state := NewState()
	ids := []string{"A", "B"}
	shares := []float64{2, 1}
	want := []int{0, 1, 0, 0, 1, 0}
	for _, w := range want {
		got := Round(ids, shares, state)[0]
		if got != w {
			t.Fatalf("round: winner = %d, want %d", got, w)
		}
	}
	// Return-to-zero invariant: after the cycle, all deficits back to 0.
	for _, id := range ids {
		if d := state[id]; math.Abs(d) > 1e-9 {
			t.Fatalf("deficit[%s] = %v, want 0 (return-to-zero invariant)", id, d)
		}
	}

	// Unweighted pool (all shares 0): long-run frequency converges to even
	// across members (DRR's actual guarantee), checked over many rounds.
	state = NewState()
	ids3 := []string{"A", "B", "C"}
	counts := map[string]int{}
	const rounds = 300
	for r := 0; r < rounds; r++ {
		winner := Round(ids3, []float64{0, 0, 0}, state)[0]
		counts[ids3[winner]]++
	}
	for _, id := range ids3 {
		got, want := counts[id], rounds/len(ids3)
		if math.Abs(float64(got)-float64(want)) > 2 {
			t.Fatalf("unweighted %s selected %d times over %d rounds, want ~%d", id, got, rounds, want)
		}
	}
	// Deficits settle back near zero (no runaway accumulation).
	for _, id := range ids3 {
		if d := state[id]; math.Abs(d) > 1 {
			t.Fatalf("unweighted deficit[%s] = %v, want ~0", id, d)
		}
	}

	// An explicit-0 member is never selected while any sibling has a
	// positive share.
	state = NewState()
	idsZ := []string{"A", "Z"}
	got := Round(idsZ, []float64{1, 0}, state)[0]
	if got != 0 {
		t.Fatalf("zero-share member selected: winner = %d, want 0", got)
	}
}
