package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// TestProxyPoolAllMalformedKeepsEntriesAndReportsConfigError pins the
// honest treatment of a spec whose entries are all unusable: every entry
// is still listed (with its real error), the pool reports no valid
// endpoint, and ConfigError is non-nil. The pool is misconfigured, not
// exhausted — there is nothing to probe and no endpoint to fail over.
func TestProxyPoolAllMalformedKeepsEntriesAndReportsConfigError(t *testing.T) {
	p := NewProxyPool("not a proxy url,://also bad,http://")
	if p.ValidEndpoints() {
		t.Fatal("all-malformed pool must not report valid endpoints")
	}
	err := p.ConfigError()
	if err == nil {
		t.Fatal("all-malformed pool must report a configuration error")
	}
	if !strings.Contains(err.Error(), "no valid endpoints") {
		t.Fatalf("ConfigError = %q, want a clear no-valid-endpoints message", err)
	}
	if got := p.Malformed(); got != len(p.List()) {
		t.Fatalf("malformed=%d, listed=%d, want every entry kept and counted", got, len(p.List()))
	}
	for _, st := range p.List() {
		if st.URL != "" || st.Health != "unhealthy" {
			t.Errorf("malformed entry = %+v, want empty URL and unhealthy", st)
		}
	}
}

// TestToolProxyCheckAllMalformedIsConfigErrorNotExhausted drives the real
// tool handler: an all-malformed spec must be a tool error, not a
// successful "0 healthy, 0 proxies" result, and must not mark the pool
// exhausted or emit a webhook.
func TestToolProxyCheckAllMalformedIsConfigErrorNotExhausted(t *testing.T) {
	var events []string
	ph := webhooks.NewProxyPoolHealth(func(ev string, _ map[string]any) {
		events = append(events, ev)
	})
	s := newTestServer().
		WithProxyPool(NewProxyPool("not a proxy url,://also bad")).
		WithProxyPoolHealth(ph)

	if _, errMsg := toolProxyCheck(s, map[string]any{}); errMsg == "" {
		t.Fatal("proxy_check on an all-malformed pool must return a configuration error")
	} else if !strings.Contains(errMsg, "no valid endpoints") {
		t.Fatalf("proxy_check error = %q, want a clear no-valid-endpoints message", errMsg)
	}
	if len(events) != 0 {
		t.Fatalf("all-malformed pool emitted %v, want no webhook (not exhausted)", events)
	}
	if ph.State("default") != "" {
		t.Fatalf("pool state = %q, want unset (not exhausted)", ph.State("default"))
	}
}

// TestProxyPoolMixedValidAndMalformedStillProbes pins that one malformed
// entry does not poison a pool with a usable endpoint: the valid endpoint
// is still probed and the tracker still sees the real transition.
func TestProxyPoolMixedValidAndMalformedStillProbes(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer proxy.Close()

	p := NewProxyPool(proxy.URL + ", not a proxy url")
	if p.ValidEndpoints() != true {
		t.Fatal("mixed pool must report valid endpoints")
	}
	if got := p.Malformed(); got != 1 {
		t.Fatalf("malformed = %d, want 1", got)
	}
	if err := p.ConfigError(); err != nil {
		t.Fatalf("mixed pool must not be a config error: %v", err)
	}

	var events []string
	ph := webhooks.NewProxyPoolHealth(func(ev string, _ map[string]any) {
		events = append(events, ev)
	})
	s := newTestServer().WithProxyPool(p).WithProxyPoolHealth(ph)
	if _, errMsg := toolProxyCheck(s, map[string]any{}); errMsg != "" {
		t.Fatalf("proxy_check on a mixed pool must succeed (usable endpoint present): %v", errMsg)
	}
	if len(events) != 1 || events[0] != webhooks.ProxyPoolExhaustedEvent {
		t.Fatalf("events = %v, want one proxy.pool.exhausted (the valid endpoint is down)", events)
	}
}
