// M4.7a — predictive TTFT breaker (skip a target whose mean
// time-to-first-byte exceeds PredictiveTtftMs; min 5 samples).
package router

import (
	"context"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// slowFirstByteStream streams after d — its TTFT is ~d. Its Chat
// path serves the same content immediately (chat has no TTFT).
//
// The delay is taken on the engine's clock seam (see clock.go): the
// same fake clock the engine measures the TTFT on, so the sample is
// exactly d and the test costs no wall time.
func slowFirstByteStream(clk *fakeClock, d time.Duration, content string) *fakeClient {
	return &fakeClient{
		chatFn: func(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
			return &provider.ChatResponse{Content: content}, nil
		},
		streamFn: func(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
			timer := clk.newTimer(d)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C():
			}
			if onDelta != nil {
				if err := onDelta(content); err != nil {
					return nil, err
				}
			}
			return &provider.ChatResponse{Content: content}, nil
		}}
}

// drainStream drains a stream channel, returning the joined deltas.
func drainStream(t *testing.T, ch <-chan StreamEvent) string {
	t.Helper()
	var got string
	for ev := range ch {
		if ev.Err != nil {
			t.Fatalf("stream error: %v", ev.Err)
		}
		got += ev.Delta
	}
	return got
}

// seedTTFT streams n times from provider a (TTFT ~d each) so the
// predictor has n samples.
func seedTTFT(t *testing.T, eng *Engine, chain []Attempt, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		ch, err := eng.ChatStreamWithChain(context.Background(), chain, coolReq("m"))
		if err != nil {
			t.Fatalf("seed stream %d start: %v", i+1, err)
		}
		drainStream(t, ch)
	}
}

// ttftEngine builds an engine on a fake clock with a slow provider "a"
// whose first byte lands after d, and a fast sibling "b".
func ttftEngine(t *testing.T, d time.Duration, cfg Config) (*Engine, *fakeClock, *fakeClient, *fakeClient) {
	t.Helper()
	clk, _, seam := newFakeClockSeam()
	driveFakeClock(t, clk)
	a := slowFirstByteStream(clk, d, "slow")
	b := okClient("bee")
	eng := NewEngine(map[string]provider.Client{"a": a, "b": b}, nil, cfg)
	eng.clock = seam
	return eng, clk, a, b
}

// TestPredictiveTTFTSkipsSlowTarget: 5 streams at ~300 ms TTFT from
// A, threshold 100 ms — the next chat request skips A and serves
// from B without dialling A at all.
func TestPredictiveTTFTSkipsSlowTarget(t *testing.T) {
	ctx := context.Background()
	eng, _, a, b := ttftEngine(t, 300*time.Millisecond, Config{HedgeDelay: -1, PredictiveTtftMs: 100})
	seedTTFT(t, eng, chainFor("a"), 5)
	if avg, n := eng.PredictiveTTFT("a"); n != 5 || avg != 300 {
		t.Fatalf("PredictiveTTFT(a) = %.1f ms / %d samples, want exactly 300 ms / 5", avg, n)
	}
	resp, trace, err := eng.ChatWithChain(ctx, chainFor("a", "b"), coolReq("m"))
	if err != nil || resp.Content != "bee" {
		t.Fatalf("chat = %v, %v, want bee + nil (slow A skipped)", resp, err)
	}
	if got := a.chatCalls(); got != 0 {
		t.Fatalf("provider A chat-called %d times, want 0 (predicted slow, never dialled)", got)
	}
	if got := b.chatCalls(); got != 1 {
		t.Fatalf("provider B chat-called %d times, want 1", got)
	}
	found := false
	for _, att := range trace.Attempts {
		if att.Outcome == "skipped_predictive_ttft" && att.Provider == "a" {
			found = true
		}
	}
	if !found {
		t.Fatalf("trace has no skipped_predictive_ttft for A (outcomes: %v)", trace.Attempts)
	}
}

// TestPredictiveTTFTNeedsFiveSamples: 4 slow streams are not enough
// to trust the prediction — A still serves.
func TestPredictiveTTFTNeedsFiveSamples(t *testing.T) {
	ctx := context.Background()
	eng, _, _, _ := ttftEngine(t, 300*time.Millisecond, Config{HedgeDelay: -1, PredictiveTtftMs: 100})
	seedTTFT(t, eng, chainFor("a"), 4)
	resp, _, err := eng.ChatWithChain(ctx, chainFor("a", "b"), coolReq("m"))
	if err != nil || resp.Content != "slow" {
		t.Fatalf("chat = %v, %v, want slow + nil (4 samples: prediction not trusted yet)", resp, err)
	}
	if got := engLastClientCalls(t, eng, "a"); got != 1 {
		t.Fatalf("provider A chat-called %d times, want 1", got)
	}
}

// TestPredictiveTTFTLoneSlowProviderServes: a slow provider with no
// alternative still serves — slow beats failing.
func TestPredictiveTTFTLoneSlowProviderServes(t *testing.T) {
	ctx := context.Background()
	clk, _, seam := newFakeClockSeam()
	driveFakeClock(t, clk)
	a := slowFirstByteStream(clk, 300*time.Millisecond, "slow")
	eng := NewEngine(map[string]provider.Client{"a": a}, nil, Config{HedgeDelay: -1, PredictiveTtftMs: 100})
	eng.clock = seam
	seedTTFT(t, eng, chainFor("a"), 5)
	resp, _, err := eng.ChatWithChain(ctx, chainFor("a"), coolReq("m"))
	if err != nil || resp.Content != "slow" {
		t.Fatalf("chat = %v, %v, want slow + nil (lone provider serves despite the prediction)", resp, err)
	}
}

// TestPredictiveTTFTRecovery: a provider that recovers is
// un-skipped — 5 slow samples (300 ms) then 15 fast ones bring
// the 20-sample mean to ~75 ms, below the 100 ms threshold.
func TestPredictiveTTFTRecovery(t *testing.T) {
	ctx := context.Background()
	eng, _, a, _ := ttftEngine(t, 300*time.Millisecond, Config{HedgeDelay: -1, PredictiveTtftMs: 100})
	seedTTFT(t, eng, chainFor("a"), 5)
	// Fast streams: swap in a fast streamer for the same provider.
	// The swap goes through the fake client's lock, so the write
	// cannot race the provider goroutine's read of the handler.
	a.setStreamFn(func(ctx context.Context, req provider.ChatRequest, onDelta func(string) error) (*provider.ChatResponse, error) {
		if onDelta != nil {
			if err := onDelta("fast"); err != nil {
				return nil, err
			}
		}
		return &provider.ChatResponse{Content: "fast"}, nil
	})
	seedTTFT(t, eng, chainFor("a"), 15)
	if avg, n := eng.PredictiveTTFT("a"); n != 20 || avg != 75 {
		t.Fatalf("PredictiveTTFT(a) after recovery = %.1f ms / %d samples, want exactly 75 ms / 20", avg, n)
	}
	resp, _, err := eng.ChatWithChain(ctx, chainFor("a", "b"), coolReq("m"))
	if err != nil || resp.Content != "slow" {
		t.Fatalf("chat = %v, %v, want slow + nil (recovered provider serves again)", resp, err)
	}
}

// TestPredictiveTTFTOffByDefault: with PredictiveTtftMs 0 a slow
// provider is never skipped, however many slow samples exist.
func TestPredictiveTTFTOffByDefault(t *testing.T) {
	ctx := context.Background()
	eng, _, _, _ := ttftEngine(t, 300*time.Millisecond, Config{HedgeDelay: -1})
	seedTTFT(t, eng, chainFor("a"), 5)
	resp, _, err := eng.ChatWithChain(ctx, chainFor("a", "b"), coolReq("m"))
	if err != nil || resp.Content != "slow" {
		t.Fatalf("chat = %v, %v, want slow + nil (predictor off by default)", resp, err)
	}
}

// TestTTFTStatsRing: the rolling window keeps the newest 20
// samples — the mean follows the recent streams, not ancient ones.
func TestTTFTStatsRing(t *testing.T) {
	s := &ttftStats{}
	for i := 0; i < 20; i++ {
		s.add(300 * time.Millisecond)
	}
	for i := 0; i < 20; i++ {
		s.add(10 * time.Millisecond)
	}
	avg, n := s.avg()
	if n != 20 || avg != 10*time.Millisecond {
		t.Fatalf("ring avg = %v / %d, want 10ms / 20 (old samples aged out)", avg, n)
	}
	s.add(50 * time.Millisecond)
	avg, n = s.avg()
	if n != 20 || avg != 12*time.Millisecond {
		t.Fatalf("ring avg after one more = %v / %d, want 12ms / 20", avg, n)
	}
}

// TestRecordTTFTAndAllTTFTStatsBoundary: the exported recording
// path and the dashboard accessor agree exactly — mean and sample
// count per provider, providers with no recorded samples absent,
// negative samples never recorded.
func TestRecordTTFTAndAllTTFTStatsBoundary(t *testing.T) {
	eng := &Engine{ttft: make(map[string]*ttftStats)}
	if got := eng.AllTTFTStats(); len(got) != 0 {
		t.Fatalf("AllTTFTStats on a fresh engine = %+v, want empty", got)
	}
	eng.RecordTTFT("prov-a", 300*time.Millisecond)
	eng.RecordTTFT("prov-a", 100*time.Millisecond)
	eng.RecordTTFT("prov-b", 50*time.Millisecond)
	eng.RecordTTFT("prov-c", -time.Millisecond)
	// A provider entry with zero samples must not appear.
	eng.ttft["prov-empty"] = &ttftStats{}

	stats := eng.AllTTFTStats()
	if len(stats) != 2 {
		t.Fatalf("AllTTFTStats = %+v, want exactly prov-a and prov-b", stats)
	}
	byID := make(map[string]TTFTStat, len(stats))
	for _, st := range stats {
		byID[st.ProviderID] = st
	}
	if a := byID["prov-a"]; a.Samples != 2 || a.AvgMs != 200 {
		t.Fatalf("prov-a stat = %+v, want 2 samples at exactly 200ms mean", a)
	}
	if b := byID["prov-b"]; b.Samples != 1 || b.AvgMs != 50 {
		t.Fatalf("prov-b stat = %+v, want 1 sample at exactly 50ms mean", b)
	}
	if _, ok := byID["prov-c"]; ok {
		t.Fatalf("prov-c present in %+v; a negative sample must never record", stats)
	}
	if _, ok := byID["prov-empty"]; ok {
		t.Fatalf("prov-empty present in %+v; zero-sample providers must not appear", stats)
	}
}
