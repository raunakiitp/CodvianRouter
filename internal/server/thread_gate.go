package server

import (
	"context"

	"github.com/raunakiitp/codvian-router/internal/translate"
)

// Message-thread gate wiring (A6-D6 / A6-R4).
//
// The gate itself lives in internal/translate (GateThread / GateThreadWire)
// and is the single implementation: the server never re-states the rule,
// it resolves WHICH wire format this request will be translated to and
// asks the gate about that format.
//
// The resolved wire is the target's native wire — the last hop that
// encodes the request onto the wire — because that is what decides
// whether an explicit thread can be carried. This router serves a
// provider in its own wire (anthropic / gemini / openai-compatible
// clients) rather than re-encoding per hop, so the provider's wire format
// IS the translation target. The same resolution already decides the
// native relay's verbatim-vs-translate choice (relay.go, targetWire), so
// the gate and the relay cannot disagree about the target.

// targetWireFormat resolves the wire format a request for model will be
// translated to, from the provider registry: the wire of the first
// enabled provider serving the model — the same target the relay path
// resolves. ok is false when no target can be resolved at all (no
// registry wired, or no enabled provider serves the model yet); the
// caller must then treat the format as unknown rather than assume one.
//
// An empty wire name is OpenAI-compatible BY DEFINITION in this codebase
// (provider.NewClient / WireFormatServesPassthrough), so it resolves to
// the OpenAI format rather than to "unknown".
func (s *Server) targetWireFormat(ctx context.Context, model string) (string, bool) {
	if s.relayResolver == nil || model == "" {
		return "", false
	}
	target, err := s.relayResolver.ResolveRelayTarget(ctx, model)
	if err != nil || target == nil {
		return "", false
	}
	if target.WireFormat == "" {
		return string(translate.FormatOpenAI), true
	}
	return target.WireFormat, true
}

// gateRequestThread applies the message-thread gate to a request that
// presented an explicit conversation thread ID (X-Codvian-Thread) on the
// wire format its source dialect speaks. It returns the client-facing
// refusal message and true when the request must be refused.
//
// A thread whose target format cannot be resolved is refused too: nothing
// can prove it would survive a hop to a format the router cannot even
// name, and a silently dropped thread would make the client believe it
// continued a conversation it did not.
func (s *Server) gateRequestThread(ctx context.Context, model string, from translate.Format, threadID string) (string, bool) {
	if threadID == "" {
		return "", false
	}
	wire, resolved := s.targetWireFormat(ctx, model)
	var err error
	if !resolved {
		err = translate.ErrThreadTargetUnresolved(threadID, from)
	} else {
		err = translate.GateThreadWire(from, wire, threadID)
	}
	if err == nil {
		return "", false
	}
	msg, ok := translate.ThreadGateMessage(err)
	if !ok {
		// The gate only returns its own error type here; a different
		// error would be a wiring bug, but never a silent pass.
		msg = "thread_unsupported_request: message thread " + threadID + " is not supported by the target wire format"
	}
	return msg, true
}
