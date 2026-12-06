package stage

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestMinMaxLogic exercises the PRODUCTION stop path: Begin records
// real durations through the same accum update the request path uses,
// and the recorded min/max are then asserted.
//
// The instrument's `on` flag is read once at package init from
// CODVIAN_BENCH_STAGE_TIMING, so with the flag unset Begin returns a
// no-op and nothing is recorded. This test therefore re-executes
// itself as a child process with the flag set - the child runs the
// test body below and does the real measurement.
//
// Fail-when-removed: delete the min/max update from the stop func in
// stage.go and the child fails (minSeen/maxSeen stay 0, so "max never
// recorded the slow call" fires); restore it and the test passes.
func TestMinMaxLogic(t *testing.T) {
	if os.Getenv("CODVIAN_STAGE_MINMAX_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMinMaxLogic$", "-test.v")
		cmd.Env = append(os.Environ(),
			"CODVIAN_BENCH_STAGE_TIMING=1",
			"CODVIAN_STAGE_MINMAX_CHILD=1",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child run with the instrument enabled: %v\n%s", err, out)
		}
		return
	}

	const (
		name      = "minmax_test_production_path"
		calls     = 12
		fastSleep = 2 * time.Millisecond
		slowSleep = 40 * time.Millisecond
	)
	for i := 0; i < calls; i++ {
		stop := Begin(name)
		if i == calls-1 {
			time.Sleep(slowSleep) // the one call that must dominate the max
		} else {
			time.Sleep(fastSleep)
		}
		stop()
	}

	v, ok := accums.Load(name)
	if !ok {
		t.Fatalf("Begin(%q) recorded nothing: the stop func did not reach the accum", name)
	}
	acc := v.(*accum)
	acc.mmMu.Lock()
	gotMin, gotMax := acc.minSeen, acc.maxSeen
	acc.mmMu.Unlock()

	if got := acc.count.Load(); got != calls {
		t.Errorf("count = %d, want %d", got, calls)
	}
	if gotMax < int64(slowSleep) {
		t.Errorf("max = %d ns, want >= %d: the stop func did not record the slow call (min/max update removed?)", gotMax, int64(slowSleep))
	}
	if gotMin <= 0 {
		t.Errorf("min = %d ns, want > 0: the stop func recorded no minimum (min/max update removed?)", gotMin)
	}
	if gotMin > gotMax {
		t.Errorf("min = %d ns > max = %d ns: min/max bookkeeping is inverted", gotMin, gotMax)
	}
	t.Logf("recorded min=%d ns max=%d ns across %d real Begin/stop calls", gotMin, gotMax, calls)
}
