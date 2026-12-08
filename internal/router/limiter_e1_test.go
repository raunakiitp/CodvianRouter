package router

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/routetrace"
)

// TestDisableAdaptiveLimiter (E1, CHECKLIST 233) is the plumbing
// gate for the limiter-off measurement switch: with
// Config.DisableAdaptiveLimiter the engine carries a nil limiter
// (the adaptive package's fail-open stub — TryAcquire always
// admits, Record no-ops, Snapshot is empty), and by default it
// carries a real Gradient2 limiter. The behavioural proof is the
// E1 bench pair itself: the limiter-off run must show ~0% 502s
// (nothing shed) on the same tree.
func TestDisableAdaptiveLimiter(t *testing.T) {
	off := NewEngine(map[string]provider.Client{}, nil, Config{DisableAdaptiveLimiter: true})
	if off.limiter != nil {
		t.Fatal("DisableAdaptiveLimiter: engine limiter must be nil (fail-open), got a real limiter")
	}
	if got := off.ConcurrencyStats(); len(got) != 0 {
		t.Fatalf("DisableAdaptiveLimiter: ConcurrencyStats = %v, want empty (nil limiter snapshot)", got)
	}
	if !off.limiter.HasHeadroom("x") {
		t.Fatal("nil limiter must always have headroom (fail open)")
	}

	on := NewEngine(map[string]provider.Client{}, nil, Config{})
	if on.limiter == nil {
		t.Fatal("default Config: engine limiter must be a real Gradient2 limiter, got nil")
	}
	if got := on.limiter.Limit("never-used"); got != 200 {
		t.Fatalf("default limiter Limit(never-used) = %v, want initial cap 200", got)
	}
}

// TestNoteSuccessRecordsUpstreamRTT (E1) is a fail-when-removed test proving
// noteSuccess feeds the true upstream RTT (upstreamRttMs, measured around
// client.Chat() only) to the adaptive limiter — not the total attempt time
// (latencyMs, which includes router middleware). If noteSuccess is reverted
// to use latencyMs, the limiter learns an inflated RTT, collapses its
// gradient, and sheds load as http-502. This test constructs an
// attemptResult with latencyMs=1000 but upstreamRttMs=1; with the fix the
// limiter records ~1ms, without it ~1000ms.
func TestNoteSuccessRecordsUpstreamRTT(t *testing.T) {
	eng := NewEngine(
		map[string]provider.Client{"p": &fakeClient{}},
		nil,
		Config{},
	)

	res := attemptResult{
		att:           Attempt{ProviderID: "p", Model: "m"},
		latencyMs:     1000, // 1 s total attempt time (includes middleware)
		upstreamRttMs: 1,    // 1 ms true upstream RTT
		called:        true,
	}

	eng.noteSuccess(&routetrace.RouteTrace{}, res, provider.ChatRequest{})

	st, ok := eng.limiter.StateFor("p")
	if !ok {
		t.Fatal("limiter has no state for provider p")
	}

	if st.RTTMs > 5 {
		t.Fatalf("limiter RTTMs = %.1f, want close to upstreamRttMs (1ms); noteSuccess may be recording latencyMs (1000ms) instead of upstreamRttMs", st.RTTMs)
	}
}
