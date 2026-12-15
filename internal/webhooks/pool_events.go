package webhooks

// Proxy pool health transitions. A pool can be set aside (taken out of
// rotation for a real reason) or exhausted (no usable endpoint left).
// Both emit an event ONLY on a real state transition — a repeated
// set-aside or an already-exhausted pool does not re-fire — so a
// subscriber is not spammed by steady-state conditions. The tracker is
// the single source of truth for those transitions; the gateway wires it
// to the actual pool health checks.

// PoolNotifier receives a proxy-pool event and its payload. It mirrors
// the dispatcher's Notify contract; the gateway passes its dispatcher.
type PoolNotifier func(event string, payload map[string]any)

// PoolState is the health state of one proxy pool.
type PoolState string

const (
	// PoolStateActive is in rotation and serving.
	PoolStateActive PoolState = "active"
	// PoolStateSetAside is out of rotation for a reason.
	PoolStateSetAside PoolState = "set_aside"
	// PoolStateExhausted has no usable endpoint left.
	PoolStateExhausted PoolState = "exhausted"
)

// ProxyPoolHealth tracks proxy pools and edge-triggers the
// proxy.set_aside / proxy.pool.exhausted events on real transitions.
type ProxyPoolHealth struct {
	notify    PoolNotifier
	states    map[string]PoolState
	reasons   map[string]string
	remaining map[string]int
}

// NewProxyPoolHealth returns an empty tracker that emits through notify.
// A nil notifier disables emission (the tracker still tracks state).
func NewProxyPoolHealth(notify PoolNotifier) *ProxyPoolHealth {
	return &ProxyPoolHealth{
		notify:    notify,
		states:    map[string]PoolState{},
		reasons:   map[string]string{},
		remaining: map[string]int{},
	}
}

// WireProxyPoolHealth builds a tracker whose notifier is the server
// dispatcher's Notify, so real pool transitions are observed as webhooks.
// A nil dispatcher disables emission.
func WireProxyPoolHealth(d *Dispatcher) *ProxyPoolHealth {
	var notify PoolNotifier
	if d != nil {
		notify = d.Notify
	}
	return NewProxyPoolHealth(notify)
}

// ProductionPoolHealth is set by the production call sites — runMCP
// (doctor_configure_mcp.go) and runServe (main.go) — so the guard tests
// can assert both constructions are present. Only one transport runs per
// process, so the last writer wins and the other stays nil.
var ProductionPoolHealth *ProxyPoolHealth

// SetAside takes a pool out of rotation and emits proxy.set_aside on the
// real transition into set-aside. A pool already set aside (or
// exhausted) does not re-fire. Returns true if the event was emitted.
func (p *ProxyPoolHealth) SetAside(poolID, reason string) bool {
	if poolID == "" {
		return false
	}
	if p.states[poolID] == PoolStateSetAside || p.states[poolID] == PoolStateExhausted {
		return false
	}
	p.states[poolID] = PoolStateSetAside
	p.reasons[poolID] = reason
	if p.notify != nil {
		p.notify(ProxySetAsideEvent, map[string]any{"pool_id": poolID, "reason": reason})
		return true
	}
	return false
}

// MarkExhausted marks a pool as having no usable endpoint left and emits
// proxy.pool.exhausted on the real transition into exhausted. A pool
// already exhausted does not re-fire. remaining is the number of usable
// endpoints left (0 when exhausted). Returns true if the event was
// emitted.
func (p *ProxyPoolHealth) MarkExhausted(poolID string, remaining int) bool {
	if poolID == "" {
		return false
	}
	if p.states[poolID] == PoolStateExhausted {
		return false
	}
	p.states[poolID] = PoolStateExhausted
	p.remaining[poolID] = remaining
	if p.notify != nil {
		p.notify(ProxyPoolExhaustedEvent, map[string]any{"pool_id": poolID, "remaining": remaining})
		return true
	}
	return false
}

// Restore returns a pool to active (an operator or a health recovery
// clearing a set-aside/exhausted). It emits no event (restoration is not
// a degradation) and returns the prior state.
func (p *ProxyPoolHealth) Restore(poolID string) PoolState {
	prev := p.states[poolID]
	delete(p.states, poolID)
	delete(p.reasons, poolID)
	delete(p.remaining, poolID)
	return prev
}

// Recovered marks a pool as healthy again and emits proxy.set_aside with
// reason "recovered" if the pool was previously degraded (set aside or
// exhausted). A pool that was never degraded is a no-op. This is the
// webhook for a pool transitioning back up.
func (p *ProxyPoolHealth) Recovered(poolID string) bool {
	if poolID == "" {
		return false
	}
	prev := p.states[poolID]
	if prev != PoolStateSetAside && prev != PoolStateExhausted {
		return false
	}
	delete(p.states, poolID)
	delete(p.reasons, poolID)
	delete(p.remaining, poolID)
	if p.notify != nil {
		p.notify(ProxySetAsideEvent, map[string]any{"pool_id": poolID, "reason": "recovered"})
		return true
	}
	return false
}

// State reports a pool's current state (empty if unknown).
func (p *ProxyPoolHealth) State(poolID string) PoolState { return p.states[poolID] }
