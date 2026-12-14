package router

import (
	"strings"
	"testing"
)

// TestFamilyScopeTableOverridesNameSuffixHeuristic proves every
// per-provider table entry wins over the global name-suffix
// heuristic (FamilyOf): models of one documented family share the
// table's family scope, while the heuristic buckets each model
// under its own name. The source of each entry is recorded in the
// table itself and asserted here.
func TestFamilyScopeTableOverridesNameSuffixHeuristic(t *testing.T) {
	cases := []struct {
		provider   string
		models     []string
		family     string
		sourceHint string // the entry's recorded source must name this family
	}{
		// internal/catalog/verified.go, entry "yi" (verified from
		// 01.AI's own platform docs): "OpenAI-compatible chat for
		// the Yi family".
		{"yi", []string{"yi-lightning", "yi-large"}, "yi", "Yi family"},
		// internal/catalog/verified.go, entry "bigmodel" (verified
		// from Zhipu's own BigModel docs): "...hosting the GLM
		// family".
		{"bigmodel", []string{"glm-4", "glm-4v"}, "glm", "GLM family"},
		// internal/catalog/verified.go, entry "qwen-cloud" (verified
		// from Alibaba's own Model Studio docs): "OpenAI-compatible
		// chat/embeddings for the Qwen family".
		{"qwen-cloud", []string{"qwen-max", "qwen-plus"}, "qwen", "Qwen family"},
		// internal/catalog/verified.go, entry "maritalk" (verified
		// from Maritaca's own OpenAI-compat docs): "...for the
		// Sabia family".
		{"maritalk", []string{"sabia-3", "sabia-3-5"}, "sabia", "Sabia family"},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			var seenSource bool
			for _, e := range providerFamilyScopes {
				if e.providerID == tc.provider {
					if !strings.Contains(e.source, tc.sourceHint) {
						t.Fatalf("entry for %q carries no source hint %q: %q", tc.provider, tc.sourceHint, e.source)
					}
					if e.family != tc.family {
						t.Fatalf("entry for %q: family = %q, want %q", tc.provider, e.family, tc.family)
					}
					seenSource = true
				}
			}
			if !seenSource {
				t.Fatalf("no table entry for provider %q", tc.provider)
			}
			// All of the provider's models share the documented
			// family scope.
			for _, m := range tc.models {
				if got := familyScope(tc.provider, m); got != tc.family {
					t.Fatalf("familyScope(%q, %q) = %q, want %q", tc.provider, m, got, tc.family)
				}
			}
			// The name-suffix heuristic does not compute this:
			// it buckets sibling models under their own names,
			// so a quota-family failure on one model would not
			// lock its documented siblings — the misclassification
			// the table corrects. Unlisted providers keep the
			// heuristic unchanged.
			if len(tc.models) >= 2 && FamilyOf(tc.models[0]) == FamilyOf(tc.models[1]) {
				t.Fatalf("heuristic control: FamilyOf(%q) == FamilyOf(%q), test cannot show the misclassification", tc.models[0], tc.models[1])
			}
		})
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
