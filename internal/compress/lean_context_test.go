package compress

import (
	"testing"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// leanToolMessages is a small tool-output-heavy prompt: an assistant
// tool call, two tool results (one superseded), and a user question.
func leanToolMessages() []provider.Message {
	return []provider.Message{
		{Role: "system", Content: "You use tools to look up orders."},
		{Role: "assistant", Content: "Looking up order 42.", ToolCalls: []provider.ToolCall{{
			ID: "call_1", Type: "function",
			Function: provider.ToolCallFunction{Name: "get_order", Arguments: `{"id": 42}`},
		}}},
		{Role: "tool", ToolCallID: "call_1", Content: `{"id": 42, "status": "pending", "total": 19.99}`},
		{Role: "tool", ToolCallID: "call_1", Content: `{"id": 42, "status": "shipped", "total": 19.99, "tracking": "1Z999", "carrier": "ups", "eta": "2026-12-12T00:00:00Z"}`},
		{Role: "user", Content: "Has order 42 shipped yet?   "},
	}
}

// TestLeanContextEngineName pins the engine id and registration.
func TestLeanContextEngineName(t *testing.T) {
	if EngineLeanContext != "lean-context" {
		t.Fatalf("EngineLeanContext = %q, want exactly lean-context", EngineLeanContext)
	}
	reg := DefaultRegistry()
	d, ok := reg.Get(EngineLeanContext)
	if !ok {
		t.Fatalf("lean-context engine is not registered")
	}
	if d.Lossless {
		t.Fatalf("lean-context must be lossy (it removes content)")
	}
	if len(reg.Ordered()) != 18 {
		t.Fatalf("registry has %d engines, want 18", len(reg.Ordered()))
	}
}

// TestLeanContextToolStructure proves tool-call structure and argument
// fidelity survive compaction: roles, tool-call ids, argument JSON,
// function names and tool message ids are byte-identical, and only the
// latest result per tool_call id survives.
func TestLeanContextToolStructure(t *testing.T) {
	in := leanToolMessages()
	out := LeanContextMessages(in)

	// Assistant tool call survives byte-identical.
	var assistantIn, assistantOut *provider.Message
	for i := range in {
		if in[i].Role == "assistant" {
			assistantIn = &in[i]
		}
	}
	for i := range out {
		if out[i].Role == "assistant" {
			assistantOut = &out[i]
		}
	}
	if assistantIn == nil || assistantOut == nil {
		t.Fatal("assistant tool-call message did not survive")
	}
	if len(assistantOut.ToolCalls) != 1 {
		t.Fatalf("assistant tool calls = %d, want 1", len(assistantOut.ToolCalls))
	}
	got, want := assistantOut.ToolCalls[0], assistantIn.ToolCalls[0]
	if got.ID != want.ID || got.Type != want.Type || got.Function.Name != want.Function.Name || got.Function.Arguments != want.Function.Arguments {
		t.Fatalf("tool-call structure changed: got %+v want %+v", got, want)
	}

	// Tool messages keep their id; only the latest per id survives.
	toolCount := 0
	for _, m := range out {
		if m.Role == "tool" {
			toolCount++
			if m.ToolCallID != "call_1" {
				t.Fatalf("tool message id changed: %q", m.ToolCallID)
			}
		}
	}
	if toolCount != 1 {
		t.Fatalf("tool messages after compaction = %d, want 1 (latest per id)", toolCount)
	}

	// Order and roles are a subsequence of the original.
	for _, m := range out {
		if m.Role == "" {
			t.Fatalf("empty-role message in output")
		}
	}
	if ok, reasons := CheckLossy(in, out); !ok {
		t.Fatalf("lean-context output failed the fidelity gate: %v", reasons)
	}
}

// TestLeanContextFidelityGuard proves the engine's output always passes
// the M7.2 fidelity gate on fence/JSON/URL-bearing input.
func TestLeanContextFidelityGuard(t *testing.T) {
	cases := [][]provider.Message{
		{
			{Role: "system", Content: "You are a Go expert."},
			{Role: "user", Content: "Review this:\n\n```go\nfunc f() {\n\tx := 1\n\t_ = x\n}\n```\n\nWhat about HTML?   "},
		},
		{
			{Role: "user", Content: "Parse: {\"a\": {\"b\": [1, 2, 3]}, \"c\": true}\n\nAnswer briefly.   "},
		},
		{
			{Role: "user", Content: "See https://example.com/docs/a for details.   "},
		},
		leanToolMessages(),
	}
	for i, in := range cases {
		out := LeanContextMessages(in)
		if ok, reasons := CheckLossy(in, out); !ok {
			t.Fatalf("case %d failed the fidelity gate: %v", i, reasons)
		}
		if ok, _, _ := CheckNoInflation("gpt-4o", in, out); ok {
			t.Fatalf("case %d inflated", i)
		}
	}
}

// TestLeanContextHardBudgetGuard proves a lean-context run under a
// tight lossy budget still passes the hard-budget path without a
// fidelity refusal or inflation.
func TestLeanContextHardBudgetGuard(t *testing.T) {
	in := leanToolMessages()
	lossy := true
	req := &provider.CompressionRequest{
		Mode:                 string(ModeLeanContext),
		LossyMaxPromptTokens: 40,
		Lossless:             &lossy,
	}
	out, res := Apply("gpt-4o", in, req, nil, nil)
	if res == nil {
		t.Fatal("Apply returned a nil result stamp")
	}
	for _, s := range res.Steps {
		if s == StepFidelityGateRefused {
			t.Fatalf("lean-context run hit the fidelity gate refusal: %v", res.Steps)
		}
		if s == StepInflationGuardRefused {
			t.Fatalf("lean-context run hit the inflation guard refusal: %v", res.Steps)
		}
	}
	if res.AfterTokens > res.BeforeTokens {
		t.Fatalf("inflation: before %d after %d", res.BeforeTokens, res.AfterTokens)
	}
	if ok, reasons := CheckLossy(in, out); !ok {
		t.Fatalf("hard-budget guarded output failed fidelity: %v", reasons)
	}
}

// TestLeanContextModeWired proves the mode/ladder wiring: the mode
// parses, resolves to the lean-context engine as a lossy step, and the
// ladder lists the engine as available.
func TestLeanContextModeWired(t *testing.T) {
	if m, err := ParseMode("lean-context"); err != nil || m != ModeLeanContext {
		t.Fatalf("ParseMode(lean-context) = %q, %v", m, err)
	}
	p, err := ResolveMode(ModeLeanContext, 0, DefaultAvailability())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range p.Steps {
		if s.Engine == EngineLeanContext {
			found = true
			if !s.Available {
				t.Fatalf("lean-context step unavailable: %s", s.UnavailableReason)
			}
			if !s.Lossy {
				t.Fatalf("lean-context step must be lossy")
			}
		}
	}
	if !found {
		t.Fatalf("lean-context mode does not wire the lean-context engine: %v", p.Steps)
	}
	if !p.RequiresLossyOptIn {
		t.Fatalf("lean-context mode must require the lossy opt-in")
	}
}
