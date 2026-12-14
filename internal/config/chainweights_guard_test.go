package config

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/chainweights"
)

// TestChainWeightsSingleImplementationGuard: config.Validate and
// strategy.ValidateWeights must agree on every chain_weights input — they
// share the one implementation in internal/chainweights. If a divergent
// inline copy is ever reintroduced in config, the outcomes diverge and this
// test fails.
func TestChainWeightsSingleImplementationGuard(t *testing.T) {
	cases := []map[string]map[string]float64{
		nil,
		{},
		{"m": {"a/m1": 1, "b/m2": 2}},
		{"m": {"a/m1": 0, "b/m2": 1}},       // single zero among positives
		{"m": {"a/m1": 0, "b/m2": 0}},        // all-zero chain
		{"m": {"a/m1": -1}},                  // negative
		{"m": {"a/m1": 0.25, "b/m2": 0.75}},  // fractional
		{"": {"a/m1": 1}},                    // empty chain key
		{"unknown-chain": {"z/m9": 3}},       // unknown chain key allowed
		{"m": {"z/m9": 3}},                   // unknown target key allowed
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
}
