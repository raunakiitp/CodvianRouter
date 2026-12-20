// Lazy recovery for the circuit breaker (parity tracker:524,
// the sector baseline RESILIENCE_GUIDE "Lazy recovery"): when OPEN
// expires, reads refresh the state to HALF_OPEN (already true
// via breakerAllow), and the same reads — and the next failure —
// decay a stale DEGRADED back to CLOSED. No background timer.
//
// These tests drive breakerFailure directly (the breaker-counted
// failure entry point) with an OAuth profile (degrades at 5,
// opens at 8) and a 50 ms open window, so the decay hold is
// 50 ms. The quiet period is taken on the engine's clock seam
// (see clock.go): the test advances the fake clock past the hold
// instead of sleeping through it, so the decay is exact, the test
// costs no wall time, and no sleep can drift towards the mutation
// gate's timeout. Without the decay, a DEGRADED breaker reads
// DEGRADED forever and a failure after a long quiet period counts
// consecutively (6th failure, still DEGRADED) instead of fresh
// (1st failure, CLOSED).
package router

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// breakerQuietPeriod is how far past the decay hold the tests go.
const breakerQuietPeriod = 500 * time.Millisecond

// lazyEngine builds an engine whose provider "a" takes the OAuth
// breaker profile (degrade 5 / open 8) with a 50 ms open window,
// so the lazy-recovery decay hold is 50 ms. The returned clock is the
// engine's fake clock: advance it to take the quiet period.
func lazyEngine(t *testing.T) (*Engine, *fakeClock) {
	t.Helper()
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 50 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	})
	clk, _ := installFakeClock(t, eng)
	return eng, clk
}

// TestBreakerStaleDegradedDecaysToClosedOnRead: five failures
// degrade provider a; immediately it reads DEGRADED, but after
// a whole decay hold with no new failure the same read reports
// CLOSED. The count stays (read-only decay) until the next
// failure or a success.
func TestBreakerStaleDegradedDecaysToClosedOnRead(t *testing.T) {
	eng, clk := lazyEngine(t)
	for i := 0; i < 5; i++ {
		eng.breakerFailure("a", "boom")
	}
	if st := breakerStatesByID(eng)["a"]; st.State != BreakerDegraded || st.Open {
		t.Fatalf("fresh: %+v, want DEGRADED, not open", st)
	}
	if eng.BreakerDegradedForProvider("a") != true {
		t.Fatalf("fresh: BreakerDegradedForProvider = false, want true")
	}
	clk.advance(breakerQuietPeriod)
	if st := breakerStatesByID(eng)["a"]; st.State != BreakerClosed || st.Open {
		t.Fatalf("stale: %+v, want CLOSED (decayed), not open", st)
	}
	if eng.BreakerDegradedForProvider("a") {
		t.Fatalf("stale: BreakerDegradedForProvider = true, want false (decayed to CLOSED)")
	}
	// The read decayed the state, not the history: the count
	// survives until the next failure or a success.
	if st := breakerStatesByID(eng)["a"]; st.ConsecutiveFailures != 5 {
		t.Fatalf("stale: consecutive failures = %d, want 5 (read-only decay keeps the count)", st.ConsecutiveFailures)
	}
}

// TestBreakerNextFailureAfterQuietHoldCountsFresh: five failures
// degrade provider a; after a whole decay hold with no new
// failure, the next failure counts as the FIRST (1, CLOSED),
// not the sixth (6, still DEGRADED).
func TestBreakerNextFailureAfterQuietHoldCountsFresh(t *testing.T) {
	eng, clk := lazyEngine(t)
	for i := 0; i < 5; i++ {
		eng.breakerFailure("a", "boom")
	}
	clk.advance(breakerQuietPeriod)
	eng.breakerFailure("a", "late")
	if st := breakerStatesByID(eng)["a"]; st.State != BreakerClosed || st.ConsecutiveFailures != 1 {
		t.Fatalf("after quiet hold + 1 failure: %+v, want CLOSED with 1 consecutive failure (fresh count)", st)
	}
}

// TestBreakerStaleDegradedPersistsAcrossReload: the lazy-recovery
// clock survives a restart. Five failures, reload at once: still
// DEGRADED (the last failure was recent). Reload again after a
// whole decay hold: CLOSED. Without lastFailureAt in the store
// file, the reloaded state would have an unknown clock and never
// decay.
func TestBreakerStaleDegradedPersistsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "breakers.json")
	// The decay hold is the open window (breakerDecayHold returns
	// breakerOpenFor), and every breakerFailure writes the store file
	// synchronously. Five of those writes on a LOADED host can take
	// longer than a 250 ms hold, and then the staleness reset fires
	// mid-burst: the count is reset and only the failures after the
	// reset count, so the reload sees fewer than 5 (observed: 3).
	//
	// The hold is therefore 4 s - far longer than the write burst even
	// under heavy load. The quiet period below is taken on the fake
	// clock, so it costs no wall time and cannot drift: the clock
	// only moves when the test moves it, so the write burst can
	// never cross the hold. The ASSERTIONS are unchanged: the
	// persisted DEGRADED state with all 5 failures must survive the
	// reload, and a state older than the hold must decay to CLOSED on
	// the next read.
	cfg := Config{
		HedgeDelay:       -1,
		BreakerOpenFor:   4 * time.Second,
		BreakerStorePath: path,
		AuthProfileFor:   func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	// One clock for every engine: the reloads must read the same
	// timeline the failures were written on.
	clk, _, seam := newFakeClockSeam()
	driveFakeClock(t, clk)
	newEngine := func() *Engine {
		eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
		eng.clock = seam
		return eng
	}
	eng := newEngine()
	for i := 0; i < 5; i++ {
		eng.breakerFailure("a", "boom")
	}
	eng2 := newEngine()
	if st := breakerStatesByID(eng2)["a"]; st.State != BreakerDegraded || st.ConsecutiveFailures != 5 {
		t.Fatalf("after reload (fresh): %+v, want DEGRADED with 5 failures", st)
	}
	clk.advance(6 * time.Second)
	eng3 := newEngine()
	if st := breakerStatesByID(eng3)["a"]; st.State != BreakerClosed {
		t.Fatalf("after reload (stale): %+v, want CLOSED (lastFailureAt survived the restart, so the decay still applies)", st)
	}
}

// TestBreakerOpenKeepsEscalationAfterQuietHold: the staleness
// reset must NOT touch an OPEN/HALF_OPEN breaker. Eight failures
// trip provider a (1 trip); after the open window elapses, a
// failure delivered without a probe claim reopens it as the
// NEXT trip (trips 2, escalated) — not as a fresh first failure.
func TestBreakerOpenKeepsEscalationAfterQuietHold(t *testing.T) {
	eng, clk := lazyEngine(t)
	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	if st := breakerStatesByID(eng)["a"]; !st.Open || st.Trips != 1 {
		t.Fatalf("tripped: %+v, want OPEN with 1 trip", st)
	}
	clk.advance(breakerQuietPeriod)
	eng.breakerFailure("a", "late")
	if st := breakerStatesByID(eng)["a"]; !st.Open || st.Trips != 2 || st.ConsecutiveFailures != 9 {
		t.Fatalf("after quiet hold + failure on open breaker: %+v, want OPEN with 2 trips, 9 failures (escalation kept, not reset)", st)
	}
}
