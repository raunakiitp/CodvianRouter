package webhooks

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type rebindCapture struct {
	mu  sync.Mutex
	url string
	got []string
	ch  chan string
}

func newRebindCapture(t *testing.T) *rebindCapture {
	t.Helper()
	c := &rebindCapture{ch: make(chan string, 16)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Event string `json:"event"`
		}
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		c.got = append(c.got, env.Event)
		c.mu.Unlock()
		select {
		case c.ch <- env.Event:
		default:
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	c.url = srv.URL
	return c
}

// TestRebindFollowsNewDispatcher proves the tracker can be repointed at a
// rebuilt dispatcher without losing state: after Rebind, a transition
// delivers to the new endpoint set and not to the old one.
func TestRebindFollowsNewDispatcher(t *testing.T) {
	oldCap := newRebindCapture(t)
	newCapObj := newRebindCapture(t)

	old := New([]Endpoint{{ID: "old", URL: oldCap.url, Events: []string{ProxySetAsideEvent}}}, &http.Client{}, nil)
	ph := WireProxyPoolHealth(old)
	if !ph.SetAside("p", "first") {
		t.Fatal("first set-aside should emit")
	}
	select {
	case <-oldCap.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("old endpoint did not receive the first set-aside")
	}

	// Rebuild the dispatcher (endpoint deleted, new one added) and rebind.
	updated := New([]Endpoint{{ID: "new", URL: newCapObj.url, Events: []string{ProxySetAsideEvent}}}, &http.Client{}, nil)
	ph.Rebind(updated)
	ph.Restore("p")
	if !ph.SetAside("p", "second") {
		t.Fatal("second set-aside should emit")
	}
	select {
	case ev := <-newCapObj.ch:
		if ev != ProxySetAsideEvent {
			t.Fatalf("new endpoint received %q, want set_aside", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("new endpoint did not receive the post-rebind set-aside")
	}
	// The old endpoint must not receive the second event.
	select {
	case ev := <-oldCap.ch:
		t.Fatalf("old endpoint received %q after rebind, want silence", ev)
	case <-time.After(500 * time.Millisecond):
	}
}
