// Table-driven tests for the SLA scorer's policy resolution and score
// arithmetic. Every expected number here is derived by hand from the
// documented weights (0.35 latency / 0.35 error / 0.15 health / 0.10
// cost / 0.05 stability) and the documented violation formula, so a
// regression in the ranking math cannot hide behind a loose bound.
package sla

import (
	"math"
	"testing"
)

const eps = 1e-9

func close(a, b float64) bool { return math.Abs(a-b) <= eps }

// TestPolicyResolveAsymmetry pins the deliberate asymmetry: a zero
// MaxErrorRate is a REAL zero-tolerance policy (never "unset"), while
// zero/negative targets fall back to the default; a negative cost cap
// is normalised to "no cap" (0).
func TestPolicyResolveAsymmetry(t *testing.T) {
	cases := []struct {
		name string
		in   Policy
		want Policy
	}{
		{"zero target falls back", Policy{TargetP95Ms: 0, MaxErrorRate: 0.1}, Policy{TargetP95Ms: 2000, MaxErrorRate: 0.1}},
		{"negative target falls back", Policy{TargetP95Ms: -5}, Policy{TargetP95Ms: 2000}},
		{"positive target kept", Policy{TargetP95Ms: 500}, Policy{TargetP95Ms: 500}},
		{"zero error rate is zero-tolerance", Policy{TargetP95Ms: 100, MaxErrorRate: 0}, Policy{TargetP95Ms: 100, MaxErrorRate: 0}},
		{"negative error rate falls back", Policy{MaxErrorRate: -1}, Policy{TargetP95Ms: 2000, MaxErrorRate: 0.05}},
		{"negative cost cap is no cap", Policy{MaxCostPer1MTokens: -1}, Policy{TargetP95Ms: 2000}},
		{"positive cost cap kept", Policy{MaxCostPer1MTokens: 12.5, MaxErrorRate: 0.02}, Policy{TargetP95Ms: 2000, MaxCostPer1MTokens: 12.5, MaxErrorRate: 0.02}},
	}
	for _, tc := range cases {
		if got := tc.in.Resolve(); got != tc.want {
			t.Errorf("%s: Resolve() = %+v; want %+v", tc.name, got, tc.want)
		}
	}
}

// TestScoreAllUnknownExactlyNeutral: a candidate with no measurement
// scores exactly neutral (0.5) and no violation — unknown never ranks
// as perfect.
func TestScoreAllUnknownExactlyNeutral(t *testing.T) {
	violation, score := Score(Candidate{}, DefaultPolicy(), 0)
	if violation != 0 {
		t.Errorf("violation = %v; want 0 for an all-unknown candidate", violation)
	}
	if !close(score, 0.5) {
		t.Errorf("score = %v; want exactly 0.5 (all signals neutral)", score)
	}
}

// TestScoreMeetsEverySLOExact: a candidate that meets every objective
// scores each signal at 1.0 → 0.35+0.35+0.15+0.10+0.025 = 0.975, with
// zero violation.
func TestScoreMeetsEverySLOExact(t *testing.T) {
	p := Policy{TargetP95Ms: 2000, MaxErrorRate: 0.05, MaxCostPer1MTokens: 10}
	c := Candidate{
		LatencyMs: 1000, HasLatency: true,
		ErrorRate: 0.01, HasErrorRate: true,
		Health: 1, HasHealth: true,
		CostPer1MTokens: 5, HasCost: true,
	}
	violation, score := Score(c, p, 10)
	if violation != 0 {
		t.Errorf("violation = %v; want 0 (every SLO met)", violation)
	}
	if !close(score, 0.975) {
		t.Errorf("score = %v; want 0.975", score)
	}
}

// TestScoreViolationAggregation: every breached objective adds its own
// violation term, and the weighted score drops exactly as the
// documented mix dictates (0.5 latency, 0.5 error, 0 health, 0.5 cost
// → 0.425).
func TestScoreViolationAggregation(t *testing.T) {
	p := Policy{TargetP95Ms: 2000, MaxErrorRate: 0.05, MaxCostPer1MTokens: 10}
	c := Candidate{
		LatencyMs: 4000, HasLatency: true, // 2x target: +1.0 violation, score 0.5
		ErrorRate: 0.10, HasErrorRate: true, // 2x tolerated: +1.0 violation, score 0.5
		Health: 0, HasHealth: true, // every attempt failed: +1.0 violation, score 0
		CostPer1MTokens: 20, HasCost: true, // 2x cap: +1.0 violation, score 0.5
	}
	violation, score := Score(c, p, 20)
	if !close(violation, 4.0) {
		t.Errorf("violation = %v; want 4.0", violation)
	}
	if !close(score, 0.425) {
		t.Errorf("score = %v; want 0.425", score)
	}
}

// TestScoreRelativeCostWhenNoCap: with no cap, cost scores relative to
// the pool maximum (1 - cost/maxCost), not against a threshold.
func TestScoreRelativeCostWhenNoCap(t *testing.T) {
	c := Candidate{CostPer1MTokens: 2.5, HasCost: true}
	violation, score := Score(c, Policy{}, 10) // no cap; pool max 10
	if violation != 0 {
		t.Errorf("violation = %v; want 0 (relative cost adds no violation)", violation)
	}
	// 0.35*0.5 + 0.35*0.5 + 0.15*0.5 + 0.10*0.75 + 0.05*0.5 = 0.525
	if !close(score, 0.525) {
		t.Errorf("score = %v; want 0.525", score)
	}
}

// TestScoreZeroToleranceErrorPolicy: with MaxErrorRate 0, ANY observed
// error scores 0 and adds its raw rate as violation.
func TestScoreZeroToleranceErrorPolicy(t *testing.T) {
	p := Policy{TargetP95Ms: 2000, MaxErrorRate: 0}
	c := Candidate{ErrorRate: 0.01, HasErrorRate: true}
	violation, score := Score(c, p, 0)
	if !close(violation, 0.01) {
		t.Errorf("violation = %v; want 0.01 (the raw rate, no cap to normalise against)", violation)
	}
	// error score 0: 0.35*0.5 + 0 + 0.15*0.5 + 0.10*0.5 + 0.05*0.5 = 0.325
	if !close(score, 0.325) {
		t.Errorf("score = %v; want 0.325", score)
	}
}

// TestScoreThresholdBoundaryExact: a value exactly at the objective
// scores 1.0 and adds no violation (at-or-below, not strictly-below).
func TestScoreThresholdBoundaryExact(t *testing.T) {
	p := Policy{TargetP95Ms: 2000, MaxErrorRate: 0.05, MaxCostPer1MTokens: 10}
	c := Candidate{
		LatencyMs: 2000, HasLatency: true,
		ErrorRate: 0.05, HasErrorRate: true,
		Health: 1, HasHealth: true,
		CostPer1MTokens: 10, HasCost: true,
	}
	violation, score := Score(c, p, 10)
	if violation != 0 {
		t.Errorf("violation = %v; want 0 at the exact boundary", violation)
	}
	if !close(score, 0.975) {
		t.Errorf("score = %v; want 0.975 (every signal exactly at its objective)", score)
	}
}

// TestBetterHardVsSoft: hard constraints rank by violation count first
// (score only breaks ties); soft constraints rank by score alone.
func TestBetterHardVsSoft(t *testing.T) {
	cases := []struct {
		name           string
		av, as, bv, bs float64
		hard, want     bool
	}{
		{"hard: fewer violations wins despite lower score", 0, 0.2, 1, 0.9, true, true},
		{"hard: more violations loses despite higher score", 2, 0.9, 1, 0.1, true, false},
		{"hard: tie on violations → higher score wins", 1, 0.4, 1, 0.5, true, false},
		{"hard: tie on both → not better", 1, 0.5, 1, 0.5, true, false},
		{"soft: higher score wins despite more violations", 2, 0.9, 0, 0.1, false, true},
		{"soft: lower score loses despite fewer violations", 0, 0.1, 2, 0.9, false, false},
		{"soft: tie → not better", 0, 0.5, 3, 0.5, false, false},
	}
	for _, tc := range cases {
		if got := Better(tc.av, tc.as, tc.bv, tc.bs, tc.hard); got != tc.want {
			t.Errorf("%s: Better(%v,%v,%v,%v,hard=%v) = %v; want %v",
				tc.name, tc.av, tc.as, tc.bv, tc.bs, tc.hard, got, tc.want)
		}
	}
}

// TestDefaultPolicyValues pins the shipped defaults the docs promise:
// 2000 ms p95, 5% errors, no cost cap, soft constraints.
func TestDefaultPolicyValues(t *testing.T) {
	p := DefaultPolicy()
	if p.TargetP95Ms != 2000 || p.MaxErrorRate != 0.05 || p.MaxCostPer1MTokens != 0 || p.HardConstraints {
		t.Errorf("DefaultPolicy() = %+v; want {2000 0.05 0 false}", p)
	}
}
