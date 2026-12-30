package health

import "testing"

func TestEmptyTurnCounter(t *testing.T) {
	c := NewEmptyTurnCounter(3)
	if c.Count("gpt-4o") != 0 {
		t.Fatalf("count = %d, want 0 for unrecorded model", c.Count("gpt-4o"))
	}
	c.Add("gpt-4o")
	c.Add("gpt-4o")
	c.Add("claude")
	if got := c.Count("gpt-4o"); got != 2 {
		t.Fatalf("count(gpt-4o) = %d, want 2", got)
	}
	if got := c.Count("claude"); got != 1 {
		t.Fatalf("count(claude) = %d, want 1", got)
	}
	// Counts is a copy: mutating it must not affect the counter.
	got := c.Counts()
	got["gpt-4o"] = 999
	if c.Count("gpt-4o") != 2 {
		t.Fatalf("counts copy leaked into counter: %d", c.Count("gpt-4o"))
	}
	// Empty model id is ignored.
	c.Add("")
	c.Add("   ")
	if c.Counts()[""] != 0 || len(c.Counts()) != 2 {
		t.Fatalf("empty model ids were tracked: %v", c.Counts())
	}
	// Capacity: only maxPerModel distinct models tracked.
	c2 := NewEmptyTurnCounter(2)
	c2.Add("a")
	c2.Add("b")
	c2.Add("c") // at capacity, ignored
	counts := c2.Counts()
	if _, ok := counts["c"]; ok {
		t.Fatal("over-capacity model was tracked")
	}
	if len(counts) != 2 {
		t.Fatalf("expected 2 models, got %d: %v", len(counts), counts)
	}
	c.Reset()
	if c.Count("gpt-4o") != 0 {
		t.Fatalf("after reset count = %d, want 0", c.Count("gpt-4o"))
	}
}
