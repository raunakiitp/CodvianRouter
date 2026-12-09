// G7 acceptance: the model lockout scopes by status to the QUOTA
// FAMILY. A 402/403/429 on one model locks every model sharing its
// quota family; a 404 locks only the bare model; a 502/503/504 locks
// only the exact triple; 500 never locks. The engine consults the
// family lock, and the operator's re-enable clears both scopes.
package router

import (
	"testing"
	"time"
)

func g7Lockout() *ModelLockout {
	return NewModelLockout(LockoutConfig{Enabled: true})
}

func TestFamilyOfStripsDatedVariants(t *testing.T) {
	cases := map[string]string{
		"gpt-4o":                  "gpt-4o",
		"gpt-4o-2024-11-20":       "gpt-4o",
		"gpt-4o-20241120":         "gpt-4o",
		"gemini-2.5-flash":        "gemini-2.5-flash",
		"gemini-2.5-flash-latest": "gemini-2.5-flash",
		"claude-opus-4-preview":   "claude-opus-4",
		"qwen3-235b-beta":         "qwen3-235b",
		"deepseek-chat":           "deepseek-chat",
	}
	for in, want := range cases {
		if got := FamilyOf(in); got != want {
			t.Fatalf("FamilyOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModelLockoutFamilyScope(t *testing.T) {
	m := g7Lockout()
	const provider = "p1"
	const key = "k1"

	// 429 on gpt-4o locks its sibling gpt-4o-2024-11-20 (same
	// family) and vice versa.
	if locked, _ := m.Record(provider, key, "gpt-4o", 429); !locked {
		t.Fatalf("429 must lock")
	}
	if _, locked := m.Locked(provider, key, "gpt-4o-2024-11-20"); !locked {
		t.Fatalf("429 on gpt-4o must lock the sibling in the same quota family")
	}

	// 404 locks only the bare model: the sibling stays dialable.
	m2 := g7Lockout()
	m2.Record(provider, key, "gpt-4o", 404)
	if _, locked := m2.Locked(provider, key, "gpt-4o-2024-11-20"); locked {
		t.Fatalf("404 must lock only the bare model, not the family")
	}

	// 502/503/504 lock only the exact triple.
	m3 := g7Lockout()
	m3.Record(provider, key, "gpt-4o", 502)
	if _, locked := m3.Locked(provider, key, "gpt-4o-2024-11-20"); locked {
		t.Fatalf("502 must lock only the exact triple")
	}

	// 500 stays out entirely.
	m4 := g7Lockout()
	if locked, _ := m4.Record(provider, key, "gpt-4o", 500); locked {
		t.Fatalf("500 must never lock")
	}

	// 402 and 403 are quota-family statuses too.
	for _, status := range []int{402, 403} {
		m5 := g7Lockout()
		m5.Record(provider, key, "gpt-4o", status)
		if _, locked := m5.Locked(provider, key, "gpt-4o-2024-11-20"); !locked {
			t.Fatalf("%d must lock the whole quota family", status)
		}
	}

	// A family lock and a sibling family are independent: gemini
	// stays dialable while gpt is locked.
	if _, locked := m.Locked(provider, key, "gemini-2.5-flash"); locked {
		t.Fatalf("a different quota family must stay unlocked")
	}

	// A different key is a different quota pool: not locked.
	if _, locked := m.Locked(provider, "k2", "gpt-4o-2024-11-20"); locked {
		t.Fatalf("a different key is a different quota pool; must stay unlocked")
	}
}

func TestModelLockoutReEnable(t *testing.T) {
	m := g7Lockout()
	const provider = "p1"
	const key = "k1"

	m.Record(provider, key, "gpt-4o", 429)
	if _, locked := m.Locked(provider, key, "gpt-4o-2024-11-20"); !locked {
		t.Fatalf("family lock expected before re-enable")
	}
	if !m.ReEnable(provider, key, "gpt-4o") {
		t.Fatalf("re-enable must report a removal")
	}
	if _, locked := m.Locked(provider, key, "gpt-4o"); locked {
		t.Fatalf("re-enable must clear the triple lock")
	}
	if _, locked := m.Locked(provider, key, "gpt-4o-2024-11-20"); locked {
		t.Fatalf("re-enable must clear the family lock too")
	}
	if m.ReEnable(provider, key, "gpt-4o") {
		t.Fatalf("re-enable with nothing locked must report false")
	}

	// A success on the model also clears the family (Clear).
	m.Record(provider, key, "gpt-4o", 429)
	m.Clear(provider, key, "gpt-4o-2024-11-20")
	if _, locked := m.Locked(provider, key, "gpt-4o"); locked {
		t.Fatalf("a success on any family member must clear the family lock")
	}
}

func TestModelLockoutLocksIncludesFamilyRows(t *testing.T) {
	m := g7Lockout()
	m.Record("p1", "k1", "gpt-4o", 429)
	locks := m.Locks()
	found := false
	for _, l := range locks {
		if l.Model == FamilyOf("gpt-4o") && l.ProviderID == "p1" && l.KeyID == "k1" {
			found = true
			if l.Failures < 1 {
				t.Fatalf("family lock row must carry the failure count")
			}
			if (time.Time{}).Equal(l.Until) {
				t.Fatalf("family lock row must carry its until")
			}
		}
	}
	if !found {
		t.Fatalf("Locks() must include the quota-family row")
	}
}
