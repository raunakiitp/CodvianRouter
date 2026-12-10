// A12-S3: model comparison + scorecards + per-model and cost trends, all
// from real runs.
package eval

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// modelEngine answers per MODEL so one suite can be run against two models
// with genuinely different results, and reports provider-style token usage
// so the cost math is exercised with measured tokens.
type modelEngine map[string]string

func (e modelEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	body := e[req.Model]
	return &provider.ChatResponse{
		Content: body,
		Model:   req.Model,
		Usage: provider.Usage{
			PromptTokens:     1000,
			CompletionTokens: 500,
			TotalTokens:      1500,
		},
	}, nil
}

// byModelPromptEngine answers per (model, prompt) and reports provider
// token usage, so two models can answer the SAME suite differently.
type byModelPromptEngine struct {
	answers map[string]map[string]string
}

func (e *byModelPromptEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	p := ""
	if len(req.Messages) > 0 {
		p = req.Messages[0].Content
	}
	body := e.answers[req.Model][p]
	return &provider.ChatResponse{
		Content: body,
		Model:   req.Model,
		Usage: provider.Usage{
			PromptTokens:     1000,
			CompletionTokens: 500,
			TotalTokens:      1500,
		},
	}, nil
}

// generalQualityAnswers maps the general-quality suite's fixed prompts to
// the competent answers the suite's expectations accept.
func generalQualityAnswers() map[string]string {
	m := map[string]string{}
	for _, su := range BuiltinSuites() {
		if su.ID != "general-quality" {
			continue
		}
		for _, c := range su.Cases {
			m[c.Prompt] = correctAnswer(c.ID)
		}
	}
	return m
}

// priceyAnswers is generalQualityAnswers with one case answered WRONGLY.
func priceyAnswers() map[string]string {
	m := generalQualityAnswers()
	m["Name a primary colour. Reply with the single word only."] = "purple"
	return m
}

// TestComparisonRunsOneSuiteAgainstTwoModels: both legs are real runs of
// the same suite, attributed to their models, and the scorecard builds a
// row set per model from those runs only.
func TestComparisonRunsOneSuiteAgainstTwoModels(t *testing.T) {
	st, _ := Open("")
	st.SetPriceFn(func(model string, p, c int) (float64, bool) {
		switch model {
		case "cheap-model":
			return 0.001, true
		case "pricey-model":
			return 0.10, true
		}
		return 0, false
	})
	// cheap-model answers every general-quality case correctly;
	// pricey-model answers the one-word-colour case with a colour the
	// expectation does not name. The difference is the ENGINE's answer,
	// never a different scoring rule: both legs run the same cases
	// through the same buildRun.
	eng := func() Engine {
		return &byModelPromptEngine{answers: map[string]map[string]string{
			"cheap-model":  generalQualityAnswers(),
			"pricey-model": priceyAnswers(),
		}}
	}
	sched := &Scheduler{Store: st, NewEngine: eng}
	cmp, err := st.CreateComparison("q4 pick", "general-quality", []string{"cheap-model", "pricey-model"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.Status != ComparisonPending {
		t.Fatalf("new comparison status = %q, want pending", cmp.Status)
	}
	done := sched.RunComparison(context.Background(), cmp)
	if done.Status != ComparisonCompleted {
		t.Fatalf("comparison status = %q, want completed (%+v)", done.Status, done)
	}
	if len(done.RunIDs) != 2 {
		t.Fatalf("run ids = %v, want one per model", done.RunIDs)
	}
	runs := st.History("", 0)
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2 legs", len(runs))
	}
	byModel := map[string]Run{}
	for _, r := range runs {
		if r.ComparisonID != done.ID {
			t.Fatalf("leg %s not tied to comparison %s", r.ID, done.ID)
		}
		byModel[r.Model] = r
	}
	// G41 grew the general-quality suite to 10 cases (every built-in
	// suite now has at least 10, pinned by TestBuiltinSuites): cheap
	// answers all 10 correctly, pricey misses exactly the one-word-colour
	// case.
	gq, _ := (&Store{}).SuiteDefinition("general-quality")
	wantPasses := len(gq.Cases)
	cheap, pricey := byModel["cheap-model"], byModel["pricey-model"]
	if cheap.Passed != wantPasses || pricey.Passed != wantPasses-1 {
		t.Fatalf("passes = cheap %d/%d, pricey %d/%d; want %d and %d", cheap.Passed, wantPasses, pricey.Passed, wantPasses, wantPasses, wantPasses-1)
	}
	if pricey.PassRate >= cheap.PassRate {
		t.Fatalf("pricey pass rate %v >= cheap %v, want strictly lower", pricey.PassRate, cheap.PassRate)
	}
	if len(pricey.FailedCases) != 1 || pricey.FailedCases[0] != "general/one-word-colour" {
		t.Fatalf("pricey failures = %v, want exactly general/one-word-colour", pricey.FailedCases)
	}
	card := st.Scorecard("general-quality", done.ID)
	if card.Runs != 2 || len(card.Models) != 2 {
		t.Fatalf("scorecard runs=%d models=%d, want 2/2", card.Runs, len(card.Models))
	}
	if len(card.Cases) != wantPasses {
		t.Fatalf("scorecard cases = %d, want the suite's %d", len(card.Cases), wantPasses)
	}
	for _, ms := range card.Models {
		if ms.Runs != 1 || ms.CompletedRuns != 1 {
			t.Fatalf("model %q row = %+v, want 1 completed run", ms.Model, ms)
		}
		if ms.PassRate == nil {
			t.Fatalf("model %q pass rate is nil, want measured", ms.Model)
		}
		if ms.CostUSD == nil || *ms.CostUSD <= 0 {
			t.Fatalf("model %q cost = %v, want a priced cost", ms.Model, ms.CostUSD)
		}
	}
	if len(card.CaseTable) != 2 {
		t.Fatalf("case table = %+v, want one row set per model", card.CaseTable)
	}
	for _, tbl := range card.CaseTable {
		if len(tbl.Cases) != len(card.Cases) {
			t.Fatalf("model %q case rows = %d, want %d", tbl.Model, len(tbl.Cases), len(card.Cases))
		}
	}
}

// perModelAnswers answers per model with one body (no usage), used where
// only the scoring difference matters.
type perModelAnswers map[string]string

func (e perModelAnswers) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	return &provider.ChatResponse{Content: e[req.Model], Model: req.Model}, nil
}

// TestScorecardWithNoRunsIsEmptyNotZeros: no runs means an empty
// scorecard — an empty list and a run count of 0, never zero-filled rates.
func TestScorecardWithNoRunsIsEmptyNotZeros(t *testing.T) {
	st, _ := Open("")
	card := st.Scorecard("coding", "")
	if card.Runs != 0 {
		t.Fatalf("runs = %d, want 0", card.Runs)
	}
	if card.Models == nil || len(card.Models) != 0 || len(card.CaseTable) != 0 || len(card.Cases) != 0 {
		t.Fatalf("empty scorecard should be empty, got %+v", card)
	}
	cmp, err := st.CreateComparison("", "coding", []string{"a", "b"}, true)
	if err != nil {
		t.Fatal(err)
	}
	card = st.Scorecard("coding", cmp.ID)
	if card.Runs != 0 || len(card.Models) != 0 {
		t.Fatalf("comparison with no runs = %+v, want empty", card)
	}
}

// TestComparisonNeedsTwoModels: one model is not a comparison.
func TestComparisonNeedsTwoModels(t *testing.T) {
	st, _ := Open("")
	if _, err := st.CreateComparison("", "coding", []string{"only-one"}, true); err == nil {
		t.Fatal("a one-model comparison should be refused")
	}
	if _, err := st.CreateComparison("", "coding", []string{"dupe", "dupe"}, true); err == nil {
		t.Fatal("a comparison that dedups to one model should be refused")
	}
	if _, err := st.CreateComparison("", "nope", []string{"a", "b"}, false); err == nil {
		t.Fatal("a comparison against an unknown suite should be refused")
	}
}

// TestUnpricedModelIsUnknownCostNotFree: a run whose model has no price
// contributes no cost and is reported as unpriced.
func TestUnpricedModelIsUnknownCostNotFree(t *testing.T) {
	st, _ := Open("")
	st.SetPriceFn(func(model string, p, c int) (float64, bool) { return 0, false })
	sched := &Scheduler{Store: st, NewEngine: func() Engine { return modelEngine{"m1": "red", "m2": "purple"} }}
	cmp, _ := st.CreateComparison("", "general-quality", []string{"m1", "m2"}, true)
	sched.RunComparison(context.Background(), cmp)
	card := st.Scorecard("general-quality", cmp.ID)
	for _, ms := range card.Models {
		if ms.CostUSD != nil {
			t.Fatalf("model %q cost = %v, want nil for an unpriced model", ms.Model, ms.CostUSD)
		}
		if ms.UnpricedRuns != 1 {
			t.Fatalf("model %q unpriced runs = %d, want 1 (the run reported tokens)", ms.Model, ms.UnpricedRuns)
		}
	}
	ct := st.CostOverTime("general-quality", "", 0)
	if len(ct.Points) != 0 || ct.TotalCostUSD != nil {
		t.Fatalf("cost trend = %+v, want no priced points", ct)
	}
	if ct.UnpricedRuns != 2 {
		t.Fatalf("unpriced runs in cost trend = %d, want 2", ct.UnpricedRuns)
	}
}

// TestModelTrendsArePerModel: each model gets its own series; direction is
// unknown with one completed run and real with two.
func TestModelTrendsArePerModel(t *testing.T) {
	st, _ := Open("")
	base := time.Now().Add(-time.Hour)
	add := func(model string, rate float64, i int) {
		// Scored:true is what buildRun sets when cases received a
		// strategy verdict — these are simulated scored runs, not
		// unscoreable ones.
		if _, err := st.AddRun(&Run{
			ScheduleID: "s", Suite: "coding", Model: model,
			StartedAt: base.Add(time.Duration(i) * time.Minute),
			Status:    "completed", Scored: true, Total: 6, Passed: int(rate * 6), PassRate: rate,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("alpha", 0.5, 0)
	add("alpha", 0.9, 1)
	add("alpha", 0.7, 2)
	add("beta", 0.8, 0)

	trends := st.ModelTrends("coding", 20)
	if len(trends) != 2 {
		t.Fatalf("model trends = %d, want 2 (alpha and beta)", len(trends))
	}
	byModel := map[string]ModelTrend{}
	for _, mt := range trends {
		byModel[mt.Model] = mt
	}
	a, ok := byModel["alpha"]
	if !ok || a.CompletedRuns != 3 || len(a.Points) != 3 {
		t.Fatalf("alpha trend = %+v, want 3 completed points", a)
	}
	if a.LatestPassRate == nil || *a.LatestPassRate != 0.7 {
		t.Fatalf("alpha latest = %v, want 0.7", a.LatestPassRate)
	}
	// 0.5, 0.9, 0.7 → latest 0.7, baseline mean(0.5,0.9) = 0.7 → flat.
	if a.Direction != "flat" {
		t.Fatalf("alpha direction = %q, want flat", a.Direction)
	}
	if a.BaselinePassRate == nil || *a.BaselinePassRate < 0.699 || *a.BaselinePassRate > 0.701 {
		t.Fatalf("alpha baseline = %v, want 0.7", a.BaselinePassRate)
	}
	b := byModel["beta"]
	if b.CompletedRuns != 1 || b.Direction != "unknown" {
		t.Fatalf("beta = %+v, want one completed run and unknown direction", b)
	}
	if b.Delta != nil {
		t.Fatalf("beta delta = %v, want nil with one run", b.Delta)
	}
	if a.Points[0].PassRate != 0.5 || a.Points[2].PassRate != 0.7 {
		t.Fatalf("alpha points not chronological: %+v", a.Points)
	}

	// Up and down are real directions on real history.
	st2, _ := Open("")
	for i, rate := range []float64{0.4, 0.95} {
		if _, err := st2.AddRun(&Run{
			Suite: "coding", Model: "up", StartedAt: base.Add(time.Duration(i) * time.Minute),
			Status: "completed", Scored: true, Total: 6, Passed: int(rate * 6), PassRate: rate,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := st2.ModelTrends("coding", 20)[0].Direction; got != "up" {
		t.Fatalf("direction = %q, want up", got)
	}
}

// TestModelTrendsSkipFailedRunsAndEmptyModels: a failed run is never a 0%
// point, and a model with no completed run still appears as "no data".
func TestModelTrendsSkipFailedRunsAndEmptyModels(t *testing.T) {
	st, _ := Open("")
	if _, err := st.AddRun(&Run{
		ScheduleID: "s", Suite: "coding", Model: "only-failed",
		StartedAt: time.Now(), Status: "failed", Error: "all cases failed",
	}); err != nil {
		t.Fatal(err)
	}
	trends := st.ModelTrends("coding", 20)
	if len(trends) != 1 {
		t.Fatalf("trends = %d, want 1", len(trends))
	}
	mt := trends[0]
	if mt.CompletedRuns != 0 || len(mt.Points) != 0 {
		t.Fatalf("failed-only model trend = %+v, want an empty series", mt)
	}
	if mt.LatestPassRate != nil || mt.Delta != nil {
		t.Fatalf("failed-only model reported a rate: %+v", mt)
	}
	// An unknown suite has no history and therefore no models.
	if got := st.ModelTrends("no-such-suite", 20); len(got) != 0 {
		t.Fatalf("unknown suite trends = %+v, want none", got)
	}
}

// TestCostOverTimeUsesOnlyPricedRuns: price math from real tokens, and
// unpriced runs counted rather than priced as zero.
func TestCostOverTimeUsesOnlyPricedRuns(t *testing.T) {
	st, _ := Open("")
	st.SetPriceFn(func(model string, p, c int) (float64, bool) {
		if model != "priced" {
			return 0, false
		}
		// 1 USD per 1000 tokens, for a readable number.
		return float64(p+c) / 1000.0, true
	})
	base := time.Now().Add(-time.Hour)
	for i, spec := range []struct {
		model string
		p, c  int
	}{{"priced", 600, 400}, {"unpriced", 600, 400}, {"priced", 300, 200}} {
		r := &Run{
			ScheduleID: "s", Suite: "coding", Model: spec.model,
			StartedAt:  base.Add(time.Duration(i) * time.Minute),
			FinishedAt: base.Add(time.Duration(i)*time.Minute + time.Second),
			Status:     "completed", Scored: true, Total: 6, Passed: 6, PassRate: 1,
			PromptTokens: spec.p, CompletionTokens: spec.c,
		}
		r.CostUSD = st.priceRun(spec.model, spec.p, spec.c)
		if _, err := st.AddRun(r); err != nil {
			t.Fatal(err)
		}
	}
	ct := st.CostOverTime("coding", "", 0)
	if len(ct.Points) != 2 {
		t.Fatalf("cost points = %d, want 2 (the unpriced run is excluded)", len(ct.Points))
	}
	if ct.UnpricedRuns != 1 {
		t.Fatalf("unpriced runs = %d, want 1", ct.UnpricedRuns)
	}
	if ct.TotalCostUSD == nil {
		t.Fatal("total cost should be measured")
	}
	if got, want := *ct.TotalCostUSD, 1.0+0.5; got < want-1e-9 || got > want+1e-9 {
		t.Fatalf("total cost = %v, want %v", got, want)
	}
	if ct.CostPerRunUSD == nil || *ct.CostPerRunUSD < 0.749 || *ct.CostPerRunUSD > 0.751 {
		t.Fatalf("cost per run = %v, want 0.75", ct.CostPerRunUSD)
	}
	if ct.Points[0].PromptTokens != 600 || ct.Points[1].PromptTokens != 300 {
		t.Fatalf("points not chronological: %+v", ct.Points)
	}
	// A schedule filter narrows it.
	ct2 := st.CostOverTime("coding", "no-such-schedule", 0)
	if len(ct2.Points) != 0 || ct2.TotalCostUSD != nil {
		t.Fatalf("filtered cost trend = %+v, want empty", ct2)
	}
}

// TestComparisonPersists: a comparison and its legs survive a restart.
func TestComparisonPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eval.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sched := &Scheduler{Store: st, NewEngine: func() Engine { return perModelAnswers{"m1": "red", "m2": "purple"} }}
	cmp, _ := st.CreateComparison("keep", "general-quality", []string{"m1", "m2"}, true)
	sched.RunComparison(context.Background(), cmp)
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.GetComparison(cmp.ID)
	if !ok || len(got.RunIDs) != 2 || got.Suite != "general-quality" {
		t.Fatalf("comparison did not survive: %+v (ok=%v)", got, ok)
	}
	card := reopened.Scorecard("general-quality", cmp.ID)
	if card.Runs != 2 {
		t.Fatalf("reopened scorecard runs = %d, want 2", card.Runs)
	}
	// Run ids must not collide after a restart (the counter resumes).
	if _, err := reopened.AddRun(&Run{ScheduleID: "x", Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range reopened.History("", 0) {
		if ids[r.ID] {
			t.Fatalf("duplicate run id %q after restart", r.ID)
		}
		ids[r.ID] = true
	}
}
