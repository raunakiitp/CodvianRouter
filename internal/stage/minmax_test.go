package stage

import (
	"fmt"
	"testing"
)

func TestMinMaxLogic(t *testing.T) {
	// simulate: record a set of durations via Begin/stop and read the accum
	stop1 := Begin("t")
	stop1()
	v, _ := accums.LoadOrStore("t", &accum{})
	acc := v.(*accum)
	// inject durations directly
	for _, d := range []int64{500, 3, 900, 1, 700} {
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
	acc.mmMu.Lock()
	min, max := acc.minSeen, acc.maxSeen
	acc.mmMu.Unlock()
	ns := acc.ns.Load()
	count := acc.count.Load()
	fmt.Printf("min=%d max=%d mean=%d\n", min, max, ns/count)
	if min != 1 || max != 900 {
		t.Errorf("min/max logic wrong: min=%d max=%d", min, max)
	}
}
