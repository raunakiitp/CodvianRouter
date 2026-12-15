package router

import (
	"strings"
	"testing"
)

// TestFamilyScopeTableOverridesNameSuffixHeuristic proves every
// per-provider table entry wins over the global name-suffix
// heuristic (FamilyOf): models of one documented family share the
// table's family scope. The source of each entry is recorded in the
// table itself and asserted here. Providers absent from the table keep
// the heuristic (see TestFamilyScopeHeuristicRetainedElsewhere).
func TestFamilyScopeTableOverridesNameSuffixHeuristic(t *testing.T) {
	cases := []struct {
		provider   string
		model      string
		family     string
		sourceHint string // the entry's recorded source must name this family
	}{
		// internal/catalog/verified.go, entry "yi" (verified from
		// 01.AI's own platform docs): "OpenAI-compatible chat for
		// the Yi family".
		{"yi", "yi-lightning", "yi", "Yi family"},
		// internal/catalog/verified.go, entry "bigmodel" (verified
		// from Zhipu's own BigModel docs): "...hosting the GLM
		// family".
		{"bigmodel", "glm-4", "glm", "GLM family"},
		// internal/catalog/verified.go, entry "maritalk" (verified
		// from Maritaca's own OpenAI-compat docs): "...for the
		// Sabia family".
		{"maritalk", "sabia-3", "sabia", "Sabia family"},
		// item C6/G7-2: evidenced typhoon row. internal/catalog/
		// verified.go entry "typhoon" (verified from OpenTyphoon's
		// own docs): "...for the Typhoon Thai-language family".
		{"typhoon", "typhoon-v1", "typhoon", "Typhoon"},
		// item C6/G7-1: qwen-cloud split by the ACTUAL model family
		// (catalog static model list entry "qwen-cloud"), not all-as-Qwen.
		{"qwen-cloud", "qwen-max", "qwen", "Qwen family"},
		{"qwen-cloud", "kimi-k3", "kimi", "Kimi"},
		{"qwen-cloud", "glm-5.2", "glm", "GLM"},
		{"qwen-cloud", "deepseek-v4-flash-0731", "deepseek", "DeepSeek"},
		{"qwen-cloud", "mindlab/macaron-v1.1-venti", "macaron", "Macaron"},
	}
	for _, tc := range cases {
		t.Run(tc.provider+"/"+tc.model, func(t *testing.T) {
			var seen bool
			for _, e := range providerFamilyScopes {
				if e.providerID != tc.provider {
					continue
				}
				if len(e.models) > 0 {
					covered := false
					for _, m := range e.models {
						if m == tc.model {
							covered = true
							break
						}
					}
					if !covered {
						continue
					}
				}
				if !strings.Contains(e.source, tc.sourceHint) {
					t.Fatalf("entry for %q model %q carries no source hint %q: %q", tc.provider, tc.model, tc.sourceHint, e.source)
				}
				if e.family != tc.family {
					t.Fatalf("entry for %q model %q: family = %q, want %q", tc.provider, tc.model, e.family, tc.family)
				}
				seen = true
			}
			if !seen {
				t.Fatalf("no table entry covers %q of %q", tc.model, tc.provider)
			}
			if got := familyScope(tc.provider, tc.model); got != tc.family {
				t.Fatalf("familyScope(%q, %q) = %q, want %q", tc.provider, tc.model, got, tc.family)
			}
		})
	}

	// Heuristic control: the name-suffix heuristic buckets kimi-k3 under
	// its own name ("kimi-k3"), not the documented Kimi family — so without
	// the table a 429 on kimi-k3 would widen to the wrong bucket. The
	// split qwen-cloud row corrects this (see the lockout probe below).
	if FamilyOf("kimi-k3") == "kimi" {
		t.Fatalf("heuristic control: FamilyOf(kimi-k3) = %q, want != %q", "kimi", "kimi")
	}

	// Unlisted providers fall back to the heuristic unchanged.
	if got := familyScope("p1", "gpt-4o-2024-11-20"); got != "gpt-4o" {
		t.Fatalf("familyScope unlisted provider = %q, want the heuristic result %q", got, "gpt-4o")
	}
}

// TestModelLockoutHonorsPerProviderFamilyTable guards the call
// sites: quota-family failures (402/403/429) on one model of a
// table-listed provider lock every sibling model of that provider
// through the family lock, not through the name-suffix heuristic.
func TestModelLockoutHonorsPerProviderFamilyTable(t *testing.T) {
	m := NewModelLockout(LockoutConfig{Enabled: true})
	const provider = "qwen-cloud"
	const key = "k1"

	// qwen-max and qwen-plus are one documented Qwen family: a
	// 429 on one must lock the other.
	if locked, _ := m.Record(provider, key, "qwen-max", 429); !locked {
		t.Fatalf("429 must lock")
	}
	if _, locked := m.Locked(provider, key, "qwen-max"); !locked {
		t.Fatalf("429 must lock the model itself")
	}
	if _, locked := m.Locked(provider, key, "qwen-plus"); !locked {
		t.Fatalf("429 on qwen-max must lock qwen-plus: one documented family, one quota bucket")
	}

	// A 404 stays exact-triple: the sibling stays dialable.
	m2 := NewModelLockout(LockoutConfig{Enabled: true})
	m2.Record(provider, key, "qwen-max", 404)
	if _, locked := m2.Locked(provider, key, "qwen-plus"); locked {
		t.Fatalf("404 must lock only the bare model, not the family")
	}

	// Re-enable clears the family lock too.
	if !m.ReEnable(provider, key, "qwen-max") {
		t.Fatalf("re-enable must report a removal")
	}
	if _, locked := m.Locked(provider, key, "qwen-plus"); locked {
		t.Fatalf("re-enable must clear the family lock")
	}

	// Control: an unlisted provider keeps the heuristic — sibling
	// models with distinct names are distinct families, and a
	// dated variant still shares its base's family.
	m3 := NewModelLockout(LockoutConfig{Enabled: true})
	m3.Record("p1", key, "gpt-4o", 429)
	if _, locked := m3.Locked("p1", key, "gpt-4o-2024-11-20"); !locked {
		t.Fatalf("control: heuristic family must still lock dated variants")
	}
	if _, locked := m3.Locked("p1", key, "claude-opus-4"); locked {
		t.Fatalf("control: heuristic keeps unrelated models unlocked")
	}
}

// TestQwenCloudLockoutSplitsByActualFamily is the C6/G7-1 guard: a
// 429 on kimi-k3 (Kimi family) locks the Kimi family but MUST NOT lock
// qwen-max (Qwen family) — the misclassification the split row fixes.
func TestQwenCloudLockoutSplitsByActualFamily(t *testing.T) {
	m := NewModelLockout(LockoutConfig{Enabled: true})
	const provider = "qwen-cloud"
	const key = "k1"

	if locked, _ := m.Record(provider, key, "kimi-k3", 429); !locked {
		t.Fatalf("429 must lock")
	}
	if _, locked := m.Locked(provider, key, "kimi-k3.1-pro"); !locked {
		t.Fatalf("429 on kimi-k3 must lock kimi-k3.1-pro: one Kimi family, one quota bucket")
	}
	if _, locked := m.Locked(provider, key, "qwen-max"); locked {
		t.Fatalf("kimi-k3 429 must NOT lock qwen-max: different families, different quota buckets")
	}

	// qwen-max still locks qwen-plus (one documented Qwen family).
	m2 := NewModelLockout(LockoutConfig{Enabled: true})
	m2.Record(provider, key, "qwen-max", 429)
	if _, locked := m2.Locked(provider, key, "qwen-plus"); !locked {
		t.Fatalf("429 on qwen-max must lock qwen-plus")
	}
}

// TestTyphoonFamilyRow is the C6/G7-2 guard: the evidenced typhoon row
// scopes typhoon models to the Typhoon family.
func TestTyphoonFamilyRow(t *testing.T) {
	if got := familyScope("typhoon", "typhoon-v1"); got != "typhoon" {
		t.Fatalf("familyScope(typhoon, typhoon-v1) = %q, want %q", got, "typhoon")
	}
	m := NewModelLockout(LockoutConfig{Enabled: true})
	const provider = "typhoon"
	const key = "k1"
	if locked, _ := m.Record(provider, key, "typhoon-v1", 429); !locked {
		t.Fatalf("429 must lock")
	}
	if _, locked := m.Locked(provider, key, "typhoon-v2"); !locked {
		t.Fatalf("429 on typhoon-v1 must lock typhoon-v2: one Typhoon family")
	}
}

// TestFamilyScopeHeuristicRetainedElsewhere is the C6/G7-3 honesty
// test: only evidenced providers (catalog family data) have table rows;
// every other provider keeps the name-suffix heuristic. No invented
// families.
func TestFamilyScopeHeuristicRetainedElsewhere(t *testing.T) {
	unlisted := []string{"p1", "openai", "anthropic", "deepseek"}
	for _, p := range unlisted {
		if got := familyScope(p, "gpt-4o-2024-11-20"); got != "gpt-4o" {
			t.Fatalf("familyScope(%q, gpt-4o-2024-11-20) = %q, want heuristic result %q (heuristic retained)", p, got, "gpt-4o")
		}
	}
}
