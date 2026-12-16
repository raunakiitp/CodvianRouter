// Package health addition: per-model empty-turn counting.
//
// An "empty turn" is a model turn that produced no usable content (no
// generated text, no tool calls, no tokens). Counting them per model is
// a health signal: a model that repeatedly returns empty turns is
// unhealthy even when its key is valid and its provider-level probe is
// up. The counter is keyed by model id (not provider): a provider can be
// up while one of its models keeps returning empty turns.
//
// Counts are real (incremented only when a turn is observed empty),
// bounded per model, and never synthesized. A model with no recorded
// empty turns reports zero — not "unknown" and not "healthy".
package health

import (
	"strings"
	"sync"
)

// EmptyTurnCounter counts empty turns per model. Safe for concurrent use.
type EmptyTurnCounter struct {
	mu          sync.Mutex
	counts      map[string]int
	streaks     map[string]int
	maxPerModel int // cap per model so one runaway model cannot grow memory without bound
}

// NewEmptyTurnCounter returns a counter retaining at most maxPerModel
// distinct models and at most maxCount counts per model (older counts
// for a model are not tracked individually — only the total, which is
// why the cap is on distinct models, not on the count).
func NewEmptyTurnCounter(maxPerModel int) *EmptyTurnCounter {
	if maxPerModel <= 0 {
		maxPerModel = 1000
	}
	return &EmptyTurnCounter{counts: map[string]int{}, streaks: map[string]int{}, maxPerModel: maxPerModel}
}

// Add records one empty turn for model and increments its consecutive
// streak.
func (c *EmptyTurnCounter) Add(model string) {
	if strings.TrimSpace(model) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	if c.streaks == nil {
		c.streaks = map[string]int{}
	}
	if _, ok := c.counts[model]; !ok {
		if len(c.counts) >= c.maxPerModel {
			return // at capacity: do not track new models
		}
	}
	c.counts[model]++
	c.streaks[model]++
}

// NoteSuccess records a non-empty (successful) turn for model: it
// resets the consecutive empty-turn streak to zero. The total count
// is not reset — it remains a cumulative lifetime counter.
func (c *EmptyTurnCounter) NoteSuccess(model string) {
	if strings.TrimSpace(model) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.streaks == nil {
		c.streaks = map[string]int{}
	}
	c.streaks[model] = 0
}

// Count returns the number of empty turns recorded for model.
func (c *EmptyTurnCounter) Count(model string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[model]
}

// Streak returns the current consecutive empty-turn streak for model.
func (c *EmptyTurnCounter) Streak(model string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streaks[model]
}

// Decision returns whether the model's empty-turn streak has reached
// the given threshold and is therefore considered unhealthy. A zero
// threshold means no decision (always false). The streak is the
// consecutive empty turns since the last non-empty turn.
func (c *EmptyTurnCounter) Decision(model string, threshold int) bool {
	if threshold <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streaks[model] >= threshold
}

// Counts returns a copy of all model -> empty-turn counts.
func (c *EmptyTurnCounter) Counts() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.counts))
	for m, n := range c.counts {
		out[m] = n
	}
	return out
}

// Streaks returns a copy of all model -> consecutive empty-turn streaks.
func (c *EmptyTurnCounter) Streaks() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.streaks))
	for m, n := range c.streaks {
		out[m] = n
	}
	return out
}

// Reset clears all counts and streaks (tests and operator reset).
func (c *EmptyTurnCounter) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts = map[string]int{}
	c.streaks = map[string]int{}
}
