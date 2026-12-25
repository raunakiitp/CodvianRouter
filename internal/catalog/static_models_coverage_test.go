package catalog

import (
	"strings"
	"testing"
)

// wantEntries pins the static model-list coverage: how many live catalog
// entries carry a non-empty Models list. A dropped seed (a provider silently
// losing its list) fails the build instead of rotting.
const wantEntries = 310 // 308 models.dev-sourced + the lane-G62 SubQ entry (subq-savant-1.4) + voyage-ai (Lane D6/G3, official docs)

// TestStaticModelsCoverage (Lane G3) pins the static model-list coverage:
// how many live catalog entries carry a non-empty Models list, where the
// lists come from the models.dev snapshot in providers_models.go. The
// count is pinned so a dropped seed (a provider silently losing its
// list) fails the build instead of rotting. Entries with no public
// static list stay empty on purpose — the live /v1/models probe at add
// time covers them, and inventing IDs would breach the catalog's
// honesty rules (see the PR for the named remainder).
func TestStaticModelsCoverage(t *testing.T) {
	var withModels, totalModels int
	for _, p := range All() {
		if len(p.Models) == 0 {
			continue
		}
		withModels++
		totalModels += len(p.Models)
		seen := make(map[string]bool, len(p.Models))
		for _, m := range p.Models {
			if strings.TrimSpace(m) == "" {
				t.Fatalf("%q carries an empty static model ID", p.ID)
			}
			if seen[m] {
				t.Fatalf("%q carries duplicate static model %q", p.ID, m)
			}
			seen[m] = true
		}
		// StaticModels returns the same list (a copy), never a divergence.
		if got := p.StaticModels(); len(got) != len(p.Models) {
			t.Fatalf("%q StaticModels length = %d, Models length = %d", p.ID, len(got), len(p.Models))
		}
	}
	t.Logf("static model coverage: %d/%d live entries carry a list, %d model IDs total", withModels, Count(), totalModels)
	if wantEntries > 0 && withModels != wantEntries {
		t.Fatalf("entries with a static model list = %d, want %d (pin it to the tree count; a dropped seed or a new catalog entry fails this deliberately)", withModels, wantEntries)
	}
	if withModels == 0 {
		t.Fatal("no catalog entry carries a static model list — the models.dev seed is not wired")
	}
}
