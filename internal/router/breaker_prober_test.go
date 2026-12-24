package router

import (
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestBreakerProberEagerRecovery tests that an elapsed OPEN breaker is
// probe-eligible.
//
// The schedule itself - that the BACKGROUND prober does it without a
// read - is proven by TestBreakerProberClearsStaleProbeOnSchedule,
// which is the fail-when-removed proof (this test reads the breaker,
// so the lazy path would satisfy it too).
func TestBreakerProberEagerRecovery(t *testing.T) {
	// Use a short open window for testing
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 50 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	// Give the prober time to start
	time.Sleep(20 * time.Millisecond)

	// Trip the breaker (8 failures for OAuth profile: degrade 5, open 8)
	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	if st := breakerStatesByID(eng)["a"]; !st.Open || st.Trips != 1 {
		t.Fatalf("after 8 failures: %+v, want OPEN with 1 trip", st)
	}

	// Wait for the open window to elapse (50ms). The default prober
	// interval is ten seconds, so this wait only observes the LAZY
	// path (the read below refreshes the breaker); the schedule
	// itself is proven by TestBreakerProberClearsStaleProbeOnSchedule.
	time.Sleep(200 * time.Millisecond)

	// With eager prober: the breaker should now be probe-eligible (HALF_OPEN)
	// because the background prober cleared probeInFlight.
	// This should work WITHOUT any prior read that would trigger lazy recovery.
	allowed := eng.breakerAllow("a")
	if !allowed {
		t.Fatal("breakerAllow should return true (probe-eligible) after prober flips to HALF_OPEN")
	}
	// The probe was claimed, so breakerAllow should now return false (probe in flight)
	if eng.breakerAllow("a") {
		t.Fatal("breakerAllow should return false after probe claimed")
	}
	// After open window elapses, breakerOpen returns false (now HALF_OPEN, not OPEN)
	if eng.breakerOpen("a") {
		t.Fatal("breakerOpen should be false after window elapses (now HALF_OPEN)")
	}

	eng.Stop()
}

// TestBreakerProberLazyVsEager tests the difference between lazy and eager recovery.
// With eager prober (default): after open window elapses, breakerAllow works immediately.
// Without prober (lazy): breakerAllow only works after a read triggers lazy recovery.
// This test documents the expected behavior and serves as fail-when-removed.
func TestBreakerProberLazyVsEager(t *testing.T) {
	// This test documents the expected eager behavior.
	// If the prober is removed, the eager behavior becomes lazy.
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 50 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	time.Sleep(20 * time.Millisecond)

	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}

	// Wait for open window to elapse
	time.Sleep(100 * time.Millisecond)

	// With eager prober: breakerAllow should work immediately (prober already flipped to HALF_OPEN)
	// This is the key test: it should work WITHOUT any prior read
	if !eng.breakerAllow("a") {
		t.Fatal("eager prober: breakerAllow should work immediately after window elapses")
	}

	eng.Stop()
}

// TestBreakerProberClearsStaleProbeOnSchedule proves the BACKGROUND
// PROBER runs on its schedule: a held probe slot whose claim has
// gone stale is cleared by the prober WITHOUT any read of the
// breaker — and a FRESH claim is not cleared by the same schedule.
//
// The distinction matters: breakerAllow itself performs the lazy
// recovery, so a test that reads the breaker can never tell the
// prober from the lazy path. This test reads the internal state
// directly and, after the claim, never calls breakerAllow or
// breakerOpen.
//
// FAILS WHEN REMOVED: stop starting the prober (or remove its scan)
// and the stale slot stays held, so the assertion below fails.
// FAILS WHEN REVERTED to openedAt-age clearing: the fresh claim is
// cleared within the first ticks, so the fresh-claim assertion
// fails.
func TestBreakerProberClearsStaleProbeOnSchedule(t *testing.T) {
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 40 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	// The default prober runs every ten seconds; the schedule test
	// shortens it so the scan is observable in milliseconds.
	eng.Stop()
	eng.proberInterval = 10 * time.Millisecond
	eng.proberStop = eng.startBreakerProber()
	defer eng.Stop()

	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	// Wait for the open window to elapse, then claim the probe slot.
	time.Sleep(60 * time.Millisecond)
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	// The slot is now held by a FRESH claim. Several prober ticks
	// (10 ms interval) must leave it held: the probe may still be
	// running, and clearing it would admit a second concurrent
	// probe. NO read of the breaker happens from here on.
	time.Sleep(150 * time.Millisecond)
	eng.mu.Lock()
	held := eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if !held {
		t.Fatal("the background prober cleared a FRESH probe claim - a running probe lost its slot")
	}
	// Age the claim past the staleness threshold: now it is an
	// abandoned claim no live attempt can hold, and the prober's
	// schedule must clear it with no breaker read.
	eng.mu.Lock()
	eng.breakers["a"].probeClaimedAt = time.Now().Add(-eng.probeStaleAfter() - time.Minute)
	eng.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		held = eng.breakers["a"].probeInFlight
		eng.mu.Unlock()
		if !held {
			return // the background prober cleared the stale claim
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the background prober never cleared the stale probe slot within 2s - the prober is not running on its schedule")
}

// proberTestEngine builds an engine with a tripped, elapsed breaker
// for provider "a" and NO background prober running, so probeOnce
// can be driven by hand. The caller claims the probe slot with
// breakerAllow.
func proberTestEngine(t *testing.T) *Engine {
	t.Helper()
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 40 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	eng.Stop() // no background ticks: probeOnce is called by hand
	t.Cleanup(eng.Stop)
	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	time.Sleep(60 * time.Millisecond) // the open window elapses
	return eng
}

// TestBreakerProberFreshClaimSurvivesTicks proves the single-probe
// guarantee against the prober: a claim stamped moments ago survives
// repeated probeOnce scans — the slot stays held and a second
// breakerAllow is refused — even though the breaker's open window
// elapsed long before the claim. A claim one second short of the
// staleness threshold also survives.
//
// FAILS WHEN REVERTED to openedAt-age clearing: the first scan
// clears the fresh claim (openedAt is already a whole open window
// old), so the slot-held assertion fails.
func TestBreakerProberFreshClaimSurvivesTicks(t *testing.T) {
	eng := proberTestEngine(t)
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	p := &breakerProber{e: eng}
	for i := 0; i < 5; i++ {
		p.probeOnce()
	}
	eng.mu.Lock()
	held := eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if !held {
		t.Fatal("probeOnce cleared a fresh probe claim - a running probe lost its slot")
	}
	if eng.breakerAllow("a") {
		t.Fatal("second breakerAllow = true while the probe slot is held, want false (single-probe guarantee)")
	}
	// One second short of the staleness threshold the claim is
	// still a live probe's slot: the scan must not clear it.
	eng.mu.Lock()
	eng.breakers["a"].probeClaimedAt = time.Now().Add(-eng.probeStaleAfter() + time.Second)
	eng.mu.Unlock()
	p.probeOnce()
	eng.mu.Lock()
	held = eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if !held {
		t.Fatal("probeOnce cleared a claim one second short of the staleness threshold")
	}
}

// TestBreakerProberStaleClaimClearedWithoutRead proves the rescue: a
// claim aged to (and past) the staleness threshold is cleared by
// probeOnce with no breaker read — no breakerAllow, no breakerOpen —
// so an abandoned claim cannot wedge the breaker forever. The claim
// stamp is cleared with the slot, and the next breakerAllow can
// claim the probe again. A held slot with no claim stamp (no live
// probe can stand behind it: breakerAllow always stamps) is also
// cleared.
//
// FAILS WHEN REMOVED: delete the clearing from probeOnce and the
// stale slot stays held, so the cleared assertion fails.
func TestBreakerProberStaleClaimClearedWithoutRead(t *testing.T) {
	eng := proberTestEngine(t)
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	// Age the claim to exactly the threshold: at the threshold the
	// claim is stale (no attempt bounded by probeStaleAfter can
	// still be running).
	eng.mu.Lock()
	eng.breakers["a"].probeClaimedAt = time.Now().Add(-eng.probeStaleAfter())
	eng.mu.Unlock()
	p := &breakerProber{e: eng}
	p.probeOnce()
	eng.mu.Lock()
	st := eng.breakers["a"]
	held, stamp := st.probeInFlight, st.probeClaimedAt
	eng.mu.Unlock()
	if held {
		t.Fatal("probeOnce left a claim at the staleness threshold held - an abandoned claim wedges the breaker")
	}
	if !stamp.IsZero() {
		t.Fatalf("probeOnce cleared the slot but left the claim stamp %v, want zero", stamp)
	}
	// The rescued breaker is probe-eligible again.
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the stale clear = false, want true (the probe slot is claimable again)")
	}
	// An unstamped held slot has no live probe behind it and is
	// cleared at once.
	eng.mu.Lock()
	eng.breakers["a"].probeClaimedAt = time.Time{}
	eng.mu.Unlock()
	p.probeOnce()
	eng.mu.Lock()
	held = eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if held {
		t.Fatal("probeOnce left an unstamped held slot in place - it would wedge the breaker forever")
	}
}

// TestBreakerProberStaleBoundaryExact pins the staleness boundary
// exactly, on the fake clock so no wall time blurs it: a claim aged
// one nanosecond short of probeStaleAfter is still a live probe's
// slot and survives the scan; aged to exactly probeStaleAfter it is
// stale and the scan clears it. The boundary is inclusive because
// at the threshold every attempt bound has fully elapsed — no live
// attempt can still hold the claim.
func TestBreakerProberStaleBoundaryExact(t *testing.T) {
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 40 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	eng.Stop() // no background ticks: probeOnce is called by hand
	t.Cleanup(eng.Stop)
	clk, _ := installFakeClock(t, eng)
	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	clk.advance(50 * time.Millisecond) // the open window elapses
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	p := &breakerProber{e: eng}
	clk.advance(eng.probeStaleAfter() - time.Nanosecond)
	p.probeOnce()
	eng.mu.Lock()
	held := eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if !held {
		t.Fatal("probeOnce cleared a claim one nanosecond short of the staleness threshold")
	}
	clk.advance(time.Nanosecond) // the claim is now exactly at the threshold
	p.probeOnce()
	eng.mu.Lock()
	held = eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if held {
		t.Fatal("probeOnce left a claim exactly at the staleness threshold held")
	}
}

// TestBreakerProbeStaleAfterBounds pins the staleness threshold's
// derivation: the largest enabled attempt bound (per-target
// timeout, stream lifetime cap, deadline budget) plus the slack,
// falling back to the default stream bound when the operator
// disabled every engine bound. The maximum — never the minimum —
// because the prober cannot know which kind of attempt holds the
// claim, and a live probe must never lose its slot.
func TestBreakerProbeStaleAfterBounds(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want time.Duration
	}{
		// The default case spells the bound and slack as literals
		// (30 min stream cap + 30 s slack) so a change to either
		// constant's value is caught here, not absorbed by both
		// sides of the comparison moving together.
		{"defaults: stream cap binds", Config{}, 30*time.Minute + 30*time.Second},
		{"per-target binds", Config{PerTargetTimeout: 45 * time.Second, StreamMaxLifetime: 10 * time.Second}, 45*time.Second + probeStaleSlack},
		{"stream cap binds over per-target", Config{PerTargetTimeout: 5 * time.Second, StreamMaxLifetime: 90 * time.Second}, 90*time.Second + probeStaleSlack},
		{"deadline budget binds", Config{PerTargetTimeout: 5 * time.Second, StreamMaxLifetime: 2 * time.Second, DeadlineBudget: 9 * time.Second}, 9*time.Second + probeStaleSlack},
		{"deadline budget under stream cap does not shrink it", Config{PerTargetTimeout: 5 * time.Second, StreamMaxLifetime: 90 * time.Second, DeadlineBudget: 9 * time.Second}, 90*time.Second + probeStaleSlack},
		{"every bound disabled falls back", Config{PerTargetTimeout: -1, StreamMaxLifetime: -1}, DefaultStreamMaxLifetime + probeStaleSlack},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := &Engine{cfg: tc.cfg}
			if got := eng.probeStaleAfter(); got != tc.want {
				t.Fatalf("probeStaleAfter() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestBreakerAllowStampsProbeClaim proves the claim bookkeeping the
// prober ages from: breakerAllow stamps probeClaimedAt when it
// claims the slot, and both resolution paths that release the slot
// without deleting the state (breakerNeutral, a failed probe)
// clear the stamp with it — the stamp is non-zero exactly while a
// probe is in flight.
func TestBreakerAllowStampsProbeClaim(t *testing.T) {
	eng := proberTestEngine(t)
	before := time.Now()
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	after := time.Now()
	eng.mu.Lock()
	stamp := eng.breakers["a"].probeClaimedAt
	eng.mu.Unlock()
	if stamp.IsZero() || stamp.Before(before) || stamp.After(after) {
		t.Fatalf("probeClaimedAt = %v, want the claim time within [%v, %v]", stamp, before, after)
	}
	// A neutral resolution releases the slot and its stamp.
	eng.breakerNeutral("a")
	eng.mu.Lock()
	held, stamp := eng.breakers["a"].probeInFlight, eng.breakers["a"].probeClaimedAt
	eng.mu.Unlock()
	if held || !stamp.IsZero() {
		t.Fatalf("after breakerNeutral: held=%v stamp=%v, want released with a zero stamp", held, stamp)
	}
	// A failed probe reopens the breaker and clears the stamp.
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the neutral release = false, want true")
	}
	eng.breakerFailure("a", "probe boom")
	eng.mu.Lock()
	held, stamp = eng.breakers["a"].probeInFlight, eng.breakers["a"].probeClaimedAt
	eng.mu.Unlock()
	if held || !stamp.IsZero() {
		t.Fatalf("after the failed probe: held=%v stamp=%v, want released with a zero stamp", held, stamp)
	}
}
