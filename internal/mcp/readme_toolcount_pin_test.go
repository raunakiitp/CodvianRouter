package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestReadmeMCPToolCountPinned pins every "MCP: N tools" / "N tools"
// tool-surface figure in README.md to len(Tools()) — the list the stdio
// server and GET /dashboard/mcp actually serve. The README announces the
// count in three places (the What's-new entry, the capability table and
// the MCP section); a stale figure in any of them is a false claim about
// the shipped surface, so every occurrence is checked against the live
// registry rather than a hardcoded number.
func TestReadmeMCPToolCountPinned(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	want := len(Tools())
	if want == 0 {
		t.Fatal("len(Tools()) = 0: the registry is empty, so the README figure cannot be pinned")
	}
	// "110 tools", "**MCP: 110 tools**", "MCP server (110 tools;" — any
	// "<number> tools" claim in the tool-surface sentences.
	re := regexp.MustCompile(`([0-9][0-9,]*) tools\b`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	if len(matches) == 0 {
		t.Fatalf("README.md states no \"<N> tools\" figure; want the MCP tool count %d pinned", want)
	}
	for _, m := range matches {
		got, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		if err != nil {
			t.Fatalf("README.md tool count %q is not a number", m[1])
		}
		if got != want {
			t.Errorf("README.md advertises %d tools, but len(mcp.Tools()) = %d", got, want)
		}
	}
	// The registered/built-in split must add up too: the README states
	// "(3 built-in + N registered)".
	builtin := len(builtinToolOrder)
	splitRe := regexp.MustCompile(`3 built-in \+ ([0-9][0-9,]*) registered`)
	for _, m := range splitRe.FindAllStringSubmatch(string(raw), -1) {
		got, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		if err != nil {
			t.Fatalf("README.md registered tool count %q is not a number", m[1])
		}
		if got != want-builtin {
			t.Errorf("README.md says 3 built-in + %d registered, but the registry is %d built-in + %d registered", got, builtin, want-builtin)
		}
	}
}
