// The engine's clock seam.
//
// Every wait the engine performs goes through this seam: the Retry-After
// floor, the transient backoff, the 429 backoff, the hedge delay and the
// preferred-failover timer. The wall clock is the default, so production
// behaviour is byte-for-byte what it was; a test can install a fake clock
// (see clock_fake_test.go) and drive time by hand.
//
// The seam exists because a wall-clock wait is a wall-clock wait. A test
// that proves "the 10 s Retry-After floor is really waited out" used to
// cost 10 s of suite time, and a suite that sleeps for 30 s can cross a
// 60 s budget that has nothing to do with what it measures: the mutation
// gate runs each mutant against the covering tests under a 60 s timeout,
// so a slow test turns into a TIMED OUT mutant — one whose verdict then
// flips with the load on the machine. A fake clock makes the wait
// deterministic and free: the engine still waits for exactly the duration
// it computed, the test still asserts that duration, and no wait can
// approach the timeout boundary.
//
// The same shape as the SSE batcher's injectable timer (internal/server
// sse_batch.go): the production code takes the seam as a parameter, the
// test supplies the fake.
package router

import (
	"context"
	"time"
)

// clockTimer is the minimal timer surface the engine needs: a channel
// that fires once, and a way to cancel it before it fires.
type clockTimer interface {
	C() <-chan time.Time
	Stop() bool
}

// realClockTimer adapts *time.Timer to clockTimer (time.Timer exposes
// its channel as a field, not a method).
type realClockTimer struct{ *time.Timer }

func (t realClockTimer) C() <-chan time.Time { return t.Timer.C }

// routerClock is the engine's seam over the wall clock. The zero value is
// not usable; take realClock or a fake.
type routerClock struct {
	// newTimer arms a timer that fires once after d.
	newTimer func(time.Duration) clockTimer
	// afterFunc arms a timer that calls f after d.
	afterFunc func(time.Duration, func()) clockTimer
	// now reads the clock.
	now func() time.Time
}

// realClock is the wall clock: the default for every engine.
var realClock = routerClock{
	newTimer:  func(d time.Duration) clockTimer { return realClockTimer{time.NewTimer(d)} },
	afterFunc: func(d time.Duration, f func()) clockTimer { return realClockTimer{time.AfterFunc(d, f)} },
	now:       time.Now,
}

// clk returns the engine's clock seam, falling back to the wall clock for
// an engine that was not built by NewEngine.
func (e *Engine) clk() *routerClock {
	if e == nil || e.clock == nil {
		return &realClock
	}
	return e.clock
}

// sleep waits for d or until ctx is done. It reports false if ctx ended.
// The wait goes through the clock seam, so a test with a fake clock pays
// no wall time for it.
func (e *Engine) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := e.clk().newTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C():
		return true
	}
}
