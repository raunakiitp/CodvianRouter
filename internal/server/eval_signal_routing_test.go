// GAP-eval-signal: scheduled eval results must feed a per-model quality
// signal the router/scoring path can read, used where a signal exists and
// honestly "unknown" where it does not. This proves the chain end to end:
// a completed scheduled eval run changes the server's per-model signal
// (pass rate + latency + the run IDs behind it), and that signal changes
// a routing decision (scoring.Rank order) — while before any run the
// signal is reported unknown, never fabricated.
package server

import (
	"context"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/scoring"
)

// evalPassEngine returns, per permanent-case prompt, a response containing
// that case's expected substrings, so the full permanent suite passes with
// a deterministic PassRate of 1.0 (mock only — no provider is dialled).
type evalPassEngine struct{}

func (evalPassEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	markers := map[string]string{
		"Return a standard chat completion.":           `{"role":"assistant","content":"ok","request_id":"r-1","prompt_tokens":9,"total_tokens":18}`,
		"Call the nested model 'org/team/gpt-5-mini'.": "using org/team/gpt-5-mini",
		"Think step by step and answer.":               "reasoning: considered options",
		"Report token usage.":                          "prompt_tokens=9 completion_tokens=9 total_tokens=18",
		"":                                             "empty prompt accepted",
		"Primary provider is down; fail over.":         "fallback: served by secondary",
		"Route by strategy.":                           "strategy: balanced",
		"Include a request id.":                        "request_id=r-1",
	}
	body := ""
	if len(req.Messages) > 0 {
		body = markers[req.Messages[0].Content]
	}
	if body == "" {
		body = "response"
	}
	return &provider.ChatResponse{Content: body}, nil
}

func TestCompletedEvalRunChangesSignalAndRouting(t *testing.T) {
	s := newKeyBudgetSetup(t)
	srv := s.server(t)

	store, err := srv.ensureEvalStore()
	if err != nil {
		t.Fatalf("ensureEvalStore: %v", err)
	}

	// Before any run, the model's eval signal is honestly UNKNOWN — it is
	// never presented with no runs behind it.
	if _, ok := srv.EvalModelSignal("gpt-4o", 0); ok {
		t.Fatal("eval signal must be unknown before any completed run")
	}

	// Schedule a quality eval attributed to gpt-4o and run it with a mock
	// engine (never spends provider credits).
	// UseRealEngine opts in so the injected pass-everything engine is the
	// one that runs (a default schedule is mock-backed, a12 §3).
	if err := store.Upsert(&eval.Schedule{ID: "quality", Model: "gpt-4o", Enabled: true, Every: time.Hour, UseRealEngine: true}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	sched := &eval.Scheduler{Store: store, NewEngine: func() eval.Engine { return evalPassEngine{} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go sched.Run(ctx, 5*time.Millisecond)

	// Wait for the completed run to feed the per-model signal.
	deadline := time.Now().Add(4 * time.Second)
	var surfaced bool
	var sig eval.ModelSignal
	for time.Now().Before(deadline) {
		var ok bool
		sig, ok = srv.EvalModelSignal("gpt-4o", 0)
		if ok {
			surfaced = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !surfaced || !sig.Known {
		t.Fatal("a completed eval run did not surface the per-model signal (Known=false)")
	}
	if sig.Runs != 1 || len(sig.RunIDs) == 0 {
		t.Fatalf("signal = %+v, want exactly 1 completed run with an id behind it", sig)
	}
	if sig.PassRate != 1.0 {
		t.Fatalf("pass rate = %v, want 1.0 (every permanent case passed)", sig.PassRate)
	}
	// LatencyMs is carried but a mock run finishes in well under a
	// millisecond, so 0 is a legitimate measurement — the mean-latency
	// aggregation over non-zero runs is proven in the eval package test.

	// The completed-run signal changes a routing decision: under
	// ModeQuality, an identical candidate WITH the eval signal outranks
	// one with NO eval signal (unknown). Before this wiring, eval results
	// were observability-only and could not move routing at all.
	build := func(evalKnown bool) scoring.Signals {
		base := scoring.Signals{LatencyMs: 100, SuccessRate: 0.9, CostUSDPer1M: 5, QuotaHint: 50}
		if evalKnown {
			base.Eval = scoring.EvalSignal{Model: sig.Model, PassRate: sig.PassRate, LatencyMs: sig.LatencyMs, RunIDs: sig.RunIDs, Runs: sig.Runs, Known: true}
		}
		return base
	}
	ranked := scoring.Rank(
		[]scoring.Candidate{{ProviderID: "a", Model: "gpt-4o"}, {ProviderID: "b", Model: "gpt-4o"}},
		map[scoring.Candidate]scoring.Signals{
			{ProviderID: "a", Model: "gpt-4o"}: build(true),
			{ProviderID: "b", Model: "gpt-4o"}: build(false),
		},
		scoring.ModeQuality,
	)
	if ranked[0].ProviderID != "a" {
		t.Fatalf("with the completed-run eval signal, expected provider a first, got %s (the signal must change the routing decision)", ranked[0].ProviderID)
	}
}
