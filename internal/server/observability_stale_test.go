// Package server_test (external): it can import both server and
// degrade without an import cycle (degrade imports server), which is
// exactly what proving the production stack needs — the serving engine
// in cmd/codvian-router/main.go is degrade.WrapWithSemantic(...),
// i.e. a *degrade.StaleEngine (possibly wrapped by
// degrade.WithSavings), handed to server as server.Engine.
package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/degrade"
	"github.com/raunakiitp/codvian-router/internal/ledger"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/router"
	"github.com/raunakiitp/codvian-router/internal/server"
)

// obsStack builds the production serving stack verbatim: a real router
// engine over a real ledger and a static upstream, wrapped by
// degrade.WrapWithSemantic (serve mode), exactly as
// cmd/codvian-router/main.go wires it. The server then sees a
// *degrade.StaleEngine (possibly savings-wrapped) as s.engine, so the
// observability feed's interface probe reaches StaleEngine's
// delegating accessors — if they exist.
func obsStack(t *testing.T) *server.Server {
	t.Helper()
	led, err := ledger.Open(t.TempDir() + "/ledger.db")
	if err != nil {
		t.Fatalf("ledger.Open: %v", err)
	}
	t.Cleanup(func() { _ = led.Close() })

	eng := router.NewEngine(map[string]provider.Client{
		"mock": &obsStreamingClient{content: "ok"},
	}, led, router.Config{
		MaxAttempts:      3,
		HedgeDelay:       -1,
		BackoffBase:      time.Millisecond,
		BackoffMax:       5 * time.Millisecond,
		BreakerThreshold: 5,
		BreakerOpenFor:   time.Minute,
		RetryAfterCap:    30 * time.Second,
		ChainFor: func(model string) []router.Attempt {
			return []router.Attempt{{ProviderID: "mock", Model: model}}
		},
	})
	serving := degrade.WrapWithSemantic(eng, nil, nil, degrade.DefaultPolicy())
	srv := server.New(serving,
		server.WithStaticKeys("test-key-123"),
		server.WithLogger(log.New(io.Discard, "", 0)),
	)
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// obsStreamingClient answers every request and delivers one content
// delta on the stream, so the first content byte reaches the client
// and the engine's onCommit (recordTTFT + ledger attempt) fires.
type obsStreamingClient struct{ content string }

func (c *obsStreamingClient) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: c.content}, nil
}
func (c *obsStreamingClient) ChatStream(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
	if err := onDelta(c.content); err != nil {
		return nil, err
	}
	return &provider.ChatResponse{Content: c.content}, nil
}
func (c *obsStreamingClient) ListModels(ctx context.Context) ([]string, error) { return nil, nil }
func (c *obsStreamingClient) TestKey(ctx context.Context) error                { return nil }

func obsPost(t *testing.T, srv *server.Server, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, path, rdr)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	srv.FlushAccessLog()
	return rec
}

func obsGet(t *testing.T, srv *server.Server, path, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	srv.FlushAccessLog()
	return rec
}

// obsFeed decodes GET /dashboard/observability into plain floats so the
// test is not coupled to the unexported observabilityResponse type.
func obsFeed(t *testing.T, srv *server.Server) map[string]any {
	t.Helper()
	rec := obsGet(t, srv, "/dashboard/observability", "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard/observability status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode observability: %v (body %s)", err, rec.Body.String())
	}
	return m
}

// TestOpenStackObservabilityGuard is the open-stack guard for PR #426:
// the production stack (real router engine + real ledger +
// degrade.StaleEngine, wired like serve mode) serves real HTTP traffic,
// and GET /dashboard/observability must report the real engine's live
// accessor values — not constant zeros.
//
// Phase 1 (before traffic): honest zeros — nothing has run yet.
// Phase 2 (after one real streaming chat request): the feed numbers
// move — ledger_record_attempts > 0 and predictive_ttft non-empty.
//
// Bite proof (executed against production code, not a test seam):
//   - neutralize: stub StaleEngine's five delegating accessors to the
//     zero state in internal/degrade/degrade.go -> this guard FAILS
//     (feed stays at zero after real traffic), exit code != 0;
//   - restore: put the delegation back -> this guard PASSES, exit 0.
//
// Both runs and their real exit codes are recorded in PR #426's
// correction-round evidence.
func TestOpenStackObservabilityGuard(t *testing.T) {
	srv := obsStack(t)

	// --- Phase 1: before traffic the feed answers honest zeros. ---
	before := obsFeed(t, srv)
	if got := before["ledger_record_attempts"]; got != float64(0) {
		t.Fatalf("ledger_record_attempts = %v before traffic, want 0", got)
	}
	if ttft, _ := before["predictive_ttft"].([]any); len(ttft) != 0 {
		t.Fatalf("predictive_ttft = %d entries before traffic, want 0", len(ttft))
	}

	// --- Phase 2: one real streaming request through the production stack. ---
	body := `{"model":"mock","messages":[{"role":"user","content":"hi"}],"stream":true}`
	rec := obsPost(t, srv, "/v1/chat/completions", body, "test-key-123")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	// --- Phase 3: the feed must now reflect the real traffic. ---
	after := obsFeed(t, srv)
	attempts, _ := after["ledger_record_attempts"].(float64)
	if attempts <= 0 {
		t.Fatalf("ledger_record_attempts = %v after one real request, want > 0 (feed still reads zero: delegation not reaching the engine)", attempts)
	}
	ttft, _ := after["predictive_ttft"].([]any)
	if len(ttft) == 0 {
		t.Fatal("predictive_ttft empty after a real streamed request, want at least one provider entry (feed still reads zero)")
	}
	entry, _ := ttft[0].(map[string]any)
	samples, _ := entry["samples"].(float64)
	if samples <= 0 {
		t.Fatalf("predictive_ttft[0].samples = %v, want > 0", samples)
	}
}
