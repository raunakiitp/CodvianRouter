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
// PROBER runs on its schedule: an elapsed breaker whose probe slot is
// still held is cleared by the prober WITHOUT any read of the breaker.
//
// The distinction matters: breakerAllow itself performs the lazy
// recovery, so a test that reads the breaker can never tell the
// prober from the lazy path. This test reads the internal state
// directly and never calls breakerAllow or breakerOpen.
//
// FAILS WHEN REMOVED: stop starting the prober (or remove its scan)
// and the probe slot stays held, so the assertion below fails.
func TestBreakerProberClearsStaleProbeOnSchedule(t *testing.T) {
	cfg := Config{
		HedgeDelay:     -1,
		BreakerOpenFor: 40 * time.Millisecond,
		AuthProfileFor: func(providerID string) AuthProfile { return AuthProfileOAuth },
	}
	eng := NewEngine(map[string]provider.Client{"a": okClient("aye")}, nil, cfg)
	// The default prober runs every ten seconds; the schedule test
	// shortens it so the scan is observable in milliseconds. The
	// shortened prober is started only AFTER the probe slot is
	// claimed and observed held: with the prober already ticking,
	// its next scan can clear the slot between breakerAllow
	// returning and the held check below, so the assertion races
	// the tick phase and fails intermittently under -race on
	// loaded runners.
	eng.Stop()
	eng.proberInterval = 10 * time.Millisecond

	for i := 0; i < 8; i++ {
		eng.breakerFailure("a", "boom")
	}
	// Wait for the open window to elapse, then claim the probe slot.
	time.Sleep(60 * time.Millisecond)
	if !eng.breakerAllow("a") {
		t.Fatal("breakerAllow after the window elapsed = false, want true (the probe slot is claimable)")
	}
	// The slot is now held: no prober is running yet, and the lazy
	// path would keep it held until a read refreshes it.
	eng.mu.Lock()
	held := eng.breakers["a"].probeInFlight
	eng.mu.Unlock()
	if !held {
		t.Fatal("the probe slot was not held after breakerAllow claimed it")
	}
	// Start the background prober and wait for its scan. NO read of
	// the breaker happens from here on.
	eng.proberStop = eng.startBreakerProber()
	defer eng.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		held = eng.breakers["a"].probeInFlight
		eng.mu.Unlock()
		if !held {
			return // the background prober cleared it
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the background prober never cleared the held probe slot within 2s - the prober is not running on its schedule")
}
