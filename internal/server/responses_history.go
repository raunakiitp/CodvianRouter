package server

import (
	"encoding/json"

	"github.com/raunakiitp/codvian-router/internal/provider"
	"github.com/raunakiitp/codvian-router/internal/wire"
)

// providerMessagesFromWire converts the restored transcript turns into
// the canonical provider messages a continuation request is built on.
// The stored transcript is written from the canonical messages, so the
// conversion is lossless; a content value that is not a plain string
// is carried through verbatim rather than dropped.
func providerMessagesFromWire(msgs []wire.ChatMessage) []provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]provider.Message, 0, len(msgs))
	for _, m := range msgs {
		pm := provider.Message{Role: m.Role, ToolCallID: m.ToolCallID, Name: m.Name}
		if len(m.Content) > 0 {
			var text string
			if err := json.Unmarshal(m.Content, &text); err == nil {
				pm.Content = text
			} else {
				pm.Content = string(m.Content)
			}
		}
		if len(m.ToolCalls) > 0 {
			pm.ToolCalls = append(pm.ToolCalls, m.ToolCalls...)
		}
		out = append(out, pm)
	}
	return out
}
