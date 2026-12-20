package webtool

import (
	"errors"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

func TestBindWebToolsBindsDefinitions(t *testing.T) {
	tool := wire.ToolDefinition{Type: "function"}
	tool.Function.Name = "web_search"
	tool.Function.Description = "search the web"
	bound, err := BindWebTools("You are a coding assistant.", []wire.ToolDefinition{tool})
	if err != nil {
		t.Fatalf("BindWebTools: %v", err)
	}
	if !strings.HasPrefix(bound, "You are a coding assistant.") {
		t.Errorf("bound prompt lost the system prompt: %q", bound)
	}
	for _, want := range []string{"<tools>", "web_search", "</tools>"} {
		if !strings.Contains(bound, want) {
			t.Errorf("bound prompt missing %q: %q", want, bound)
		}
	}
}

func TestBindWebToolsRefusesUnnamedTool(t *testing.T) {
	var unnamed wire.ToolDefinition
	unnamed.Type = "function"
	_, err := BindWebTools("prompt", []wire.ToolDefinition{unnamed})
	if err == nil {
		t.Fatal("expected binding a nameless tool to be rejected")
	}
	var bindingErr *ErrWebToolBinding
	if !errors.As(err, &bindingErr) {
		t.Fatalf("expected *ErrWebToolBinding, got %T %v", err, err)
	}
}
