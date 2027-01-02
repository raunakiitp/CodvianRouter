package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/mcp"
	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// TestProbeOnceAllMalformedIsConfigErrorNotExhausted pins the serve-side
// probe: an all-malformed CODVIAN_PROXY_ENDPOINTS spec must produce a
// clear error and must NOT mark the pool exhausted or emit a webhook.
// Exhaustion would be a lie — the operator configured no reachable
// proxy, not a proxy that is down.
func TestProbeOnceAllMalformedIsConfigErrorNotExhausted(t *testing.T) {
	var events []string
	ph := webhooks.NewProxyPoolHealth(func(ev string, _ map[string]any) {
		events = append(events, ev)
	})
	pool := mcp.NewProxyPool("not a proxy url,://also bad")

	err := probeOnce(pool, ph)
	if err == nil {
		t.Fatal("probeOnce must return a clear configuration error for an all-malformed spec")
	}
	if !strings.Contains(err.Error(), "no valid endpoints") {
		t.Fatalf("probeOnce error = %q, want a clear no-valid-endpoints message", err)
	}
	if len(events) != 0 {
		t.Fatalf("all-malformed pool emitted %v, want no webhook (not exhausted)", events)
	}
	if ph.State("default") != "" {
		t.Fatalf("pool state = %q, want unset (not exhausted)", ph.State("default"))
	}
}

// TestProxyPoolHealthMonitorAllMalformedStopsWithoutExhaustion runs the
// real serve monitor loop against an all-malformed spec: it must stop on
// the configuration error and never emit exhaustion, even across ticks.
func TestProxyPoolHealthMonitorAllMalformedStopsWithoutExhaustion(t *testing.T) {
	var events []string
	ph := webhooks.NewProxyPoolHealth(func(ev string, _ map[string]any) {
		events = append(events, ev)
	})
	t.Setenv("CODVIAN_PROXY_HEALTH_INTERVAL", "50ms")
	t.Setenv("CODVIAN_PROXY_ENDPOINTS", "not a proxy url,://also bad")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The monitor must return on the configuration error before the first
	// tick, having emitted nothing and left the pool unset.
	proxyPoolHealthMonitor(ctx, ph, "not a proxy url,://also bad")
	if len(events) != 0 {
		t.Fatalf("all-malformed pool emitted %v, want no webhook (not exhausted)", events)
	}
	if ph.State("default") != "" {
		t.Fatalf("pool state = %q, want unset (not exhausted)", ph.State("default"))
	}
}

// TestProbeOnceHealthyToExhaustedToRecovered drives the real serve probe
// against a local fake proxy so the new configuration-error path cannot
// have broken the normal down/up transition.
func TestProbeOnceHealthyToExhaustedToRecovered(t *testing.T) {
	var status = http.StatusOK
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	defer proxy.Close()

	t.Setenv("CODVIAN_PROXY_PROBE_TARGET", "http://127.0.0.1:1/health")
	t.Setenv("CODVIAN_PROXY_HEALTH_INTERVAL", "50ms")

	var events []string
	ph := webhooks.NewProxyPoolHealth(func(ev string, _ map[string]any) {
		events = append(events, ev)
	})
	pool := mcp.NewProxyPool(proxy.URL)

	// Healthy initial state: no transition, no event.
	if err := probeOnce(pool, ph); err != nil {
		t.Fatalf("healthy probe: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("healthy probe emitted %v, want none", events)
	}

	status = http.StatusInternalServerError
	if err := probeOnce(pool, ph); err != nil {
		t.Fatalf("down probe: %v", err)
	}
	if len(events) != 1 || events[0] != webhooks.ProxyPoolExhaustedEvent {
		t.Fatalf("down events = %v, want one proxy.pool.exhausted", events)
	}

	status = http.StatusOK
	if err := probeOnce(pool, ph); err != nil {
		t.Fatalf("up probe: %v", err)
	}
	if len(events) != 2 || events[1] != webhooks.ProxySetAsideEvent {
		t.Fatalf("up events = %v, want one proxy.set_aside (recovered)", events)
	}
}
