// B18 regression pin: config must never accept a routing strategy the
// router will silently ignore.
//
// routing.global_strategy and routing.chain_strategies are handed
// verbatim to internal/strategy.Parse on the request path (the engine
// stores them as opaques strings in the router Config and
// strategy.HookFactory ranks whatever Parse resolves). A name that
// config accepts but Parse refuses therefore does not fail loudly: the
// engine falls back to priority order and the operator's setting is
// silently discarded — a false acceptance, worse than a rejection.
//
// That is exactly what a bare isStrategyName() check got wrong for
// "quota-share": it is the engine's internal DRR pool selector
// (internal/router/cascade.go quotaShareStrategy), correct in
// strategytree's vocabulary but never a chat-route strategy
// (internal/autorouter/autovariants.go). This test walks the whole
// published vocabulary — the same 51 spellings the config allowlist is
// pinned to by TestB18StrategyAllowlistParity — and requires every name
// config accepts to be one strategy.Parse accepts too.
//
// This is an external test package so it can import internal/strategy
// (config itself must not: that would pull the router into config).
package config_test

import (
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/strategytree"
	"github.com/raunakiitp/codvian-router/internal/strategy"
)

// b18ValidateGlobal builds a minimal valid config naming name as the
// global strategy and returns Validate's verdict.
func b18ValidateGlobal(t *testing.T, name string) error {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing = &config.RoutingConfig{GlobalStrategy: name}
	return cfg.Validate()
}

// b18ValidateChain builds a minimal valid config naming name as one
// chain's strategy and returns Validate's verdict.
func b18ValidateChain(t *testing.T, name string) error {
	t.Helper()
	cfg := config.DefaultConfig(t.TempDir())
	cfg.Routing = &config.RoutingConfig{ChainStrategies: map[string]string{"gpt-4o": name}}
	return cfg.Validate()
}

// TestB18ConfigGlobalStrategyParsedByRouter is the missing pin: for
// every strategy spelling in the published vocabulary, if config
// accepts it in routing.global_strategy it must also be accepted by
// strategy.Parse, i.e. config never admits a setting the router would
// quietly replace with priority order.
func TestB18ConfigGlobalStrategyParsedByRouter(t *testing.T) {
	names := strategytree.KnownStrategyNames()
	if len(names) == 0 {
		t.Fatal("strategytree.KnownStrategyNames() is empty; the vocabulary pin has nothing to check")
	}
	accepted := 0
	for _, name := range names {
		if err := b18ValidateGlobal(t, name); err != nil {
			continue // refused by config: nothing can be silently ignored
		}
		accepted++
		if _, ok := strategy.Parse(name); !ok {
			t.Errorf("routing.global_strategy %q is accepted by config.Validate but strategy.Parse refuses it: the router would silently fall back to priority order", name)
		}
	}
	if accepted == 0 {
		t.Fatal("config accepted none of the published strategy names; the allowlist is broken")
	}
}

// TestB18ConfigChainStrategyParsedByRouter is the same invariant for
// routing.chain_strategies, which also feeds strategy.Parse (the
// engine's ChainStrategy hook returns it verbatim).
func TestB18ConfigChainStrategyParsedByRouter(t *testing.T) {
	accepted := 0
	for _, name := range strategytree.KnownStrategyNames() {
		if err := b18ValidateChain(t, name); err != nil {
			continue
		}
		accepted++
		if _, ok := strategy.Parse(name); !ok {
			t.Errorf("routing.chain_strategies entry %q is accepted by config.Validate but strategy.Parse refuses it: the chain would silently fall back to priority order", name)
		}
	}
	if accepted == 0 {
		t.Fatal("config accepted none of the published strategy names for chain_strategies")
	}
}

// TestB18QuotaShareRefusedForChatRouteFields pins the concrete
// regression: "quota-share" is internal-only, so both config fields
// reject it with a message naming the accepted values, while
// strategytree still accepts it (a tree node naming it is meaningful —
// the engine orders that node with its own DRR).
func TestB18QuotaShareRefusedForChatRouteFields(t *testing.T) {
	if _, ok := strategy.Parse("quota-share"); ok {
		t.Fatal("strategy.Parse accepts \"quota-share\"; if that changed, it is wired as a chat strategy and this pin must be revisited")
	}

	err := b18ValidateGlobal(t, "quota-share")
	if err == nil {
		t.Fatal("config accepted routing.global_strategy \"quota-share\"; strategy.Parse refuses it, so the router would silently ignore it")
	}
	msg := err.Error()
	for _, want := range []string{"routing.global_strategy", "internal-only", "accepted values:", "priority", "cheapest"} {
		if !strings.Contains(msg, want) {
			t.Errorf("global_strategy error %q does not mention %q", msg, want)
		}
	}
	if strings.Contains(msg, "quota-share,") {
		t.Errorf("global_strategy error still lists quota-share among the accepted values: %q", msg)
	}

	err = b18ValidateChain(t, "quota-share")
	if err == nil {
		t.Fatal("config accepted routing.chain_strategies \"quota-share\"; strategy.Parse refuses it")
	}
	if !strings.Contains(err.Error(), "internal-only") || !strings.Contains(err.Error(), "accepted values:") {
		t.Errorf("chain_strategies error = %q, want an internal-only message naming the accepted values", err.Error())
	}

	// The internal name stays valid where it is meaningful.
	if !strategytree.IsValidStrategy("quota-share") {
		t.Error("strategytree.IsValidStrategy(\"quota-share\") = false; a tree node may still name it")
	}

	// A valid value still passes, so the rejection is not a blunt wall.
	if err := b18ValidateGlobal(t, "cheapest"); err != nil {
		t.Errorf("config rejected routing.global_strategy \"cheapest\": %v", err)
	}
}
