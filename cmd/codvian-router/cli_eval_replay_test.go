package main

// G41 CLI tests — `eval replay` and `eval compare` driven through the
// REAL CLI entry (run()) over a REAL recorded store: the runs are
// recorded by the scheduler's own synchronous path (Scheduler.RunSchedule,
// mock engine, zero credits) into a temp eval store, never fabricated.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/eval"
)

// g41RecordStore opens a temp eval store and records one real run of the
// reasoning-logic suite per schedule (the mock engine answers, so every
// case gets a real verdict — a pass or a genuine fail — through the same
// scoring path the scheduled nightly runs use).
func g41RecordStore(t *testing.T, schedules ...*eval.Schedule) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "eval-schedules.json")
	st, err := eval.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sched := &eval.Scheduler{Store: st}
	ctx := context.Background()
	for _, sch := range schedules {
		if err := st.Upsert(sch); err != nil {
			t.Fatalf("Upsert %s: %v", sch.ID, err)
		}
		if run := sched.RunSchedule(ctx, sch); run == nil {
			t.Fatalf("RunSchedule %s recorded no run", sch.ID)
		}
	}
	return path
}

// TestEvalReplayCLIReproducesRecordedScores: `eval replay` through run()
// over a store with one real recorded run prints that run's row and
// reports the replay reproduced its recorded score exactly.
func TestEvalReplayCLIReproducesRecordedScores(t *testing.T) {
	path := g41RecordStore(t, &eval.Schedule{
		ID: "cli-replay", Suite: "reasoning-logic", Model: "model-a",
		Every: time.Hour, Enabled: true,
	})
	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "replay", "--suite", "reasoning-logic", "--eval-store", path})
	})
	if code != 0 {
		t.Fatalf("eval replay exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	if !strings.Contains(out, "1 recorded run(s)") {
		t.Errorf("eval replay stdout does not count the recorded run: %q", out)
	}
	if !strings.Contains(out, "reproduces its recorded score exactly") {
		t.Errorf("eval replay stdout does not report the exact-reproduction verdict: %q", out)
	}
	if !strings.Contains(out, "model-a") || !strings.Contains(out, "reasoning/") {
		t.Errorf("eval replay stdout does not carry the run's model and case rows: %q", out)
	}

	// The artifact write (--out) is the same JSON shape as the nightly
	// eval scorecard's suite rows: suite/total/passed/pass_rate/cases.
	artifact := filepath.Join(t.TempDir(), "scorecard.json")
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "replay", "--suite", "reasoning-logic", "--eval-store", path, "--out", artifact})
	})
	if code != 0 {
		t.Fatalf("eval replay --out exit = %d, want 0 (stdout %q)", code, out)
	}
	if !strings.Contains(out, "scorecard artifact written to") {
		t.Errorf("eval replay did not write the artifact: %q", out)
	}
}

// TestEvalCompareCLIPrintsDeltaTable: `eval compare` through run() over a
// store with two recorded configurations prints the per-suite, per-model
// and per-case delta table for the SAME recorded set.
func TestEvalCompareCLIPrintsDeltaTable(t *testing.T) {
	path := g41RecordStore(t,
		&eval.Schedule{
			ID: "cli-cmp-a", Suite: "reasoning-logic", Model: "model-a", Config: "config-a",
			Every: time.Hour, Enabled: true,
		},
		&eval.Schedule{
			ID: "cli-cmp-b", Suite: "reasoning-logic", Model: "model-b", Config: "config-b",
			Every: time.Hour, Enabled: true,
		},
	)
	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "compare", "--a", "config-a", "--b", "config-b", "--suite", "reasoning-logic", "--eval-store", path})
	})
	if code != 0 {
		t.Fatalf("eval compare exit = %d, want 0 (stdout %q stderr %q)", code, out, errOut)
	}
	for _, want := range []string{
		"config-a", "config-b", "1 recorded run(s)",
		"suite pass rate", "per-model pass rate", "per-case pass rate",
		"delta (A-B)", "model-a", "model-b", "reasoning/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("eval compare stdout is missing %q: %q", want, out)
		}
	}
}

// TestEvalReplayCompareCLIRefusals: the honest refusals exit 2 naming the
// missing flag, an unknown suite exits 1, and a suite with no recorded
// runs is a no-evidence result — never a fabricated table.
func TestEvalReplayCompareCLIRefusals(t *testing.T) {
	var code int
	var out, errOut string

	out, errOut = a10CaptureOutput(t, func() { code = run([]string{"eval", "replay"}) })
	if code != 2 || !strings.Contains(errOut, "--suite") {
		t.Errorf("bare eval replay: exit = %d stderr %q; want 2 naming --suite", code, errOut)
	}

	out, errOut = a10CaptureOutput(t, func() { code = run([]string{"eval", "compare", "--suite", "coding"}) })
	if code != 2 || !strings.Contains(errOut, "--a") {
		t.Errorf("eval compare without configs: exit = %d stderr %q; want 2 naming --a", code, errOut)
	}

	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "compare", "--a", "x", "--b", "x", "--suite", "coding"})
	})
	if code != 2 || !strings.Contains(errOut, "different") {
		t.Errorf("eval compare with identical configs: exit = %d stderr %q; want 2", code, errOut)
	}

	// Unknown suite: refused, naming it.
	store := filepath.Join(t.TempDir(), "eval-schedules.json")
	_, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "replay", "--suite", "no-such-suite", "--eval-store", store})
	})
	if code != 1 || !strings.Contains(errOut, "unknown suite") {
		t.Errorf("eval replay unknown suite: exit = %d stderr %q; want 1 naming it", code, errOut)
	}

	// Known suite, no recorded runs: honest no-evidence, exit 0.
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "replay", "--suite", "reasoning-logic", "--eval-store", store})
	})
	if code != 0 || !strings.Contains(out, "no recorded runs") {
		t.Errorf("eval replay with empty store: exit = %d stdout %q; want 0 + no recorded runs", code, out)
	}
	out, _ = a10CaptureOutput(t, func() {
		code = run([]string{"eval", "compare", "--a", "a", "--b", "b", "--suite", "reasoning-logic", "--eval-store", store})
	})
	if code != 0 || !strings.Contains(out, "no-evidence") {
		t.Errorf("eval compare with empty store: exit = %d stdout %q; want 0 + no-evidence", code, out)
	}
}
