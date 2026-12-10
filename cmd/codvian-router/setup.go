package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/cli"
	"github.com/raunakiitp/codvian-router/internal/config"
)

// runSetup handles `codvian-router setup [agent]`.
func runSetup(opts options, args []string) int {
	return runSetupIO(opts, args, os.Stdout, os.Stderr)
}

// AgentConfigManager defines the interface for configuring an agent CLI.
type AgentConfigManager interface {
	Name() string
	DefaultConfigPath() (string, error)
	ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error)
}

// CodvianConfigManager manages configuration for Codvian.
type CodvianConfigManager struct{}

func (c *CodvianConfigManager) Name() string { return "Codvian" }

func (c *CodvianConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("CODVIAN_CONFIG_PATH"); custom != "" {
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codvian", "config.json"), nil
}

func (c *CodvianConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfgMap); err != nil {
			return nil, nil, fmt.Errorf("invalid existing Codvian config JSON: %w", err)
		}
	}
	changes := make(map[string]any)

	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}

	cfgMap["api_endpoint"] = endpoint
	changes["api_endpoint"] = endpoint

	cfgMap["model"] = model
	changes["model"] = model

	cfgMap["provider"] = "codvian"
	changes["provider"] = "codvian"

	cfgMap["wire_format"] = "openai"
	changes["wire_format"] = "openai"

	if apiKey != "" {
		cfgMap["api_key"] = apiKey
		changes["api_key"] = "[set]"
	} else {
		cfgMap["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
		changes["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
	}

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return out, changes, nil
}

// ClaudeConfigManager manages configuration for Claude Code.
type ClaudeConfigManager struct{}

func (c *ClaudeConfigManager) Name() string { return "Claude Code" }

func (c *ClaudeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

func (c *ClaudeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	cfgMap["anthropic_base_url"] = endpoint
	changes["anthropic_base_url"] = endpoint
	if model != "" {
		cfgMap["model"] = model
		changes["model"] = model
	}
	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// ContinueConfigManager manages configuration for Continue.
type ContinueConfigManager struct{}

func (c *ContinueConfigManager) Name() string { return "Continue" }

func (c *ContinueConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".continue", "config.json"), nil
}

func (c *ContinueConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}
	modelsList, _ := cfgMap["models"].([]any)
	newModel := map[string]any{
		"title":    "Codvian Router - " + model,
		"provider": "openai",
		"model":    model,
		"apiBase":  endpoint,
	}
	if apiKey != "" {
		newModel["apiKey"] = apiKey
	} else {
		newModel["apiKey"] = "CODVIAN_ROUTER_API_KEY"
	}
	cfgMap["models"] = append([]any{newModel}, modelsList...)
	changes["models"] = fmt.Sprintf("prepended Codvian Router (%s)", model)
	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// --- P1.3 CLI Integration Expansion ---
// Ten additional AI coding client setup integrations.

// CodexConfigManager manages configuration for OpenAI Codex CLI.
type CodexConfigManager struct{}

func (c *CodexConfigManager) Name() string { return "codex" }

func (c *CodexConfigManager) DefaultConfigPath() (string, error) {
	// Codex CLI reads TOML config from ~/.codex/config.toml
	if custom := os.Getenv("CODEX_CONFIG_PATH"); custom != "" {
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "config.toml"), nil
}

// codexRouterKeys are the top-level TOML keys the router owns in
// ~/.codex/config.toml. Every other line (the user's profiles,
// sections, comments) is preserved.
var codexRouterKeys = map[string]bool{
	"model": true, "base_url": true, "api_key": true, "api_key_env": true,
}

func (c *CodexConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// DEFECT A fix: merge, never overwrite. The router's top-level
	// keys are replaced in place (or inserted at the top when the
	// file has none yet, because in TOML a key written after a
	// [section] header would belong to that section); everything
	// else the user put in the file survives.
	routerLines := []string{
		"# Codvian Router configuration",
		fmt.Sprintf("model = %q", model),
		fmt.Sprintf("base_url = %q", endpoint),
	}
	if apiKey != "" {
		routerLines = append(routerLines, fmt.Sprintf("api_key = %q", apiKey))
		changes["api_key"] = "[set]"
	} else {
		routerLines = append(routerLines, `api_key_env = "CODVIAN_ROUTER_API_KEY"`)
		changes["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
	}
	changes["model"] = model
	changes["base_url"] = endpoint

	out := mergeTopLevelMachineConfig(existing, routerLines, codexRouterKeys, tomlKeyOfLine)
	_ = c
	return out, changes, nil
}

// OpenCodeConfigManager manages configuration for OpenCode.
type OpenCodeConfigManager struct{}

func (c *OpenCodeConfigManager) Name() string { return "opencode" }

func (c *OpenCodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opencode", "opencode.json"), nil
}

func (c *OpenCodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// OpenCode uses nested providers.openai.settings
	providers, _ := cfgMap["providers"].(map[string]any)
	if providers == nil {
		providers = make(map[string]any)
		cfgMap["providers"] = providers
	}
	openai, _ := providers["openai"].(map[string]any)
	if openai == nil {
		openai = make(map[string]any)
		providers["openai"] = openai
	}
	settings, _ := openai["settings"].(map[string]any)
	if settings == nil {
		settings = make(map[string]any)
		openai["settings"] = settings
	}
	if apiKey != "" {
		settings["apiKey"] = apiKey
		changes["providers.openai.settings.apiKey"] = "[set]"
	} else {
		settings["apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
		changes["providers.openai.settings.apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
	}
	settings["baseURL"] = endpoint
	changes["providers.openai.settings.baseURL"] = endpoint

	cfgMap["model"] = model
	changes["model"] = model

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// CursorConfigManager manages configuration for Cursor.
type CursorConfigManager struct{}

func (c *CursorConfigManager) Name() string { return "cursor" }

func (c *CursorConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cursor", "mcp.json"), nil
}

func (c *CursorConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// Cursor uses MCP servers configuration under "mcpServers"
	mcpServers, _ := cfgMap["mcpServers"].(map[string]any)
	if mcpServers == nil {
		mcpServers = make(map[string]any)
		cfgMap["mcpServers"] = mcpServers
	}

	codvianMCP := map[string]any{
		"command": "codvian-router",
		"args":    []string{"mcp"},
		"env": map[string]any{
			"CODVIAN_ROUTER_BASE_URL": endpoint,
		},
	}
	if apiKey != "" {
		codvianMCP["env"].(map[string]any)["CODVIAN_ROUTER_API_KEY"] = apiKey
	}
	mcpServers["codvian-router"] = codvianMCP
	changes["mcpServers.codvian-router"] = "added Codvian Router MCP server"

	// DEFECT B fix: the MCP server entry alone does not route the
	// tool's own model calls. Also pin the tool's model and base URL
	// to the router (the same model + endpoint the openai-wire
	// managers write), so requests do not go straight to the
	// upstream/default provider.
	cfgMap["model"] = model
	changes["model"] = model
	cfgMap["base_url"] = endpoint
	changes["base_url"] = endpoint

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// ClineConfigManager manages configuration for Cline.
type ClineConfigManager struct{}

func (c *ClineConfigManager) Name() string { return "cline" }

func (c *ClineConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cline", "mcp.json"), nil
}

func (c *ClineConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// Cline MCP settings use "mcpServers" key (clients.dev guide)
	mcpServers, _ := cfgMap["mcpServers"].(map[string]any)
	if mcpServers == nil {
		mcpServers = make(map[string]any)
		cfgMap["mcpServers"] = mcpServers
	}

	codvianMCP := map[string]any{
		"command": "codvian-router",
		"args":    []string{"mcp"},
		"env": map[string]any{
			"CODVIAN_ROUTER_BASE_URL": endpoint,
		},
	}
	if apiKey != "" {
		codvianMCP["env"].(map[string]any)["CODVIAN_ROUTER_API_KEY"] = apiKey
	}
	mcpServers["codvian-router"] = codvianMCP
	changes["mcpServers.codvian-router"] = "added Codvian Router MCP server"

	// DEFECT B fix: also pin the tool's model + base URL to the
	// router (see CursorConfigManager).
	cfgMap["model"] = model
	changes["model"] = model
	cfgMap["base_url"] = endpoint
	changes["base_url"] = endpoint

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// AiderConfigManager manages configuration for Aider.
type AiderConfigManager struct{}

func (c *AiderConfigManager) Name() string { return "aider" }

func (c *AiderConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".aider.conf.yml"), nil
}

// aiderRouterKeys are the top-level YAML keys the router owns in
// ~/.aider.conf.yml.
var aiderRouterKeys = map[string]bool{
	"model": true, "openai-api-base": true, "openai-api-key": true, "openai-api-key-env": true,
}

func (c *AiderConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// DEFECT A fix: merge, never overwrite. Aider's config is flat
	// YAML (key: value), so the router's keys are replaced in place
	// or appended, and every other setting the user had survives.
	routerLines := []string{
		"# Codvian Router configuration for Aider",
		fmt.Sprintf("model: %q", model),
		fmt.Sprintf("openai-api-base: %q", endpoint),
	}
	if apiKey != "" {
		routerLines = append(routerLines, fmt.Sprintf("openai-api-key: %q", apiKey))
		changes["openai-api-key"] = "[set]"
	} else {
		routerLines = append(routerLines, "openai-api-key-env: CODVIAN_ROUTER_API_KEY")
		changes["openai-api-key-env"] = "CODVIAN_ROUTER_API_KEY"
	}
	changes["model"] = model
	changes["openai-api-base"] = endpoint

	out := mergeTopLevelMachineConfig(existing, routerLines, aiderRouterKeys, yamlKeyOfLine)
	_ = c
	return out, changes, nil
}

// GeminiCLIConfigManager manages configuration for Gemini CLI.
type GeminiCLIConfigManager struct{}

func (c *GeminiCLIConfigManager) Name() string { return "gemini" }

func (c *GeminiCLIConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "settings.json"), nil
}

func (c *GeminiCLIConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gemini-2.5-pro"
	}

	cfgMap["endpoint"] = endpoint
	changes["endpoint"] = endpoint

	cfgMap["model"] = model
	changes["model"] = model

	if apiKey != "" {
		cfgMap["api_key"] = apiKey
		changes["api_key"] = "[set]"
	} else {
		cfgMap["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
		changes["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
	}

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// QwenCodeConfigManager manages configuration for Qwen Code.
type QwenCodeConfigManager struct{}

func (c *QwenCodeConfigManager) Name() string { return "qwen" }

func (c *QwenCodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".qwen", "settings.json"), nil
}

func (c *QwenCodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "qwen3-coder"
	}

	// Qwen Code uses nested model.name and model.baseUrl
	modelMap, _ := cfgMap["model"].(map[string]any)
	if modelMap == nil {
		modelMap = make(map[string]any)
		cfgMap["model"] = modelMap
	}
	modelMap["name"] = model
	changes["model.name"] = model

	modelMap["baseUrl"] = endpoint
	changes["model.baseUrl"] = endpoint

	if apiKey != "" {
		cfgMap["apiKey"] = apiKey
		changes["apiKey"] = "[set]"
	} else {
		cfgMap["apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
		changes["apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
	}

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// GooseConfigManager manages configuration for Goose.
type GooseConfigManager struct{}

func (c *GooseConfigManager) Name() string { return "goose" }

func (c *GooseConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "goose", "config.yaml"), nil
}

// gooseCodvianBlock builds the codvian provider block (4-space body
// under the 2-space provider key) the router owns in Goose's
// ~/.config/goose/config.yaml. The base_url points Goose's model
// calls at the router, like the OpenAI-wire managers.
func gooseCodvianBlock(endpoint, model, apiKey string) []string {
	lines := []string{
		"  codvian:",
		"    enabled: true",
		fmt.Sprintf("    model: %q", model),
		fmt.Sprintf("    base_url: %q", endpoint),
		"    configured: true",
	}
	if apiKey != "" {
		lines = append(lines, fmt.Sprintf("    api_key: %q", apiKey))
	} else {
		lines = append(lines, "    api_key_env: CODVIAN_ROUTER_API_KEY")
	}
	return lines
}

func (c *GooseConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// DEFECT A fix: merge, never overwrite. Goose's config is nested
	// YAML: the router owns the top-level active_provider scalar and
	// the providers.codvian block; every other setting — including
	// the user's other providers — survives untouched.
	out := mergeGooseConfig(existing, gooseCodvianBlock(endpoint, model, apiKey))
	changes["active_provider"] = "codvian"
	changes["providers.codvian"] = "added Codvian provider"
	if apiKey != "" {
		changes["api_key"] = "[set]"
	} else {
		changes["api_key_env"] = "CODVIAN_ROUTER_API_KEY"
	}
	_ = c
	return out, changes, nil
}

// RooCodeConfigManager manages configuration for Roo Code.
type RooCodeConfigManager struct{}

func (c *RooCodeConfigManager) Name() string { return "roo" }

func (c *RooCodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".roo", "mcp_settings.json"), nil
}

func (c *RooCodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}

	// Roo Code global MCP settings use "mcpServers" key in ~/.roo/mcp_settings.json
	mcpServers, _ := cfgMap["mcpServers"].(map[string]any)
	if mcpServers == nil {
		mcpServers = make(map[string]any)
		cfgMap["mcpServers"] = mcpServers
	}

	codvianMCP := map[string]any{
		"command": "codvian-router",
		"args":    []string{"mcp"},
		"env": map[string]any{
			"CODVIAN_ROUTER_BASE_URL": endpoint,
		},
	}
	if apiKey != "" {
		codvianMCP["env"].(map[string]any)["CODVIAN_ROUTER_API_KEY"] = apiKey
	}
	mcpServers["codvian-router"] = codvianMCP
	changes["mcpServers.codvian-router"] = "added Codvian Router MCP server"

	// DEFECT B fix: also pin the tool's model + base URL to the
	// router (see CursorConfigManager).
	cfgMap["model"] = model
	changes["model"] = model
	cfgMap["base_url"] = endpoint
	changes["base_url"] = endpoint

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// KiloCodeConfigManager manages configuration for Kilo Code.
type KiloCodeConfigManager struct{}

func (c *KiloCodeConfigManager) Name() string { return "kilo" }

func (c *KiloCodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "kilo", "kilo.json"), nil
}

func (c *KiloCodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "gpt-5"
	}
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &cfgMap)
	}

	// Kilo Code uses nested providers.openai.settings (OpenCode-compatible kilo.json)
	providers, _ := cfgMap["providers"].(map[string]any)
	if providers == nil {
		providers = make(map[string]any)
		cfgMap["providers"] = providers
	}
	openai, _ := providers["openai"].(map[string]any)
	if openai == nil {
		openai = make(map[string]any)
		providers["openai"] = openai
	}
	settings, _ := openai["settings"].(map[string]any)
	if settings == nil {
		settings = make(map[string]any)
		openai["settings"] = settings
	}
	if apiKey != "" {
		settings["apiKey"] = apiKey
		changes["providers.openai.settings.apiKey"] = "[set]"
	} else {
		settings["apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
		changes["providers.openai.settings.apiKeyEnv"] = "CODVIAN_ROUTER_API_KEY"
	}
	settings["baseURL"] = endpoint
	changes["providers.openai.settings.baseURL"] = endpoint

	cfgMap["model"] = model
	changes["model"] = model

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// setupPreviewer is implemented by managers whose ApplyConfig has a live
// side effect (a HTTP call or a shell-out). PreviewConfig computes the same
// proposed change without performing it, keeping --dry-run side-effect-free.
type setupPreviewer interface {
	PreviewConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error)
}

// mergeTopLevelMachineConfig merges router-owned keys into a
// hand-editable machine config file (TOML or flat YAML) without
// destroying anything else the user has in it. keyOf returns the
// key a line assigns (after trimming leading whitespace) and whether
// the line assigns one at all; a line whose key is in owned is
// replaced by routerLines at its position, or routerLines are
// inserted at the very top when the file has none of the keys yet.
// Every other line — comments, user settings, sections — is
// preserved verbatim. An empty existing file simply becomes
// routerLines.
//
// This is the DEFECT A fix: the router used to write a fresh file
// over the user's, silently wiping every setting they had.
func mergeTopLevelMachineConfig(existing []byte, routerLines []string, owned map[string]bool, keyOf func(string, bool) (string, bool)) []byte {
	if len(strings.TrimSpace(string(existing))) == 0 {
		return []byte(strings.Join(routerLines, "\n") + "\n")
	}
	lines := strings.Split(strings.TrimRight(string(existing), "\n"), "\n")
	kept := make([]string, 0, len(lines)+len(routerLines))
	insertAt := -1
	inSection := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") {
			inSection = true // TOML: later keys belong to this table
		}
		if key, ok := keyOf(raw, inSection); ok && owned[key] {
			if insertAt < 0 {
				insertAt = len(kept)
			}
			continue // replaced by the router's own line below
		}
		kept = append(kept, raw)
	}
	if insertAt < 0 {
		// The file had none of the router's keys: put them at the
		// top (in TOML a later top-level key would fall inside the
		// last section).
		insertAt = 0
	}
	out := make([]string, 0, len(kept)+len(routerLines))
	out = append(out, kept[:insertAt]...)
	out = append(out, routerLines...)
	out = append(out, kept[insertAt:]...)
	return []byte(strings.Join(out, "\n") + "\n")
}

// tomlKeyOfLine returns the key a top-level TOML assignment sets
// ("model = \"x\"" -> "model"). Inside a [table] (inSection) nothing
// belongs to the router: the same key name there belongs to the user's
// table, not to the top-level router config.
func tomlKeyOfLine(raw string, inSection bool) (string, bool) {
	if inSection {
		return "", false
	}
	if raw != strings.TrimLeft(raw, " \t") {
		return "", false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	key, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(key), true
}

// yamlKeyOfLine returns the key a top-level YAML mapping entry sets
// ("model: \"x\"" -> "model"). Indented lines and comments assign
// nothing the router owns.
func yamlKeyOfLine(raw string, _ bool) (string, bool) {
	if raw != strings.TrimLeft(raw, " \t") {
		return "", false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	key, _, ok := strings.Cut(trimmed, ":")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(key), true
}

// mergeGooseConfig merges the codvian provider block and the
// active_provider scalar into Goose's nested YAML config without
// destroying anything else: the user's other top-level settings and
// other providers under `providers:` all survive. The block is
// inserted under `providers:` (created at the end when missing); a
// previous codvian block is replaced; active_provider: codvian is
// inserted where a previous active_provider line was, else at the top.
func mergeGooseConfig(existing []byte, block []string) []byte {
	if len(strings.TrimSpace(string(existing))) == 0 {
		out := []string{"active_provider: codvian", "providers:"}
		out = append(out, block...)
		return []byte(strings.Join(out, "\n") + "\n")
	}
	lines := strings.Split(strings.TrimRight(string(existing), "\n"), "\n")
	kept := make([]string, 0, len(lines)+len(block)+1)
	activeAt := -1
	providersAt := -1
	i := 0
	for i < len(lines) {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if indentOf(raw) == 0 && strings.HasPrefix(trimmed, "active_provider:") {
			if activeAt < 0 {
				activeAt = len(kept)
			}
			i++
			continue
		}
		if indentOf(raw) == 0 && (trimmed == "providers:" || strings.HasPrefix(trimmed, "providers:")) {
			providersAt = len(kept)
			kept = append(kept, raw)
			i++
			// Walk this providers block's children: drop a previous
			// codvian child (and its deeper body), keep every other
			// child and its subtree.
			for i < len(lines) {
				child := lines[i]
				ind := indentOf(child)
				if ind <= 2 {
					if ind < 2 {
						break // back to top level
					}
					if strings.HasPrefix(strings.TrimSpace(child), "codvian:") {
						i++
						for i < len(lines) && indentOf(lines[i]) > 2 {
							i++
						}
						continue
					}
				}
				kept = append(kept, child)
				i++
			}
			continue
		}
		kept = append(kept, raw)
		i++
	}
	if providersAt < 0 {
		providersAt = len(kept)
		kept = append(kept, "providers:")
	}
	out := make([]string, 0, len(kept)+len(block)+1)
	out = append(out, kept[:providersAt+1]...)
	out = append(out, block...)
	out = append(out, kept[providersAt+1:]...)
	if activeAt >= 0 {
		if activeAt > providersAt {
			activeAt += len(block)
		}
		out = append(out[:activeAt], append([]string{"active_provider: codvian"}, out[activeAt:]...)...)
	} else {
		out = append([]string{"active_provider: codvian"}, out...)
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// indentOf returns the number of leading space/tab bytes on a line.
func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func getAgentManager(agentName string) (AgentConfigManager, error) {
	if m, ok := lookupExtraAgentManager(agentName); ok {
		return m, nil
	}
	switch strings.ToLower(strings.TrimSpace(agentName)) {
	case "", "codvian":
		return &CodvianConfigManager{}, nil
	case "claude", "claude-code":
		return &ClaudeConfigManager{}, nil
	case "continue":
		return &ContinueConfigManager{}, nil
	// P1.3 CLI Integration Expansion — ten additional clients
	case "codex", "codex-cli", "openai-codex":
		return &CodexConfigManager{}, nil
	case "opencode", "open-code":
		return &OpenCodeConfigManager{}, nil
	case "cursor":
		return &CursorConfigManager{}, nil
	case "cline":
		return &ClineConfigManager{}, nil
	case "aider":
		return &AiderConfigManager{}, nil
	case "gemini", "gemini-cli":
		return &GeminiCLIConfigManager{}, nil
	case "qwen", "qwen-code":
		return &QwenCodeConfigManager{}, nil
	case "goose":
		return &GooseConfigManager{}, nil
	case "roo", "roo-code":
		return &RooCodeConfigManager{}, nil
	case "kilo", "kilo-code":
		return &KiloCodeConfigManager{}, nil
	default:
		return nil, fmt.Errorf("unknown agent %q: supported agents are %s", agentName, strings.Join(supportedAgentList(), ", "))
	}
}

// runSetupIO executes the agent setup workflow with testable streams.
func runSetupIO(opts options, args []string, out, errOut io.Writer) int {
	agentName := "codvian"
	if len(args) > 0 {
		agentName = args[0]
	}

	// Lane G34: the per-client setup-* surface has a help path that
	// lists each setup-<client> command (the count is pinned by
	// TestSetupHelpListsPerClientCommands).
	if agentName == "--help" || agentName == "-h" || agentName == "help" {
		optsIO := cli.CLIOptions{Out: out, ErrOut: errOut}
		return cli.RunSetupHelp(optsIO)
	}

	if agentName == "--list" || agentName == "list" {
		fmt.Fprintln(out, "Supported agents:")
		for _, name := range supportedAgentList() {
			fmt.Fprintf(out, "  %s\n", name)
		}
		return 0
	}

	if reason, refused := setupRefusalFor(agentName); refused {
		fmt.Fprintf(errOut, "codvian-router setup: %s cannot be configured by this command: %s\n", agentName, reason)
		return 2
	}

	mgr, err := getAgentManager(agentName)
	if err != nil {
		fmt.Fprintf(errOut, "codvian-router setup: %v\n", err)
		return 1
	}

	cfgTarget := opts.configPath
	if cfgTarget == "" {
		cfgTarget, err = mgr.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(errOut, "codvian-router setup: cannot resolve config path for %s: %v\n", mgr.Name(), err)
			return 1
		}
	}

	bakPath := cfgTarget + ".bak"

	// Revert flow
	if opts.revert {
		if _, err := os.Stat(bakPath); err != nil {
			fmt.Fprintf(errOut, "codvian-router setup revert: no backup found at %s\n", bakPath)
			return 1
		}
		data, err := os.ReadFile(bakPath)
		if err != nil {
			fmt.Fprintf(errOut, "codvian-router setup revert: cannot read backup %s: %v\n", bakPath, err)
			return 1
		}
		if err := os.WriteFile(cfgTarget, data, 0o600); err != nil {
			fmt.Fprintf(errOut, "codvian-router setup revert: cannot restore %s: %v\n", cfgTarget, err)
			return 1
		}
		fmt.Fprintf(out, "Restored %s configuration from backup %s\n", mgr.Name(), bakPath)
		return 0
	}

	// Resolve router endpoint URL
	endpoint := opts.endpoint
	if endpoint == "" {
		endpoint = opts.baseURL
	}
	if endpoint == "" {
		routerCfgPath, err := resolveConfigPath("")
		if err == nil {
			if rcfg, err := config.Load(routerCfgPath); err == nil && rcfg.Listen != "" {
				port, err := gatewayPort(rcfg.Listen)
				if err == nil {
					endpoint = fmt.Sprintf("http://127.0.0.1:%d/v1", port)
				}
			}
		}
	}
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}

	// Read existing config if present
	var existing []byte
	if data, err := os.ReadFile(cfgTarget); err == nil {
		existing = data
	}

	// In dry-run mode prefer a side-effect-free preview when the manager
	// provides one (managers whose ApplyConfig performs a live server call
	// or a shell-out), so --dry-run never mutates anything.
	var merged []byte
	var changes map[string]any
	if opts.dryRun {
		if p, ok := mgr.(setupPreviewer); ok {
			merged, changes, err = p.PreviewConfig(existing, endpoint, opts.model, opts.apiKey)
		} else {
			merged, changes, err = mgr.ApplyConfig(existing, endpoint, opts.model, opts.apiKey)
		}
	} else {
		merged, changes, err = mgr.ApplyConfig(existing, endpoint, opts.model, opts.apiKey)
	}
	if err != nil {
		fmt.Fprintf(errOut, "codvian-router setup: cannot generate configuration: %v\n", err)
		return 1
	}

	if opts.dryRun {
		fmt.Fprintf(out, "=== DRY RUN: %s configuration (%s) ===\n", mgr.Name(), cfgTarget)
		fmt.Fprintf(out, "Proposed changes:\n")
		for k, v := range changes {
			fmt.Fprintf(out, "  + %s: %v\n", k, v)
		}
		fmt.Fprintf(out, "\nProposed config contents:\n%s\n", string(merged))
		return 0
	}

	// Take backup before overwriting
	if len(existing) > 0 {
		_ = os.WriteFile(bakPath, existing, 0o600)
		timestampBak := fmt.Sprintf("%s.%d", bakPath, time.Now().Unix())
		_ = os.WriteFile(timestampBak, existing, 0o600)
	}

	if err := os.MkdirAll(filepath.Dir(cfgTarget), 0o700); err != nil {
		fmt.Fprintf(errOut, "codvian-router setup: cannot create config directory: %v\n", err)
		return 1
	}

	if err := os.WriteFile(cfgTarget, merged, 0o600); err != nil {
		fmt.Fprintf(errOut, "codvian-router setup: cannot write configuration to %s: %v\n", cfgTarget, err)
		return 1
	}

	fmt.Fprintf(out, "Successfully configured %s to use Codvian Router!\n", mgr.Name())
	fmt.Fprintf(out, "Config file: %s\n", cfgTarget)
	if len(existing) > 0 {
		fmt.Fprintf(out, "Backup created: %s\n", bakPath)
	}
	fmt.Fprintf(out, "Applied settings:\n")
	for k, v := range changes {
		fmt.Fprintf(out, "  - %s: %v\n", k, v)
	}
	fmt.Fprintf(out, "\nTo launch %s:\n", mgr.Name())
	if agentName == "codvian" {
		fmt.Fprintf(out, "  codvian\n")
		fmt.Fprintf(out, "or run through router:\n")
		fmt.Fprintf(out, "  codvian-router run codvian --model %s\n", opts.model)
	} else if agentName == "codex" || agentName == "codex-cli" || agentName == "openai-codex" {
		fmt.Fprintf(out, "  codex\n")
		fmt.Fprintf(out, "or run through router:\n")
		fmt.Fprintf(out, "  codvian-router run codex --model %s\n", opts.model)
	} else {
		fmt.Fprintf(out, "  Run %s and it will read the configured Codvian Router endpoint.\n", mgr.Name())
	}
	return 0
}
