package strategy

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/handoff"
)

// affinityGoPath returns the path of affinity.go next to this test file.
func affinityGoPath() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "affinity.go")
}

// assertHandoffDelegates is the duplication detector for the handoff
// rendering consolidation. An identical reintroduced inline rendering body
// produces byte-identical output, so behaviour alone cannot catch it:
// BuildHandoffText must structurally delegate to handoff.Render with no
// inline copy.
func assertHandoffDelegates(t *testing.T) {
	t.Helper()
	assertSingleReturnCallTo(t, affinityGoPath(), "BuildHandoffText", "handoff.Render")
}

// TestHandoffRenderingSingleImplementationGuard: strategy.BuildHandoffText
// must produce byte-identical output to the canonical handoff.Render for the
// same fields — there is one rendering implementation (in internal/handoff).
// If an inline rendering body is ever reintroduced in either call site, the
// outputs diverge and this test fails. The structural assertion below
// additionally detects a reintroduced identical copy, which behaviour cannot.
func TestHandoffRenderingSingleImplementationGuard(t *testing.T) {
	s := HandoffSummary{
		Summary:        "prior work summary",
		TaskProgress:   "in flight",
		KeyDecisions:   []string{"use model A", "raise timeout"},
		ActiveEntities: []string{"entity-1", "entity-2"},
		MessageCount:   7,
	}
	want := handoff.Render(handoff.HandoffBlock{
		Summary:        s.Summary,
		TaskProgress:   s.TaskProgress,
		KeyDecisions:   s.KeyDecisions,
		ActiveEntities: s.ActiveEntities,
		MessageCount:   s.MessageCount,
		Summarised:     true,
	})
	got := BuildHandoffText(s)
	if got != want {
		t.Fatalf("BuildHandoffText diverged from handoff.Render:\ngot:\n%s\nwant:\n%s", got, want)
	}
	// Structural invariants that must hold whatever the summary content.
	for _, need := range []string{
		"<context_handoff>",
		"<transfer_reason>Account quota transfer - continuing from previous session</transfer_reason>",
		"<session_summary>prior work summary</session_summary>",
		"<task_progress>in flight</task_progress>",
		"<messages_processed>7</messages_processed>",
		"</context_handoff>",
		"You are continuing a conversation that was transferred from another account due to quota limits.",
	} {
		if !strings.Contains(got, need) {
			t.Fatalf("BuildHandoffText missing %q:\n%s", need, got)
		}
	}
	// A strategy handoff is always summarised: no transfer note.
	if strings.Contains(got, "<transfer_note>") {
		t.Fatal("strategy BuildHandoffText must not emit a transfer note")
	}
	assertHandoffDelegates(t)
}
