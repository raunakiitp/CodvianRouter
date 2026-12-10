// G37: team quality floor enforced on the eval-scheduler path.
//
// The floor (org.Team.MinEvalQuality) was already enforced on the
// interactive routing path (evaluateTeamPolicy, internal/server/teams.go)
// but the eval scheduler dispatched a team-bound schedule's named model
// regardless of it. These tests pin the scheduler-path enforcement: the
// SAME floor value read from the org model (a real org.Store, not a
// copy), the SAME comparison the routing path uses (a measured signal
// below the floor blocks; no signal is allowed), and a recorded
// enforcement outcome per run so a blocked run is distinguishable from
// a run that never started.
package eval

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/org"
	"github.com/raunakiitp/codvian-router/internal/provider"
)

// floorFromOrg returns the scheduler hook wired to a real org.Store, the
// same shape of wiring the server installs (Server.teamEvalQualityFloor):
// the floor is read from the org model at dispatch time, never copied.
func floorFromOrg(orgs *org.Store) func(teamID string) (float64, bool) {
	return func(teamID string) (float64, bool) {
		team, ok := orgs.Team(teamID)
		if !ok || team == nil || team.MinEvalQuality <= 0 {
			return 0, false
		}
		return team.MinEvalQuality, true
	}
}

// seedModelRun records one completed scheduled run attributed to model,
// so Store.ModelSignal reports a measured signal for it exactly as a
// real completed schedule run would.
func seedModelRun(t *testing.T, st *Store, model string, passRate float64) {
	t.Helper()
	if _, err := st.AddRun(&Run{
		ScheduleID: "seed-" + model,
		Model:      model,
		Status:     "completed",
		PassRate:   passRate,
		Total:      10,
		Passed:     int(passRate * 10),
		StartedAt:  time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatalf("seeding model signal for %s: %v", model, err)
	}
}

// countingEngine wraps fakeSchedEngine and counts every engine call, so
// a blocked run can prove no case ever reached the engine.
type countingEngine struct {
	inner fakeSchedEngine
	calls int
}

func (c *countingEngine) Chat(ctx context.Context, req provider.ChatRequest) (*provider.ChatResponse, error) {
	c.calls++
	return c.inner.Chat(ctx, req)
}

func TestSchedulerQualityFloor(t *testing.T) {
	orgs, err := org.Open(filepath.Join(t.TempDir(), "org.json"))
	if err != nil {
		t.Fatalf("opening org store: %v", err)
	}
	if err := orgs.AddOrg(&org.Organization{ID: "org-g37", Name: "G37"}, org.RoleOwner); err != nil {
		t.Fatalf("adding org: %v", err)
	}
	// Three teams: one whose latest eval signal is below its floor, one
	// at/above it, and one with no floor at all.
	for _, tc := range []struct {
		id    string
		floor float64
	}{{"team-below", 0.5}, {"team-above", 0.5}, {"team-nofloor", 0}} {
		if err := orgs.AddTeam(&org.Team{ID: tc.id, OrgID: "org-g37", Name: tc.id, MinEvalQuality: tc.floor}, org.RoleOwner); err != nil {
			t.Fatalf("adding team %s: %v", tc.id, err)
		}
	}

	st, err := Open("") // in-memory
	if err != nil {
		t.Fatalf("opening eval store: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := &countingEngine{inner: fakeSchedEngine{pass: true}}
	s := &Scheduler{
		Store:                st,
		NewEngine:            func() Engine { return eng },
		TeamEvalQualityFloor: floorFromOrg(orgs),
	}

	// Model signals from completed scheduled runs: the same source the
	// routing path reads (Server.EvalModelSignal -> Store.ModelSignal).
	seedModelRun(t, st, "m-below", 0.2) // below the 0.5 floor
	seedModelRun(t, st, "m-above", 0.8) // at/above the 0.5 floor

	// A team-bound schedule runs the permanent regression suite against
	// its named model; fakeSchedEngine{pass: true} passes every case.
	mkSchedule := func(id, teamID, model string) {
		t.Helper()
		if err := st.Upsert(&Schedule{
			ID: id, Every: time.Hour, Enabled: true,
			Suite: "permanent", Model: model, TeamID: teamID,
			UseRealEngine: true,
		}); err != nil {
			t.Fatalf("upserting schedule %s: %v", id, err)
		}
	}

	t.Run("below floor blocks the scheduled run", func(t *testing.T) {
		mkSchedule("sched-below", "team-below", "m-below")
		before := eng.calls
		run, ok := s.RunNowSync(ctx, "sched-below")
		if !ok || run == nil {
			t.Fatal("RunNowSync returned no run record")
		}
		if run.Status != "blocked" {
			t.Fatalf("run status = %q, want \"blocked\" (error=%q)", run.Status, run.Error)
		}
		if run.Total != 0 || run.Passed != 0 || run.Scored {
			t.Fatalf("blocked run executed cases: total=%d passed=%d scored=%v", run.Total, run.Passed, run.Scored)
		}
		if eng.calls != before {
			t.Fatalf("blocked run reached the engine %d time(s)", eng.calls-before)
		}
		if run.QualityFloor == nil {
			t.Fatal("blocked run carries no QualityFloor outcome")
		}
		qf := run.QualityFloor
		if qf.TeamID != "team-below" || qf.Floor != 0.5 || qf.Passed {
			t.Fatalf("QualityFloor = %+v, want team-below / floor 0.5 / not passed", qf)
		}
		if !qf.Known || qf.Signal != 0.2 {
			t.Fatalf("QualityFloor signal = %+v, want known 0.2 (the model's latest eval signal)", qf)
		}
		if !strings.Contains(run.Error, "below team team-below floor 0.5") {
			t.Fatalf("run.Error = %q, want it to name the team and floor", run.Error)
		}
		// The blocked run is IN history — distinguishable from a run
		// that never started (which would leave no record at all).
		hist := st.History("sched-below", 5)
		if len(hist) != 1 || hist[0].Status != "blocked" || hist[0].QualityFloor == nil {
			t.Fatalf("blocked run not recorded in history: %+v", hist)
		}
	})

	t.Run("at or above floor runs normally", func(t *testing.T) {
		mkSchedule("sched-above", "team-above", "m-above")
		run, ok := s.RunNowSync(ctx, "sched-above")
		if !ok || run == nil {
			t.Fatal("RunNowSync returned no run record")
		}
		if run.Status != "completed" || run.Total == 0 {
			t.Fatalf("run status = %q total = %d, want a normally executed run", run.Status, run.Total)
		}
		if run.QualityFloor == nil {
			t.Fatal("enforced run carries no QualityFloor outcome")
		}
		qf := run.QualityFloor
		if qf.TeamID != "team-above" || qf.Floor != 0.5 || !qf.Passed || !qf.Known || qf.Signal != 0.8 {
			t.Fatalf("QualityFloor = %+v, want team-above / floor 0.5 / passed on known signal 0.8", qf)
		}
	})

	t.Run("team with no floor is unaffected", func(t *testing.T) {
		// The model's signal is below 0.5, but the team has no floor:
		// the routing path would not enforce one, so the scheduler must
		// not either.
		mkSchedule("sched-nofloor", "team-nofloor", "m-below")
		run, ok := s.RunNowSync(ctx, "sched-nofloor")
		if !ok || run == nil {
			t.Fatal("RunNowSync returned no run record")
		}
		if run.Status != "completed" || run.Total == 0 {
			t.Fatalf("run status = %q total = %d, want a normally executed run", run.Status, run.Total)
		}
		if run.QualityFloor != nil {
			t.Fatalf("run with no floor in force carries a QualityFloor outcome: %+v", run.QualityFloor)
		}
	})

	t.Run("model with no eval signal is allowed under a floor", func(t *testing.T) {
		// Mirrors the routing path's rule: absence of evidence is not
		// failure. team-below has a 0.5 floor, m-unknown has never had a
		// completed attributed run.
		mkSchedule("sched-unknown", "team-below", "m-unknown")
		run, ok := s.RunNowSync(ctx, "sched-unknown")
		if !ok || run == nil {
			t.Fatal("RunNowSync returned no run record")
		}
		if run.Status != "completed" || run.Total == 0 {
			t.Fatalf("run status = %q total = %d, want a normally executed run", run.Status, run.Total)
		}
		if run.QualityFloor == nil || run.QualityFloor.Known || !run.QualityFloor.Passed {
			t.Fatalf("QualityFloor = %+v, want floor applied with unknown signal and passed", run.QualityFloor)
		}
	})
}
