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

// TestConfigDocsCensusCoversExtensionBackedTypes guards the census
// blind spot that let the extension-backed key_groups records go
// undocumented: KeyGroup and GroupModelRule are reachable only through
// Config.Extensions (typed accessors KeyGroups/SetKeyGroups), not
// through a Config field, so a field-only reachability walk never sees
// them. The generated reference must carry their pages, the index must
// name the key_groups key, and the KeyGroup page must document its
// storage. Removing the generator's extension discovery (or the
// pages) fails this test even though regeneration would still match.
func TestConfigDocsCensusCoversExtensionBackedTypes(t *testing.T) {
	root := repoRootConfigDocs(t)
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(data)
	}

	index := read("docs/config/index.md")
	for _, want := range []string{"`key_groups`", "types/KeyGroup.md", "types/GroupModelRule.md"} {
		if !strings.Contains(index, want) {
			t.Errorf("docs/config/index.md does not contain %q; the extension-backed key_groups records must be documented", want)
		}
	}

	keyGroup := read("docs/config/types/KeyGroup.md")
	for _, want := range []string{"`id`", "`name`", "`rules`", "key_groups", "Config.KeyGroups()"} {
		if !strings.Contains(keyGroup, want) {
			t.Errorf("docs/config/types/KeyGroup.md does not contain %q", want)
		}
	}

	rule := read("docs/config/types/GroupModelRule.md")
	for _, want := range []string{"`effect`", "`pattern`", "`provider`"} {
		if !strings.Contains(rule, want) {
			t.Errorf("docs/config/types/GroupModelRule.md does not contain %q", want)
		}
	}
}

// TestConfigDocsProverPasses runs the config-reference prover
// (scripts/check-config-docs.go): code-derived census, field pages,
// links and runtime defaults. The same prover runs in CI's
// docs-sync-gate job; this shipped guard makes a prover failure a
// test failure everywhere go test runs, not only in that one job.
func TestConfigDocsProverPasses(t *testing.T) {
	root := repoRootConfigDocs(t)
	cmd := exec.Command("go", "run", "scripts/check-config-docs.go")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go run scripts/check-config-docs.go failed: %v\n%s", err, out)
	}
}

// TestConfigDocsInboundLink guards discoverability: the generated
// configuration reference must be linked from the README's
// Configuration section, so a reader can find it without knowing the
// path. Removing the link fails this test.
func TestConfigDocsInboundLink(t *testing.T) {
	root := repoRootConfigDocs(t)
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	if !strings.Contains(string(data), "](docs/config/index.md)") {
		t.Fatal("README.md does not link to docs/config/index.md; the generated configuration reference must be discoverable from the README")
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "config", "index.md")); err != nil {
		t.Fatalf("README.md links to docs/config/index.md but the target does not exist: %v", err)
	}
}
