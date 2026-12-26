// Background prober for circuit breaker probe-slot rescue.
// The sector baseline (RESILIENCE_GUIDE) describes "lazy recovery":
// when a breaker's OPEN window elapses, the next read refreshes
// it to HALF_OPEN, and the next successful probe closes it. That
// transition needs no prober: HALF_OPEN is computed from openedAt
// plus the open window, and breakerAllow claims the probe slot on
// the next request.
//
// What lazy recovery cannot do is rescue a probe slot that was
// claimed but never resolved. A claim is resolved by the attempt
// that holds it (success deletes the state, failure reopens,
// neutral releases) — but a claimed attempt can still be skipped
// by a later gate (model lockout, terminal credential, token or
// budget limits) before it ever dials, and then nothing resolves
// the claim: probeInFlight stays set and every later breakerAllow
// refuses the provider forever. This prober runs on a schedule
// and clears a held slot ONLY once the claim is genuinely stale —
// older than every bound a live probe attempt can run under (see
// probeStaleAfter) — so an abandoned claim never wedges the
// breaker, and a probe that is legitimately still running never
// loses its slot to a second concurrent probe.
//
// The claim's age is measured from probeClaimedAt (stamped by
// breakerAllow when it claims the slot), never from openedAt:
// openedAt predates every claim by the whole open window, so
// ageing from it cleared slots claimed milliseconds earlier and
// broke breakerAllow's single-probe guarantee.
//
// No new config, no new flags — the prober starts automatically
// when the engine is built and stops when the context is cancelled.
package router

import (
	"context"
	"sync"
	"time"
)

// breakerProberConfig holds the prober's runtime config.
type breakerProberConfig struct {
	interval time.Duration // how often to scan for elapsed breakers
}

// defaultProberInterval is the scan interval. Chosen to be frequent
// enough to recover quickly under low traffic, but not so frequent
// as to add contention. The sector baseline's shortest cooldown is
// 1 min (local profile), so 10 s gives ~6 scans per cooldown.
const defaultProberInterval = 10 * time.Second

// breakerProber is the background worker that scans for held
// probe slots whose claim has gone stale (see probeStaleAfter)
// and clears them by resetting the probeInFlight flag (which
// allows breakerAllow to claim the probe slot on the next
// request). Fresh claims are never touched: the single-probe
// guarantee holds for as long as a probe can legitimately run.
type breakerProber struct {
	e *Engine
	// interval is how often the prober scans for elapsed breakers.
	interval time.Duration
	stop     func()
	stopped  chan struct{}
	once     sync.Once
	wg       sync.WaitGroup
}

// startBreakerProber launches the background prober. It is called
// from NewEngine after the engine is fully initialized. The returned
// stop function cancels the prober; call it from a test or from a
// server shutdown path. Safe to call multiple times (idempotent).
func (e *Engine) startBreakerProber() func() {
	interval := e.proberInterval
	if interval <= 0 {
		interval = defaultProberInterval
	}
	p := &breakerProber{
		e:        e,
		interval: interval,
		stopped:  make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	p.wg.Add(1)
	go p.run(ctx)
	return func() {
		p.once.Do(func() {
			p.stop()
			p.wg.Wait()
			close(p.stopped)
		})
	}
}

// run is the prober's main loop. It scans for held probe slots
// whose claim has gone stale and clears the probeInFlight flag
// so the next request can claim the probe.
func (p *breakerProber) run(ctx context.Context) {
	defer p.wg.Done()
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.probeOnce()
		}
	}
}

// probeStaleSlack is the grace added on top of the longest
// attempt bound before a held probe claim counts as stale. When
// the binding bound fires, the attempt still has to unwind and
// record its outcome (noteSuccess / noteFailure / breakerNeutral)
// before the claim clears; that bookkeeping is in-process and
// normally sub-second, and the slack absorbs scheduling delays
// on a loaded host without materially delaying the rescue of a
// genuinely abandoned claim (whose delay is dominated by the
// bound itself).
const probeStaleSlack = 30 * time.Second

// probeStaleAfter is how old a probe claim must be before the
// prober may clear it: longer than any probe attempt can
// legitimately run, so a live probe never loses its slot, while
// an abandoned claim still clears in bounded time.
//
// A claimed probe is one attempt, and every attempt the engine
// dials is bounded in code:
//   - a non-streaming attempt by perTargetTimeout (default
//     DefaultPerTargetTimeout, 120 s; the provider client's own
//     120 s default timeout sits inside the same bound);
//   - a streaming attempt by streamMaxLifetime (default
//     DefaultStreamMaxLifetime, 30 min): a stream that never
//     produces a first event is cut far earlier (preread +
//     throughput watchdog, ~65 s), but a producing stream
//     legitimately holds its claim until it ends, so the
//     lifetime cap is the binding bound;
//   - any attempt by the per-combo DeadlineBudget when one is
//     configured (it bounds the whole request, probe included).
//
// The threshold is the LARGEST enabled bound plus probeStaleSlack
// — the maximum, never the minimum, because the prober cannot
// know which kind of attempt holds the claim. When the operator
// disabled every engine bound (per-target timeout off, stream
// lifetime off, no deadline budget), an attempt is bounded only
// by the caller's context, which the engine cannot see; the
// threshold then falls back to DefaultStreamMaxLifetime, the
// engine's own default worst-case stream bound, so an abandoned
// claim still clears instead of wedging the breaker forever.
func (e *Engine) probeStaleAfter() time.Duration {
	bound := max(e.perTargetTimeout(), e.streamMaxLifetime(), e.cfg.DeadlineBudget)
	if bound <= 0 {
		bound = DefaultStreamMaxLifetime
	}
	return bound + probeStaleSlack
}

// probeOnce scans all breakers and clears every held probe slot
// whose claim is genuinely stale: the claim age (now minus
// probeClaimedAt, the stamp breakerAllow set when it claimed the
// slot) has reached probeStaleAfter, so no live attempt can
// still hold it. A fresh claim is never cleared, however long
// ago the breaker opened — ageing from openedAt was the defect
// this replaces, since openedAt predates every claim by the
// whole open window. A held slot with no claim stamp is cleared
// at once: breakerAllow always stamps, so an unstamped slot has
// no live probe behind it and must not wedge the breaker.
//
// Clearing does NOT change the consecutiveFailures count or the
// trips count — the breaker remains at the threshold, and a
// successful probe will call breakerSuccess which deletes the
// state entirely (resetting the escalation). A failed probe
// will reopen with an escalated openFor (breakerFailureLocked
// handles the probeInFlight case).
func (p *breakerProber) probeOnce() {
	now := p.e.clk().now()
	staleAfter := p.e.probeStaleAfter()
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	for _, st := range p.e.breakers {
		if st == nil || !st.probeInFlight {
			continue
		}
		if st.probeClaimedAt.IsZero() || now.Sub(st.probeClaimedAt) >= staleAfter {
			st.probeInFlight = false
			st.probeClaimedAt = time.Time{}
		}
	}
}
