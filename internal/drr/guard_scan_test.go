package drr

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// guardRepoRoot returns the module root (the directory holding go.mod),
// found by walking up from this test file.
func guardRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s", file)
		}
		dir = parent
	}
}

// guardParse parses path as a Go source file and fails the test on a
// parse error.
func guardParse(t *testing.T, path string) (*ast.File, *token.FileSet) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return f, fset
}

// guardFindFunc returns the top-level function named name in f.
func guardFindFunc(f *ast.File, name string) *ast.FuncDecl {
	var found *ast.FuncDecl
	ast.Inspect(f, func(n ast.Node) bool {
		if d, ok := n.(*ast.FuncDecl); ok && d.Name.Name == name {
			found = d
			return false
		}
		return true
	})
	return found
}

// guardBodyText renders a function body in canonical form so two
// semantically identical bodies compare equal even if the source
// formatting differs.
func guardBodyText(fset *token.FileSet, body *ast.BlockStmt) string {
	var b strings.Builder
	if err := printer.Fprint(&b, fset, body); err != nil {
		return "<unrenderable>"
	}
	return b.String()
}

// guardPattern is a duplicate-shaped function body: every ident in
// Idents and every substring of each string in Strs must occur in the
// same function body. The canonical file (Exclude) is exempt when set.
type guardPattern struct {
	Name    string
	Idents  []string
	Strs    []string
	Exclude string
}

// guardBodyMatches reports whether body contains every ident and
// string substring in p.
func guardBodyMatches(body ast.Node, p guardPattern) bool {
	idents := map[string]bool{}
	var strs []string
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			idents[x.Name] = true
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil {
					strs = append(strs, s)
				}
			}
		}
		return true
	})
	for _, id := range p.Idents {
		if !idents[id] {
			return false
		}
	}
	for _, want := range p.Strs {
		found := false
		for _, s := range strs {
			if strings.Contains(s, want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// guardAssertNoForbiddenDuplicates scans every non-test Go file in the
// module and fails if any function body outside the canonical file
// matches one of the patterns.
func guardAssertNoForbiddenDuplicates(t *testing.T, patterns ...guardPattern) {
	t.Helper()
	root := guardRepoRoot(t)
	walkErr := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, _ := guardParse(t, path)
		ast.Inspect(f, func(n ast.Node) bool {
			fd, ok := n.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				return true
			}
			for _, p := range patterns {
				if p.Exclude != "" {
					canonical, err := filepath.Abs(p.Exclude)
					if err == nil {
						if self, err := filepath.Abs(path); err == nil && self == canonical {
							continue
						}
					}
				}
				if guardBodyMatches(fd.Body, p) {
					t.Errorf("%s: func %s matches the reintroduced-duplicate pattern %q; the logic must live in the single canonical implementation",
						path, fd.Name.Name, p.Name)
				}
			}
			return true
		})
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking %s: %v", root, walkErr)
	}
}

// guardAssertNoDuplicateBody fails if any non-test Go file outside
// canonicalPath declares a function whose body is identical to the
// body of canonicalName.
func guardAssertNoDuplicateBody(t *testing.T, canonicalPath, canonicalName string) {
	t.Helper()
	root := guardRepoRoot(t)
	canonicalAbs, err := filepath.Abs(canonicalPath)
	if err != nil {
		t.Fatalf("resolving %s: %v", canonicalPath, err)
	}
	canonF, canonFset := guardParse(t, canonicalPath)
	canonFD := guardFindFunc(canonF, canonicalName)
	if canonFD == nil || canonFD.Body == nil {
		t.Fatalf("%s: func %s not found", canonicalPath, canonicalName)
	}
	canonBody := guardBodyText(canonFset, canonFD.Body)

	walkErr := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		self, err := filepath.Abs(path)
		if err != nil {
			return nil
		}
		f, fset := guardParse(t, path)
		ast.Inspect(f, func(n ast.Node) bool {
			fd, ok := n.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				return true
			}
			if self == canonicalAbs && fd.Name.Name == canonicalName {
				return true
			}
			if guardBodyText(fset, fd.Body) == canonBody {
				t.Errorf("%s: func %s has a body identical to %s.%s; that is a duplicate implementation",
					path, fd.Name.Name, canonicalPath, canonicalName)
			}
			return true
		})
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking %s: %v", root, walkErr)
	}
}

// guardAssertNoFuncNamed fails if any non-test Go file outside exclude
// declares a top-level function with one of the given names. This
// catches a reintroduced copy of a removed helper (e.g. the old
// normalizeQuotaShare / normalizeShare pair) under its old name.
func guardAssertNoFuncNamed(t *testing.T, exclude string, names ...string) {
	t.Helper()
	root := guardRepoRoot(t)
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	excludeAbs, err := filepath.Abs(exclude)
	if err != nil {
		t.Fatalf("resolving %s: %v", exclude, err)
	}
	walkErr := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		self, err := filepath.Abs(path)
		if err == nil && self == excludeAbs {
			return nil
		}
		f, _ := guardParse(t, path)
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && want[fd.Name.Name] {
				t.Errorf("%s: func %s is a reintroduced duplicate helper; it must live only in the canonical package", path, fd.Name.Name)
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking %s: %v", root, walkErr)
	}
}
