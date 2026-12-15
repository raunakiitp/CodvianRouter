// ServeCache on an unwired engine: the flag is set, but no cache
// layers are wired. The cache is therefore NOT live — every
// cacheable request still dials the provider.
//
// Companion control: TestServeCacheWiredEngineServesFromCache proves
// the gate works the other way once layers are installed via
// Engine.SetCaches.
package router

import (
	"context"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

func servecacheUnwiredReq() provider.ChatRequest {
	return provider.ChatRequest{
		Model:       "m",
		CallerID:    "tenant-1",
		Temperature: 0,
		Messages:    []provider.Message{{Role: "user", Content: "what is a mutex?"}},
	}
}

// TestServeCacheUnwiredEngineDialsProviderEveryTime pins the comment on
// Config.ServeCache (internal/router/router.go): ServeCache=true on an
// engine whose exactCache/semanticCache layers are nil serves no hits,
// so two identical cacheable requests dial the provider twice. If the
// cache were live (layers silently wired), the second request would be
// served from cache and the provider would be called once.
func TestServeCacheUnwiredEngineDialsProviderEveryTime(t *testing.T) {
	fc := okClient("live-answer")
	cfg := testConfig()
	cfg.ServeCache = true
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "a", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"a": fc}, nil, cfg)
	if eng.exactCache != nil || eng.semanticCache != nil {
		t.Fatalf("NewEngine wired a cache layer; want both nil so the unwired cache is off")
	}
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		resp, err := eng.Chat(ctx, servecacheUnwiredReq())
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if resp.Content != "live-answer" {
			t.Fatalf("request %d content = %q, want the live answer (unwired cache must not serve)", i, resp.Content)
		}
	}
	if got := fc.chatCalls(); got != 2 {
		t.Fatalf("provider calls = %d, want 2: an unwired cache serves no hits", got)
	}
}

// TestServeCacheWiredEngineServesFromCache is the control: with the
// exact layer wired through SetCaches, the second identical request is
// served from the cache with zero extra provider calls.
func TestServeCacheWiredEngineServesFromCache(t *testing.T) {
	exact := cache.NewExactCache(16)
	fc := okClient("live-answer")
	cfg := testConfig()
	cfg.ServeCache = true
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "a", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"a": fc}, nil, cfg)
	eng.SetCaches(exact, nil)
	req := servecacheUnwiredReq()
	if _, err := eng.Chat(context.Background(), req); err != nil {
		t.Fatalf("first Chat: %v", err)
	}
	if _, err := eng.Chat(context.Background(), req); err != nil {
		t.Fatalf("second Chat: %v", err)
	}
	if got := fc.chatCalls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1 (second request served from the wired cache)", got)
	}
}
