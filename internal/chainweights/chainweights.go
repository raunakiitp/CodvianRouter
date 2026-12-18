// Package chainweights holds the single canonical implementation of the
// operator-configured per-target weight validation for the "weighted"
// strategy (routing.chain_weights). It is a leaf package (stdlib only) so
// both internal/config and internal/strategy can import it without an
// import cycle: config must not import strategy (strategy imports router,
// router imports config), and strategy must not import config through a
// path that reaches back into strategy.
//
// One implementation keeps the config-load rule and the strategy rule in
// lockstep: weights must be finite and >= 0, no chain may have all-zero
// weights, and chain keys must be non-empty.
package chainweights

import (
	"errors"
	"fmt"
	"math"
)

// ValidateWeights applies the chain_weights validation rules, naming the
// chain and target on any violation:
//
//   - a weight that is negative, NaN, or infinite (weights must be finite
//     and >= 0);
//   - a chain whose weights are all zero (a draw over all-zero weights is
//     meaningless — omit the chain, or give a target a positive weight;
//     a single zero among positives is fine);
//   - an empty chain key.
//
// Unknown chain keys are allowed (chains are operator-defined), as are
// unknown target keys, and a nil/empty map — or a chain with an empty
// inner map — is valid and means all weights 1.
func ValidateWeights(weights map[string]map[string]float64) error {
	for chain, targets := range weights {
		if chain == "" {
			return errors.New("chain_weights has an empty chain key")
		}
		allZero := true
		for target, w := range targets {
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
				return fmt.Errorf("chain_weights[%q][%q] must be finite and >= 0 (got %v)", chain, target, w)
			}
			if w > 0 {
				allZero = false
			}
		}
		if len(targets) > 0 && allZero {
			return fmt.Errorf("chain_weights[%q] has all-zero weights: a draw over all-zero weights is meaningless (omit the chain or give a target a positive weight)", chain)
		}
	}
	return nil
}
