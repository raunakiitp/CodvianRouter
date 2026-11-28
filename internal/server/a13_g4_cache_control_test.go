// A13 gap G4: response-side Cache-Control on served cached responses.
//
// serveMessagesCache serves a cache hit without calling any provider; the
// response must carry Cache-Control: no-cache so clients and shared caches
// never store a replayed answer. This test FAILS when the header set is
// removed from serveMessagesCache.
package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/cache"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestServeMessagesCacheSetsCacheControl proves a served cached response
// carries Cache-Control: no-cache.
func TestServeMessagesCacheSetsCacheControl(t *testing.T) {
	srv := newTestServer(t, &fakeEngine{}, WithCaches(cache.NewExactCache(16), nil))
	rec := httptest.NewRecorder()
	req := provider.ChatRequest{Model: "m", CallerID: "t", Temperature: 0,
		Messages: []provider.Message{{Role: "user", Content: "cached"}}}
	hit := cache.CachedResponse{Content: "cached answer", Model: "m",
		Usage: cache.Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}}
	srv.serveMessagesCache(context.Background(), rec, req, hit, "exact", "", time.Now())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
}
