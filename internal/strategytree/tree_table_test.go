// Table-driven tests for the strategy-tree config model: strategy
// validation, the error paths Validate must refuse (a nil tree, a null
// child, a provider-less leaf, a strategy on a leaf, a picker that is
// also a target, an unknown strategy, depth overrun), deep-clone
// isolation, and LeafPath resolution with the per-request root
// override.
package strategytree

import (
	"strings"
	"testing"
)

// TestIsValidStrategyAliasesTable: canonical names and aliases are
// accepted case-insensitively (trimmed); unknown and empty are not.
func TestIsValidStrategyAliasesTable(t *testing.T) {
	cases := map[string]bool{
		"priority": true, "cheap": true, "FASTEST": true, " Most-Reliable ": true,
		"sla": true, "sla-aware": true, "custom": true, "quota-share": true,
		"eco": true, "p2c": true, "fusion": true, "chaos-mode": true,
		"nope": false, "": false, "fastest-": false, "CHEAP ": true,
	}
	for in, want := range cases {
		if got := IsValidStrategy(in); got != want {
			t.Errorf("IsValidStrategy(%q) = %v; want %v", in, got, want)
		}
	}
}

// TestCanonicalStrategyTable: aliases map to the canonical name,
// case-insensitively; unknown and empty come back unchanged.
func TestCanonicalStrategyTable(t *testing.T) {
	cases := map[string]string{
		"cheap":     "cheapest",
		"fast":      "fastest",
		"reliable":  "most-reliable",
		"sla":       "sla-aware",
		"FASTEST":   "fastest",
		" priority": "priority",
		"weird":     "weird",
		"":          "",
	}
	for in, want := range cases {
		if got := CanonicalStrategy(in); got != want {
			t.Errorf("CanonicalStrategy(%q) = %q; want %q", in, got, want)
		}
	}
}

// TestValidateNilRootErrors: a nil tree is a config error, never a
// silent "no tree".
func TestValidateNilRootErrors(t *testing.T) {
	if err := Validate(nil); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("Validate(nil) = %v; want an 'empty' error", err)
	}
}

// TestValidateNullChildErrors: a null node inside a children slice is
// an error naming the exact path.
func TestValidateNullChildErrors(t *testing.T) {
	root := &Node{Children: []*Node{nil}}
	err := Validate(root)
	if err == nil {
		t.Fatal("Validate accepted a null child")
	}
	if !strings.Contains(err.Error(), "root.children[0]") || !strings.Contains(err.Error(), "null") {
		t.Errorf("error = %q; want the node path root.children[0] and 'null'", err.Error())
	}
}

// TestValidateLeafMustNameProvider: a leaf with no provider is an
// error naming the node path.
func TestValidateLeafMustNameProvider(t *testing.T) {
	root := &Node{Children: []*Node{{Provider: "prov-a"}, {Model: "m"}}}
	err := Validate(root)
	if err == nil {
		t.Fatal("Validate accepted a provider-less leaf")
	}
	if !strings.Contains(err.Error(), "root.children[1]") || !strings.Contains(err.Error(), "leaf with no provider") {
		t.Errorf("error = %q; want the path and the provider complaint", err.Error())
	}
}

// TestValidateLeafWithStrategyErrors: a leaf has no children to pick
// among, so a strategy on it is a config error.
func TestValidateLeafWithStrategyErrors(t *testing.T) {
	root := &Node{Children: []*Node{{Strategy: "cheapest", Provider: "prov-a"}}}
	err := Validate(root)
	if err == nil || !strings.Contains(err.Error(), "carries strategy") {
		t.Errorf("Validate = %v; want the leaf-strategy error", err)
	}
}

// TestValidatePickerAndTargetExclusive: a node with children AND a
// provider cannot be both a picker and a target.
func TestValidatePickerAndTargetExclusive(t *testing.T) {
	root := &Node{
		Strategy: "cheapest", Provider: "prov-x",
		Children: []*Node{{Provider: "prov-a"}},
	}
	err := Validate(root)
	if err == nil || !strings.Contains(err.Error(), "never both") {
		t.Errorf("Validate = %v; want the picker-and-target error", err)
	}
}

// TestValidateUnknownStrategyNamesNodePath: an unknown strategy is
// refused and the error names the node's config path.
func TestValidateUnknownStrategyNamesNodePath(t *testing.T) {
	root := &Node{Strategy: "cheapest", Children: []*Node{
		{Provider: "prov-a"},
		{Strategy: "no-go", Children: []*Node{{Provider: "prov-b"}}},
	}}
	err := Validate(root)
	if err == nil {
		t.Fatal("Validate accepted an unknown strategy")
	}
	if !strings.Contains(err.Error(), "root.children[1]") || !strings.Contains(err.Error(), "no-go") {
		t.Errorf("error = %q; want the node path and the bad strategy name", err.Error())
	}
}

// chainOf builds a straight chain of n nested pickers with one leaf at
// the bottom (total depth n).
func chainOf(n int) *Node {
	leaf := &Node{Provider: "prov-a"}
	node := leaf
	for i := 1; i < n; i++ {
		node = &Node{Strategy: "cheapest", Children: []*Node{node}}
	}
	return node
}

// TestValidateDepthEightOkNineFails: MaxDepth is 8 counted root to
// leaf — depth exactly 8 validates, depth 9 is refused.
func TestValidateDepthEightOkNineFails(t *testing.T) {
	if err := Validate(chainOf(MaxDepth)); err != nil {
		t.Errorf("depth %d rejected: %v; want valid", MaxDepth, err)
	}
	err := Validate(chainOf(MaxDepth + 1))
	if err == nil || !strings.Contains(err.Error(), "maximum depth") {
		t.Errorf("depth %d = %v; want the maximum-depth error", MaxDepth+1, err)
	}
}

// TestValidateSharedSubtreeErrors: the same node pointer under two
// parents is a shared subtree — refused, never silently duplicated.
func TestValidateSharedSubtreeErrors(t *testing.T) {
	shared := &Node{Provider: "prov-a"}
	root := &Node{Strategy: "cheapest", Children: []*Node{
		{Strategy: "fastest", Children: []*Node{shared}},
		{Strategy: "priority", Children: []*Node{shared}},
	}}
	err := Validate(root)
	if err == nil || !strings.Contains(err.Error(), "only once") {
		t.Errorf("Validate = %v; want the shared-node error", err)
	}
}

// TestCloneNilRootReturnsNil: cloning "no tree" is "no tree".
func TestCloneNilRootReturnsNil(t *testing.T) {
	if got := Clone(nil); got != nil {
		t.Errorf("Clone(nil) = %v; want nil", got)
	}
}

// TestCloneMutationIsolation: a caller's clone is fully independent —
// mutating a cloned child or appending to its children never touches
// the original tree.
func TestCloneMutationIsolation(t *testing.T) {
	orig := &Node{Strategy: "cheapest", Children: []*Node{
		{Provider: "prov-a", Model: "m1"},
		{Provider: "prov-b"},
	}}
	clone := Clone(orig)
	if clone == orig {
		t.Fatal("Clone returned the same pointer")
	}
	clone.Children[0].Provider = "mutated"
	clone.Children = append(clone.Children, &Node{Provider: "extra"})
	clone.Strategy = "fastest"
	if orig.Children[0].Provider != "prov-a" {
		t.Errorf("original child mutated via the clone: %q", orig.Children[0].Provider)
	}
	if len(orig.Children) != 2 {
		t.Errorf("original gained a child via the clone: %d children", len(orig.Children))
	}
	if orig.Strategy != "cheapest" {
		t.Errorf("original strategy mutated via the clone: %q", orig.Strategy)
	}
}

// TestLeafPathWithRootOverrideCanonicalised: the per-request root
// override replaces ONLY the root's strategy and is canonicalised
// (cheap → cheapest) — the path names what actually ordered the chain.
func TestLeafPathWithRootOverrideCanonicalised(t *testing.T) {
	root := &Node{Strategy: "priority", Children: []*Node{
		{Strategy: "fastest", Children: []*Node{{Provider: "prov-a"}}},
		{Provider: "prov-b"},
	}}
	path := LeafPathWithRoot(root, "prov-a", "", "cheap")
	want := []string{"cheapest", "fastest", "prov-a"}
	if len(path) != len(want) {
		t.Fatalf("path = %v; want %v", path, want)
	}
	for i := range want {
		if path[i] != want[i] {
			t.Errorf("path[%d] = %q; want %q", i, path[i], want[i])
		}
	}
	// Without the override the file's own root strategy governs.
	path = LeafPath(root, "prov-a", "")
	if path[0] != "priority" {
		t.Errorf("LeafPath root = %q; want the tree's own 'priority'", path[0])
	}
}

// TestLeafPathModelMatching: a leaf with a model only serves that
// model; a leaf without a model serves any model of its provider.
func TestLeafPathModelMatching(t *testing.T) {
	root := &Node{Children: []*Node{
		{Provider: "prov-a", Model: "m1"},
		{Provider: "prov-b"},
	}}
	if path := LeafPath(root, "prov-a", "m1"); path == nil {
		t.Error("matching (provider, model) not found")
	}
	if path := LeafPath(root, "prov-a", "m2"); path != nil {
		t.Errorf("wrong model matched: %v; want nil", path)
	}
	if path := LeafPath(root, "prov-b", "anything"); path == nil {
		t.Error("model-less leaf must match any model")
	}
	if path := LeafPath(root, "prov-z", "m1"); path != nil {
		t.Errorf("unknown provider matched: %v; want nil", path)
	}
}

// TestIsLeafTable: nil and childless nodes are leaves; pickers are not.
func TestIsLeafTable(t *testing.T) {
	var nilNode *Node
	if !nilNode.IsLeaf() {
		t.Error("nil node should read as a leaf")
	}
	if !(&Node{Provider: "p"}).IsLeaf() {
		t.Error("childless node should read as a leaf")
	}
	if (&Node{Children: []*Node{{Provider: "p"}}}).IsLeaf() {
		t.Error("picker should not read as a leaf")
	}
}
