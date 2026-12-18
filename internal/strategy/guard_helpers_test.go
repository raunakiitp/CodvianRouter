package strategy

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
// found by walking up from this test file. The duplication scans cover
// the whole module so a copy reintroduced in any package is visible.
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

// guardExprString renders an expression back to source form.
func guardExprString(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unrenderable>"
	}
	return b.String()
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
// Idents and every substring of each string in Strants must occur in
// the same function body. The canonical file (Exclude) is exempt so
// the canonical implementation itself never trips the check.
type guardPattern struct {
	Name    string
	Idents  []string
	Strs    []string
	Exclude string // absolute path of the canonical file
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
// matches one of the patterns. This is what turns "the duplicate is
// behaviourally indistinguishable" into a hard failure: an inline copy
// reintroduced at a call site (or as a new helper) carries the same
// identifiers/strings as the removed body and is caught even though it
// produces identical output.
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
// body of canonicalName. This catches a byte-identical copy added as a
// new helper, not just a copy pasted into the call site.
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

// guardAssertNoMarkerMapCopyInDir fails if any non-test Go file in dir
// (except exclude) declares a package-level variable whose value is a
// composite literal containing all of wants. This catches a copied
// prompt-cache marker map reintroduced under a new name, which the
// declaration-name check alone would miss.
func guardAssertNoMarkerMapCopyInDir(t *testing.T, dir string, wants []string, exclude string) {
	t.Helper()
	excludeAbs, err := filepath.Abs(exclude)
	if err != nil {
		t.Fatalf("resolving %s: %v", exclude, err)
	}
	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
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
		ast.Inspect(f, func(n ast.Node) bool {
			gen, ok := n.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				return true
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, value := range vs.Values {
					var strs []string
					ast.Inspect(value, func(node ast.Node) bool {
						if lit, ok := node.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if s, err := strconv.Unquote(lit.Value); err == nil {
								strs = append(strs, s)
							}
						}
						return true
					})
					all := true
					for _, want := range wants {
						found := false
						for _, s := range strs {
							if strings.Contains(s, want) {
								found = true
								break
							}
						}
						if !found {
							all = false
							break
						}
					}
					if all {
						t.Errorf("%s: package-level variable %s is a copy of the marker map (%v); the marker set must live only in internal/cache",
							path, vs.Names[0].Name, wants)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", dir, err)
	}
}

// guardAssertSingleDelegation asserts that funcName's body in path is
// exactly a single return of a call to wantCallee. Any inline body
// (including an identical copy of the canonical implementation) makes
// the body something other than a delegation and fails.
func guardAssertSingleDelegation(t *testing.T, path, funcName, wantCallee string) {
	t.Helper()
	f, fset := guardParse(t, path)
	fd := guardFindFunc(f, funcName)
	if fd == nil || fd.Body == nil {
		t.Fatalf("%s: func %s not found or has no body", path, funcName)
	}
	if len(fd.Body.List) != 1 {
		t.Fatalf("%s: %s is not a single delegation; body has %d statements (a reintroduced inline copy fails this guard)",
			path, funcName, len(fd.Body.List))
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		t.Fatalf("%s: %s body is not a single return", path, funcName)
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		t.Fatalf("%s: %s return is not a call", path, funcName)
	}
	if got := guardExprString(fset, call.Fun); got != wantCallee {
		t.Fatalf("%s: %s calls %s, want a single call to %s", path, funcName, got, wantCallee)
	}
}

// guardAssertAdapterCalls fails unless funcName's body calls wantCallee
// and contains none of the forbidden string literals (the markers of
// an inlined renderer/copy). Adapters are allowed multiple statements
// (they map types), unlike the pure delegates checked above.
func guardAssertAdapterCalls(t *testing.T, path, funcName, wantCallee string, forbiddenStrs ...string) {
	t.Helper()
	f, fset := guardParse(t, path)
	fd := guardFindFunc(f, funcName)
	if fd == nil || fd.Body == nil {
		t.Fatalf("%s: func %s not found or has no body", path, funcName)
	}
	calls := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if got := guardExprString(fset, call.Fun); got == wantCallee {
			calls = true
		}
		return true
	})
	if !calls {
		t.Fatalf("%s: %s does not call %s (a reintroduced inline copy fails this guard)", path, funcName, wantCallee)
	}
	var strs []string
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				strs = append(strs, s)
			}
		}
		return true
	})
	for _, need := range forbiddenStrs {
		for _, s := range strs {
			if strings.Contains(s, need) {
				t.Fatalf("%s: %s contains an inlined marker %q; it must delegate to %s instead", path, funcName, need, wantCallee)
			}
		}
	}
}
