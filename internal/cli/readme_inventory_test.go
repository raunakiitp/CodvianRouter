package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// README figures, pinned so the documentation cannot rot:
// "75 packages with tests (of 76 packages)" in the Testing and CI
// section. Adding a package, removing one, or stripping test files must
// update the tree count and this test together with the README.
const (
	readmePackages          = 76
	readmePackagesWithTests = 75
)

// TestReadmePackageCounts re-measures the live tree and fails if the
// README's package counts drift. A directory counts as a package when
// it holds any .go file (a test-only directory is still a package) and
// as "with tests" when it holds a _test.go file; build tags are
// included, so the figure is the same on every platform.
func TestReadmePackageCounts(t *testing.T) {
	root, err := moduleRoot(t)
	if err != nil {
		t.Fatalf("locate module root: %v", err)
	}
	packages, withTests := countGoPackages(root)
	if packages != readmePackages {
		t.Errorf("README says %d packages, tree has %d", readmePackages, packages)
	}
	if withTests != readmePackagesWithTests {
		t.Errorf("README says %d packages with tests of %d, tree has %d of %d",
			readmePackagesWithTests, readmePackages, withTests, packages)
	}
}

// moduleRoot walks up from this test file to the go.mod that holds the
// module, so the count works regardless of the package's working
// directory.
func moduleRoot(t *testing.T) (string, error) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", os.ErrNotExist
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", os.ErrNotExist
		}
		dir = parent
	}
}

// countGoPackages counts directories holding Go files and, separately,
// directories holding test files. A directory with only _test.go files
// is still a package (Go builds it as a test-only package), so "any
// .go file" — not just a non-test one — defines a package here.
func countGoPackages(root string) (packages, withTests int) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if path != root {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "testdata":
				return filepath.SkipDir
			}
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil
		}
		hasGo, hasTest := false, false
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			switch {
			case strings.HasSuffix(name, "_test.go"):
				hasTest = true
				hasGo = true
			case strings.HasSuffix(name, ".go"):
				hasGo = true
			}
		}
		if hasGo {
			packages++
		}
		if hasTest {
			withTests++
		}
		return nil
	})
	return packages, withTests
}
