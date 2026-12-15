package loadshed

import (
	"errors"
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

func TestPriorityString(t *testing.T) {
	if PriorityCritical.String() != "critical" || PriorityLow.String() != "low" {
		t.Errorf("bad priority names")
	}
}
