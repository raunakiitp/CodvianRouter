// G46 regression: the two gate scripts must stay wired into CI. The
// gate-scripts workflow runs scripts/verify-action-pins.sh and then
// scripts/audit-fake.sh on every pull request and push to main; this
// test fails if either reference disappears from .github/workflows/.
package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestG46GateScriptsWiredIntoWorkflows(t *testing.T) {
	root := filepath.Join("..", "..", ".github", "workflows")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("reading %s: %v", root, err)
	}
	pins, fake := 0, 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatalf("reading %s: %v", e.Name(), err)
		}
		s := string(raw)
		if strings.Contains(s, "verify-action-pins") {
			pins++
		}
		if strings.Contains(s, "audit-fake") {
			fake++
		}
	}
	if pins < 1 {
		t.Errorf("verify-action-pins.sh referenced %d times in .github/workflows/, want >= 1 (gate-scripts.yml must run it)", pins)
	}
	if fake < 1 {
		t.Errorf("audit-fake.sh referenced %d times in .github/workflows/, want >= 1 (gate-scripts.yml must run it)", fake)
	}
}
