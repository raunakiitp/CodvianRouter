// Background prober for circuit breaker eager recovery.
// The sector baseline (RESILIENCE_GUIDE) describes "lazy recovery":
// when a breaker's OPEN window elapses, the next read refreshes
// it to HALF_OPEN, and the next successful probe closes it.
// Under low traffic, a recovered provider can stay excluded
// indefinitely because no read arrives to trigger the transition.
// This prober runs on a schedule and explicitly flips elapsed
// OPEN breakers to HALF_OPEN so the next request can probe them.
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

// breakerProber is the background worker that scans for breakers
// whose OPEN window has elapsed and flips them to HALF_OPEN by
// clearing the probeInFlight flag (which allows breakerAllow to
// claim the probe slot on the next request).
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

// run is the prober's main loop. It scans for providers whose
// breaker is OPEN but whose open window has elapsed, and clears
// the probeInFlight flag so the next request can claim the probe.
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

// probeOnce scans all breakers and flips any elapsed OPEN ones to
// HALF_OPEN by clearing probeInFlight. It does NOT change the
// consecutiveFailures count or the trips count — the breaker
// remains at the threshold, and a successful probe will call
// breakerSuccess which deletes the state entirely (resetting the
// escalation). A failed probe will reopen with an escalated
// openFor (breakerFailureLocked handles the probeInFlight case).
func (p *breakerProber) probeOnce() {
	now := time.Now()
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	for provider, st := range p.e.breakers {
		if st == nil {
			continue
		}
		// Only act on breakers that are OPEN (have an openedAt and
		// the open window has elapsed) but still have probeInFlight
		// set — these are the ones the lazy recovery would leave
		// stuck until a read arrives.
		if !st.openedAt.IsZero() && !st.probeInFlight {
			// Already flipped by a prior probe or never claimed.
			continue
		}
		openFor := p.e.openForOf(provider, st)
		if now.Sub(st.openedAt) >= openFor {
			// The open window has elapsed. Clear probeInFlight so
			// the next breakerAllow call can claim the probe slot.
			// This is the eager recovery action: instead of waiting
			// for a read to refresh the state, we proactively make
			// the breaker probe-eligible.
			if st.probeInFlight {
				st.probeInFlight = false
				// Optional: notify observers that the breaker is now
				// HALF_OPEN (probe-eligible). The existing
				// ProviderRecovered event fires on success, not on
				// transition to HALF_OPEN, so we don't fire here.
			}
		}
	}
}
