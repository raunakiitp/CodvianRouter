package growth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// readmeFigureLine is the "Testing and CI" bullet that publishes the
// tree's test surface. It is parsed (not trusted) and compared with a
// fresh measurement, so a stale number fails CI instead of rotting.
var readmeFigureLine = regexp.MustCompile(
	`\*\*([\d,]+) packages with tests\*\* \(of \*\*([\d,]+)\*\* packages\),\s*\*\*([\d,]+) test functions\*\* \(([\d,]+) standard-signature.*?\+ ([\d]+) ` + "`TestMain`",
)

// TestReadmeFigurePin re-measures the tree and fails if README.md's
// "Testing and CI" figure disagrees:
//   - packages with tests (directories carrying at least one _test.go)
//     and total packages (go list ./...),
//   - standard-signature func TestX(t *testing.T) functions,
//   - the TestMain test-driver count.
//
// The measurement is the same one the README describes: every Go
// package in the module, counted from source, not from a stored
// expectation. Changing the number without the tree (or vice versa)
// fails here.
func TestReadmeFigurePin(t *testing.T) {
	readme := readmePath(t)
	raw, err := os.ReadFile(readme)
	if err != nil {
		t.Fatalf("read README: %v", err)
	}
	m := readmeFigureLine.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("README testing/CI figure not found or unparsable in %s", readme)
	}
	claimedPkgs, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("parse claimed packages-with-tests: %v", err)
	}
	claimedTotal, err := strconv.Atoi(m[2])
	if err != nil {
		t.Fatalf("parse claimed total packages: %v", err)
	}
	claimedTests, err := strconv.Atoi(strings.ReplaceAll(m[3], ",", ""))
	if err != nil {
		t.Fatalf("parse claimed test functions: %v", err)
	}
	claimedStandard, err := strconv.Atoi(strings.ReplaceAll(m[4], ",", ""))
	if err != nil {
		t.Fatalf("parse claimed standard-signature count: %v", err)
	}
	claimedMains, err := strconv.Atoi(m[5])
	if err != nil {
		t.Fatalf("parse claimed TestMain count: %v", err)
	}
	if claimedStandard != claimedTests {
		t.Fatalf("README figure is inconsistent: %s test functions but %s standard-signature", m[3], m[4])
	}

	dirs := moduleDirs(t)
	actualTotal := len(dirs)
	actualWithTests := 0
	var actualTests, actualMains int
	for _, dir := range dirs {
		hasTest := false
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read package dir %s: %v", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			if strings.HasSuffix(e.Name(), "_test.go") {
				hasTest = true
			}
			f := parseGoFile(t, filepath.Join(dir, e.Name()))
			ast.Inspect(f, func(n ast.Node) bool {
				fd, ok := n.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					return true
				}
				switch {
				case isTestMain(fd):
					actualMains++
				case isStandardTest(fd):
					actualTests++
				}
				return true
			})
		}
		if hasTest {
			actualWithTests++
		}
	}

	if claimedPkgs != actualWithTests {
		t.Errorf("README says %d packages with tests, tree has %d", claimedPkgs, actualWithTests)
	}
	if claimedTotal != actualTotal {
		t.Errorf("README says %d total packages, go list ./... has %d", claimedTotal, actualTotal)
	}
	if claimedTests != actualTests {
		t.Errorf("README says %d test functions, tree has %d standard-signature func TestX(t *testing.T)", claimedTests, actualTests)
	}
	if claimedMains != actualMains {
		t.Errorf("README says %d TestMain drivers, tree has %d", claimedMains, actualMains)
	}
}

// readmePath returns the repository-root README.md from this package's
// directory (internal/growth -> ../../README.md).
func readmePath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "README.md")
}

// moduleDirs returns the directory of every package in go list ./...,
// deduplicated. GOTOOLCHAIN=local keeps the test from downloading a
// toolchain in environments that pin one.
func moduleDirs(t *testing.T) []string {
	t.Helper()
	cmd := exec.Command("go", "list", "-buildvcs=false", "-f", "{{.Dir}}", "./...")
	cmd.Dir = filepath.Dir(readmePath(t))
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Fatalf("go list ./... failed: %v\n%s", err, ee.Stderr)
		}
		t.Fatalf("go list ./...: %v", err)
	}
	seen := map[string]bool{}
	var dirs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		dirs = append(dirs, line)
	}
	return dirs
}

// parseGoFile parses one Go file and fails the test on error.
func parseGoFile(t *testing.T, path string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return f
}

// isStandardTest reports whether fd is a standard-signature
// func TestX(t *testing.T) with no results — the shape the README
// counts. TestMain (m *testing.M) is separate.
func isStandardTest(fd *ast.FuncDecl) bool {
	if fd.Name == nil || !strings.HasPrefix(fd.Name.Name, "Test") {
		return false
	}
	if fd.Type.Results != nil && len(fd.Type.Results.List) != 0 {
		return false
	}
	fs := fd.Type.Params.List
	if len(fs) != 1 || len(fs[0].Names) != 1 || fs[0].Names[0].Name != "t" {
		return false
	}
	return isStarIdent(fs[0].Type, "testing", "T")
}

// isTestMain reports whether fd is func TestMain(m *testing.M).
func isTestMain(fd *ast.FuncDecl) bool {
	if fd.Name == nil || fd.Name.Name != "TestMain" {
		return false
	}
	if fd.Type.Results != nil && len(fd.Type.Results.List) != 0 {
		return false
	}
	fs := fd.Type.Params.List
	if len(fs) != 1 || len(fs[0].Names) != 1 || fs[0].Names[0].Name != "m" {
		return false
	}
	return isStarIdent(fs[0].Type, "testing", "M")
}

// isStarIdent reports whether e is *pkg.Name.
func isStarIdent(e ast.Expr, pkg, name string) bool {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	return ok && pkgIdent.Name == pkg && sel.Sel.Name == name
}
