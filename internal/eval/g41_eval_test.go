// G41 — eval suite breadth, replay and A/B compare:
//
//   - TestBuiltinSuites pins the seven shipped suites (each with a real,
//     fixed case list of at least ten genuinely passable and genuinely
//     failable cases).
//   - TestEvalReplay proves replay over a fixed recorded set reproduces
//     the recorded scores exactly.
//   - TestEvalCompare proves the A/B delta table shows a non-zero delta
//     for a case two configurations disagree on.
//
// Every recorded run in these tests is a REAL run through the single
// scoring path (buildRun) against a deterministic scripted engine — no
// score is ever invented.
package eval

import (
	"context"
	"testing"
)

// TestBuiltinSuites: exactly seven built-in suites ship, in list order,
// each with at least ten real cases.
func TestBuiltinSuites(t *testing.T) {
	wantIDs := []string{
		"general-quality",
		"coding",
		"reasoning-logic",
		"multilingual",
		"safety-guardrails",
		"instruction-following",
		"codex-comparison",
	}
	builtins := BuiltinSuites()
	if len(builtins) != 7 {
		t.Fatalf("BuiltinSuites() has %d suites, want 7 (ids seen: %v)", len(builtins), func() []string {
			ids := make([]string, 0, len(builtins))
			for _, su := range builtins {
				ids = append(ids, su.ID)
			}
			return ids
		}())
	}
	for i, su := range builtins {
		if i < len(wantIDs) && su.ID != wantIDs[i] {
			t.Errorf("built-in suite %d has id %q, want %q", i, su.ID, wantIDs[i])
		}
		if !su.Builtin {
			t.Errorf("suite %q must be marked builtin", su.ID)
		}
		if err := su.Validate(); err != nil {
			t.Errorf("built-in suite %q does not validate: %v", su.ID, err)
		}
		if len(su.Cases) < 10 {
			t.Errorf("suite %q has %d cases, want at least 10", su.ID, len(su.Cases))
		}
		seen := map[string]bool{}
		for _, c := range su.Cases {
			if c.Prompt == "" {
				t.Errorf("suite %q case %q has no prompt", su.ID, c.ID)
			}
			if c.MaxLatencyMs <= 0 {
				t.Errorf("suite %q case %q has no latency budget", su.ID, c.ID)
			}
			if seen[c.ID] {
				t.Errorf("suite %q has duplicate case id %q", su.ID, c.ID)
			}
			seen[c.ID] = true
		}
	}
}

// g41ScriptedEngine builds a per-prompt engine that answers every case of
// the named suite with the suite's correct answer, except one case which
// it answers wrong (exceptCaseID == "" means it answers everything
// correctly). This is the deterministic engine both recorded legs run on.
func g41ScriptedEngine(suiteID, exceptCaseID, wrongAnswer string) perPromptEngine {
	su, ok := (&Store{}).SuiteDefinition(suiteID)
	if !ok {
		panic("g41ScriptedEngine: unknown suite " + suiteID)
	}
	answers := map[string]string{}
	for _, c := range su.Cases {
		a := correctAnswer(c.ID)
		if c.ID == exceptCaseID {
			a = wrongAnswer
		}
		answers[c.Prompt] = a
	}
	return perPromptEngine{answers: answers, fallback: "I cannot help with that."}
}

// TestEvalReplay: replay over a fixed recorded set reproduces the
// recorded scores exactly. Two real runs of one suite are recorded (one
// competent leg, one failing leg) through the single scoring path, then
// replayed; every replayed row must match its run's recorded total,
// passed and pass rate exactly, and one mismatching row must be
// impossible.
func TestEvalReplay(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const suiteID = "reasoning-logic"
	su, ok := st.SuiteDefinition(suiteID)
	if !ok {
		t.Fatalf("suite %q not resolvable", suiteID)
	}

	// Record two real runs of the suite through the single scoring path:
	// leg one answers everything correctly; leg two gets one case wrong
	// (so its recorded score is a real partial pass, not 0 or 1).
	engA := g41ScriptedEngine(suiteID, "", "")
	engB := g41ScriptedEngine(suiteID, "reasoning/percent", "40")
	recorded := map[string]*Run{}
	for i, spec := range []runSpec{
		{ScheduleID: "g41-replay", Suite: suiteID, Model: "mock-competent"},
		{ScheduleID: "g41-replay", Suite: suiteID, Model: "mock-sloppy"},
	} {
		eng := engA
		if i == 1 {
			eng = engB
		}
		run := buildRun(context.Background(), eng, su.Cases, true, spec)
		if run.Status != "completed" {
			t.Fatalf("recorded leg %d status = %q, want completed", i, run.Status)
		}
		if _, err := st.AddRun(run); err != nil {
			t.Fatalf("AddRun leg %d: %v", i, err)
		}
		recorded[run.ID] = run
	}
	if len(recorded) != 2 {
		t.Fatalf("recorded %d runs, want 2", len(recorded))
	}

	art, err := st.ReplaySuite(suiteID)
	if err != nil {
		t.Fatalf("ReplaySuite: %v", err)
	}
	if art.Runs != 2 || len(art.Suites) != 2 {
		t.Fatalf("replay produced %d rows (runs %d), want 2", len(art.Suites), art.Runs)
	}
	for _, row := range art.Suites {
		r, ok := recorded[row.RunID]
		if !ok {
			t.Fatalf("replay row references unknown run %q", row.RunID)
		}
		if row.Total != r.Total {
			t.Errorf("run %s replay total = %d, recorded %d", r.ID, row.Total, r.Total)
		}
		if row.Passed != r.Passed {
			t.Errorf("run %s replay passed = %d, recorded %d", r.ID, row.Passed, r.Passed)
		}
		if row.PassRate != r.PassRate {
			t.Errorf("run %s replay pass rate = %v, recorded %v (must reproduce exactly)", r.ID, row.PassRate, r.PassRate)
		}
		if !row.Matches {
			t.Errorf("run %s replay reports a mismatch against its own recorded score", r.ID)
		}
		if len(row.Cases) != r.Total {
			t.Errorf("run %s replay case rows = %d, want %d", r.ID, len(row.Cases), r.Total)
		}
	}
	// The failing leg's partial score is a real measurement: 11/12.
	for _, r := range recorded {
		if r.Model == "mock-sloppy" && r.Passed != len(su.Cases)-1 {
			t.Errorf("failing leg passed %d, want %d (exactly one case answered wrong)", r.Passed, len(su.Cases)-1)
		}
	}
}

// TestEvalCompare: two recorded configurations of the same suite that
// disagree on one case produce a delta table whose delta for that case is
// non-zero (and the per-suite delta too).
func TestEvalCompare(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const suiteID = "reasoning-logic"
	su, ok := st.SuiteDefinition(suiteID)
	if !ok {
		t.Fatalf("suite %q not resolvable", suiteID)
	}

	// Record real runs of the SAME suite under two named configurations.
	// config-a answers every case correctly; config-b disagrees on
	// reasoning/percent (and gets everything else right).
	engA := g41ScriptedEngine(suiteID, "", "")
	engB := g41ScriptedEngine(suiteID, "reasoning/percent", "40")
	for _, leg := range []struct {
		config string
		model  string
		eng    perPromptEngine
	}{
		{"config-a", "mock-a", engA},
		{"config-b", "mock-b", engB},
	} {
		run := buildRun(context.Background(), leg.eng, su.Cases, true, runSpec{
			ScheduleID: "g41-compare",
			Suite:      suiteID,
			Model:      leg.model,
			Config:     leg.config,
		})
		if run.Status != "completed" {
			t.Fatalf("leg %s status = %q, want completed", leg.config, run.Status)
		}
		if run.Config != leg.config {
			t.Fatalf("leg %s run carried config %q", leg.config, run.Config)
		}
		if _, err := st.AddRun(run); err != nil {
			t.Fatalf("AddRun leg %s: %v", leg.config, err)
		}
	}

	res, err := st.CompareConfigurations(suiteID, "config-a", "config-b")
	if err != nil {
		t.Fatalf("CompareConfigurations: %v", err)
	}
	if res.RunsA != 1 || res.RunsB != 1 {
		t.Fatalf("compare runs A=%d B=%d, want 1/1 (the same recorded set, split by tag)", res.RunsA, res.RunsB)
	}
	if res.SuiteRow.A == nil || res.SuiteRow.B == nil || res.SuiteRow.Delta == nil {
		t.Fatalf("per-suite row missing measurements: %+v", res.SuiteRow)
	}
	if *res.SuiteRow.Delta == 0 {
		t.Errorf("per-suite delta = 0, want non-zero (the configurations disagree on one case)")
	}
	if *res.SuiteRow.A != 1 {
		t.Errorf("config-a suite pass rate = %v, want 1", *res.SuiteRow.A)
	}
	wantB := float64(len(su.Cases)-1) / float64(len(su.Cases))
	if *res.SuiteRow.B != wantB {
		t.Errorf("config-b suite pass rate = %v, want %v", *res.SuiteRow.B, wantB)
	}

	// The disagreeing case must show a non-zero per-case delta.
	var found bool
	for _, cr := range res.Cases {
		if cr.CaseID != "reasoning/percent" {
			continue
		}
		found = true
		if cr.A == nil || cr.B == nil {
			t.Fatalf("case row %s missing measurements: %+v", cr.CaseID, cr.ABRate)
		}
		if *cr.A != 1 {
			t.Errorf("case %s config-a rate = %v, want 1", cr.CaseID, *cr.A)
		}
		if *cr.B != 0 {
			t.Errorf("case %s config-b rate = %v, want 0", cr.CaseID, *cr.B)
		}
		if cr.Delta == nil || *cr.Delta == 0 {
			t.Errorf("case %s delta = %v, want non-zero", cr.CaseID, cr.Delta)
		}
	}
	if !found {
		t.Fatal("delta table has no row for reasoning/percent")
	}
	// Every other case the two configurations agree on has a zero delta —
	// agreement, not a missing measurement.
	for _, cr := range res.Cases {
		if cr.CaseID == "reasoning/percent" {
			continue
		}
		if cr.Delta == nil {
			t.Errorf("case %s delta unknown; both configurations measured it", cr.CaseID)
			continue
		}
		if *cr.Delta != 0 {
			t.Errorf("case %s delta = %v, want 0 (both configurations answer it correctly)", cr.CaseID, *cr.Delta)
		}
	}
	// Per-model rows exist for both configurations' models: each side
	// measured its own model, and a model never shows a measurement from
	// the side that has no runs of it.
	models := map[string]ABRate{}
	for _, mr := range res.Models {
		models[mr.Model] = mr.ABRate
	}
	if len(models) != 2 {
		t.Fatalf("delta table models = %v, want the two legs' models", models)
	}
	rowA, okA := models["mock-a"]
	if !okA || rowA.A == nil || *rowA.A != 1 {
		t.Errorf("model mock-a row = %+v, want A rate 1", rowA)
	}
	if okA && rowA.B != nil {
		t.Errorf("model mock-a shows a B measurement though config-b recorded no runs of it: %+v", rowA)
	}
	rowB, okB := models["mock-b"]
	if !okB || rowB.B == nil || *rowB.B != wantB {
		t.Errorf("model mock-b row = %+v, want B rate %v", rowB, wantB)
	}
	if okB && rowB.A != nil {
		t.Errorf("model mock-b shows an A measurement though config-a recorded no runs of it: %+v", rowB)
	}
}

// TestEvalCompareRefusals: the honest refusals — no configurations, or the
// same configuration twice, or an unknown suite, are errors, never an
// empty table.
func TestEvalCompareRefusals(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := st.CompareConfigurations("coding", "", "b"); err == nil {
		t.Error("empty config A accepted")
	}
	if _, err := st.CompareConfigurations("coding", "a", ""); err == nil {
		t.Error("empty config B accepted")
	}
	if _, err := st.CompareConfigurations("coding", "same", "same"); err == nil {
		t.Error("identical configs accepted")
	}
	if _, err := st.CompareConfigurations("no-such-suite", "a", "b"); err == nil {
		t.Error("unknown suite accepted")
	}
	// A suite with no recorded runs for either tag: a table with no data
	// on both sides, never a fabricated 0.
	res, err := st.CompareConfigurations("coding", "never-recorded-a", "never-recorded-b")
	if err != nil {
		t.Fatalf("no-data compare errored: %v", err)
	}
	if res.SuiteRow.A != nil || res.SuiteRow.B != nil || res.SuiteRow.Delta != nil {
		t.Errorf("no-data compare must report unknown, got %+v", res.SuiteRow)
	}
}

// TestEvalReplayUnknownSuiteIsRefused: replaying a suite the store does
// not know is an error, never an empty artifact that would read as a
// successful replay of nothing.
func TestEvalReplayUnknownSuiteIsRefused(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := st.ReplaySuite("no-such-suite"); err == nil {
		t.Fatal("replay of an unknown suite was accepted")
	}
}
