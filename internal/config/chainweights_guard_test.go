package config

import (
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/chainweights"
)

// assertChainWeightsDelegated is the duplication detector for the
// chain_weights consolidation. An identical reintroduced inline copy
// agrees with chainweights.ValidateWeights on every input, so behaviour
// alone cannot catch it: config.Validate must structurally delegate to
// chainweights.ValidateWeights, no copy of the old inline block may
// survive anywhere in the module (it carried allZero and the
// chain_weights error texts), and strategy.ValidateWeights must remain
// a one-line delegate.
func assertChainWeightsDelegated(t *testing.T) {
	t.Helper()
	root := guardRepoRoot(t)
	cfgPath := filepath.Join(root, "internal", "config", "config.go")
	f, _ := guardParse(t, cfgPath)
	validate := guardFindFunc(f, "Validate")
	if validate == nil || validate.Body == nil {
		t.Fatalf("%s: Config.Validate not found", cfgPath)
	}
	delegates := false
	ast.Inspect(validate.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "chainweights" && sel.Sel.Name == "ValidateWeights" {
					delegates = true
				}
			}
		}
		return true
	})
	if !delegates {
		t.Fatalf("%s: Config.Validate does not delegate chain_weights validation to chainweights.ValidateWeights", cfgPath)
	}

	// The old inline block (and any byte-identical copy of it) is
	// identifiable by its allZero flag and its error texts; a copy
	// under new names still carries the texts. Neither may exist
	// outside the single implementation.
	canon := filepath.Join(root, "internal", "chainweights", "chainweights.go")
	guardAssertNoForbiddenDuplicates(t,
		guardPattern{
			Name:    "inline chain_weights validation (allZero block)",
			Idents:  []string{"allZero"},
			Strs:    []string{"chain_weights has an empty chain key", "has all-zero weights"},
			Exclude: canon,
		},
		guardPattern{
			Name:    "inline chain_weights validation (error texts)",
			Strs:    []string{"chain_weights has an empty chain key", "has all-zero weights"},
			Exclude: canon,
		},
		guardPattern{
			Name:    "config-prefixed chain_weights error",
			Strs:    []string{"config: routing.chain_weights"},
			Exclude: canon,
		},
	)
	guardAssertNoDuplicateBody(t, canon, "ValidateWeights")

	// Strategy side: one-line delegate to the canonical implementation.
	stratPath := filepath.Join(root, "internal", "strategy", "chainweights.go")
	guardAssertSingleDelegation(t, stratPath, "ValidateWeights", "chainweights.ValidateWeights")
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
