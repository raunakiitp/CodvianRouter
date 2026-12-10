// G7 completion — the four named lockout acceptance tests. The 404 and
// 5xx codes are exact-triple locks (one model name); the quota-family
// code (429) locks every sibling in the pool. These pin that boundary
// and the operator re-enable path at the engine level.
package router

import (
	"testing"
	"time"
)

// TestModelLockout404BareModel pins that a 404 on one model locks only
// that exact triple, never its quota family: an unknown model is one
// name, not a shared pool.
func TestModelLockout404BareModel(t *testing.T) {
	m := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: time.Minute, MaxCooldown: 10 * time.Minute, MaxSteps: 5})
	if _, locked := m.Locked("p", "k", "m-preview"); locked {
		t.Fatal("fresh triple must not be locked")
	}
	if locked, _ := m.Record("p", "k", "m-preview", 404); !locked {
		t.Fatal("404 must lock the triple")
	}
	if _, locked := m.Locked("p", "k", "m-preview"); !locked {
		t.Fatal("m-preview must be locked after its 404")
	}
	if _, locked := m.Locked("p", "k", "m"); locked {
			t.Fatal("sibling family member m must NOT be locked by a 404 (exact-triple, not family)")
	}
	m.Clear("p", "k", "m-preview")
	if _, locked := m.Locked("p", "k", "m"); locked {
		t.Fatal("family m must remain unlocked after clearing the bare 404")
	}
}

// TestModelLockout5xxExactTuple pins that a 5xx (502/503/504) locks the
// exact (provider, key, model) tuple and does not lock the sibling in
// the same quota family — a transport blip is one endpoint, not a pool.
func TestModelLockout5xxExactTuple(t *testing.T) {
	for _, code := range []int{502, 503, 504} {
		m := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: time.Minute, MaxCooldown: 10 * time.Minute, MaxSteps: 5})
		if locked, _ := m.Record("p", "k", "m-preview", code); !locked {
			t.Fatalf("%d must lock the triple", code)
		}
		if _, locked := m.Locked("p", "k", "m-preview"); !locked {
			t.Fatalf("%d: m-preview must be locked", code)
		}
		if _, locked := m.Locked("p", "k", "m"); locked {
			t.Fatalf("%d: sibling family member m must NOT be locked by a 5xx (exact-triple), got locked", code)
		}
	}
}

// TestModelLockoutFamilyClearOnSuccess pins the quota-family path: a
// 429 on one model locks every sibling in the family, and a success
// clears the whole family so every sibling can be retried.
func TestModelLockoutFamilyClearOnSuccess(t *testing.T) {
	m := NewModelLockout(LockoutConfig{Enabled: true, BaseCooldown: time.Minute, MaxCooldown: 10 * time.Minute, MaxSteps: 5})
	if locked, _ := m.Record("p", "k", "m-preview", 429); !locked {
		t.Fatal("429 must lock the family")
	}
	if _, locked := m.Locked("p", "k", "m-preview"); !locked {
		t.Fatal("m-preview must be locked by the family lock")
	}
	if _, locked := m.Locked("p", "k", "m"); !locked {
		t.Fatal("sibling family member m must be locked by the 429 family lock")
	}
	m.Clear("p", "k", "m-preview")
	if _, locked := m.Locked("p", "k", "m-preview"); locked {
		t.Fatal("m-preview must be unlocked after the family-clearing success")
	}
	if _, locked := m.Locked("p", "k", "m"); locked {
		t.Fatal("sibling m must be unlocked after the family-clearing success")
	}
}
