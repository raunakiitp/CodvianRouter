package compress

import (
	"strings"
	"testing"
)

// TestTruncateMiddleSingleBodyGuard: truncateMiddle and truncateCodexMiddle
// must share ONE truncation body (truncateMiddleMarker), differing only in the
// marker. If a duplicate inline body is ever reintroduced, these behavioral
// assertions diverge and the test fails.
func TestTruncateMiddleSingleBodyGuard(t *testing.T) {
	if truncationMarker == codexTruncationMarker {
		t.Fatal("truncationMarker and codexTruncationMarker must stay distinct")
	}
	cases := []struct {
		s   string
		frac float64
	}{
		{"", 0.5},
		{"short", 0.5},
		{"abcdefghij", 0.5},
		{strings.Repeat("x", 100), 0.3},
		{strings.Repeat("y", 100), 0.9},
		{"the quick brown fox jumps over the lazy dog", 0.5},
		{strings.Repeat("\n", 10), 0.5},
	}
	for _, c := range cases {
		if got, want := truncateMiddle(c.s, c.frac), truncateMiddleMarker(c.s, c.frac, truncationMarker); got != want {
			t.Fatalf("truncateMiddle(%q, %g) = %q, want shared-body %q", c.s, c.frac, got, want)
		}
		if got, want := truncateCodexMiddle(c.s, c.frac), truncateMiddleMarker(c.s, c.frac, codexTruncationMarker); got != want {
			t.Fatalf("truncateCodexMiddle(%q, %g) = %q, want shared-body %q", c.s, c.frac, got, want)
		}
		// The two entry points must NOT produce identical output (markers differ),
		// confirming they remain two distinct entry points over one body.
		if truncateMiddle(c.s, c.frac) == truncateCodexMiddle(c.s, c.frac) && c.s != "" {
			t.Fatalf("truncateMiddle and truncateCodexMiddle produced identical output for %q; markers must differ", c.s)
		}
	}
}
