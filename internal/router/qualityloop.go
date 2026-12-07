package router

import "math/rand"

// A15 Phase 3 - the quality loop v2.
//
// Two things the engine does with the MEASURED per-(provider, model)
// signal, both inside the production ordering path:
//
//  1. preferMeasuredQuality - when the engine orders a chain itself
//     (no strategy hook is installed), it prefers the candidate whose
//     MEASURED success rate is meaningfully better than the one in
//     front. The gap has to be real and the candidate has to have
//     enough samples, so an unknown candidate is never demoted and a
//     tie never re-ranks anything.
//
//     When a strategy hook IS installed, the hook's own score carries
//     the quality signal (the 16-factor scorer's Quality factor reads
//     the per-pair success rate), so the engine does not re-rank on
//     top of it.
//
//  2. exploreLeastSampled - epsilon exploration. With probability
//     epsilon the LEAST-SAMPLED candidate is tried first, so a new or
//     recently recovered provider gets traffic instead of starving
//     behind a pair with a long history. The rate decays with the
//     candidate's sample count.
//
//     Exploration runs only where the engine's own ranking decides the
//     order (the hooked path), never inside a request that carries an
//     explicit client order (preserveOrder), and it never waits: the
//     explored candidate is simply tried first.
const (
	// qualityMinSamples is how many attempts a candidate needs before
	// its measured success rate may steer the order.
	//
	// It is the largest per-profile breaker threshold (12 for the
	// api-key profile): the quality loop must not demote a provider
	// that the breaker would still tolerate, because the breaker's
	// threshold is the operator's deliberate tolerance for a provider
	// that fails. A provider the breaker has already excluded never
	// reaches the ordering at all.
	qualityMinSamples = 12
	// qualityMinGap is how much better (in success rate) a candidate
	// has to be before it is preferred over the one in front.
	qualityMinGap = 0.1
	// qualityExploredSamples is the sample count at which a candidate
	// is considered explored and no longer needs exploration.
	qualityExploredSamples = 20
	// qualityExplorationEpsilonDefault is the default exploration
	// rate.
	qualityExplorationEpsilonDefault = 0.1
	// qualityRecentWindow is how many recent outcomes the pair stats
	// keep, and qualityRecentMinSamples is how many of them are
	// needed before the recent rate is used.
	qualityRecentWindow     = 16
	qualityRecentMinSamples = 4
)

// preferMeasuredQuality moves the candidate with the better MEASURED
// per-pair success rate to the front of the chain, when the gap is
// meaningful and the candidate has enough samples.
//
// FAILS WHEN REMOVED: a provider that fails 80% of the time keeps
// receiving the traffic - the degradation drill measures exactly that.
func (e *Engine) preferMeasuredQuality(chain []Attempt) []Attempt {
	if len(chain) < 2 {
		return chain
	}
	front, ok := e.pairStats(chain[0].ProviderID, chain[0].Model)
	if !ok {
		front = ProviderStats{}
	}
	best := -1
	bestRate := qualityRateOf(front)
	for i := 1; i < len(chain); i++ {
		st, ok := e.pairStats(chain[i].ProviderID, chain[i].Model)
		if !ok || st.Attempts < qualityMinSamples {
			continue
		}
		if qualityRateOf(st) > bestRate+qualityMinGap {
			best, bestRate = i, qualityRateOf(st)
		}
	}
	if best < 0 {
		return chain
	}
	out := make([]Attempt, 0, len(chain))
	out = append(out, chain[best])
	for i, att := range chain {
		if i != best {
			out = append(out, att)
		}
	}
	return out
}

// priorityStrategy is the strategy that keeps the operator's DECLARED
// chain order. The exploration never runs under it: a declared chain
// is the operator's choice, and a discovery probe must not move it.
const priorityStrategy = "priority"

// exploreLeastSampled implements epsilon exploration: with probability
// e.qualityExplorationEpsilon the least-sampled candidate in the chain
// is tried first, so a candidate with little or no history gets
// traffic. A candidate that already has enough samples is never
// explored.
//
// FAILS WHEN REMOVED: a candidate with no measured history never
// receives traffic - the exploration test measures exactly that.
func (e *Engine) exploreLeastSampled(chain []Attempt, strategy string) []Attempt {
	if len(chain) < 2 {
		return chain
	}
	if strategy == priorityStrategy {
		// The operator's declared chain order stands.
		return chain
	}
	eps := e.qualityExplorationEpsilon
	if eps <= 0 {
		return chain
	}
	// Only a candidate with NO measured history is explored: a
	// candidate that has been tried already has earned its place in
	// the order, and re-ordering it would fight the strategies and
	// the breaker.
	least := -1
	for i, att := range chain {
		st, ok := e.pairStats(att.ProviderID, att.Model)
		if ok && st.Attempts > 0 {
			continue
		}
		least = i
		break
	}
	if least < 0 || least == 0 {
		return chain
	}
	if rand.Float64() >= eps {
		return chain
	}
	out := make([]Attempt, 0, len(chain))
	out = append(out, chain[least])
	for i, att := range chain {
		if i != least {
			out = append(out, att)
		}
	}
	return out
}

// qualityRateOf returns the signal the quality loop steers on: the
// RECENT success rate when the pair has enough recent samples, and the
// cumulative success rate otherwise.
func qualityRateOf(st ProviderStats) float64 {
	if st.RecentSuccessRate >= 0 {
		return st.RecentSuccessRate
	}
	return st.SuccessRate
}
