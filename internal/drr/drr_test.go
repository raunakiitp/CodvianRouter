package drr

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// drrRepoPath returns the path of a repo file relative to this package's directory.
func drrRepoPath(rel string) string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), rel)
}

// exprString renders one expression back to source text.
func exprString(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unrenderable>"
	}
	return b.String()
}

// hasDRRRoundCall reports whether funcName's body in path calls drr.Round.
func hasDRRRoundCall(t *testing.T, path, funcName string) bool {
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
	found := false
	dup := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "drr" && sel.Sel.Name == "Round" {
					found = true
				}
			}
		case *ast.Ident:
			switch x.Name {
			case "unweighted", "quantum":
				dup = true
			}
		}
		return true
	})
	if !found {
		t.Fatalf("%s: %s does not call drr.Round (consolidated implementation missing)", path, funcName)
	}
	if dup {
		t.Fatalf("%s: %s still contains the inline DRR body (unweighted/quantum declarations present); a reintroduced duplicate fails this guard", path, funcName)
	}
	return true
}

// assertDRRDelegates is the duplication detector for the DRR
// consolidation. An identical reintroduced inline DRR body makes
// identical selections, so behaviour alone cannot catch it:
// quotaShareDRR (router) and applyDRR (strategy) must structurally
// delegate to drr.Round with no inline deficit-driven selection loop,
// and no copy of the old body may survive anywhere in the module.
func assertDRRDelegates(t *testing.T) {
	hasDRRRoundCall(t, drrRepoPath("../router/cascade.go"), "quotaShareDRR")
	hasDRRRoundCall(t, drrRepoPath("../strategy/quotashare.go"), "applyDRR")

	root := guardRepoRoot(t)
	canon := filepath.Join(root, "internal", "drr", "drr.go")
	guardAssertNoForbiddenDuplicates(t, guardPattern{
		Name:    "inline DRR body",
		Idents:  []string{"unweighted", "quantum"},
		Exclude: canon,
	})
	// Inside the canonical file itself, only the canonical
	// implementation may carry the inline body; a helper copy there
	// would be a second implementation.
	f, _ := guardParse(t, canon)
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			return true
		}
		if fd.Name.Name == "Round" || fd.Name.Name == "normalizeShare" {
			return true
		}
		if guardBodyMatches(fd.Body, guardPattern{Name: "inline DRR body", Idents: []string{"unweighted", "quantum"}}) {
			t.Errorf("%s: func %s carries an inline DRR body alongside the canonical implementation", canon, fd.Name.Name)
		}
		return true
	})
	guardAssertNoDuplicateBody(t, canon, "Round")
	guardAssertNoFuncNamed(t, canon, "normalizeQuotaShare", "normalizeShare")
}

// TestDRRSingleImplementationGuard pins the single canonical DRR algorithm:
// deterministic winner order, exact long-run share ratio, return-to-zero
// invariant, unweighted even sharing, and explicit-zero disable. Any
// reintroduced duplicate inline DRR body that drr.Round is changed away from
// would diverge from these pinned behaviors. The structural assertion below
// additionally detects a reintroduced identical copy in either call site,
// which behaviour cannot (identical input, identical output).
func TestDRRSingleImplementationGuard(t *testing.T) {
	// Reference 2:1 sequence A,B,A,A,B,A with deficits returning to zero.
	state := NewState()
	ids := []string{"A", "B"}
	shares := []float64{2, 1}
	want := []int{0, 1, 0, 0, 1, 0}
	for _, w := range want {
		got := Round(ids, shares, state)[0]
		if got != w {
			t.Fatalf("round: winner = %d, want %d", got, w)
		}
	}
	// Return-to-zero invariant: after the cycle, all deficits back to 0.
	for _, id := range ids {
		if d := state[id]; math.Abs(d) > 1e-9 {
			t.Fatalf("deficit[%s] = %v, want 0 (return-to-zero invariant)", id, d)
		}
	}

	// Unweighted pool (all shares 0): long-run frequency converges to even
	// across members (DRR's actual guarantee), checked over many rounds.
	state = NewState()
	ids3 := []string{"A", "B", "C"}
	counts := map[string]int{}
	const rounds = 300
	for r := 0; r < rounds; r++ {
		winner := Round(ids3, []float64{0, 0, 0}, state)[0]
		counts[ids3[winner]]++
	}
	for _, id := range ids3 {
		got, want := counts[id], rounds/len(ids3)
		if math.Abs(float64(got)-float64(want)) > 2 {
			t.Fatalf("unweighted %s selected %d times over %d rounds, want ~%d", id, got, rounds, want)
		}
	}
	// Deficits settle back near zero (no runaway accumulation).
	for _, id := range ids3 {
		if d := state[id]; math.Abs(d) > 1 {
			t.Fatalf("unweighted deficit[%s] = %v, want ~0", id, d)
		}
	}

	// An explicit-0 member is never selected while any sibling has a
	// positive share.
	state = NewState()
	idsZ := []string{"A", "Z"}
	got := Round(idsZ, []float64{1, 0}, state)[0]
	if got != 0 {
		t.Fatalf("zero-share member selected: winner = %d, want 0", got)
	}

	assertDRRDelegates(t)
}
