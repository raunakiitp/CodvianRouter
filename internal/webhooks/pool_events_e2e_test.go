package webhooks

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestProxyPoolHealthE2E proves a real pool transition (down then up)
// delivers a webhook to the registered endpoint. The tracker is built
// with WireProxyPoolHealth so the dispatcher's Notify is the real
// delivery path; no sample payload is used.
func TestProxyPoolHealthE2E(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var env struct {
			Event     string         `json:"event"`
			Timestamp string         `json:"timestamp"`
			Data      map[string]any `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		mu.Lock()
		got = append(got, map[string]any{"event": env.Event, "data": env.Data})
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	d := New([]Endpoint{
		{ID: "ep-down", URL: srv.URL, Events: []string{ProxySetAsideEvent, ProxyPoolExhaustedEvent}},
	}, &http.Client{}, nil)
	ph := WireProxyPoolHealth(d)
	ProductionPoolHealth = ph

	// Down: all proxies unhealthy -> pool exhausted -> webhook.
	if !ph.MarkExhausted("pool-1", 0) {
		t.Fatal("first exhaustion should emit")
	}
	// Repeat exhaustion must not re-fire.
	if ph.MarkExhausted("pool-1", 0) {
		t.Fatal("repeat exhaustion must not re-fire")
	}
	// Up: pool recovers -> webhook (proxy.set_aside reason recovered).
	if !ph.Recovered("pool-1") {
		t.Fatal("recovery should emit")
	}
	// Already recovered: no re-fire.
	if ph.Recovered("pool-1") {
		t.Fatal("repeat recovery must not re-fire")
	}

	// Wait for both asynchronous deliveries.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	events := make([]string, 0, len(got))
	for _, g := range got {
		events = append(events, g["event"].(string))
	}
	mu.Unlock()

	want := map[string]bool{ProxyPoolExhaustedEvent: false, ProxySetAsideEvent: false}
	for _, e := range events {
		want[e] = true
	}
	if !want[ProxyPoolExhaustedEvent] || !want[ProxySetAsideEvent] {
		t.Fatalf("missing webhooks: got %v, want both %v", events, want)
	}
}
