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
	return &EmptyTurnCounter{counts: map[string]int{}, maxPerModel: maxPerModel}
}

// Add records one empty turn for model.
func (c *EmptyTurnCounter) Add(model string) {
	if strings.TrimSpace(model) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	if _, ok := c.counts[model]; !ok {
		if len(c.counts) >= c.maxPerModel {
			return // at capacity: do not track new models
		}
	}
	c.counts[model]++
}

// Count returns the number of empty turns recorded for model.
func (c *EmptyTurnCounter) Count(model string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[model]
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

// Reset clears all counts (tests and operator reset).
func (c *EmptyTurnCounter) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts = map[string]int{}
}
