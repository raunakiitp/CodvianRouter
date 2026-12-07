// A15 Phase 4 — the per-request budget cap's degrade path.
//
// An optional per-request budget cap (the X-Codvian-Budget header)
// normally refuses a request whose priced prompt-only estimate alone
// exceeds the cap: the estimate is a LOWER BOUND on the request's
// true cost (the completion is not in it), so serving it would
// guarantee an overspend on the prompt alone.
//
// In the NON-strict mode the request can instead DEGRADE to the
// globally cheapest candidate: the cheapest (provider, model) pair in
// the live catalog whose own priced prompt estimate fits the cap. The
// request is then served by a candidate that is known to fit, instead
// of failing.
//
// The strict mode (X-Codvian-Budget-Strict, and the gateway's own
// fail-closed budget) is untouched: a strict request still refuses,
// with the same typed 402 error as before.
//
// The candidate list comes from the LIVE catalog (the same supplier
// the auto-router resolves against: the registry's providers and the
// operator's price book). No price is invented: a candidate with no
// configured price is never a candidate.
package router

import (
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// cheapestBudgetCandidate returns the globally cheapest candidate whose
// priced prompt estimate fits the request's remaining budget.
//
// It reports false when the request carries no cap, when no price
// function is wired, when the catalog is empty, or when no candidate
// fits — the caller then keeps the existing behaviour (the strict
// gate refuses, the non-strict chain continues and the overage is
// recorded).
func (e *Engine) cheapestBudgetCandidate(req provider.ChatRequest, spentUSD float64) (Attempt, bool) {
	if req.BudgetUSD == nil || e.cfg.PriceFunc == nil {
		return Attempt{}, false
	}
	remaining := *req.BudgetUSD - spentUSD
	if remaining <= 0 {
		return Attempt{}, false
	}
	catalog := e.liveAutoCatalog()
	if len(catalog) == 0 {
		return Attempt{}, false
	}
	best := Attempt{}
	bestPrice := 0.0
	found := false
	for _, cm := range catalog {
		if !cm.HasPrice || cm.Provider == "" || cm.Model == "" {
			continue
		}
		if !e.hasClient(cm.Provider) {
			continue
		}
		prompt := e.localPromptCount(cm.Model, e.wireFor(cm.Provider), req)
		if prompt <= 0 {
			continue
		}
		est := e.cfg.PriceFunc(cm.Provider, cm.Model, prompt, 0)
		if est <= 0 || est > remaining {
			continue
		}
		if !found || cm.PriceUSDPerMTok < bestPrice {
			found = true
			bestPrice = cm.PriceUSDPerMTok
			best = Attempt{ProviderID: cm.Provider, Model: cm.Model}
		}
	}
	return best, found
}

// attemptFitsBudget reports whether the attempt's priced prompt
// estimate fits the request's remaining budget.
//
// A request with no cap, no price function, no countable prompt or an
// unpriceable pair fits: the gate cannot price it, so it never
// blocks — the same rule the per-hop budget gate uses.
func (e *Engine) attemptFitsBudget(req provider.ChatRequest, att Attempt, spentUSD float64) bool {
	if req.BudgetUSD == nil || e.cfg.PriceFunc == nil {
		return true
	}
	prompt := e.localPromptCount(att.Model, e.wireFor(att.ProviderID), req)
	if prompt <= 0 {
		return true
	}
	est := e.cfg.PriceFunc(att.ProviderID, att.Model, prompt, 0)
	if est <= 0 {
		return true
	}
	return spentUSD+est <= *req.BudgetUSD
}

// degradeBudgetCandidate returns the globally cheapest candidate that
// fits the request's remaining budget, for the mid-chain degrade.
//
// The attempt that was just blocked is never returned: degrading to
// the very target the budget blocked would loop. When no candidate
// fits — or the cheapest one IS the blocked attempt — the caller
// keeps the strict refusal, which is the honest answer: nothing the
// router knows can serve this request within the cap.
func (e *Engine) degradeBudgetCandidate(req provider.ChatRequest, blocked Attempt, spentUSD float64) (Attempt, bool) {
	if req.BudgetUSD == nil {
		return Attempt{}, false
	}
	cheaper, ok := e.cheapestBudgetCandidate(req, spentUSD)
	if !ok {
		return Attempt{}, false
	}
	if cheaper.ProviderID == blocked.ProviderID && cheaper.Model == blocked.Model {
		return Attempt{}, false
	}
	return cheaper, true
}
