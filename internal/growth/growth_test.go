package growth

import (
	"os"
	"testing"
)

// TestGrowthTableMatchesCatalog regenerates the newest growth row from
// the live tree and fails if the README's latest row disagrees.
//
// The check is a re-measurement, not a stored expectation: it counts the
// providers and models in the live catalog registry, the strategies in
// internal/strategy, and the route entries in internal/server/guard.go,
// then compares them with the last row of README's growth table. A row
// that drifts from the live tree (or a growth section that was removed)
// fails here, so the published table cannot rot.
func TestGrowthTableMatchesCatalog(t *testing.T) {
	raw, err := os.ReadFile(ReadmePath())
	if err != nil {
		t.Fatalf("read README: %v", err)
	}
	rows, err := ParseTable(string(raw))
	if err != nil {
		t.Fatalf("README growth table: %v", err)
	}
	latest := rows[len(rows)-1]

	live, err := LiveRow(latest.Label)
	if err != nil {
		t.Fatalf("measure live tree: %v", err)
	}

	if latest.Providers != live.Providers {
		t.Errorf("growth table row %q says %d providers, live catalog has %d", latest.Label, latest.Providers, live.Providers)
	}
	if latest.ModelsCell() != live.ModelsCell() {
		t.Errorf("growth table row %q says %s models, live catalog has %s", latest.Label, latest.ModelsCell(), live.ModelsCell())
	}
	if latest.Strategies != live.Strategies {
		t.Errorf("growth table row %q says %d strategies, live tree has %d", latest.Label, latest.Strategies, live.Strategies)
	}
	if latest.Routes != live.Routes {
		t.Errorf("growth table row %q says %d routes, live guard route table has %d", latest.Label, latest.Routes, live.Routes)
	}
}
