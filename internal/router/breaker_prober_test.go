package router

import (
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestBreakerProberEagerRecovery tests that the background prober
// flips an elapsed OPEN breaker to HALF_OPEN (probe-eligible) on schedule.
// This proves the prober ACTUALLY RUNS on a schedule, not just that the code exists.
// Fail-when-removed: if you remove eng.proberStop = eng.startBreakerProber() from NewEngine,
// this test will FAIL because the breaker won't be probe-eligible until a read occurs.
func TestBreakerProberEagerRecovery(t *testing.T) {
	// Use a short open window for testing
	cfg := Config{
		HedgeDelay:       -1,
		BreakerOpenFor:   50 * time.Millisecond,
		AuthProfileFor:   func(providerID string) AuthProfile { return AuthProfileOAuth },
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

	// Wait for the open window to elapse (50ms) plus prober interval (10ms)
	// The prober runs every 10ms, so it should flip within ~20ms after window elapses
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
		HedgeDelay:       -1,
		BreakerOpenFor:   50 * time.Millisecond,
		AuthProfileFor:   func(providerID string) AuthProfile { return AuthProfileOAuth },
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
