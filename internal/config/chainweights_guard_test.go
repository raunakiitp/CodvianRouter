package config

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

	"github.com/raunakiitp/codvian-router/internal/chainweights"
)

// configGoPath returns the path of config.go next to this test file.
func configGoPath() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "config.go")
}

// findFunc returns the top-level FuncDecl named name in the parsed file.
func findFunc(f *ast.File, name string) *ast.FuncDecl {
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

// exprString renders one expression back to source text.
func exprString(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unrenderable>"
	}
	return b.String()
}

// assertSingleReturnCallTo asserts that funcName's body in path is exactly
// a single return of a call whose rendered callee is wantFun (e.g.
// "truncateMiddleMarker" or "chainweights.ValidateWeights").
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
	fd := findFunc(f, funcName)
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

// assertChainWeightsDelegated is the duplication detector for the
// chain_weights consolidation. An identical reintroduced inline copy
// agrees with chainweights.ValidateWeights on every input, so behaviour
// alone cannot catch it: config.Validate must structurally delegate to
// chainweights.ValidateWeights (no `allZero`-based inline body), and
// strategy.ValidateWeights must remain a one-line delegate.
func assertChainWeightsDelegated(t *testing.T) {
	t.Helper()
	cfgPath := configGoPath()
	src, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading %s: %v", cfgPath, err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, cfgPath, src, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", cfgPath, err)
	}
	validate := findFunc(f, "Validate")
	if validate == nil || validate.Body == nil {
		t.Fatalf("%s: Config.Validate not found", cfgPath)
	}
	delegates := false
	duplicated := false
	ast.Inspect(validate.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "chainweights" && sel.Sel.Name == "ValidateWeights" {
					delegates = true
				}
			}
		case *ast.Ident:
			if x.Name == "allZero" {
				duplicated = true
			}
		}
		return true
	})
	if !delegates {
		t.Fatalf("%s: Config.Validate does not delegate chain_weights validation to chainweights.ValidateWeights", cfgPath)
	}
	if duplicated {
		t.Fatalf("%s: Config.Validate still contains an inline chain_weights validation copy (allZero)", cfgPath)
	}

	// Strategy side: one-line delegate to the canonical implementation.
	_, curFile, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	stratPath := filepath.Join(filepath.Dir(curFile), "..", "strategy", "chainweights.go")
	assertSingleReturnCallTo(t, stratPath, "ValidateWeights", "chainweights.ValidateWeights")
}

// TestChainWeightsSingleImplementationGuard: config.Validate and
// strategy.ValidateWeights must agree on every chain_weights input — they
// share the one implementation in internal/chainweights. If a divergent
// inline copy is ever reintroduced in config, the outcomes diverge and this
// test fails. The structural assertion below additionally detects a
// reintroduced identical copy, which behaviour cannot (identical input,
// identical output).
func TestChainWeightsSingleImplementationGuard(t *testing.T) {
	cases := []map[string]map[string]float64{
		nil,
		{},
		{"m": {"a/m1": 1, "b/m2": 2}},
		{"m": {"a/m1": 0, "b/m2": 1}},       // single zero among positives
		{"m": {"a/m1": 0, "b/m2": 0}},       // all-zero chain
		{"m": {"a/m1": -1}},                 // negative
		{"m": {"a/m1": 0.25, "b/m2": 0.75}}, // fractional
		{"": {"a/m1": 1}},                   // empty chain key
		{"unknown-chain": {"z/m9": 3}},      // unknown chain key allowed
		{"m": {"z/m9": 3}},                  // unknown target key allowed
	}
	for _, weights := range cases {
		wantErr := chainweights.ValidateWeights(weights) != nil
		c := DefaultConfig(t.TempDir())
		c.Routing = &RoutingConfig{}
		if weights != nil {
			c.Routing.ChainWeights = weights
		}
		err := c.Validate()
		gotErr := err != nil
		if gotErr != wantErr {
			t.Fatalf("chain_weights %v: config.Validate error=%v, want error=%v (matching chainweights.ValidateWeights)", weights, err, wantErr)
		}
	}
	assertChainWeightsDelegated(t)
}
