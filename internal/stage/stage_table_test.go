// Tests for the bench-only stage-timing instrument. The instrument is
// gated by CODVIAN_BENCH_STAGE_TIMING read once at package init: under
// `go test` it is off, so the tests pin the OFF behaviour (a no-op
// stop func, a silent Dump) and skip the accumulation path under a
// bench env where the flag is legitimately set.
package stage

import (
	"bytes"
	"os"
	"testing"
)

// TestEnabledMatchesEnvFlag: Enabled reflects the init-time env read —
// it must never drift from CODVIAN_BENCH_STAGE_TIMING.
func TestEnabledMatchesEnvFlag(t *testing.T) {
	want := os.Getenv("CODVIAN_BENCH_STAGE_TIMING") == "1"
	if got := Enabled(); got != want {
		t.Errorf("Enabled() = %v; want %v (env flag is %q)", got, want, os.Getenv("CODVIAN_BENCH_STAGE_TIMING"))
	}
}

// TestBeginStopIsCallableAnyMode: Begin returns a stop func that is
// safe to call in both modes — in the off mode it must be a no-op (no
// allocation, no panic); calling it twice must never panic either.
func TestBeginStopIsCallableAnyMode(t *testing.T) {
	stop := Begin("stage-test-probe")
	stop()
	stop()
}

// TestDumpSilentWhenDisabled: with the instrument off, Dump prints
// nothing — the table must never leak into non-bench output.
func TestDumpSilentWhenDisabled(t *testing.T) {
	if Enabled() {
		t.Skip("CODVIAN_BENCH_STAGE_TIMING is set: the instrument is legitimately on, the off-path does not apply")
	}
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	Dump()
	os.Stdout = old
	_ = w.Close()

	buf := &bytes.Buffer{}
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("read captured output: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("Dump printed %q while disabled; want silence", buf.String())
	}
}
