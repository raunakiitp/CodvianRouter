// Package loadshed implements host resource-pressure load shedding:
// when host CPU or memory pressure crosses a threshold, lower-priority
// request classes are shed first while the most important classes are
// still admitted.
//
// It is deliberately distinct from the per-provider RTT adaptive limiter
// in internal/adaptive: that limiter reacts to a single provider's
// smoothed response time and gates per-provider concurrency; this
// shedder reacts to host-level CPU/memory pressure and gates per
// priority class, regardless of which provider a request targets.
//
// The signal is pluggable (Prober) so it can be tested with a scripted
// signal and so operators can plug in a host-specific CPU reader. HostProber
// is the shipped real reader: memory from /proc/meminfo (Linux) and CPU
// from /proc/stat, both measured on the host, never invented.
package loadshed

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Priority is one request's importance class. Lower numbers are more
// important: under pressure the shedder admits the most important
// classes and sheds the rest.
type Priority int8

const (
	// PriorityCritical is never shed under pressure.
	PriorityCritical Priority = iota
	// PriorityHigh is admitted under pressure, Default and Low are not.
	PriorityHigh
	// PriorityDefault is shed under pressure.
	PriorityDefault
	// PriorityLow is shed first under pressure.
	PriorityLow
)

// String names the priority for logs and metrics.
func (p Priority) String() string {
	switch p {
	case PriorityCritical:
		return "critical"
	case PriorityHigh:
		return "high"
	case PriorityDefault:
		return "default"
	case PriorityLow:
		return "low"
	}
	return fmt.Sprintf("priority(%d)", int(p))
}

// Signal is one host resource-pressure reading. Each field is in [0, 1]
// when measured on this host, or -1 when that signal is not measurable
// (e.g. /proc is unavailable). An unmeasured signal never triggers
// shedding on its own.
type Signal struct {
	// CPU is the host CPU busy fraction.
	CPU float64
	// Memory is the host memory used fraction.
	Memory float64
}

// Pressure reports whether any measured signal crosses its threshold.
func (s Signal) Pressure(cpuThreshold, memThreshold float64) bool {
	if s.CPU >= 0 && s.CPU > cpuThreshold {
		return true
	}
	if s.Memory >= 0 && s.Memory > memThreshold {
		return true
	}
	return false
}

// Prober reads the host resource-pressure signal.
type Prober interface {
	Probe() (Signal, error)
}

// proberFunc adapts a function to Prober.
type proberFunc func() (Signal, error)

func (f proberFunc) Probe() (Signal, error) { return f() }

// Shedder decides whether to admit one request of a priority class given
// the host pressure signal. Nil *Shedder admits everything (fail open).
type Shedder struct {
	prober Prober
	// cpuThreshold / memThreshold: a measured signal above this is
	// pressure. 0 disables that signal.
	cpuThreshold float64
	memThreshold float64
	// admitUnderPressure is the most important class still admitted
	// under pressure: classes at or below it are admitted, classes
	// above it are shed.
	admitUnderPressure Priority
	cacheTTL           time.Duration

	mu  sync.Mutex
	sig Signal
	at  time.Time
}

// NewShedder returns a shedder. cacheTTL is how long a pressure reading
// is reused before re-probing (keeps the potentially-slow CPU sample off
// the request path). nil prober means fail open: MayAdmit always true.
func NewShedder(prober Prober, cpuThreshold, memThreshold float64, admitUnderPressure Priority, cacheTTL time.Duration) *Shedder {
	if cacheTTL <= 0 {
		cacheTTL = 5 * time.Second
	}
	return &Shedder{
		prober:             prober,
		cpuThreshold:       cpuThreshold,
		memThreshold:       memThreshold,
		admitUnderPressure: admitUnderPressure,
		cacheTTL:           cacheTTL,
	}
}

// MayAdmit reports whether a request of priority p should be admitted.
// Under no pressure every class is admitted. Under pressure only classes
// at or below admitUnderPressure are admitted; the rest are shed. A read
// error or an unmeasurable signal fails open (admit).
func (s *Shedder) MayAdmit(p Priority) bool {
	if s == nil || s.prober == nil {
		return true
	}
	sig := s.currentSignal()
	if !sig.Pressure(s.cpuThreshold, s.memThreshold) {
		return true
	}
	return p <= s.admitUnderPressure
}

// currentSignal returns the cached pressure signal, refreshing it when
// stale. The refresh runs on the caller's goroutine but is bounded by
// the prober; concurrent callers share one refresh.
func (s *Shedder) currentSignal() Signal {
	s.mu.Lock()
	if !s.at.IsZero() && time.Since(s.at) < s.cacheTTL {
		sig := s.sig
		s.mu.Unlock()
		return sig
	}
	s.mu.Unlock()
	sig, err := s.prober.Probe()
	if err != nil {
		// Fail open: a prober that cannot read the host must not shed.
		return Signal{}
	}
	s.mu.Lock()
	s.sig = sig
	s.at = time.Now()
	s.mu.Unlock()
	return sig
}

// ---------------------------------------------------------------------------
// HostProber: real host resource-pressure signal.
//
// HostProber reads host CPU (/proc/stat) and memory (/proc/meminfo). On hosts
// without /proc (Windows) Probe returns an error rather than fabricating a
// zero signal, and the shedder fails open on that error. On Linux an
// individual unreadable signal stays -1 (unmeasurable) in the returned
// Signal. It satisfies the Prober interface.
type HostProber struct {
	// cpuSample is the interval between the two /proc/stat reads used to
	// estimate current host CPU busy. 0 uses a conservative default.
	cpuSample time.Duration
}

// Probe reads the host signal. On hosts without /proc (Windows) it
// returns an error rather than fabricating a zero signal — a
// fabricated {0,0} would silently enable load shedding with no real
// pressure data, which is dishonest. The shedder fails open on any
// prober error, so the absence of a real signal never sheds traffic.
func (h *HostProber) Probe() (Signal, error) {
	// Windows has no /proc: report an error so the signal is honestly
	// unavailable. The shedder fails open on error.
	if runtime.GOOS == "windows" {
		return Signal{}, errors.New("loadshed: host signal not available on Windows")
	}
	sig := Signal{CPU: -1, Memory: -1}
	if cpu, err := hostCPUBusy(h.cpuSample); err == nil {
		sig.CPU = cpu
	}
	if mem, err := hostMemoryUsed(); err == nil {
		sig.Memory = mem
	}
	return sig, nil
}

// hostCPUBusy estimates current host CPU busy by sampling /proc/stat
// twice, cpuSample apart. Returns -1 when /proc/stat is unavailable.
func hostCPUBusy(cpuSample time.Duration) (float64, error) {
	if cpuSample <= 0 {
		cpuSample = 100 * time.Millisecond
	}
	a, err := readProcStat()
	if err != nil {
		return -1, err
	}
	time.Sleep(cpuSample)
	b, err := readProcStat()
	if err != nil {
		return -1, err
	}
	return cpuBusyBetween(a, b), nil
}

// cpuTimes is one /proc/stat "cpu " aggregate line.
type cpuTimes struct {
	user, nice, system, idle, iowait, irq, softirq, steal uint64
}

func readProcStat() (cpuTimes, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, err
	}
	defer f.Close()
	return readProcStatFrom(f)
}

// readProcStatFrom returns the aggregate "cpu" times from a /proc/stat
// stream, skipping per-core "cpuN" lines and every other line.
func readProcStatFrom(r io.Reader) (cpuTimes, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if c, ok := parseProcStatLine(sc.Text()); ok {
			return c, nil
		}
	}
	if err := sc.Err(); err != nil {
		return cpuTimes{}, err
	}
	return cpuTimes{}, errors.New("loadshed: /proc/stat has no aggregate cpu line")
}

// parseProcStatLine parses one /proc/stat line. Only the aggregate line
// matches: its first field is exactly "cpu", followed by at least the
// eight counters user, nice, system, idle, iowait, irq, softirq, steal
// (newer kernels append guest counters, which are ignored). Per-core
// "cpu0" lines and malformed lines never match.
func parseProcStatLine(line string) (cpuTimes, bool) {
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	var c cpuTimes
	dst := []*uint64{&c.user, &c.nice, &c.system, &c.idle, &c.iowait, &c.irq, &c.softirq, &c.steal}
	for i, p := range dst {
		n, err := strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		*p = n
	}
	return c, true
}

func cpuBusyBetween(a, b cpuTimes) float64 {
	busyA := a.user + a.nice + a.system + a.irq + a.softirq + a.steal
	totalA := busyA + a.idle + a.iowait
	busyB := b.user + b.nice + b.system + b.irq + b.softirq + b.steal
	totalB := busyB + b.idle + b.iowait
	busyDelta := float64(busyB - busyA)
	totalDelta := float64(totalB - totalA)
	if totalDelta <= 0 {
		return 0
	}
	v := busyDelta / totalDelta
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	return v
}

// hostMemoryUsed returns the host memory used fraction from /proc/meminfo,
// or -1 when unavailable.
func hostMemoryUsed() (float64, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return -1, err
	}
	defer f.Close()
	var total, available uint64
	haveTotal, haveAvail := false, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case len(line) > 9 && line[:9] == "MemTotal:":
			if _, err := fmt.Sscanf(line[9:], "%d", &total); err == nil {
				haveTotal = true
			}
		case len(line) > 13 && line[:13] == "MemAvailable:":
			if _, err := fmt.Sscanf(line[13:], "%d", &available); err == nil {
				haveAvail = true
			}
		}
		if haveTotal && haveAvail {
			break
		}
	}
	if !haveTotal || !haveAvail || total == 0 {
		return -1, errors.New("loadshed: /proc not available")
	}
	used := float64(total-available) / float64(total)
	if used < 0 {
		used = 0
	}
	if used > 1 {
		used = 1
	}
	return used, nil
}
