// G18 acceptance: session-dedup is wired into the named-mode layer.
// DefaultAvailability().SessionDedup reports TRUE (the engine exists
// and runs in the pipelines; without a configured store the step
// no-ops), and every named mode that should dedup includes the
// session-dedup step in its pipeline: standard, aggressive, ultra and
// stacked. lite stays the pure sector-baseline lossless 3-step, rtk is
// exactly the filter, off is nothing. The mode layer drives the SAME
// engine as the server pre-pass (DeduplicateSession), never a
// duplicate implementation.
package compress

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

func TestNamedModeSessionDedup(t *testing.T) {
	avail := DefaultAvailability()
	if !avail.SessionDedup {
		t.Fatalf("DefaultAvailability().SessionDedup = false, want true: the engine is wired")
	}

	withDedup := []Mode{ModeStandard, ModeAggressive, ModeUltra, ModeStacked}
	for _, mode := range withDedup {
		p, err := ResolveMode(mode, 1000, avail)
		if err != nil {
			t.Fatalf("ResolveMode(%s): %v", mode, err)
		}
		if !p.Available {
			t.Fatalf("mode %s unavailable after wiring session-dedup: %v", mode, p.Unavailable)
		}
		found := false
		for _, s := range p.Steps {
			if s.Engine == EngineSessionDedup {
				found = true
				if !s.Available {
					t.Fatalf("mode %s lists session-dedup but marks it unavailable", mode)
				}
			}
		}
		if !found {
			t.Fatalf("mode %s pipeline has no session-dedup step", mode)
		}
	}

	withoutDedup := []Mode{ModeOff, ModeLite, ModeRTK}
	for _, mode := range withoutDedup {
		p, err := ResolveMode(mode, 1000, avail)
		if err != nil {
			t.Fatalf("ResolveMode(%s): %v", mode, err)
		}
		for _, s := range p.Steps {
			if s.Engine == EngineSessionDedup {
				t.Fatalf("mode %s must not include session-dedup", mode)
			}
		}
	}
}

// TestNamedModeSessionDedupRuns drives the mode pipeline through
// ApplyWithOptions with a real store: the step runs, records
// StepSessionDedup, and the change came from the same engine the
// server pre-pass uses (DeduplicateSession) — the mode layer does not
// reimplement it. Without a store the same request records no step.
func TestNamedModeSessionDedupRuns(t *testing.T) {
	a := "Background context block that will be repeated verbatim in a later turn of the same session."
	store := NewSessionDedupStore()
	sessionID := "s-g18"
	reqStd := &provider.CompressionRequest{Lossless: boolPtr(true), Mode: "standard"}

	// Turn 1 records the assistant block into the session store.
	firstTurn := []provider.Message{
		{Role: "user", Content: "here is long reference material"},
		{Role: "assistant", Content: a},
	}
	ApplyWithOptions("m", firstTurn, reqStd, nil, nil, ApplyOptions{
		DedupStore: store,
		SessionID:  sessionID,
	})

	// Turn 2 of the same session carries the identical assistant
	// block again: the cross-turn repeat is markerised and the
	// step is recorded.
	secondTurn := []provider.Message{
		{Role: "user", Content: "go on"},
		{Role: "assistant", Content: a},
	}
	_, resWith := ApplyWithOptions("m", secondTurn, reqStd, nil, nil, ApplyOptions{
		DedupStore: store,
		SessionID:  sessionID,
	})
	found := false
	for _, st := range resWith.Steps {
		if st == StepSessionDedup {
			found = true
		}
	}
	if !found {
		t.Fatalf("ApplyWithOptions with a store and session id did not record StepSessionDedup; steps: %v", resWith.Steps)
	}

	_, resWithout := ApplyWithOptions("m", secondTurn, reqStd, nil, nil, ApplyOptions{})
	for _, st := range resWithout.Steps {
		if st == StepSessionDedup {
			t.Fatalf("ApplyWithOptions without a store recorded StepSessionDedup; the step must no-op")
		}
	}
}
