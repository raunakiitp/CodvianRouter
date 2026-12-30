package translate

import (
	"errors"
	"strings"
	"testing"
)

// TestFormatForWire pins A6-R4's wire -> format mapping: the gate must be
// reachable from a provider wire NAME, because that is what the server
// resolves for a request. An empty wire is OpenAI-compatible by
// definition (provider.NewClient's rule), anthropic and vertex map to
// their native wires, and a format registered under its own wire name
// resolves to itself so a format opting into threads is reachable.
func TestFormatForWire(t *testing.T) {
	cases := []struct {
		wire string
		want Format
		ok   bool
	}{
		{"", FormatOpenAI, true},
		{"openai", FormatOpenAI, true},
		{"anthropic", FormatClaude, true},
		{"vertex", FormatGemini, true},
		{"gemini", FormatGemini, true},
		{"claude", FormatClaude, true},
		{"openai-responses", FormatOpenAIResponses, true},
		{"kiro", FormatKiro, true},
		// Wires this package models no format for: the hub cannot
		// translate into them, so they must not resolve to anything.
		{"cohere", "", false},
		{"bedrock-converse", "", false},
		{"ollama", "", false},
		{"unknown", "", false},
		{"a6-r4-nonexistent", "", false},
	}
	for _, c := range cases {
		got, ok := FormatForWire(c.wire)
		if ok != c.ok || got != c.want {
			t.Errorf("FormatForWire(%q) = (%q, %v), want (%q, %v)", c.wire, got, ok, c.want, c.ok)
		}
	}
}

// TestGateThreadWireRefusesRealTarget: the production entry point refuses
// a presented thread on the wire the caller actually resolved, and the
// refusal names that wire's format — not a format the caller assumed.
func TestGateThreadWireRefusesRealTarget(t *testing.T) {
	err := GateThreadWire(FormatOpenAI, "anthropic", "thread-9")
	if err == nil {
		t.Fatal("GateThreadWire(openai -> anthropic, thread-9) must fail")
	}
	var te *threadUnsupportedError
	if !errors.As(err, &te) || te.Code() != "thread_unsupported_request" {
		t.Fatalf("thread error code = %v, want thread_unsupported_request", err)
	}
	msg, ok := ThreadGateMessage(err)
	if !ok {
		t.Fatal("gate error does not carry a client-facing message")
	}
	if !strings.Contains(msg, "openai -> claude") || !strings.Contains(msg, "thread-9") {
		t.Errorf("message = %q, want the resolved pairing and the thread id", msg)
	}
}

// TestGateThreadWirePassesWithoutThread: no thread presented, no refusal,
// on any target wire including one this package cannot name.
func TestGateThreadWirePassesWithoutThread(t *testing.T) {
	for _, wire := range []string{"", "openai", "anthropic", "gemini", "cohere", "ollama", "unknown"} {
		if err := GateThreadWire(FormatOpenAI, wire, ""); err != nil {
			t.Errorf("GateThreadWire(openai -> %q, no thread) = %v, want nil", wire, err)
		}
	}
}

// TestGateThreadWireRefusesUnmodeledTarget: a thread aimed at a wire with
// no registered format cannot be proven carryable, so it is refused on the
// same code and names the wire it could not satisfy.
func TestGateThreadWireRefusesUnmodeledTarget(t *testing.T) {
	err := GateThreadWire(FormatOpenAI, "cohere", "thread-9")
	if err == nil {
		t.Fatal("GateThreadWire(openai -> cohere, thread-9) must fail")
	}
	if _, ok := err.(*threadUnsupportedError); !ok {
		t.Fatalf("err = %v, want a thread-unsupported error", err)
	}
	msg, ok := ThreadGateMessage(err)
	if !ok || !strings.Contains(msg, "cohere") {
		t.Fatalf("message = %q, want it to name the unmodeled wire", msg)
	}
}

// TestGateThreadWireReadsTargetSupport is the falsifying case for the
// registry read: a format that declares thread support passes, which is
// impossible if the gate checked a fixed format.
func TestGateThreadWireReadsTargetSupport(t *testing.T) {
	const name = "a6-r4-wire-support-probe"
	prev, had := FormatInfoOf(name)
	RegisterFormat(&FormatInfo{Name: name, Supported: true, SupportsThread: true})
	t.Cleanup(func() {
		if had {
			RegisterFormat(prev)
			return
		}
		RegisterFormat(&FormatInfo{Name: name, Supported: false, Reason: "test-only format; removed by cleanup"})
	})
	if err := GateThreadWire(FormatOpenAI, name, "thread-9"); err != nil {
		t.Fatalf("GateThreadWire to a thread-capable format = %v, want nil", err)
	}
	if !SupportsThread(name) {
		t.Fatalf("SupportsThread(%q) = false, want true", name)
	}
}

// TestErrThreadTargetUnresolvedCarriesCode: an unresolved target is the
// SAME client-facing code as an unsupported one (the thread cannot be
// carried either way), with a distinct, honest reason.
func TestErrThreadTargetUnresolvedCarriesCode(t *testing.T) {
	err := ErrThreadTargetUnresolved("thread-1", FormatOpenAI)
	var te *threadUnsupportedError
	if !errors.As(err, &te) || te.Code() != "thread_unsupported_request" {
		t.Fatalf("thread error code = %v, want thread_unsupported_request", err)
	}
	msg, ok := ThreadGateMessage(err)
	if !ok || !strings.Contains(msg, "could not be resolved") {
		t.Fatalf("message = %q, want it to name the unresolved target", msg)
	}
	if strings.Contains(msg, "->") {
		t.Errorf("message = %q, must not invent a from -> to pairing", msg)
	}
}
