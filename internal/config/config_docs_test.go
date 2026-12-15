// Config docs drift gate.
//
// docs/config/* are generated from this package by
// scripts/gen-config-docs.go (one page per top-level Config field, one
// page per config struct type, plus an index). This test regenerates
// and byte-compares against the committed pages: any config change that
// isn't regenerated fails the test, which `go test ./...` runs on every
// CI job. Regenerate with:
//
//	go run scripts/gen-config-docs.go
package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// repoRoot resolves the repository root from this test file's location.
func repoRootConfigDocs(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// internal/config/config_docs_test.go -> three levels up is the repo root
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// snapshotDir walks dir and returns relative path -> file bytes. A
// missing dir yields an empty map.
func snapshotConfigDocsDir(t *testing.T, dir string) (map[string][]byte, error) {
	t.Helper()
	out := make(map[string][]byte)
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = data
		return nil
	})
	if os.IsNotExist(err) {
		return out, nil
	}
	return out, err
}

// TestConfigDocsGeneratedInSync fails when docs/config/* drift from the
// config code: the committed pages must equal a fresh regeneration.
// The tree is restored byte-for-byte afterwards, so the test leaves no
// side effects either way.
func TestConfigDocsGeneratedInSync(t *testing.T) {
	root := repoRootConfigDocs(t)
	dir := filepath.Join(root, "docs", "config")

	before, err := snapshotConfigDocsDir(t, dir)
	if err != nil {
		t.Fatalf("snapshot docs/config: %v", err)
	}

	cmd := exec.Command("go", "run", "scripts/gen-config-docs.go")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go run scripts/gen-config-docs.go failed: %v\n%s", err, out)
	}

	after, err := snapshotConfigDocsDir(t, dir)
	if err != nil {
		t.Fatalf("resnapshot docs/config: %v", err)
	}

	var changed []string
	for name, data := range after {
		if string(before[name]) != string(data) {
			changed = append(changed, name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			changed = append(changed, name+" (removed by regeneration)")
		}
	}

	// Restore the tree exactly as found.
	for name, data := range before {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatalf("restore %s: %v", name, err)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				t.Fatalf("remove %s: %v", name, err)
			}
		}
	}

	if len(changed) > 0 {
		sort.Strings(changed)
		t.Fatalf("docs/config is out of sync with the config code (run: go run scripts/gen-config-docs.go):\n\t%s",
			strings.Join(changed, "\n\t"))
	}
}
