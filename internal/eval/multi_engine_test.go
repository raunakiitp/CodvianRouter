// Per-provider comparison (G45) tests.
//
// TestPerProviderComparison proves the shape the feature exists for: one
// multi-engine run over TWO providers and ONE suite stores two distinct
// per-provider scores, each from a real run of the real suite through the
// shared buildRun scoring path — never a seeded summary.
package eval

import (
	"context"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// multiEngineTestEngine answers per model, so the two legs of one
// multi-engine run earn genuinely different scores from the SAME suite:
// the difference comes from what the engine says, not from a different
// scoring rule.
type multiEngineTestEngine struct {
	bodies map[string]string
}

func (e multiEngineTestEngine) Chat(_ context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: e.bodies[req.Model], Model: req.Model}, nil
}

func TestPerProviderComparison(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// general-quality is the built-in suite a schedule runs across
	// providers; its greeting case is an "exact hello" check, so an
	// engine that answers "hello" passes it and one that answers
	// "goodbye" does not — two distinct real scores.
	eng := multiEngineTestEngine{bodies: map[string]string{
		"m-alpha": "hello",
		"m-beta":  "goodbye",
	}}
	sched := &Scheduler{Store: st}

	mer, err := st.CreateMultiEngineRun("general-quality", []MultiEngineLeg{
		{Provider: "alpha", Model: "m-alpha"},
		{Provider: "beta", Model: "m-beta"},
	}, true)
	if err != nil {
		t.Fatalf("create multi-engine run: %v", err)
	}
	done := sched.RunMultiEngine(context.Background(), mer, func(MultiEngineLeg) Engine { return eng })
	if done.Status != MultiEngineCompleted {
		t.Fatalf("run status = %q, want completed (error %q)", done.Status, done.Error)
	}
	if len(done.RunIDs) != 2 {
		t.Fatalf("leg run ids = %v, want 2", done.RunIDs)
	}

	// One score per (provider, model, suite) triple, stored as a real
	// run in the same store the scorecard reads.
	runs := st.allRuns()
	if len(runs) != 2 {
		t.Fatalf("stored runs = %d, want 2 leg runs", len(runs))
	}
	byProvider := map[string]Run{}
	for _, r := range runs {
		if r.Suite != "general-quality" {
			t.Errorf("leg run %s suite = %q, want general-quality", r.ID, r.Suite)
		}
		if r.MultiEngineRunID != mer.ID {
			t.Errorf("leg run %s multi_engine_run_id = %q, want %q", r.ID, r.MultiEngineRunID, mer.ID)
		}
		if r.Provider == "" || r.Model == "" {
			t.Errorf("leg run %s missing provider/model: %+v", r.ID, r)
		}
		byProvider[r.Provider] = r
	}
	if byProvider["alpha"].ID == byProvider["beta"].ID {
		t.Fatalf("the two providers stored the same run: %+v", byProvider)
	}

	// The derived per-provider view reports both providers, with a real
	// pass rate each and DISTINCT scores (alpha passes the exact case,
	// beta's answer fails it).
	pc := st.ProviderComparison("general-quality", "")
	if pc.Runs != 2 || len(pc.Providers) != 2 {
		t.Fatalf("providers = %d (runs %d), want 2 providers over 2 runs: %+v", len(pc.Providers), pc.Runs, pc)
	}
	if len(pc.Cases) == 0 {
		t.Error("provider comparison carries no case ids")
	}
	scores := map[string]float64{}
	for _, ps := range pc.Providers {
		if ps.PassRate == nil {
			t.Fatalf("provider %q has no pass rate though it ran: %+v", ps.Provider, ps)
		}
		if ps.Runs != 1 || ps.CompletedRuns != 1 {
			t.Fatalf("provider %q runs = %d/%d, want 1/1", ps.Provider, ps.Runs, ps.CompletedRuns)
		}
		if ps.TotalCases == 0 {
			t.Fatalf("provider %q recorded no cases: %+v", ps.Provider, ps)
		}
		scores[ps.Provider] = *ps.PassRate
	}
	if scores["alpha"] <= scores["beta"] {
		t.Fatalf("per-provider scores not distinct: alpha=%v beta=%v", scores["alpha"], scores["beta"])
	}
	if scores["beta"] != 0 {
		t.Errorf("beta answered nothing expected, pass rate = %v, want 0", scores["beta"])
	}

	// The per-model pass rates are the Scorecard's own aggregates over
	// the same leg runs — the triple is (provider, model, suite).
	card := st.Scorecard("general-quality", "")
	models := map[string]bool{}
	for _, ms := range card.Models {
		models[ms.Model] = true
	}
	if !models["m-alpha"] || !models["m-beta"] {
		t.Fatalf("scorecard models = %v, want m-alpha and m-beta", card.Models)
	}

	// The honest empty state: a suite with no multi-engine run has no
	// rows, never a zero-filled table.
	empty := st.ProviderComparison("coding", "")
	if empty.Runs != 0 || len(empty.Providers) != 0 {
		t.Fatalf("no-run view = %+v, want empty", empty)
	}
}

// TestScheduledMultiEngineRunRunsEveryConnectedProvider proves the
// scheduled wiring: a schedule with MultiEngine true runs the suite once
// per leg the scheduler reports (every connected provider), recording one
// multi-engine run with a leg run per provider — mock-backed, so nothing
// is spent.
func TestScheduledMultiEngineRunRunsEveryConnectedProvider(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sched := &Scheduler{
		Store: st,
		MultiEngineLegs: func() []MultiEngineLeg {
			return []MultiEngineLeg{
				{Provider: "alpha", Model: "m-alpha"},
				{Provider: "beta", Model: "m-beta"},
			}
		},
	}
	sch := &Schedule{
		ID:          "nightly-provider-comparison",
		Suite:       "general-quality",
		MultiEngine: true,
		Every:       24 * time.Hour,
		Enabled:     true,
	}
	if err := st.Upsert(sch); err != nil {
		t.Fatalf("upsert schedule: %v", err)
	}
	run, ok := sched.RunNowSync(context.Background(), sch.ID)
	if !ok || run == nil {
		t.Fatal("RunNowSync did not record a leg run for the multi-engine schedule")
	}
	list := st.ListMultiEngineRuns("general-quality", 0)
	if len(list) != 1 {
		t.Fatalf("multi-engine runs = %d, want 1", len(list))
	}
	mer := list[0]
	if len(mer.Legs) != 2 || len(mer.RunIDs) != 2 {
		t.Fatalf("multi-engine run = %+v, want 2 legs / 2 leg runs", mer)
	}
	for _, id := range mer.RunIDs {
		found := false
		for _, r := range st.History(sch.ID, 0) {
			if r.ID == id {
				found = true
			}
		}
		if !found {
			t.Errorf("leg run %s is not in the schedule history", id)
		}
	}
	// No connected provider is recorded honestly, never as an empty pass.
	noProviders := &Scheduler{Store: st, MultiEngineLegs: func() []MultiEngineLeg { return nil }}
	sch2 := &Schedule{ID: "nightly-no-providers", Suite: "general-quality", MultiEngine: true, Every: 24 * time.Hour, Enabled: true}
	if err := st.Upsert(sch2); err != nil {
		t.Fatalf("upsert schedule: %v", err)
	}
	if _, ok := noProviders.RunNowSync(context.Background(), sch2.ID); ok {
		t.Error("a multi-engine run with no connected provider reported a leg run")
	}
	failed := st.ListMultiEngineRuns("general-quality", 0)
	if len(failed) != 2 || failed[0].Status != MultiEngineFailed || failed[0].Error == "" {
		t.Fatalf("no-provider run = %+v, want a FAILED run with a named error", failed)
	}
}
