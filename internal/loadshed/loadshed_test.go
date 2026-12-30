package loadshed

import (
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// scriptedProber returns a fixed signal, optionally refreshing from an
// atomic value so tests can flip pressure mid-run.
type scriptedProber struct {
	sig atomic.Value // holds Signal
}

func (s *scriptedProber) Probe() (Signal, error) { return s.sig.Load().(Signal), nil }
func (s *scriptedProber) set(sig Signal)         { s.sig.Store(sig) }

func TestMayAdmitNoPressure(t *testing.T) {
	p := &scriptedProber{}
	p.set(Signal{CPU: 0.2, Memory: 0.3})
	s := NewShedder(p, 0.8, 0.9, PriorityHigh, time.Second)
	for _, prio := range []Priority{PriorityCritical, PriorityHigh, PriorityDefault, PriorityLow} {
		if !s.MayAdmit(prio) {
			t.Errorf("MayAdmit(%v) = false under no pressure, want true", prio)
		}
	}
}

func TestMayAdmitShedsLowClasses(t *testing.T) {
	p := &scriptedProber{}
	p.set(Signal{CPU: 0.95, Memory: 0.1}) // CPU pressure only
	s := NewShedder(p, 0.8, 0.9, PriorityHigh, time.Second)
	if !s.MayAdmit(PriorityCritical) {
		t.Errorf("MayAdmit(critical) = false under pressure, want true")
	}
	if !s.MayAdmit(PriorityHigh) {
		t.Errorf("MayAdmit(high) = false under pressure, want true")
	}
	if s.MayAdmit(PriorityDefault) {
		t.Errorf("MayAdmit(default) = true under pressure, want false")
	}
	if s.MayAdmit(PriorityLow) {
		t.Errorf("MayAdmit(low) = true under pressure, want false")
	}
}

func TestMayAdmitMemoryPressure(t *testing.T) {
	p := &scriptedProber{}
	p.set(Signal{CPU: 0.1, Memory: 0.95}) // memory pressure only
	s := NewShedder(p, 0.8, 0.9, PriorityCritical, time.Second)
	if !s.MayAdmit(PriorityCritical) {
		t.Errorf("MayAdmit(critical) = false under memory pressure, want true")
	}
	if s.MayAdmit(PriorityHigh) {
		t.Errorf("MayAdmit(high) = true under memory pressure, want false")
	}
}

func TestMayAdmitFailOpenOnProberError(t *testing.T) {
	p := &erroringProber{}
	s := NewShedder(p, 0.8, 0.9, PriorityCritical, time.Second)
	if !s.MayAdmit(PriorityLow) {
		t.Errorf("MayAdmit(low) = false on prober error, want true (fail open)")
	}
}

func TestMayAdmitUnmeasuredSignalNeverSheds(t *testing.T) {
	p := &scriptedProber{}
	p.set(Signal{CPU: -1, Memory: -1}) // nothing measurable
	s := NewShedder(p, 0.8, 0.9, PriorityCritical, time.Second)
	if !s.MayAdmit(PriorityLow) {
		t.Errorf("MayAdmit(low) = false with no measurable signal, want true")
	}
	// One measured signal below threshold: no pressure.
	p.set(Signal{CPU: -1, Memory: 0.5})
	if !s.MayAdmit(PriorityLow) {
		t.Errorf("MayAdmit(low) = false below threshold, want true")
	}
}

// HostProber must satisfy the Prober interface so the shedder can be built
// with the real host reader in production.
var _ Prober = (*HostProber)(nil)

// TestHostProberSignalsPresentOnThisHost: the host signal must be present
// (measurable) on the host the router runs on — an unmeasurable -1 would
// silently disable load shedding. On this host (Windows, no /proc) the
// signal honestly reports an error (no fabricated {0,0}); on Linux the
// signal reports real CPU/memory in [0,1].
func TestHostProberSignalsPresentOnThisHost(t *testing.T) {
	sig, err := (&HostProber{}).Probe()
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Fatalf("Probe: expected error on Windows, got signal %+v", sig)
		}
		return
	}
	if err != nil {
		t.Fatalf("Probe: %v, want a usable signal on this host", err)
	}
	if sig.CPU == -1 || sig.Memory == -1 {
		t.Fatalf("signal = %+v, want no unmeasurable -1 fields", sig)
	}
	if sig.CPU < 0 || sig.CPU > 1 || sig.Memory < 0 || sig.Memory > 1 {
		t.Fatalf("signal = %+v, want both fields in [0,1]", sig)
	}
}

// TestHostProberShedsUnderScriptedPressure keeps the scripted signal path
// covered (the shipped reader cannot apply pressure on demand).
func TestHostProberShedsUnderScriptedPressure(t *testing.T) {
	p := &scriptedProber{}
	p.set(Signal{CPU: 0.95, Memory: 0.1})
	s := NewShedder(p, 0.8, 0.9, PriorityHigh, time.Second)
	if !s.MayAdmit(PriorityCritical) || !s.MayAdmit(PriorityHigh) {
		t.Errorf("critical/high must be admitted under CPU pressure")
	}
	if s.MayAdmit(PriorityDefault) || s.MayAdmit(PriorityLow) {
		t.Errorf("default/low must be shed under CPU pressure")
	}
}

// TestSignalPressure checks the threshold edges of Signal.Pressure.
func TestSignalPressure(t *testing.T) {
	sig := Signal{CPU: 0.9, Memory: 0.1}
	if !sig.Pressure(0.8, 0.9) {
		t.Error("cpu pressure not detected")
	}
	sig = Signal{CPU: 0.1, Memory: 0.95}
	if !sig.Pressure(0.8, 0.9) {
		t.Error("memory pressure not detected")
	}
	sig = Signal{CPU: 0.8, Memory: 0.9}
	if sig.Pressure(0.8, 0.9) {
		t.Error("exactly-at-threshold is not pressure")
	}
	sig = Signal{CPU: -1, Memory: -1}
	if sig.Pressure(0.8, 0.9) {
		t.Error("unmeasured signals are not pressure")
	}
}

type erroringProber struct{}

func (erroringProber) Probe() (Signal, error) { return Signal{}, errors.New("probe failed") }

// TestParseProcStatLine pins the /proc/stat aggregate-line parse: the
// "cpu" line yields its eight counters exactly; per-core, lookalike,
// short, and non-numeric lines never match.
func TestParseProcStatLine(t *testing.T) {
	c, ok := parseProcStatLine("cpu  100 2 50 900 10 3 4 5 6 7")
	if !ok {
		t.Fatal("aggregate cpu line did not parse")
	}
	want := cpuTimes{user: 100, nice: 2, system: 50, idle: 900, iowait: 10, irq: 3, softirq: 4, steal: 5}
	if c != want {
		t.Errorf("parsed = %+v, want %+v", c, want)
	}
	for _, line := range []string{
		"cpu0 100 2 50 900 10 3 4 5",
		"cpufoo 100 2 50 900 10 3 4 5",
		"cpu 100 2 50",
		"cpu a b c d e f g h",
		"intr 12345",
		"",
	} {
		if _, ok := parseProcStatLine(line); ok {
			t.Errorf("parseProcStatLine(%q) matched, want no match", line)
		}
	}
}

// TestReadProcStatFromSkipsPerCoreLines: a /proc/stat stream whose
// aggregate line follows per-core lines still yields the aggregate
// counters, and a stream with no aggregate line errors honestly.
func TestReadProcStatFromSkipsPerCoreLines(t *testing.T) {
	stream := "cpu0 1 1 1 1 1 1 1 1\ncpu1 2 2 2 2 2 2 2 2\ncpu  10 20 30 40 50 60 70 80\nintr 9\n"
	c, err := readProcStatFrom(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("readProcStatFrom: %v", err)
	}
	want := cpuTimes{user: 10, nice: 20, system: 30, idle: 40, iowait: 50, irq: 60, softirq: 70, steal: 80}
	if c != want {
		t.Errorf("read = %+v, want aggregate %+v", c, want)
	}
	if _, err := readProcStatFrom(strings.NewReader("cpu0 1 1 1 1 1 1 1 1\n")); err == nil {
		t.Error("readProcStatFrom with no aggregate line = nil error, want error")
	}
}

func TestPriorityString(t *testing.T) {
	if PriorityCritical.String() != "critical" || PriorityLow.String() != "low" {
		t.Errorf("bad priority names")
	}
}
