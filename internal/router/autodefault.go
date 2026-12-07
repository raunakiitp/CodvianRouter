// A15 Phase 4 — the auto path's default ordering.
//
// The auto-router resolves a request's MODEL from the live catalog.
// The ORDER the resolved model's providers are tried in is the
// router's decision, and this file holds the rule for it:
//
//   - By default the auto path routes CHEAPEST-FIRST: the cheapest
//     provider that serves the resolved model is tried first.
//   - "Balanced" stays an explicit choice: a client that asks for it
//     (per-request strategy, "auto:balanced" alias) gets it, exactly.
//   - An EXPLICIT model request still does exactly what the user
//     asked: it never reaches this rule (the auto-router did not
//     resolve it), so its chain and its order are untouched.
//   - The operator's DECLARED priority chain is never overridden by
//     default: a configured global or per-chain strategy, and a
//     declared fallback chain, all keep the operator's order.
//
// The rule is deliberately narrow: it applies only to a request the
// auto-router RESOLVED, and only when the operator declared nothing.
package router

// configuredStrategy returns the operator's configured strategy for
// the model and whether one is configured at all.
//
// It walks the same precedence chain effectiveStrategy walks, minus
// the per-request override: a runtime per-chain override, the
// configured per-chain strategy, a runtime global override, the
// configured global strategy.
func (e *Engine) configuredStrategy(model string) (string, bool) {
	e.mu.Lock()
	runtimeChain, hasRuntimeChain := e.runtimeChains[model]
	runtimeGlobal := e.runtimeGlobal
	e.mu.Unlock()
	if hasRuntimeChain && runtimeChain != "" {
		return runtimeChain, true
	}
	if e.cfg.ChainStrategy != nil {
		if s := e.cfg.ChainStrategy(model); s != "" {
			return s, true
		}
	}
	if runtimeGlobal != "" {
		return runtimeGlobal, true
	}
	if e.cfg.Strategy != "" {
		return e.cfg.Strategy, true
	}
	return "", false
}

// chainIsDeclared reports whether the chain for this request was
// DECLARED by the operator rather than built by the engine from the
// registered providers.
//
// A declared chain is a declarative per-model fallback chain (the
// engine's own store), a configured chain (Config.ChainFor), or a
// dispatched multi-model order (the auto-router's own decision, e.g.
// the thrifty ladder or the subscription rung pool). The operator's
// declared order stands: the default never overrides it.
func (e *Engine) chainIsDeclared(model string, ordered []string) bool {
	if len(ordered) > 1 {
		return true
	}
	if len(e.FallbackChainFor(model)) > 0 {
		return true
	}
	if e.cfg.ChainFor != nil && len(e.cfg.ChainFor(model)) > 0 {
		return true
	}
	return false
}
