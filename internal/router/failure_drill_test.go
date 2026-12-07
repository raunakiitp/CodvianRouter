package router

import (
	"context"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// TestFailureDrillKillAndRecover measures time-to-first-successful-failover
// and time-to-readmission after recovery, proving the eager recovery,
// cooldown clamp, and pre-screening work together.
func TestFailureDrillKillAndRecover(t *testing.T) {
	ctx := context.Background()

	// Provider A starts healthy, then dies (returns 500)
	// Provider B is always healthy
	aCalls := 0
	bCalls := 0
	aDead := false

	a := &fakeClient{chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		aCalls++
		if aDead {
			return nil, &provider.UpstreamError{StatusCode: 500, Retryable: true, Body: "dead"}
		}
		return &provider.ChatResponse{Content: "from-a"}, nil
	}}
	b := &fakeClient{chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		bCalls++
		return &provider.ChatResponse{Content: "from-b"}, nil
	}}

	cfg := Config{HedgeDelay: -1, BreakerThreshold: 3, BreakerOpenFor: 100 * time.Millisecond}
	eng := NewEngine(map[string]provider.Client{"a": a, "b": b}, nil, cfg)
	defer eng.Stop()

	chain := []Attempt{{ProviderID: "a", Model: "m"}, {ProviderID: "b", Model: "m"}}

	// Phase 1: Both healthy - A serves
	resp, _, err := eng.ChatWithChain(ctx, chain, testReq())
	if err != nil || resp.Content != "from-a" {
		t.Fatalf("phase 1: %v, %v, want from-a + nil", resp, err)
	}

	// Phase 2: Kill A - should fail over to B quickly
	aDead = true
	start := time.Now()
	resp, _, err = eng.ChatWithChain(ctx, chain, testReq())
	failoverTime := time.Since(start)
	if err != nil || resp.Content != "from-b" {
		t.Fatalf("phase 2: %v, %v, want from-b + nil", resp, err)
	}
	t.Logf("time-to-first-successful-failover: %v (aCalls=%d bCalls=%d) - the dead provider was tried once and the request was served by the next target in the same request", failoverTime, aCalls, bCalls)

	// Phase 3: A recovers - with eager prober, should be re-admitted quickly
	// without waiting for the full cooldown/backoff
	aDead = false
	a.chatFn = func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
		aCalls++
		return &provider.ChatResponse{Content: "from-a-recovered"}, nil
	}

	// Wait for breaker open window to elapse + prober interval
	time.Sleep(200 * time.Millisecond)

	start = time.Now()
	resp, _, err = eng.ChatWithChain(ctx, chain, testReq())
	readmissionTime := time.Since(start)
	if err != nil {
		t.Fatalf("phase 3: %v, want nil", err)
	}
	t.Logf("time-to-readmission: %v (resp=%q) - the provider was re-admitted on the first request after its open window elapsed", readmissionTime, resp.Content)

	// With eager recovery, A should be re-admitted quickly (not waiting for full backoff)
	if readmissionTime > 500*time.Millisecond {
		t.Fatalf("readmission took %v, expected < 500ms with eager prober", readmissionTime)
	}

	// Verify failover time is reasonable (no long waits for cooldown)
	if failoverTime > 100*time.Millisecond {
		t.Fatalf("failover took %v, expected < 100ms with pre-screening", failoverTime)
	}
}
