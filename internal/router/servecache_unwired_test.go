// ServeCache is kept on Config for source compatibility, but the
// Engine no longer consults any cache: the degrade wrapper is the
// single cache owner and the Engine holds no cache layers at all.
// These guards pin that comment on Config.ServeCache
// (internal/router/router.go): with ServeCache=true, two identical
// cacheable requests still dial the provider twice, exactly as with
// the flag off. If the Engine ever served a hit itself again, the
// second request would be answered from cache and the provider would
// be called once.
package router

import (
	"context"
	"testing"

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

func servecacheDialCount(t *testing.T, serveCache bool) int {
	t.Helper()
	fc := okClient("live-answer")
	cfg := testConfig()
	cfg.ServeCache = serveCache
	cfg.ChainFor = func(model string) []Attempt {
		return []Attempt{{ProviderID: "a", Model: model}}
	}
	eng := NewEngine(map[string]provider.Client{"a": fc}, nil, cfg)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		resp, err := eng.Chat(ctx, servecacheUnwiredReq())
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if resp.Content != "live-answer" {
			t.Fatalf("request %d content = %q, want the live answer (engine cache must not serve)", i, resp.Content)
		}
	}
	return fc.chatCalls()
}

// TestServeCacheFlagDoesNotServeFromEngineCache pins the ServeCache
// comment: setting the flag changes nothing, because the Engine holds
// no cache layers — the degrade wrapper owns caching.
func TestServeCacheFlagDoesNotServeFromEngineCache(t *testing.T) {
	if got := servecacheDialCount(t, true); got != 2 {
		t.Fatalf("provider calls = %d, want 2: ServeCache=true must not serve from an engine cache", got)
	}
}

// TestServeCacheDisabledDialsProviderEveryTime is the control: with
// the flag off the same two requests also dial twice, so the flag
// makes no difference to routing.
func TestServeCacheDisabledDialsProviderEveryTime(t *testing.T) {
	if got := servecacheDialCount(t, false); got != 2 {
		t.Fatalf("provider calls = %d, want 2 with ServeCache off", got)
	}
}
