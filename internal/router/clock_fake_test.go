package router

import (
	"sync"
	"testing"
	"time"
)

// fakeClock is a deterministic clock for the engine's waits.
//
// The test drives time by hand: advance(d) moves the clock forward and
// fires every timer whose deadline it passes, in deadline order. A timer
// armed by a firing callback is honoured in the same advance if its
// deadline is also reached. No wait costs wall time, so a test that
// proves "the 10 s Retry-After floor is really waited out" costs no
// wall time at all and can never drift towards the mutation gate's
// 60 s per-mutant timeout.
//
// The shape mirrors the SSE batcher's fake clock (internal/server
// sse_batch_test.go): timers are armed into a list, and advancing fires
// them in deadline order.
type fakeClock struct {
	mu     sync.Mutex
	cur    time.Time
	timers []*fakeClockTimer
	armed  chan struct{} // signalled (non-blocking) when a timer is armed
}

type fakeClockTimer struct {
	clk     *fakeClock
	fireAt  time.Time
	ch      chan time.Time
	fn      func()
	stopped bool
	fired   bool
}

// newFakeClock builds a fake clock at a fixed epoch, so every duration a
// test measures is exact.
func newFakeClock() *fakeClock {
	return &fakeClock{
		cur:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		armed: make(chan struct{}, 1),
	}
}

// now reads the fake clock.
func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

// newTimer arms a timer that fires once after d.
func (c *fakeClock) newTimer(d time.Duration) clockTimer {
	c.mu.Lock()
	t := &fakeClockTimer{clk: c, fireAt: c.cur.Add(d), ch: make(chan time.Time, 1)}
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	c.signalArmed()
	return t
}

// afterFunc arms a timer that calls f after d.
func (c *fakeClock) afterFunc(d time.Duration, f func()) clockTimer {
	c.mu.Lock()
	t := &fakeClockTimer{clk: c, fireAt: c.cur.Add(d), fn: f}
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	c.signalArmed()
	return t
}

func (c *fakeClock) signalArmed() {
	select {
	case c.armed <- struct{}{}:
	default:
	}
}

// C is the timer's firing channel.
func (t *fakeClockTimer) C() <-chan time.Time { return t.ch }

// Stop cancels the timer before it fires.
func (t *fakeClockTimer) Stop() bool {
	t.clk.mu.Lock()
	defer t.clk.mu.Unlock()
	if t.fired || t.stopped {
		return false
	}
	t.stopped = true
	return true
}

// advance moves the fake clock forward by d, firing every timer whose
// deadline it passes, in deadline order.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	target := c.cur.Add(d)
	for {
		var next *fakeClockTimer
		for _, t := range c.timers {
			if t.stopped || t.fired {
				continue
			}
			if !t.fireAt.After(target) && (next == nil || t.fireAt.Before(next.fireAt)) {
				next = t
			}
		}
		if next == nil {
			break
		}
		c.cur = next.fireAt
		next.fired = true
		fn := next.fn
		ch := next.ch
		at := next.fireAt
		c.mu.Unlock()
		if fn != nil {
			fn()
		} else {
			ch <- at
		}
		c.mu.Lock()
	}
	c.cur = target
	c.mu.Unlock()
}

// advanceToNext fires the earliest pending timer, moving the clock to its
// deadline. It reports false when no timer is pending.
func (c *fakeClock) advanceToNext() bool {
	c.mu.Lock()
	var next *fakeClockTimer
	for _, t := range c.timers {
		if t.stopped || t.fired {
			continue
		}
		if next == nil || t.fireAt.Before(next.fireAt) {
			next = t
		}
	}
	if next == nil {
		c.mu.Unlock()
		return false
	}
	d := next.fireAt.Sub(c.cur)
	c.mu.Unlock()
	c.advance(d)
	return true
}

// autoAdvance fires every timer the moment it is armed, so the engine's
// waits cost no wall time. It stops when done is closed.
func (c *fakeClock) autoAdvance(done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case <-c.armed:
			for c.advanceToNext() {
				select {
				case <-done:
					return
				default:
				}
			}
		}
	}
}

// waits records every duration the engine waited for, in order. It is
// the assertion surface a fake-clock test uses in place of the wall
// clock: the engine still computed the same duration, it just did not
// spend it.
type waitRecorder struct {
	mu    sync.Mutex
	waits []time.Duration
}

func (w *waitRecorder) record(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.waits = append(w.waits, d)
}

func (w *waitRecorder) all() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]time.Duration, len(w.waits))
	copy(out, w.waits)
	return out
}

func (w *waitRecorder) total() time.Duration {
	var sum time.Duration
	for _, d := range w.all() {
		sum += d
	}
	return sum
}

// newFakeClockSeam builds a fake clock, the recorder that logs what the
// engine waited for, and the engine seam that reads both. A test that
// needs the clock before the engine exists (a fake provider that waits
// on the same clock) uses this directly.
func newFakeClockSeam() (*fakeClock, *waitRecorder, *routerClock) {
	clk := newFakeClock()
	rec := &waitRecorder{}
	seam := &routerClock{
		newTimer: func(d time.Duration) clockTimer {
			rec.record(d)
			return clk.newTimer(d)
		},
		afterFunc: func(d time.Duration, f func()) clockTimer {
			rec.record(d)
			return clk.afterFunc(d, f)
		},
		now: clk.now,
	}
	return clk, rec, seam
}

// driveFakeClock starts the auto-advance driver for clk: every timer
// the engine arms fires as soon as it is armed, so a wait costs no wall
// time. The driver stops when the test ends, so no goroutine outlives it.
func driveFakeClock(t *testing.T, clk *fakeClock) {
	t.Helper()
	done := make(chan struct{})
	go clk.autoAdvance(done)
	t.Cleanup(func() { close(done) })
}

// installFakeClock puts the fake clock on the engine and starts the
// auto-advance driver. The returned recorder lists the durations the
// engine waited for; the returned clock can be driven by hand.
func installFakeClock(t *testing.T, eng *Engine) (*fakeClock, *waitRecorder) {
	t.Helper()
	clk, rec, seam := newFakeClockSeam()
	eng.clock = seam
	driveFakeClock(t, clk)
	return clk, rec
}
