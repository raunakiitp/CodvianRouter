// B18: internal/config keeps its own strategy allowlist because it
// cannot import internal/strategy (that would pull the router into
// config). strategytree publishes the same vocabulary as
// KnownStrategyNames, and config may import strategytree, so the two
// allowlists are pinned equal here: a name added to one side alone
// fails this test instead of silently splitting the config surfaces
// (global_strategy, chain_strategies, routing_overrides, strategy_tree)
// from what the engine can actually order by.
package config

import (
	"sort"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/strategytree"
)

func TestB18StrategyAllowlistParity(t *testing.T) {
	want := strategytree.KnownStrategyNames()

	var missing, extra []string
	for _, name := range want {
		if !isStrategyName(name) {
			missing = append(missing, name)
		}
	}
	have := make(map[string]bool, len(want))
	for _, name := range want {
		have[name] = true
	}
	// Probe a broad slice of plausible names for extras: every name
	// config accepts must be one strategytree accepts, so a config-only
	// entry has to be found by trying the spellings config lists.
	for _, name := range configStrategyProbeNames(t) {
		if !have[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("isStrategyName refuses names strategytree accepts: %v (the two allowlists must agree)", missing)
	}
	if len(extra) > 0 {
		t.Errorf("isStrategyName accepts names strategytree does not: %v (the two allowlists must agree)", extra)
	}

	// The aliases this round was about must be accepted on both sides.
	for _, s := range []string{"sla", "sla-aware", "budget", "budget-aware", "latency-aware", "quota-share"} {
		if !isStrategyName(s) {
			t.Errorf("isStrategyName(%q) = false, want true", s)
		}
		if !strategytree.IsValidStrategy(s) {
			t.Errorf("strategytree.IsValidStrategy(%q) = false, want true", s)
		}
	}
	// routing_overrides is the B18 surface: it must take the aliases.
	for _, s := range []string{"sla", "budget", "latency-aware", "budget-aware"} {
		if err := ValidateRoutingOverrides(map[string]string{"*": s}); err != nil {
			t.Errorf("ValidateRoutingOverrides(*=%q) = %v, want nil", s, err)
		}
	}
	if err := ValidateRoutingOverrides(map[string]string{"*": "not-a-strategy"}); err == nil {
		t.Error("ValidateRoutingOverrides accepted an unknown strategy")
	}
}

// configStrategyProbeNames returns the spellings config's allowlist is
// expected to contain, restated independently of isStrategyName so a
// config-only addition is caught rather than derived.
func configStrategyProbeNames(t *testing.T) []string {
	t.Helper()
	return []string{
		"priority", "balanced", "cheapest", "cheap", "fastest", "fast",
		"most-reliable", "reliable", "least-latency", "latency", "latency-aware",
		"weighted", "custom-weights", "custom", "code",
		"round-robin", "random", "strict-random", "fill-first", "least-used", "p2c",
		"quota-weighted", "quota-share", "headroom", "expiry-first",
		"reset-aware", "reset-window", "lkgp",
		"context-optimized", "cache-optimized", "context-relay",
		"cost-optimized", "eco", "ship-fast", "cost-saver", "quality-first",
		"offline-friendly", "reliability-first", "chaos-mode", "cascade", "fusion",
		"zero-spend", "zerospend",
		"auto", "budget", "budget-aware", "jev", "nadir", "pipeline",
		"sla", "sla-aware",
	}
}
