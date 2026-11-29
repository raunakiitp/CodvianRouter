package translate

import (
	"errors"
	"fmt"
)

// Message-thread gate (A6-D6).
//
// A request may carry an explicit conversation thread ID. The hub only
// translates a threaded request into a target wire format that declares
// thread support, so the gate has to run against the format the request
// will ACTUALLY be translated to — never a format assumed by the caller.
// No format supports threads at this baseline: thread support is a depth
// feature, and each format opts in later. A presented thread is therefore
// refused here rather than silently dropped on translation, and a thread
// whose target wire cannot be resolved is refused too: nothing can prove
// it would survive the hop. The server maps the gate error to HTTP 400
// with error code thread_unsupported_request.

// threadUnsupportedError is the message-thread gate error.
type threadUnsupportedError struct {
	Thread   string
	From, To Format
	// Unresolved is true when the target wire format could not be
	// resolved at all (no provider serves the model yet), so the
	// refusal names that instead of a from -> to pairing.
	Unresolved bool
}

func (e *threadUnsupportedError) Error() string {
	if e.Unresolved {
		return fmt.Sprintf("translate: thread %q unsupported: target wire format unresolved", e.Thread)
	}
	return fmt.Sprintf("translate: thread %q unsupported for %s -> %s", e.Thread, e.From, e.To)
}

// Code is the stable machine-readable error code: thread_unsupported_request.
func (e *threadUnsupportedError) Code() string { return "thread_unsupported_request" }

// ErrThreadUnsupported builds the gate error for a thread ID the target
// format cannot carry.
func ErrThreadUnsupported(threadID string, from, to Format) error {
	return &threadUnsupportedError{Thread: threadID, From: from, To: to}
}

// ErrThreadTargetUnresolved builds the gate error for a thread presented
// on a request whose target wire format could not be resolved. The code
// is the same thread_unsupported_request: the thread still cannot be
// carried, the reason is that no target exists to carry it.
func ErrThreadTargetUnresolved(threadID string, from Format) error {
	return &threadUnsupportedError{Thread: threadID, From: from, Unresolved: true}
}

// IsThreadUnsupported reports whether err is (or wraps) a gate error.
func IsThreadUnsupported(err error) bool {
	var t *threadUnsupportedError
	return errors.As(err, &t)
}

// ThreadCode returns the gate error code when err is a gate error.
func ThreadCode(err error) (string, bool) {
	if t, ok := err.(*threadUnsupportedError); ok {
		return t.Code(), true
	}
	var wrapped *threadUnsupportedError
	if errors.As(err, &wrapped) {
		return wrapped.Code(), true
	}
	return "", false
}

// ThreadGateMessage returns the client-facing refusal text for a gate
// error: the stable code, then the reason — which names the thread and
// the actual wire pairing that cannot carry it. ok is false when err is
// not a gate error.
func ThreadGateMessage(err error) (string, bool) {
	var t *threadUnsupportedError
	if !errors.As(err, &t) {
		return "", false
	}
	if t.Unresolved {
		return fmt.Sprintf("%s: message thread %q is not supported: the request's target wire format could not be resolved",
			t.Code(), t.Thread), true
	}
	return fmt.Sprintf("%s: message thread %q is not supported by the target wire format (%s -> %s)",
		t.Code(), t.Thread, t.From, t.To), true
}

// SupportsThread reports whether a format can carry a message thread.
// No format supports threads at this baseline; formats opt in by setting
// SupportsThread in their FormatInfo as thread support lands.
func SupportsThread(to Format) bool {
	info, ok := FormatInfoOf(to)
	return ok && info.SupportsThread
}

// GateThread refuses threadID when the target format cannot carry a
// message thread. An empty threadID (no thread presented) always passes.
// At this baseline every non-empty thread is refused; formats opt in by
// setting SupportsThread in their FormatInfo as thread support lands.
func GateThread(from, to Format, threadID string) error {
	if threadID == "" {
		return nil
	}
	if !SupportsThread(to) {
		return ErrThreadUnsupported(threadID, from, to)
	}
	return nil
}

// FormatForWire maps a provider wire-format name (the values carried by
// provider.Provider.WireFormat / provider.RelayTarget.WireFormat) to a
// registered translate.Format, so a caller holding only a wire NAME still
// reaches the registry's real per-format facts. An empty wire means
// OpenAI-compatible by definition — the same rule provider.NewClient
// applies — and "vertex" is the Gemini generateContent wire. Any other
// name resolves only when a format of that exact name is registered, so a
// format opting into thread support is reachable by its own wire name. ok
// is false for a wire this package has no format for (cohere,
// bedrock-converse, ollama, unknown).
func FormatForWire(wire string) (Format, bool) {
	switch wire {
	case "", "openai":
		return FormatOpenAI, true
	case "anthropic":
		return FormatClaude, true
	case "vertex":
		return FormatGemini, true
	}
	if info, ok := FormatInfoOf(Format(wire)); ok {
		return info.Name, true
	}
	return "", false
}

// GateThreadWire is the production entry point of the message-thread gate:
// it resolves the REAL target wire format of a request (the wire the
// request will be translated to) and applies the one gate rule there. A
// caller must pass the wire it resolved for this request, never a
// hardcoded format. An empty threadID (no thread presented) always passes.
//
// A target wire with no registered format is refused: the hub models no
// such format, so it cannot carry a thread into it and cannot claim one
// would survive — the refusal names the wire it could not satisfy.
func GateThreadWire(from Format, targetWire, threadID string) error {
	if threadID == "" {
		return nil
	}
	if to, ok := FormatForWire(targetWire); ok {
		return GateThread(from, to, threadID)
	}
	return ErrThreadUnsupported(threadID, from, Format(targetWire))
}
