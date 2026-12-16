package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/webhooks"
)

// liveCapture is a real webhook endpoint that records what the dispatcher
// delivered to it. The channel makes "did it arrive?" deterministic: the
// test waits on the channel for a positive assertion and uses a short,
// generous window for the negative one.
type liveCapture struct {
	mu   sync.Mutex
	url  string
	ch   chan string
	seen []string
}

func newLiveCapture(t *testing.T) *liveCapture {
	t.Helper()
	c := &liveCapture{url: "", ch: make(chan string, 64)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Event string `json:"event"`
		}
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		c.seen = append(c.seen, env.Event)
		c.mu.Unlock()
		select {
		case c.ch <- env.Event:
		default:
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	c.url = srv.URL
	t.Cleanup(srv.Close)
	return c
}

func (c *liveCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.seen...)
}

func (c *liveCapture) waitEvent(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-c.ch:
		if got != want {
			t.Fatalf("endpoint received %q, want %q (all: %v)", got, want, c.snapshot())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("endpoint did not receive %q (all: %v)", want, c.snapshot())
	}
}

func (c *liveCapture) assertSilent(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case got := <-c.ch:
		t.Fatalf("deleted endpoint received %q after the pool transition (all: %v)", got, c.snapshot())
	case <-time.After(d):
	}
}

// TestPoolHealthTrackerFollowsDeletedEndpoint proves the G31 tracker reads
// the server's LIVE dispatcher: after DELETE /api/webhooks/ep-a, a real
// pool transition must deliver to the surviving endpoint and must not
// deliver to the removed one. Before the rebind, the tracker was wired to
// a dispatcher snapshot from startup, so the deleted endpoint still
// received the pool event.
func TestPoolHealthTrackerFollowsDeletedEndpoint(t *testing.T) {
	a := newLiveCapture(t)
	b := newLiveCapture(t)

	cfg := config.DefaultConfig(t.TempDir())
	cfg.Webhooks = []config.WebhookConfig{
		{ID: "ep-a", URL: a.url, Events: []string{webhooks.ProxyPoolExhaustedEvent}},
		{ID: "ep-b", URL: b.url, Events: []string{webhooks.ProxyPoolExhaustedEvent}},
	}
	endpoints := make([]webhooks.Endpoint, 0, len(cfg.Webhooks))
	for _, w := range cfg.Webhooks {
		endpoints = append(endpoints, webhooks.Endpoint{ID: w.ID, URL: w.URL, Events: w.Events})
	}
	d := webhooks.New(endpoints, &http.Client{}, nil)
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithWebhooks(d))
	// Tests deliver to loopback captures; production uses the SSRF-safe
	// egress client, which correctly refuses them.
	srv.webhookClient = &http.Client{}
	ph := webhooks.WireProxyPoolHealth(d)
	srv.SetProxyPoolHealth(ph)

	// Delete ep-a through the real management handler; this must rebuild
	// the live dispatcher and rebind the tracker.
	rec := callWebhookHandler(t, srv, "DELETE", "/api/webhooks/ep-a", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete ep-a status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Drive a real pool transition through the tracker.
	if !ph.MarkExhausted("default", 0) {
		t.Fatal("expected the pool transition to emit")
	}
	b.waitEvent(t, webhooks.ProxyPoolExhaustedEvent)
	// The deleted endpoint must receive nothing, even after a generous
	// window (a stale dispatcher would have delivered within milliseconds).
	a.assertSilent(t, 750*time.Millisecond)
	if got := a.snapshot(); len(got) != 0 {
		t.Fatalf("deleted endpoint received %v, want zero deliveries", got)
	}
}

// TestPoolHealthTrackerFollowsAddedEndpoint proves the rebind is
// bidirectional: after POST /api/webhooks/ep-c, a new pool transition
// delivers to the new endpoint and still skips the deleted one.
func TestPoolHealthTrackerFollowsAddedEndpoint(t *testing.T) {
	a := newLiveCapture(t)
	b := newLiveCapture(t)
	c := newLiveCapture(t)

	cfg := config.DefaultConfig(t.TempDir())
	cfg.Webhooks = []config.WebhookConfig{
		{ID: "ep-a", URL: a.url, Events: []string{webhooks.ProxyPoolExhaustedEvent}},
		{ID: "ep-b", URL: b.url, Events: []string{webhooks.ProxyPoolExhaustedEvent, webhooks.ProxySetAsideEvent}},
	}
	endpoints := make([]webhooks.Endpoint, 0, len(cfg.Webhooks))
	for _, w := range cfg.Webhooks {
		endpoints = append(endpoints, webhooks.Endpoint{ID: w.ID, URL: w.URL, Events: w.Events})
	}
	d := webhooks.New(endpoints, &http.Client{}, nil)
	srv := newTestServer(t, &fakeEngine{}, WithConfig(cfg), WithWebhooks(d))
	// Tests deliver to loopback captures; production uses the SSRF-safe
	// egress client, which correctly refuses them.
	srv.webhookClient = &http.Client{}
	ph := webhooks.WireProxyPoolHealth(d)
	srv.SetProxyPoolHealth(ph)

	// Delete ep-a, then add ep-c to the live config and rebuild the
	// dispatcher the way the management API does. The tracker must follow
	// both directions: the new endpoint receives, the deleted one does not.
	if rec := callWebhookHandler(t, srv, "DELETE", "/api/webhooks/ep-a", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete ep-a status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	srv.cfg.Webhooks = append(srv.cfg.Webhooks, config.WebhookConfig{ID: "ep-c", URL: c.url, Events: []string{webhooks.ProxySetAsideEvent}})
	srv.rebuildWebhookDispatcher()

	// Reset the tracker to a known degraded state and transition it.
	ph.Restore("default")
	if !ph.SetAside("default", "test") {
		t.Fatal("expected the set-aside transition to emit")
	}
	c.waitEvent(t, webhooks.ProxySetAsideEvent)
	b.waitEvent(t, webhooks.ProxySetAsideEvent)
	a.assertSilent(t, 750*time.Millisecond)
	if got := a.snapshot(); len(got) != 0 {
		t.Fatalf("deleted endpoint received %v, want zero deliveries", got)
	}
}
