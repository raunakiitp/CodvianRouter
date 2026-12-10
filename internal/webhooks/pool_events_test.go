package webhooks

import (
	"testing"
)

// TestProxyPoolEvents proves the two new events are real, subscribable,
// and fire ONLY on actual pool transitions (no repeat spam): a set-aside
// fires proxy.set_aside once, a repeat does not re-fire; an exhaustion
// fires proxy.pool.exhausted once; and both names are in KnownEvents.
func TestProxyPoolEvents(t *testing.T) {
	var got []string
	p := NewProxyPoolHealth(func(event string, payload map[string]any) {
		got = append(got, event)
	})

	// Set-aside a healthy pool -> one proxy.set_aside.
	if !p.SetAside("pool-a", "health-check-failed") {
		t.Fatal("first SetAside should report emitted")
	}
	// Repeat set-aside -> no re-fire.
	if p.SetAside("pool-a", "health-check-failed") {
		t.Fatal("repeat SetAside must not re-fire")
	}
	// Exhaust the same pool (now set aside) -> no exhaustion re-fire
	// from a non-transition, but the pool is already aside; exhausting
	// it is a transition to exhausted and should fire.
	if !p.MarkExhausted("pool-a", 0) {
		t.Fatal("exhausting an aside pool should report emitted")
	}
	// Exhaust again -> no re-fire.
	if p.MarkExhausted("pool-a", 0) {
		t.Fatal("repeat MarkExhausted must not re-fire")
	}

	// A fresh pool set aside fires its own event.
	p.SetAside("pool-b", "operator-retry")
	// A fresh pool exhausted fires its own.
	p.MarkExhausted("pool-c", 0)

	want := []string{
		ProxySetAsideEvent,      // pool-a first set-aside
		ProxyPoolExhaustedEvent, // pool-a exhausted (transition aside->exhausted)
		ProxySetAsideEvent,      // pool-b set-aside
		ProxyPoolExhaustedEvent, // pool-c exhausted
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v (events must fire only on real transitions)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}

	// Both names are in the canonical set and are distinct.
	all := KnownEvents()
	count := 0
	for _, e := range all {
		if e == ProxySetAsideEvent || e == ProxyPoolExhaustedEvent {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("KnownEvents has %d proxy-pool events, want 2", count)
	}
	if len(all) != 14 {
		t.Fatalf("KnownEvents has %d events, want 14 (12 + 2 proxy pool)", len(all))
	}

	// Restore clears state without emitting.
	before := len(got)
	p.Restore("pool-b")
	if p.State("pool-b") != "" {
		t.Fatal("restored pool should have no state")
	}
	if len(got) != before {
		t.Fatal("Restore must not emit an event")
	}
}
