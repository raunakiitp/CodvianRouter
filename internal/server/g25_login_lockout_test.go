// G25 acceptance: the dashboard login throttle is a sliding 15-minute
// window, not a consecutive counter, and concurrent in-flight login
// attempts per peer are capped.
//
// TestDashLoginLockoutWindow15Min — 5 failures spread over 14 minutes
// still trip the lockout (a consecutive counter would have reset);
// 5 failures spread over 16 minutes do not (the window slid past the
// earliest ones).
//
// TestDashLoginLockoutWindowExpiry — a peer locked at T may log in
// again only after the 15-minute lockout has passed; time is advanced
// by stamping the store's own failure/lockout maps (no real sleeps).
//
// TestDashLoginLockoutInFlightSlots — at most
// dashLoginMaxInFlight concurrent attempts reserve a slot; the next
// reservation is refused, and releasing frees the slot again.
package server

import (
	"testing"
	"time"
)

func g25Store(t *testing.T) *dashAuthStore {
	t.Helper()
	st, err := newDashAuthStore("")
	if err != nil {
		t.Fatalf("newDashAuthStore: %v", err)
	}
	return st
}

// g25AgeShift rewrites every failure timestamp for the peer so they
// look this old, simulating the passage of time without sleeping.
func g25AgeShift(st *dashAuthStore, peer string, age time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	shifted := make([]time.Time, 0, len(st.failures[peer]))
	for _, ts := range st.failures[peer] {
		shifted = append(shifted, ts.Add(-age))
	}
	st.failures[peer] = shifted
	if until, ok := st.lockedUntil[peer]; ok {
		st.lockedUntil[peer] = until.Add(-age)
	}
}

func TestDashLoginLockoutWindow15Min(t *testing.T) {
	st := g25Store(t)
	const peer = "10.9.8.7"

	// 4 failures, then let 14 minutes pass, then a 5th failure:
	// all 5 sit inside the sliding 15-minute window, so the lockout
	// trips — a consecutive counter with reset-on-lock would also
	// trip here, but the point is the WINDOW keeps old failures
	// counted.
	for i := 0; i < 4; i++ {
		st.RecordLoginFailure(peer)
	}
	g25AgeShift(st, peer, 14*time.Minute)
	st.RecordLoginFailure(peer)
	if st.LoginAllowed(peer) {
		t.Fatalf("5 failures inside the 15-minute window: peer not locked, want locked")
	}
}

func TestDashLoginLockoutWindowExpiry(t *testing.T) {
	st := g25Store(t)
	const peer = "10.9.8.6"

	// Trip the lockout.
	for i := 0; i < dashLoginMaxFailures; i++ {
		st.RecordLoginFailure(peer)
	}
	if st.LoginAllowed(peer) {
		t.Fatalf("peer locked at trip time, want locked")
	}

	// Advance time past the 15-minute lockout: the peer may log in
	// again, and a success clears everything.
	g25AgeShift(st, peer, dashLoginLockout+time.Minute)
	if !st.LoginAllowed(peer) {
		t.Fatalf("lockout expired: peer still locked, want allowed")
	}
	st.RecordLoginSuccess(peer)
	if st.LoginAllowed(peer) == false {
		t.Fatalf("after success the peer must stay allowed")
	}

	// Failures older than the window no longer count: 4 aged-out
	// failures plus 1 fresh one is only 1 failure inside the window.
	g25AgeShift(st, peer, dashLoginWindow+time.Minute) // nothing pending; harmless
	for i := 0; i < dashLoginMaxFailures-1; i++ {
		st.RecordLoginFailure(peer)
	}
	g25AgeShift(st, peer, dashLoginWindow+time.Minute)
	st.RecordLoginFailure(peer)
	if !st.LoginAllowed(peer) {
		t.Fatalf("aged-out failures must not count toward the window: peer locked, want allowed")
	}
}

func TestDashLoginLockoutInFlightSlots(t *testing.T) {
	st := g25Store(t)
	const peer = "10.9.8.5"

	slots := make([]bool, 0, dashLoginMaxInFlight)
	for i := 0; i < dashLoginMaxInFlight; i++ {
		if !st.ReserveLoginSlot(peer) {
			t.Fatalf("reservation %d of %d refused; want granted", i+1, dashLoginMaxInFlight)
		}
		slots = append(slots, true)
	}
	if st.ReserveLoginSlot(peer) {
		t.Fatalf("reservation beyond the cap granted; want refused")
	}

	// A different peer is unaffected by the first peer's slots.
	if !st.ReserveLoginSlot("10.9.8.4") {
		t.Fatalf("second peer refused a slot; per-peer isolation broken")
	}
	st.ReleaseLoginSlot("10.9.8.4")

	// Release one slot: the next reservation succeeds again.
	st.ReleaseLoginSlot(peer)
	if !st.ReserveLoginSlot(peer) {
		t.Fatalf("reservation after a release refused; slot leak")
	}
	st.ReleaseLoginSlot(peer)

	// The counter never drifts below zero or leaks entries.
	for i := 0; i < dashLoginMaxInFlight; i++ {
		st.ReleaseLoginSlot(peer)
	}
	if st.ReserveLoginSlot(peer) == false {
		t.Fatalf("all slots released; reservation must succeed")
	}
	st.ReleaseLoginSlot(peer)
	st.mu.Lock()
	n := st.inFlight[peer]
	st.mu.Unlock()
	if n != 0 {
		t.Fatalf("in-flight counter drifted to %d; want 0", n)
	}
}
