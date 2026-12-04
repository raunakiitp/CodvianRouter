package main

// A10.2 DEFECT A - Codex/Aider/Goose used to build FRESH file content
// and ignore `existing`, destroying the user's config. These tests
// pre-seed a config with user settings and prove that after setup the
// settings SURVIVE and the router's keys are present.
//
// A10.2 DEFECT B - Cursor/Cline/Roo wrote only mcpServers.codvian-router
// with no model/base URL, so the tools' model calls were not routed.
// These tests prove the written config also carries the model and the
// router base URL.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func a10RunSetup(t *testing.T, cfgPath, agent, model, endpoint, apiKey string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: model, endpoint: endpoint, apiKey: apiKey}
	if code := runSetupIO(opts, []string{agent}, &out, &errOut); code != 0 {
		t.Fatalf("setup %s exit = %d, want 0 (stderr %q)", agent, code, errOut.String())
	}
	return out.String()
}

// TestSetupCodexMergePreservesUserSettings: a pre-existing
// ~/.codex/config.toml with a user profile and a custom
// model_providers table keeps both; the router's top-level keys are
// present and land before the first section (TOML scoping).
func TestSetupCodexMergePreservesUserSettings(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	existing := `profile = "work"
approval_policy = "never"

[model_providers.custom]
name = "custom"
base_url = "http://custom.example/v1"
`
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	a10RunSetup(t, cfgPath, "codex", "gpt-5", "http://127.0.0.1:20128/v1", "crk_test_key_123")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	for _, want := range []string{`profile = "work"`, `approval_policy = "never"`, "[model_providers.custom]", `base_url = "http://custom.example/v1"`} {
		if !strings.Contains(content, want) {
			t.Errorf("user setting %q was destroyed by setup:\n%s", want, content)
		}
	}
	if !strings.Contains(content, `model = "gpt-5"`) ||
		!strings.Contains(content, `base_url = "http://127.0.0.1:20128/v1"`) {
		t.Errorf("router keys missing after merge:\n%s", content)
	}
	if strings.Index(content, `model = "gpt-5"`) > strings.Index(content, "[model_providers.custom]") {
		t.Errorf("router keys landed after a section (TOML would scope them to it):\n%s", content)
	}
}

// TestSetupCodexMergeThroughCLI: the same merge through the REAL CLI
// entry (run()), not just the IO helper.
func TestSetupCodexMergeThroughCLI(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("profile = \"work\"\n"), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "setup", "codex",
			"--model", "gpt-5", "--endpoint", "http://127.0.0.1:20128/v1", "--api-key", "crk_test_key_123"})
	})
	if code != 0 {
		t.Fatalf("setup codex via CLI exit = %d, want 0 (stdout %q, stderr %q)", code, out, errOut)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(data), `profile = "work"`) {
		t.Errorf("CLI setup destroyed the user setting:\n%s", data)
	}
	if !strings.Contains(string(data), `model = "gpt-5"`) {
		t.Errorf("CLI setup did not write the router model:\n%s", data)
	}
}

// TestSetupAiderMergePreservesUserSettings
func TestSetupAiderMergePreservesUserSettings(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".aider.conf.yml")
	existing := "auto-commits: true\ndark-mode: true\nmodel: old-model\n"
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	a10RunSetup(t, cfgPath, "aider", "gpt-5", "http://127.0.0.1:20128/v1", "crk_test_key_123")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	for _, want := range []string{"auto-commits: true", "dark-mode: true"} {
		if !strings.Contains(content, want) {
			t.Errorf("user setting %q was destroyed by setup:\n%s", want, content)
		}
	}
	if !strings.Contains(content, `model: "gpt-5"`) ||
		!strings.Contains(content, `openai-api-base: "http://127.0.0.1:20128/v1"`) {
		t.Errorf("router keys missing after merge:\n%s", content)
	}
	if strings.Contains(content, "model: old-model") {
		t.Errorf("the previous model was not overwritten:\n%s", content)
	}
}

// TestSetupGooseMergePreservesUserSettings: another provider block and
// a top-level setting survive; the codvian block and active_provider
// are written exactly once.
func TestSetupGooseMergePreservesUserSettings(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	existing := `extensions:
  developer:
    enabled: true
active_provider: openai
providers:
  openai:
    api_key: user-key
    model: gpt-4
`
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	a10RunSetup(t, cfgPath, "goose", "gpt-5", "http://127.0.0.1:20128/v1", "crk_test_key_123")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	for _, want := range []string{"extensions:", "    enabled: true", "  openai:", "    api_key: user-key", "    model: gpt-4"} {
		if !strings.Contains(content, want) {
			t.Errorf("user setting %q was destroyed by setup:\n%s", want, content)
		}
	}
	if !strings.Contains(content, "  codvian:") ||
		!strings.Contains(content, `    model: "gpt-5"`) ||
		!strings.Contains(content, `    base_url: "http://127.0.0.1:20128/v1"`) {
		t.Errorf("router provider block missing after merge:\n%s", content)
	}
	if got := strings.Count(content, "active_provider: codvian"); got != 1 {
		t.Errorf("active_provider: codvian appears %d times, want exactly 1:\n%s", got, content)
	}
	if strings.Count(content, "active_provider:") != 1 {
		t.Errorf("old active_provider line was not replaced:\n%s", content)
	}
}

// TestSetupCursorClineRooRouteModelAndBaseURL (DEFECT B): each of
// Cursor/Cline/Roo must write the model and the router base URL
// alongside the MCP server entry, so the tool's own model calls route
// through the router.
func TestSetupCursorClineRooRouteModelAndBaseURL(t *testing.T) {
	for _, agent := range []string{"cursor", "cline", "roo"} {
		t.Run(agent, func(t *testing.T) {
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "mcp.json")
			// A pre-existing user MCP server must survive too.
			if err := os.WriteFile(cfgPath, []byte(`{"mcpServers":{"other":{"command":"other"}}}`), 0o600); err != nil {
				t.Fatalf("seed config: %v", err)
			}
			a10RunSetup(t, cfgPath, agent, "gpt-5", "http://127.0.0.1:20128/v1", "crk_test_key_123")
			data, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatalf("read config: %v", err)
			}
			var parsed map[string]any
			if err := json.Unmarshal(data, &parsed); err != nil {
				t.Fatalf("%s config is not JSON: %v\n%s", agent, err, data)
			}
			mcpServers, _ := parsed["mcpServers"].(map[string]any)
			if _, ok := mcpServers["codvian-router"]; !ok {
				t.Errorf("%s: mcpServers.codvian-router missing:\n%s", agent, data)
			}
			if _, ok := mcpServers["other"]; !ok {
				t.Errorf("%s: the user's other MCP server was destroyed:\n%s", agent, data)
			}
			if parsed["model"] != "gpt-5" {
				t.Errorf("%s: model = %v, want gpt-5 (model calls must route through the router):\n%s", agent, parsed["model"], data)
			}
			if parsed["base_url"] != "http://127.0.0.1:20128/v1" {
				t.Errorf("%s: base_url = %v, want the router base URL:\n%s", agent, parsed["base_url"], data)
			}
		})
	}
}
