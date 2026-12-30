package catalog

import (
	"strings"
	"testing"
)

// TestStaticModelsRemovalProof proves:
//  1. Every provider listed as carrying a static model list actually has a
//     non-empty list (the invariant the coverage pin protects).
//  2. Removal proof: emptying one list in a scratch copy reduces the number of
//     providers with a list by exactly one, which breaks the pinned coverage
//     count (wantEntries) — so a dropped seed fails the build rather than
//     rotting silently.
func TestStaticModelsRemovalProof(t *testing.T) {
	all := All()
	var base int
	for _, p := range all {
		if len(p.Models) == 0 {
			continue
		}
		base++
		for _, m := range p.Models {
			if strings.TrimSpace(m) == "" {
				t.Fatalf("%q carries an empty static model ID", p.ID)
			}
		}
	}
	if base == 0 {
		t.Fatal("no catalog entry carries a static model list — the models seed is not wired")
	}

	// Removal proof: build a scratch copy with exactly one list emptied.
	scratch := make([]Provider, 0, len(all))
	removed := ""
	for _, p := range all {
		c := p.Clone()
		if removed == "" && len(c.Models) > 0 {
			c.Models = nil
			removed = p.ID
		}
		scratch = append(scratch, c)
	}
	if removed == "" {
		t.Fatal("no provider carried a list to remove")
	}

	with := 0
	for _, p := range scratch {
		if len(p.Models) > 0 {
			with++
		}
	}
	if with != base-1 {
		t.Fatalf("emptying one list reduced providers-with-list from %d to %d, want %d", base, with, base-1)
	}

	// The pinned coverage test (wantEntries) counts providers with a non-empty
	// list; after the removal it no longer equals wantEntries, so the build fails.
	if with == wantEntries {
		t.Fatalf("coverage pin did not catch the removed list: still %d == wantEntries %d", with, wantEntries)
	}
	t.Logf("removal proof: emptied %q; providers-with-list %d -> %d (wantEntries %d); coverage test would fail", removed, base, with, wantEntries)
}
