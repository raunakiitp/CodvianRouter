package webtool

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ErrWebToolBinding is the typed error returned when web tools cannot be
// bound into a provider prompt.
type ErrWebToolBinding struct {
	Reason string
}

func (e *ErrWebToolBinding) Error() string {
	return "webtool: web tool binding: " + e.Reason
}

// BindWebTools binds the tool definitions into the system prompt a
// provider that cannot execute tools itself receives, as XML <tool>
// definitions. The provider's own surface never sees a tools array
// after this: the model is told about the tools in the prompt and its
// <tool-call> answer is parsed back by ParseToolCalls.
//
// Every tool must carry a function name, otherwise binding is refused
// with *ErrWebToolBinding.
func BindWebTools(systemPrompt string, tools []wire.ToolDefinition) (string, error) {
	for _, t := range tools {
		if strings.TrimSpace(t.Function.Name) == "" {
			return "", &ErrWebToolBinding{Reason: "tool has no function name"}
		}
	}
	bound := strings.TrimSpace(systemPrompt)
	if len(tools) > 0 {
		bound = bound + "\n\n" + "<tools>" + SerializeTools(tools) + "</tools>"
	}
	return bound, nil
}
