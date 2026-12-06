// Package stage holds the bench-only per-stage request timing
// instrument (A15 latency continuation, Stage 1.2). Gated behind
// CODVIAN_BENCH_STAGE_TIMING=1, read once at package init: with the
// flag unset every hook is a single atomic load and branch, and no
// accumulation happens. The table is printed to stdout when the
// server shuts down, so a bench harness captures it from the
// router's own output. This is a measurement instrument, not a
// production feature: the flag is never set outside a bench run.
//
// Both the server (middleware chain) and the router (engine flow)
// record into it, so one profile run reports the whole request path.
package stage

import (
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// on is read once at init from CODVIAN_BENCH_STAGE_TIMING.
var on = false

// accum accumulates one stage's total nanoseconds, call count and
// min/max, so one cold outlier (an encoder load, a GC pause) cannot
// hide inside the mean: the table shows the distribution honestly.
type accum struct {
	ns      atomic.Int64
	count   atomic.Int64
	mmMu    sync.Mutex
	minSeen int64
	maxSeen int64
}

var accums sync.Map // string -> *accum

func init() {
	on = os.Getenv("CODVIAN_BENCH_STAGE_TIMING") == "1"
}

// Enabled reports whether the instrument is on (the env flag was set
// at package init). Callers use it to gate their own bench-only
// dumps.
func Enabled() bool { return on }

// Begin returns a stop func recording the elapsed time under name.
// With timing off it returns a no-op - one atomic load, no
// allocation.
func Begin(name string) func() {
	if !on {
		return noopStop
	}
	v, _ := accums.LoadOrStore(name, &accum{})
	acc := v.(*accum)
	start := time.Now()
	return func() {
		d := int64(time.Since(start))
		acc.ns.Add(d)
		acc.count.Add(1)
		acc.mmMu.Lock()
		if acc.maxSeen == 0 || d > acc.maxSeen {
			acc.maxSeen = d
		}
		if acc.minSeen == 0 || d < acc.minSeen {
			acc.minSeen = d
		}
		acc.mmMu.Unlock()
	}
}

func noopStop() {}

// Dump prints the per-stage table: total ns, call count, and us per
// call, highest us/call first. No-op with timing off.
func Dump() {
	if !on {
		return
	}
	type row struct {
		name   string
		ns     int64
		count  int64
		usEach float64
		minUS  float64
		maxUS  float64
	}
	rows := make([]row, 0, 16)
	accums.Range(func(k, v any) bool {
		acc := v.(*accum)
		ns := acc.ns.Load()
		count := acc.count.Load()
		us := 0.0
		if count > 0 {
			us = float64(ns) / float64(count) / 1000.0
		}
		acc.mmMu.Lock()
		minNS, maxNS := acc.minSeen, acc.maxSeen
		acc.mmMu.Unlock()
		rows = append(rows, row{
			name: k.(string), ns: ns, count: count, usEach: us,
			minUS: float64(minNS) / 1000.0,
			maxUS: float64(maxNS) / 1000.0,
		})
		return true
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].usEach > rows[j].usEach })
	fmt.Println("== stage timing (bench-only instrument) ==")
	fmt.Printf("%-18s %12s %10s %12s %10s %12s\n", "stage", "total_ms", "calls", "mean_us", "min_us", "max_us")
	for _, r := range rows {
		fmt.Printf("%-18s %12.1f %10d %12.1f %10.1f %12.1f\n", r.name, float64(r.ns)/1e6, r.count, r.usEach, r.minUS, r.maxUS)
	}
}
