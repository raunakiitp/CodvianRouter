// Integration tests for the routing engine over a REAL HTTP wire: the
// provider clients here are genuine OpenAI-wire HTTP clients pointed
// at a local stub upstream, so DNS-less localhost dialling, header
// forwarding, SSE parsing and usage aggregation all run exactly as in
// production. The engine-level tests elsewhere use in-memory fakes;
// these prove the wire.
package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// wireUpstream is one stub provider on the OpenAI wire. It counts its
// chat calls, records the Authorization header and model of every
// call, and can be told to fail.
type wireUpstream struct {
	mu        sync.Mutex
	calls     int
	auths     []string
	failCount int // fail the first N calls with 500
}

func (u *wireUpstream) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.calls++
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		fail := u.calls <= u.failCount
		u.mu.Unlock()

		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if fail {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, `{"error":{"message":"wire stub exploded"}}`)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta map[string]any) string {
				b, _ := json.Marshal(map[string]any{
					"id": "cmpl-wire", "object": "chat.completion.chunk", "model": req.Model,
					"choices": []map[string]any{{"index": 0, "delta": delta}},
				})
				return "data: " + string(b) + "\n\n"
			}
			_, _ = fmt.Fprint(w, chunk(map[string]any{"content": "wire "}))
			_, _ = fmt.Fprint(w, chunk(map[string]any{"content": "hello"}))
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"cmpl-wire","object":"chat.completion","model":"`+req.Model+`",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"wire says hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`)
	})
}

func (u *wireUpstream) callCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

func (u *wireUpstream) authHeaders() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

// newWireEngine builds a real engine over the given stub upstreams.
// chain lists the provider ids in failover order.
func newWireEngine(t *testing.T, chain []string, urls map[string]string) *Engine {
	t.Helper()
	clients := map[string]provider.Client{}
	for id, url := range urls {
		c, err := provider.NewClient(url, "sk-wire-"+id,
			provider.WithWireFormat(provider.WireFormatOpenAI),
			provider.WithAllowPrivateDestinations(true))
		if err != nil {
			t.Fatalf("provider client %s: %v", id, err)
		}
		clients[id] = c
	}
	return NewEngine(clients, nil, Config{
		MaxAttempts:      len(chain),
		HedgeDelay:       -1,
		BackoffBase:      time.Millisecond,
		BackoffMax:       5 * time.Millisecond,
		BreakerThreshold: 5,
		BreakerOpenFor:   time.Minute,
		RetryAfterCap:    30 * time.Second,
		ChainFor: func(model string) []Attempt {
			out := make([]Attempt, 0, len(chain))
			for _, id := range chain {
				out = append(out, Attempt{ProviderID: id, Model: model})
			}
			return out
		},
	})
}

func wireRequest(model string) provider.ChatRequest {
	return provider.ChatRequest{
		Model:    model,
		Messages: []provider.Message{{Role: "user", Content: "wire integration"}},
	}
}

// TestEngineChatOverRealWire: the engine's chat path dialled the real
// HTTP upstream with the provider's credentials and surfaced its
// content and reported usage verbatim.
func TestEngineChatOverRealWire(t *testing.T) {
	up := &wireUpstream{}
	srv := httptest.NewServer(up.handler())
	defer srv.Close()

	eng := newWireEngine(t, []string{"only"}, map[string]string{"only": srv.URL})
	resp, err := eng.Chat(context.Background(), wireRequest("wire-model"))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "wire says hi" {
		t.Errorf("Content = %q; want the upstream answer", resp.Content)
	}
	if resp.Usage.TotalTokens != 18 || resp.Usage.PromptTokens != 11 || resp.Usage.CompletionTokens != 7 {
		t.Errorf("Usage = %+v; want the upstream-reported 11/7/18", resp.Usage)
	}
	auths := up.authHeaders()
	if len(auths) != 1 || auths[0] != "Bearer sk-wire-only" {
		t.Errorf("upstream Authorization = %v; want exactly one Bearer sk-wire-only", auths)
	}
}

// TestEngineStreamOverRealWire: the engine's stream path parses the
// upstream's real SSE frames into deltas and returns the final
// response.
func TestEngineStreamOverRealWire(t *testing.T) {
	up := &wireUpstream{}
	srv := httptest.NewServer(up.handler())
	defer srv.Close()

	eng := newWireEngine(t, []string{"only"}, map[string]string{"only": srv.URL})
	var deltas []string
	resp, err := eng.ChatStream(context.Background(), wireRequest("wire-model"), func(d string) error {
		deltas = append(deltas, d)
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if strings.Join(deltas, "") != "wire hello" {
		t.Errorf("deltas = %q; want wire hello", deltas)
	}
	if resp == nil {
		t.Fatal("final response = nil")
	}
	if up.callCount() != 1 {
		t.Errorf("upstream calls = %d; want 1", up.callCount())
	}
}

// TestEngineFailsOverToNextProviderOnUpstream500: a 500 from the first
// provider moves the attempt to the second — the client sees the
// healthy provider's answer, and the failed provider was tried once.
func TestEngineFailsOverToNextProviderOnUpstream500(t *testing.T) {
	bad := &wireUpstream{failCount: 1}
	good := &wireUpstream{}
	badSrv := httptest.NewServer(bad.handler())
	defer badSrv.Close()
	goodSrv := httptest.NewServer(good.handler())
	defer goodSrv.Close()

	eng := newWireEngine(t, []string{"bad", "good"}, map[string]string{
		"bad": badSrv.URL, "good": goodSrv.URL,
	})
	resp, err := eng.Chat(context.Background(), wireRequest("wire-model"))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "wire says hi" {
		t.Errorf("Content = %q; want the healthy provider's answer", resp.Content)
	}
	if bad.callCount() != 1 {
		t.Errorf("failed provider calls = %d; want exactly 1 before failover", bad.callCount())
	}
	if good.callCount() != 1 {
		t.Errorf("healthy provider calls = %d; want 1", good.callCount())
	}
	if auths := bad.authHeaders(); len(auths) != 1 || auths[0] != "Bearer sk-wire-bad" {
		t.Errorf("failed provider saw Authorization %v; want the bad provider's own key", auths)
	}
}

// TestEngineAllProvidersDownIsHonest: when every provider in the chain
// 500s, the engine returns an error — never a fabricated success.
func TestEngineAllProvidersDownIsHonest(t *testing.T) {
	bad1 := &wireUpstream{failCount: 99}
	bad2 := &wireUpstream{failCount: 99}
	s1 := httptest.NewServer(bad1.handler())
	defer s1.Close()
	s2 := httptest.NewServer(bad2.handler())
	defer s2.Close()

	eng := newWireEngine(t, []string{"bad1", "bad2"}, map[string]string{
		"bad1": s1.URL, "bad2": s2.URL,
	})
	resp, err := eng.Chat(context.Background(), wireRequest("wire-model"))
	if err == nil {
		t.Fatalf("Chat = (%+v, nil); want an error when every upstream fails", resp)
	}
	if resp != nil {
		t.Errorf("resp = %+v; want nil on total failure", resp)
	}
	if bad1.callCount() != 1 || bad2.callCount() != 1 {
		t.Errorf("calls = bad1:%d bad2:%d; want one attempt per provider", bad1.callCount(), bad2.callCount())
	}
}
