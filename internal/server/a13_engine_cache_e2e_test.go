// A13 Stream A (gap H1) e2e through the running server: a repeated request
// is served from the degrade wrapper's cache layer with the hit recorded
// (X-Codvian-Cache header) and no second provider call.
//
// The degrade wrapper is the single honest cache owner in production
// (main.go wires degrade.WrapWithSemantic with the exact and semantic
// stores); router.Engine.SetCaches / LastCacheHit / ClearLastCacheHit are
// dead accessors and were removed. This test exercises the real serving
// path, not the bare engine.
package server_test

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/degrade"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/server"
)

type e2eCacheLedger struct{}

func (e2eCacheLedger) RecordAttempt(providerID, model string, ok bool, _ int64, _ provider.Usage) {}

func TestE2ERepeatedRequestServedFromCache(t *testing.T) {
	var chatHits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-x","object":"chat.completion","model":"e2e-model","choices":[{"message":{"role":"assistant","content":"e2e answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer up.Close()

	client, err := provider.NewClient(up.URL, "test-key", provider.WithTimeout(2*time.Second), provider.WithAllowPrivateDestinations(true))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	eng := router.NewEngine(map[string]provider.Client{"mock": client}, e2eCacheLedger{}, router.Config{
		Strategy: "cheapest", MaxAttempts: 5, HedgeDelay: -1,
		BackoffBase: time.Millisecond, BackoffMax: 5 * time.Millisecond,
		BreakerThreshold: 5, BreakerOpenFor: time.Minute, RetryAfterCap: 30 * time.Second,
		ChainFor: func(m string) []router.Attempt {
			if m != "e2e-model" {
				return nil
			}
			return []router.Attempt{{ProviderID: "mock", Model: "e2e-model"}}
		},
	})

	// Production cache installation: degrade wrapper owns the caches.
	serving := degrade.WrapWithSemantic(eng, cache.NewExactCache(500), cache.NewLocalSemanticCache(), degrade.Policy{
		Enabled: true, AllowStale: true, ServeCache: true,
	})

	srv := server.New(serving,
		server.WithStaticKeys("test-key-123"),
		server.WithTimeout(10*time.Second),
		server.WithLogger(log.New(io.Discard, "", 0)))

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-key-123")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	body := `{"model":"e2e-model","messages":[{"role":"user","content":"same question"}]}`

	first := post(body)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	if got := chatHits.Load(); got != 1 {
		t.Fatalf("mock chat hits after first = %d, want 1", got)
	}

	second := post(body)
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	// Second request served from cache: no provider call, hit header recorded.
	if got := chatHits.Load(); got != 1 {
		t.Fatalf("mock chat hits after second = %d, want still 1 (cache served it)", got)
	}
	if got := second.Header().Get("X-Codvian-Cache"); got == "" {
		t.Errorf("X-Codvian-Cache absent on the cached response")
	}

	var out struct {
		Choices []struct {
			Message provider.Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &out); err != nil || len(out.Choices) != 1 || out.Choices[0].Message.Content != "e2e answer" {
		t.Fatalf("second body = %s, want the cached answer", second.Body.String())
	}
}
