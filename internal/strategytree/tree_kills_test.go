package strategytree

import (
	"strings"
	"testing"
)

// The root override replaces the ROOT node's strategy in the path
// and no other node's: the path names the strategy that actually
// ordered the chain at the root.
func TestLeafPathWithRootOverrideAppliesAtRootOnly(t *testing.T) {
	tree := exampleTree()
	// Override replaces "cheapest" at the root; the nested "fastest"
	// node keeps its own strategy.
	if got := LeafPathWithRoot(tree, "prov-b", "m", "balanced"); strings.Join(got, " > ") != "balanced > fastest > prov-b" {
		t.Fatalf("LeafPathWithRoot(prov-b, balanced) = %v, want [balanced fastest prov-b]", got)
	}
	// An alias override is canonicalised in the path.
	if got := LeafPathWithRoot(tree, "prov-c", "m", "cheap"); strings.Join(got, " > ") != "cheapest > prov-c" {
		t.Fatalf("LeafPathWithRoot(prov-c, cheap) = %v, want [cheapest prov-c] (alias canonicalised)", got)
	}
	// An empty override leaves the tree's own root strategy in place.
	if got := LeafPathWithRoot(tree, "prov-c", "m", ""); strings.Join(got, " > ") != "cheapest > prov-c" {
		t.Fatalf("LeafPathWithRoot(prov-c, \"\") = %v, want [cheapest prov-c]", got)
	}
	// A root with no strategy of its own and no override falls back
	// to "priority" in the path.
	bare := &Node{Children: []*Node{{Provider: "x", Model: "m"}}}
	if got := LeafPath(bare, "x", "m"); strings.Join(got, " > ") != "priority > x" {
		t.Fatalf("LeafPath(bare root) = %v, want [priority x]", got)
	}
	// The same bare root WITH an override names the override, not
	// the priority fallback.
	if got := LeafPathWithRoot(bare, "x", "m", "fastest"); strings.Join(got, " > ") != "fastest > x" {
		t.Fatalf("LeafPathWithRoot(bare, fastest) = %v, want [fastest x]", got)
	}
}
