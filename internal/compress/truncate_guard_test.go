package compress

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// compressGoPath returns the path of compress.go next to this test file.
func compressGoPath() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "compress.go")
}

// exprString renders one expression back to source text.
func exprString(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unrenderable>"
	}
	return b.String()
}

// assertSingleReturnDelegation asserts that funcName's body is exactly a
// single return of a call to canonical — i.e. the function delegates to
// the one shared implementation and contains no inline body of its own.
//
// This is the duplication half of the guard: an identical reintroduced
// copy produces identical output, so every behavioural assertion passes.
// Only a structural check fails on it, because the copied body makes the
// function something other than a single delegation.
func assertSingleReturnDelegation(t *testing.T, funcName, canonical string) {
	t.Helper()
	path := compressGoPath()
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
		t.Fatalf("%s: %s does not delegate to %s; body has %d statements (a reintroduced duplicate inline body fails this guard)", path, funcName, canonical, len(fd.Body.List))
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		t.Fatalf("%s: %s does not delegate to %s; body is not a single return", path, funcName, canonical)
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		t.Fatalf("%s: %s does not delegate to %s; return is not a call", path, funcName, canonical)
	}
	ident, ok := call.Fun.(*ast.Ident)
	if !ok || ident.Name != canonical {
		t.Fatalf("%s: %s does not delegate to %s; body calls %s", path, funcName, canonical, exprString(fset, call.Fun))
	}
}

// assertNoTruncateDuplicates is the duplication detector for the
// truncation consolidation. The shared body is truncateMiddleMarker;
// both entry points must be single delegations, and no function outside
// the canonical file may carry an old inline body (identified by the
// marker constant plus the head/keep split). A byte-identical copy
// produces identical output, so only these structural checks catch it.
func assertNoTruncateDuplicates(t *testing.T) {
	t.Helper()
	root := guardRepoRoot(t)
	canon := filepath.Join(root, "internal", "compress", "compress.go")
	guardAssertNoForbiddenDuplicates(t,
		guardPattern{Name: "inline truncate body (lossy marker)", Idents: []string{"truncationMarker", "head", "keep"}},
		guardPattern{Name: "inline truncate body (codex marker)", Idents: []string{"codexTruncationMarker", "head", "keep"}},
	)
	guardAssertNoDuplicateBody(t, canon, "truncateMiddleMarker")
	assertSingleReturnDelegation(t, "truncateMiddle", "truncateMiddleMarker")
	assertSingleReturnDelegation(t, "truncateCodexMiddle", "truncateMiddleMarker")
}

// TestTruncateMiddleSingleBodyGuard: truncateMiddle and truncateCodexMiddle
// must share ONE truncation body (truncateMiddleMarker), differing only in the
// marker. The behavioural assertions pin identical delegation output; the
// structural assertions below detect a reintroduced duplicate inline body,
// which behavioural assertions cannot (identical copy -> identical output).
func TestTruncateMiddleSingleBodyGuard(t *testing.T) {
	if truncationMarker == codexTruncationMarker {
		t.Fatal("truncationMarker and codexTruncationMarker must stay distinct")
	}
	cases := []struct {
		s    string
		frac float64
	}{
		{"", 0.5},
		{"short", 0.5},
		{"abcdefghij", 0.5},
		{strings.Repeat("x", 100), 0.3},
		{strings.Repeat("y", 100), 0.9},
		{"the quick brown fox jumps over the lazy dog", 0.5},
		{strings.Repeat("\n", 10), 0.5},
	}
	for _, c := range cases {
		if got, want := truncateMiddle(c.s, c.frac), truncateMiddleMarker(c.s, c.frac, truncationMarker); got != want {
			t.Fatalf("truncateMiddle(%q, %g) = %q, want shared-body %q", c.s, c.frac, got, want)
		}
		if got, want := truncateCodexMiddle(c.s, c.frac), truncateMiddleMarker(c.s, c.frac, codexTruncationMarker); got != want {
			t.Fatalf("truncateCodexMiddle(%q, %g) = %q, want shared-body %q", c.s, c.frac, got, want)
		}
		// The two entry points must NOT produce identical output (markers differ),
		// confirming they remain two distinct entry points over one body.
		if truncateMiddle(c.s, c.frac) == truncateCodexMiddle(c.s, c.frac) && c.s != "" {
			t.Fatalf("truncateMiddle and truncateCodexMiddle produced identical output for %q; markers must differ", c.s)
		}
	}
	// Duplication detection: both entry points must be a single delegation
	// to the shared body, and no old inline body may survive anywhere.
	// Restoring the old inline bodies (byte-identical behaviour) makes
	// these assertions fail.
	assertNoTruncateDuplicates(t)
}
