package strategy

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cache"
)

// cacheAffinityGoPath returns the path of cache_affinity.go next to this test file.
func cacheAffinityGoPath() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "cache_affinity.go")
}

// exprString renders one expression back to source text.
func exprString(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unrenderable>"
	}
	return b.String()
}

// assertSingleReturnCallTo asserts that funcName's body in path is exactly
// a single return of a call whose rendered callee is wantFun.
func assertSingleReturnCallTo(t *testing.T, path, funcName, wantFun string) {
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
	var fd *ast.FuncDecl
	ast.Inspect(f, func(n ast.Node) bool {
		if d, ok := n.(*ast.FuncDecl); ok && d.Name.Name == funcName {
			fd = d
			return false
		}
		return true
	})
	if fd == nil || fd.Body == nil {
		t.Fatalf("%s: func %s not found or has no body", path, funcName)
	}
	if len(fd.Body.List) != 1 {
		t.Fatalf("%s: %s is not a single delegation; body has %d statements", path, funcName, len(fd.Body.List))
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		t.Fatalf("%s: %s body is not a single return", path, funcName)
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		t.Fatalf("%s: %s return is not a call", path, funcName)
	}
	if got := exprString(fset, call.Fun); got != wantFun {
		t.Fatalf("%s: %s calls %s, want a single call to %s", path, funcName, got, wantFun)
	}
}

// assertNoDecl asserts that no top-level declaration declares name (a func
// or a package-level variable).
func assertNoDecl(t *testing.T, path string, names ...string) {
	t.Helper()
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	for _, d := range f.Decls {
		switch decl := d.(type) {
		case *ast.FuncDecl:
			if want[decl.Name.Name] {
				t.Fatalf("%s: duplicate implementation present: func %s still declared", path, decl.Name.Name)
			}
		case *ast.GenDecl:
			if decl.Tok != token.VAR {
				continue
			}
			for _, spec := range decl.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, n := range vs.Names {
					if want[n.Name] {
						t.Fatalf("%s: duplicate implementation present: var %s still declared", path, n.Name)
					}
				}
			}
		}
	}
}

// assertCacheAffinityDelegates is the duplication detector for the
// prompt-cache marker consolidation. An identical reintroduced mirror in
// strategy agrees with cache.SupportsPromptCacheMarker on every input, so
// behaviour alone cannot catch it: the local copy (promptCacheMarkerProviders
// / normalizeCacheProvider) must be gone and SupportsPromptCacheMarker must
// delegate to cache.
func assertCacheAffinityDelegates(t *testing.T) {
	t.Helper()
	path := cacheAffinityGoPath()
	assertNoDecl(t, path, "normalizeCacheProvider", "promptCacheMarkerProviders")
	assertSingleReturnCallTo(t, path, "SupportsPromptCacheMarker", "cache.SupportsPromptCacheMarker")

	// A copy reintroduced under a new name still carries the old
	// pair of helpers, and a copied map still carries the provider
	// keys; both are repo-wide failures, not just strategy-local ones.
	root := guardRepoRoot(t)
	guardAssertNoForbiddenDuplicates(t, guardPattern{
		Name:    "inline prompt-cache marker lookup",
		Idents:  []string{"promptCacheMarkerProviders", "normalizeCacheProvider"},
		Exclude: filepath.Join(root, "internal", "cache", "cache.go"),
	})
	guardAssertNoMarkerMapCopyInDir(t, filepath.Join(root, "internal", "strategy"),
		[]string{"anthropic", "claude"}, path)
	guardAssertNoDuplicateBody(t, filepath.Join(root, "internal", "cache", "cache.go"), "SupportsPromptCacheMarker")
}

// TestCacheAffinityMarkerSingleImplementationGuard: strategy's
// SupportsPromptCacheMarker must agree with the canonical
// cache.SupportsPromptCacheMarker on every provider input — there is one
// marker implementation (in internal/cache). If a divergent mirror is ever
// reintroduced in strategy, the outcomes diverge and this test fails.
// The structural assertion below additionally detects a reintroduced
// identical copy, which behaviour cannot (identical input, identical output).
func TestCacheAffinityMarkerSingleImplementationGuard(t *testing.T) {
	providers := []string{
		"anthropic", "claude", "openai", "gemini", "bedrock", "vertex", "cohere",
		"openrouter", "fireworks", "together", "groq", "xai",
		"Anthropic", "ANTHROPIC", " Anthropic ", "anthropic\t", "claude\n",
		"anthropic\r", "claude\r\n", " Anthropic\t\n\r ",
	}
	for _, p := range providers {
		want := cache.SupportsPromptCacheMarker(p)
		got := SupportsPromptCacheMarker(p)
		if got != want {
			t.Fatalf("SupportsPromptCacheMarker(%q) = %v, want %v (matching cache.SupportsPromptCacheMarker)", p, got, want)
		}
	}
	assertCacheAffinityDelegates(t)
}
