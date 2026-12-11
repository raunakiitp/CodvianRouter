// Integration tests: the REAL HTTP server surface over the REAL
// routing engine, with the engine's provider client pointed at a local
// stub upstream over the actual OpenAI wire — no fake engine. This
// exercises startup, routing, auth and the full chat path (including
// SSE streaming) exactly as a request travels in production, minus
// the real upstream credentials.
package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
)

// stubUpstream is a local OpenAI-wire upstream: it verifies the
// Authorization header and model it received, and answers chat
// completions (streaming and not) with fixed content and usage.
type stubUpstream struct {
	mu        sync.Mutex
	auth      []string
	models    []string
	chatCalls int
	failNext  bool
}

func (s *stubUpstream) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.Error(w, `{"error":{"message":"no such endpoint"}}`, http.StatusNotFound)
			return
		}
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.chatCalls++
		fail := s.failNext
		s.mu.Unlock()

		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request body", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.models = append(s.models, req.Model)
		s.mu.Unlock()

		if fail {
			http.Error(w, `{"error":{"message":"upstream exploded"}}`, http.StatusInternalServerError)
			return
		}

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta map[string]any) string {
				b, _ := json.Marshal(map[string]any{
					"id": "chatcmpl-stub", "object": "chat.completion.chunk", "model": req.Model,
					"choices": []map[string]any{{"index": 0, "delta": delta}},
				})
				return "data: " + string(b) + "\n\n"
			}
			_, _ = fmt.Fprint(w, chunk(map[string]any{"role": "assistant"}))
			_, _ = fmt.Fprint(w, chunk(map[string]any{"content": "he"}))
			_, _ = fmt.Fprint(w, chunk(map[string]any{"content": "llo"}))
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"chatcmpl-stub","object":"chat.completion","model":"`+req.Model+`",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"stub says hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":4,"total_tokens":9}}`)
	})
}

func (s *stubUpstream) sawAuth() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auth...)
}

func (s *stubUpstream) sawModels() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.models...)
}

// newStubEngine builds the REAL routing engine over one stub-upstream
// provider client (real HTTP wire, real SSE parsing).
func newStubEngine(t *testing.T, upstreamURL string) *router.Engine {
	t.Helper()
	client, err := provider.NewClient(upstreamURL, "sk-stub",
		provider.WithWireFormat(provider.WireFormatOpenAI),
		provider.WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("provider client: %v", err)
	}
	return router.NewEngine(map[string]provider.Client{"stub": client}, nil, router.Config{
		MaxAttempts:      2,
		HedgeDelay:       -1,
		BackoffBase:      time.Millisecond,
		BackoffMax:       5 * time.Millisecond,
		BreakerThreshold: 5,
		BreakerOpenFor:   time.Minute,
		RetryAfterCap:    30 * time.Second,
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "stub", Model: model}}
		},
	})
}

// TestIntegrationChatThroughStubUpstream: a real POST /v1/chat/completions
// travels server auth → engine → provider client (HTTP wire) → stub
// upstream and back, with the upstream content and usage surfaced.
func TestIntegrationChatThroughStubUpstream(t *testing.T) {
	up := &stubUpstream{}
	upstream := httptest.NewServer(up.handler())
	defer upstream.Close()

	srv := newTestServer(t, newStubEngine(t, upstream.URL))
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"stub-model","messages":[{"role":"user","content":"hi"}]}`, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s; want 200", rec.Code, rec.Body.String())
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not chat JSON: %v\n%s", err, rec.Body.String())
	}
	if len(resp.Choices) == 0 || resp.Choices[0].Message.Content != "stub says hi" {
		t.Errorf("content = %+v; want the stub upstream's answer", resp.Choices)
	}
	if resp.Usage.TotalTokens != 9 {
		t.Errorf("usage.total_tokens = %d; want the upstream-reported 9", resp.Usage.TotalTokens)
	}
	auths := up.sawAuth()
	if len(auths) != 1 || auths[0] != "Bearer sk-stub" {
		t.Errorf("upstream Authorization = %v; want exactly one Bearer sk-stub", auths)
	}
	if models := up.sawModels(); len(models) != 1 || models[0] != "stub-model" {
		t.Errorf("upstream models = %v; want [stub-model]", models)
	}
}

// TestIntegrationChatAuthEnforced: without a gateway key — or with the
// wrong one — the chat route refuses before the engine is reached.
func TestIntegrationChatAuthEnforced(t *testing.T) {
	up := &stubUpstream{}
	upstream := httptest.NewServer(up.handler())
	defer upstream.Close()

	srv := newTestServer(t, newStubEngine(t, upstream.URL))
	for _, key := range []string{"", "wrong-key"} {
		rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
			`{"model":"stub-model","messages":[{"role":"user","content":"hi"}]}`, key)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d; want 401", key, rec.Code)
		}
	}
	if got := len(up.sawAuth()); got != 0 {
		t.Errorf("the stub upstream saw %d calls from unauthenticated requests; want 0", got)
	}
}

// TestIntegrationChatStreamThroughStubUpstream: the streaming path is
// real SSE end to end — text/event-stream on the wire, the stub's
// deltas replayed in order, terminated by [DONE].
func TestIntegrationChatStreamThroughStubUpstream(t *testing.T) {
	up := &stubUpstream{}
	upstream := httptest.NewServer(up.handler())
	defer upstream.Close()

	srv := newTestServer(t, newStubEngine(t, upstream.URL))
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"stub-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s; want 200", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q; want text/event-stream", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{"he", "llo", "data: [DONE]"} {
		if !strings.Contains(body, want) {
			t.Errorf("SSE body missing %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "data: ") < 3 {
		t.Errorf("SSE body has %d data events; want the role + two content deltas", strings.Count(body, "data: "))
	}
}

// TestIntegrationUpstreamFailureSurfacesAsServerError: when the only
// provider 500s every attempt, the client gets a 5xx error envelope —
// never a fabricated 200.
func TestIntegrationUpstreamFailureSurfacesAsServerError(t *testing.T) {
	up := &stubUpstream{failNext: true}
	upstream := httptest.NewServer(up.handler())
	defer upstream.Close()

	srv := newTestServer(t, newStubEngine(t, upstream.URL))
	rec := doReq(t, srv, http.MethodPost, "/v1/chat/completions",
		`{"model":"stub-model","messages":[{"role":"user","content":"hi"}]}`, "test-key-123")
	if rec.Code < 500 || rec.Code > 599 {
		t.Fatalf("status = %d; want a 5xx for a failed upstream", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "error") {
		t.Errorf("body = %s; want an error envelope", rec.Body.String())
	}
	if calls := len(up.sawAuth()); calls == 0 {
		t.Error("the upstream was never called; the failure was fabricated locally")
	}
}

// TestIntegrationStartupSurfaces: on the live mux, the health probe
// and the dashboard feed answer exactly as in production.
func TestIntegrationStartupSurfaces(t *testing.T) {
	upstream := httptest.NewServer((&stubUpstream{}).handler())
	defer upstream.Close()

	srv := newTestServer(t, newStubEngine(t, upstream.URL))

	rec := doReq(t, srv, http.MethodGet, "/healthz", "", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"ok"}` {
		t.Errorf("healthz = (%d, %s); want (200, {\"status\":\"ok\"})", rec.Code, rec.Body.String())
	}

	rec = doReq(t, srv, http.MethodGet, "/dashboard", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d; want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Codvian Router") {
		t.Error("dashboard does not name the product")
	}
}

// Compile-time guard: the real engine satisfies the server's engine
// interface (this is what the integration above proves at runtime).
var _ Engine = (*router.Engine)(nil)
