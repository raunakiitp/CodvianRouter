package eval

import (
	"context"
	"testing"
	"time"
)

// A model with no completed run has NO signal: Known is false)Skip. The
// zero value must never be read as a measured 0% pass rate, so a caller
// can only ever present a signal with runs behind it.
func TestModelSignalUnknownWithoutRuns(t *testing.T) {
	s := &Store{schedules: map[string]*Schedule{}}
	got := s.ModelSignal("m", 0)
	if got.Known {
		t.Fatalf("Known = true with no runs; want false (no runs behind it)")
	}
	if got.Runs != 0 || len(got.RunIDs) != 0 {
		t.Fatalf("expected an empty signal, got %+v", got)
	}
}

// Completed runs attributed to a model aggregate into a single signal:
// mean pass rate, mean latency, the run IDs behind it, and the run
// count. Only COMPLETED runs count — a failed run and a run with no
// attributed model are recorded in history but never contribute.
func TestModelSignalAggregatesCompletedRuns(t *testing.T) {
	s := &Store{schedules: map[string]*Schedule{}}
	mustAdd := func(r *Run) string {
		id, err := s.AddRun(r)
		if err != nil {
			t.Fatalf("AddRun: %v", err)
		}
		return id
	}
	// Attributed completed runs for "gpt-4o".
	id1 := mustAdd(&Run{ScheduleID: "s1", Model: "gpt-4o", Status: "completed", PassRate: 1.0, LatencyMs: 100, Total: 8, Passed: 8})
	id2 := mustAdd(&Run{ScheduleID: "s1", Model: "gpt-4o", Status: "completed", PassRate: 0.5, LatencyMs: 300, Total: 8, Passed: 4})
	// Different model: must not leak in.
	mustAdd(&Run{ScheduleID: "s2", Model: "claude", Status: "completed", PassRate: 1.0, LatencyMs: 10, Total: 8, Passed: 8})
	// Failed run (all cases failed): must not contribute.
	mustAdd(&Run{ScheduleID: "s3", Model: "gpt-4o", Status: "failed", PassRate: 0, LatencyMs: 500, Total: 8, Passed: 0})
	// No attributed model: must not contribute.
	mustAdd(&Run{ScheduleID: "s4", Model: "", Status: "completed", PassRate: 0.9, LatencyMs: 1, Total: 8, Passed: 7})

	got := s.ModelSignal("gpt-4o", 0)
	if !got.Known {
		t.Fatalf("Known = false after completed runs; want true")
	}
	if got.Runs != 2 {
		t.Fatalf("Runs = %d, want 2 (only the two completed attributed runs)", got.Runs)
	}
	if got.PassRate != 0.75 { // (1.0 + 0.5) / 2
		t.Fatalf("PassRate = %v, want 0.75", got.PassRate)
	}
	if got.LatencyMs != 200 { // (100 + 300) / 2
		t.Fatalf("LatencyMs = %v, want 200", got.LatencyMs)
	}
	if len(got.RunIDs) != 2 || got.RunIDs[0] != id2 || got.RunIDs[1] != id1 {
		t.Fatalf("RunIDs = %v, want [%s %s] (newest first)", got.RunIDs, id2, id1)
	}
}

// The limit bounds how many completed runs a model's signal averages
// over, so a months-old run cannot keep steering routing forever.
func TestModelSignalBoundedByLimit(t *testing.T) {
	s := &Store{schedules: map[string]*Schedule{}}
	for i := 0; i < 5; i++ {
		_, err := s.AddRun(&Run{ScheduleID: "s", Model: "m", Status: "completed", PassRate: 1.0, LatencyMs: 100, Total: 8, Passed: 8, StartedAt: time.Now().Add(-time.Duration(i) * time.Minute)})
		if err != nil {
			t.Fatalf("AddRun: %v", err)
		}
	}
	got := s.ModelSignal("m", 3)
	if got.Runs != 3 {
		t.Fatalf("Runs = %d, want 3 (bounded by limit)", got.Runs)
	}
	if len(got.RunIDs) != 3 {
		t.Fatalf("RunIDs len = %d, want 3", len(got.RunIDs))
	}
}

// The scheduler stamps the schedule's Model onto every run it records,
// so the per-model signal has a run to point at and survives schedule
// deletion. Without the stamp, a completed run could never be attributed
// to a model and the router would see nothing but "unknown".
func TestSchedulerStampsModelOnRun(t *testing.T) {
	st := &Store{schedules: map[string]*Schedule{}}
	if err := st.Upsert(&Schedule{ID: "quality", Model: "gpt-4o", Enabled: true, Every: time.Hour}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	sched := &Scheduler{Store: st, NewEngine: func() Engine { return fakeSchedEngine{pass: true} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go sched.Run(ctx, 5*time.Millisecond)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(st.History("quality", 0)) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	hist := st.History("quality", 0)
	if len(hist) != 1 {
		t.Fatalf("history = %d runs, want 1", len(hist))
	}
	if hist[0].Model != "gpt-4o" {
		t.Fatalf("run.Model = %q, want gpt-4o (the scheduler must stamp the schedule's model onto the run)", hist[0].Model)
	}
	if hist[0].Status != "completed" {
		t.Fatalf("run.Status = %q, want completed", hist[0].Status)
	}
	sig := st.ModelSignal("gpt-4o", 0)
	if !sig.Known {
		t.Fatal("ModelSignal not known after the scheduler completed the run")
	}
}
