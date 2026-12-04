package main

// Group A rows 7-12 setup managers (setup breadth lanes): grok-build,
// crush, openclaude, zed, whycodes and pi. Each manager registers
// itself in init() via the setup_registry.go seam, so setup breadth
// grows one file per batch without touching setup.go built-in
// switch. Config shapes follow each tool own documentation:
//   - grok-build: ~/.grok/config.toml ([model.<id>] + [models] default,
//     GROK_HOME moves the dir; env_key preferred over inline api_key,
//     api_backend = "responses")
//   - crush: ~/.config/crush/crush.json (openai-compat provider, key
//     via $VAR expansion, never inline)
//   - openclaude: env vars are the official path (CLAUDE_CODE_USE_OPENAI,
//     OPENAI_API_KEY, OPENAI_BASE_URL, OPENAI_MODEL); setup writes a
//     sourceable env file under ~/.openclaude/ (OPENCLAUDE_CONFIG_DIR
//     moves the dir) and prints the exact export lines
//   - zed: ~/.config/zed/settings.json (language_models.openai_compatible
//     slot; Zed reads the key from the <PROVIDER>_API_KEY env var and
//     never stores keys in settings.json)
//   - whycodes: $WHYCODES_HOME/config.toml or ~/.whycodes/config.toml
//     ([providers.<name>] base_url + [default_model]; api_key unset means
//     whycodes reads <NAME>_API_KEY from the environment)
//   - pi: $PI_CODING_AGENT_DIR/models.json or ~/.pi/agent/models.json
//     (providers.<name> with baseUrl/api/apiKey, apiKey holding the
//     env-var name, never the key)
//
// Every ApplyConfig merges: user settings outside our slot survive,
// only router-owned keys are added or overwritten.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ga2RouterEndpoint is the default router endpoint, same as the
	// built-in managers in setup.go.
	ga2RouterEndpoint = "http://127.0.0.1:20128/v1"
	// ga2DefaultModel is the default model, same as the existing
	// managers use when the row does not name one.
	ga2DefaultModel = "gpt-5"
	// ga2KeyEnvVar is the env var whose NAME is stored in configs
	// instead of an inline key, wherever the tool supports key env
	// vars.
	ga2KeyEnvVar = "CODVIAN_ROUTER_API_KEY"
)

// init registers the Group A rows 7-12 managers under the aliases
// setup answers to, one line per finished row. Removal run: commenting
// the registration lines out makes every setup_ga2_test.go alias test
// fail with exit 1 (unknown agent).
func init() {
	registerAgentManager(&GrokBuildConfigManager{}, "grok-build")
	registerAgentManager(&CrushConfigManager{}, "crush")
	registerAgentManager(&OpenClaudeConfigManager{}, "openclaude")
	registerAgentManager(&ZedConfigManager{}, "zed")
	registerAgentManager(&WhyCodesConfigManager{}, "whycodes")
	registerAgentManager(&PiConfigManager{}, "pi")
}

// --- shared TOML helpers for the two TOML managers (grok-build,
// whycodes). They edit line-wise and byte-preserving: every line
// outside the managed table blocks is passed through untouched. ---

// tomlTableBounds returns the start (inclusive) and end (exclusive)
// line indexes of the table block whose header line equals header
// (after trimming). The block ends at the next line that starts a new
// table ("[" prefix). Returns (-1, -1) when the header is absent.
func tomlTableBounds(lines []string, header string) (int, int) {
	for i, ln := range lines {
		if strings.TrimSpace(ln) == header {
			j := i + 1
			for j < len(lines) {
				t := strings.TrimSpace(lines[j])
				if strings.HasPrefix(t, "[") {
					break
				}
				j++
			}
			return i, j
		}
	}
	return -1, -1
}

// tomlBlockSplice replaces the block under header with block, or
// appends block (with a blank separator) when the header is absent.
func tomlBlockSplice(existing []byte, header, block string) []byte {
	lines := strings.Split(string(existing), "\n")
	blockLines := strings.Split(strings.TrimRight(block, "\n"), "\n")
	start, end := tomlTableBounds(lines, header)
	var out []string
	if start >= 0 {
		out = append(out, lines[:start]...)
		out = append(out, blockLines...)
		out = append(out, lines[end:]...)
	} else {
		out = append(out, lines...)
		out = append(out, "")
		out = append(out, blockLines...)
	}
	s := strings.Join(out, "\n")
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s)
}

// tomlSetTableKey sets one key inside the table under header. When the
// table exists the key line is replaced in place (or inserted right
// after the header when missing); when the table does not exist it is
// appended with the single key line.
func tomlSetTableKey(existing []byte, header, key, valueLine string) []byte {
	lines := strings.Split(string(existing), "\n")
	start, end := tomlTableBounds(lines, header)
	if start < 0 {
		return tomlBlockSplice(existing, header, header+"\n"+valueLine+"\n")
	}
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, key) && strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(t, key)), "=") {
			lines[i] = valueLine
			s := strings.Join(lines, "\n")
			if !strings.HasSuffix(s, "\n") {
				s += "\n"
			}
			return []byte(s)
		}
	}
	out := append([]string{}, lines[:start+1]...)
	out = append(out, valueLine)
	out = append(out, lines[start+1:]...)
	s := strings.Join(out, "\n")
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s)
}

// --- env-file helper for the openclaude manager ---

// envFileSetVar sets one "export NAME=value" line in a sourceable env
// file: the existing export line for NAME is replaced in place, or the
// line is appended when the file does not set NAME yet. All other
// lines (user settings, comments) pass through untouched.
func envFileSetVar(existing []byte, name, value string) []byte {
	lines := strings.Split(string(existing), "\n")
	prefix := "export " + name + "="
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, prefix) && !strings.HasPrefix(t, "#") {
			lines[i] = prefix + value
			s := strings.Join(lines, "\n")
			if !strings.HasSuffix(s, "\n") {
				s += "\n"
			}
			return []byte(s)
		}
	}
	out := append([]string{}, lines...)
	// Drop one trailing empty line so the appended export sits directly
	// after the existing content.
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	out = append(out, prefix+value, "")
	return []byte(strings.Join(out, "\n"))
}

// --- row 7: grok-build (xAI grok CLI) ---

// GrokBuildConfigManager manages ~/.grok/config.toml (or
// $GROK_HOME/config.toml): one [model.codvian] custom-model table
// (model, base_url, name, env_key, api_backend="responses") plus
// [models] default="codvian". grok-build prefers env_key over an
// inline api_key, so the key env-var NAME is stored, never the key.
// context_window is deliberately not written: setup cannot know the
// served model real window and an invented number would drive wrong
// auto-compaction; grok-build inherits windows for known models and
// the operator can add context_window to the slot by hand.
type GrokBuildConfigManager struct{}

func (g *GrokBuildConfigManager) Name() string { return "grok-build" }

func (g *GrokBuildConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("GROK_HOME"); custom != "" {
		return filepath.Join(custom, "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".grok", "config.toml"), nil
}

func (g *GrokBuildConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}
	// grok-build reads the key from env_key; an inline api_key is
	// never written (the tool preference over hardcoding).
	const slot = "codvian"
	block := fmt.Sprintf(`[model.%s]
model = %q
base_url = %q
name = "Codvian Router"
env_key = %q
api_backend = "responses"
`, slot, model, endpoint, ga2KeyEnvVar)
	out := tomlBlockSplice(existing, "[model."+slot+"]", block)
	out = tomlSetTableKey(out, "[models]", "default", fmt.Sprintf("default = %q", slot))

	changes["model."+slot+".model"] = model
	changes["model."+slot+".base_url"] = endpoint
	changes["model."+slot+".env_key"] = ga2KeyEnvVar
	changes["model."+slot+".api_backend"] = "responses"
	changes["models.default"] = slot
	changes["key_env"] = "set " + ga2KeyEnvVar + " in the environment; grok-build reads the key from env_key"
	if apiKey != "" {
		changes["api_key"] = "ignored: grok-build supports env_key, the key env-var name is stored instead"
	}
	return out, changes, nil
}

// --- row 8: crush (Charm Crush) ---

// CrushConfigManager manages ~/.config/crush/crush.json: an
// openai-compat provider slot "codvian" pointing at the router with
// the key stored as "$CODVIAN_ROUTER_API_KEY" (crush expands $VAR in
// config values, so the key env-var name is stored, never an inline
// key). When the caller passes an explicit key it is persisted through
// the crush-native top-level "env" map instead of the provider slot.
// Models documented as optional (cost fields, context_window,
// default_max_tokens) are not invented; crush fills provider defaults.
type CrushConfigManager struct{}

func (c *CrushConfigManager) Name() string { return "crush" }

func (c *CrushConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "crush", "crush.json"), nil
}

func (c *CrushConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfgMap); err != nil {
			return nil, nil, fmt.Errorf("invalid existing crush config JSON: %w", err)
		}
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}

	providers, _ := cfgMap["providers"].(map[string]any)
	if providers == nil {
		providers = make(map[string]any)
		cfgMap["providers"] = providers
	}
	const slot = "codvian"
	prov, _ := providers[slot].(map[string]any)
	if prov == nil {
		prov = make(map[string]any)
		providers[slot] = prov
	}
	prov["type"] = "openai-compat"
	prov["base_url"] = endpoint
	prov["api_key"] = "$" + ga2KeyEnvVar

	// Add the model to the slot model list unless the user already
	// has an entry with the same id.
	models, _ := prov["models"].([]any)
	found := false
	for _, m := range models {
		if mm, ok := m.(map[string]any); ok && mm["id"] == model {
			found = true
			break
		}
	}
	if !found {
		prov["models"] = append(models, map[string]any{
			"id":   model,
			"name": model + " (Codvian Router)",
		})
		changes["providers."+slot+".models"] = "added " + model
	}

	if apiKey != "" {
		// Persist an explicitly passed key through the crush-native
		// top-level env map (crush sets these before providers load);
		// the provider slot keeps the env-var reference.
		envMap, _ := cfgMap["env"].(map[string]any)
		if envMap == nil {
			envMap = make(map[string]any)
			cfgMap["env"] = envMap
		}
		envMap[ga2KeyEnvVar] = apiKey
		changes["env."+ga2KeyEnvVar] = "[set]"
	}

	changes["providers."+slot+".type"] = "openai-compat"
	changes["providers."+slot+".base_url"] = endpoint
	changes["providers."+slot+".api_key"] = "$" + ga2KeyEnvVar

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	out = append(out, '\n')
	return out, changes, nil
}

// --- row 9: openclaude (open Claude Code fork) ---

// OpenClaudeConfigManager persists the official env-var path
// (CLAUDE_CODE_USE_OPENAI=1, OPENAI_API_KEY, OPENAI_BASE_URL,
// OPENAI_MODEL) into a sourceable env file at
// ~/.openclaude/env.sh (OPENCLAUDE_CONFIG_DIR moves the dir) — the
// same persistence pattern row 18 (copilot) uses for its env vars —
// and records the exact export lines in the changes map so setup
// prints them. Merge is line-wise: user export lines that are not one
// of the four managed variables pass through untouched. Without an
// explicit key the file defers to CODVIAN_ROUTER_API_KEY at source
// time instead of storing a key.
type OpenClaudeConfigManager struct{}

func (o *OpenClaudeConfigManager) Name() string { return "openclaude" }

func (o *OpenClaudeConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("OPENCLAUDE_CONFIG_DIR"); custom != "" {
		return filepath.Join(custom, "env.sh"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".openclaude", "env.sh"), nil
}

func (o *OpenClaudeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}

	keyValue := `"${` + ga2KeyEnvVar + `:-}"`
	changes["OPENAI_API_KEY"] = "defers to " + ga2KeyEnvVar + " when the file is sourced"
	if apiKey != "" {
		keyValue = fmt.Sprintf("%q", apiKey)
		changes["OPENAI_API_KEY"] = "[set]"
	}

	out := existing
	if len(existing) == 0 {
		out = []byte("# Codvian Router provider environment for OpenClaude.\n# Source this file before launching openclaude:\n#   source ~/.openclaude/env.sh\n")
	}
	out = envFileSetVar(out, "CLAUDE_CODE_USE_OPENAI", "1")
	out = envFileSetVar(out, "OPENAI_API_KEY", keyValue)
	out = envFileSetVar(out, "OPENAI_BASE_URL", fmt.Sprintf("%q", endpoint))
	out = envFileSetVar(out, "OPENAI_MODEL", fmt.Sprintf("%q", model))

	changes["CLAUDE_CODE_USE_OPENAI"] = "1"
	changes["OPENAI_BASE_URL"] = endpoint
	changes["OPENAI_MODEL"] = model
	changes["export_lines"] = "export CLAUDE_CODE_USE_OPENAI=1\n" +
		"export OPENAI_API_KEY=" + keyValue + "\n" +
		"export OPENAI_BASE_URL=" + fmt.Sprintf("%q", endpoint) + "\n" +
		"export OPENAI_MODEL=" + fmt.Sprintf("%q", model)
	changes["source_hint"] = "source ~/.openclaude/env.sh before launching openclaude"
	return out, changes, nil
}

// jsonMarshalSettings marshals a settings map the way the existing
// JSON managers do (two-space indent) and terminates the file with a
// newline.
func jsonMarshalSettings(cfgMap map[string]any) []byte {
	out, err := json.MarshalIndent(cfgMap, "", "  ")
	if err != nil {
		return nil
	}
	return append(out, '\n')
}

// --- row 10: zed (Zed editor + agent) ---

// ZedConfigManager manages ~/.config/zed/settings.json: a
// language_models.openai_compatible slot named "codvian-router" with
// api_url pointing at the router and the model added to
// available_models. Zed never stores provider keys in settings.json —
// it reads them from the environment variable named after the
// provider id uppercased plus _API_KEY, so slot "codvian-router"
// resolves to CODVIAN_ROUTER_API_KEY; setup records that env var in
// the changes map instead of writing a key. max_tokens (Zed required
// context-window size) is deliberately not written: setup cannot know
// the served model real window and inventing a number would misdrive
// Zed context accounting; Zed own Add Provider flow or a manual edit
// must supply it.
type ZedConfigManager struct{}

func (z *ZedConfigManager) Name() string { return "zed" }

func (z *ZedConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "zed", "settings.json"), nil
}

func (z *ZedConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfgMap); err != nil {
			return nil, nil, fmt.Errorf("invalid existing zed settings JSON: %w", err)
		}
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}
	_ = apiKey // Zed reads provider keys from the environment, never settings.json

	lm, _ := cfgMap["language_models"].(map[string]any)
	if lm == nil {
		lm = make(map[string]any)
		cfgMap["language_models"] = lm
	}
	oc, _ := lm["openai_compatible"].(map[string]any)
	if oc == nil {
		oc = make(map[string]any)
		lm["openai_compatible"] = oc
	}
	const slot = "codvian-router"
	prov, _ := oc[slot].(map[string]any)
	if prov == nil {
		prov = make(map[string]any)
		oc[slot] = prov
	}
	prov["api_url"] = endpoint

	models, _ := prov["available_models"].([]any)
	found := false
	for _, m := range models {
		if mm, ok := m.(map[string]any); ok && mm["name"] == model {
			found = true
			break
		}
	}
	if !found {
		prov["available_models"] = append(models, map[string]any{
			"name":         model,
			"display_name": model + " (Codvian Router)",
		})
		changes["language_models.openai_compatible."+slot+".available_models"] = "added " + model
	}

	changes["language_models.openai_compatible."+slot+".api_url"] = endpoint
	changes["key_env"] = "set " + ga2KeyEnvVar + " in the Zed process environment; Zed reads <PROVIDER>_API_KEY for slot " + slot
	return jsonMarshalSettings(cfgMap), changes, nil
}

// --- row 11: whycodes (WhyCodes agent) ---

// WhyCodesConfigManager manages $WHYCODES_HOME/config.toml or
// ~/.whycodes/config.toml: one [providers.codvian] block with
// base_url pointing at the router plus a [default_model] table
// (provider_id, model_id). api_key is intentionally left unset —
// whycodes reads <NAME>_API_KEY from the environment when api_key is
// missing, so the key travels via the CODVIAN_API_KEY env var, never
// inline. TOML edits are line-wise: everything outside the
// [providers.codvian] and [default_model] blocks passes through
// untouched.
type WhyCodesConfigManager struct{}

func (w *WhyCodesConfigManager) Name() string { return "whycodes" }

func (w *WhyCodesConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("WHYCODES_HOME"); custom != "" {
		return filepath.Join(custom, "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".whycodes", "config.toml"), nil
}

func (w *WhyCodesConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}
	_ = apiKey // whycodes reads the key from the <PROVIDER>_API_KEY env var when api_key is unset

	const slot = "codvian"
	provBlock := fmt.Sprintf("[providers.%s]\nbase_url = %q\n", slot, endpoint)
	out := tomlBlockSplice(existing, "[providers."+slot+"]", provBlock)
	dmBlock := fmt.Sprintf("[default_model]\nprovider_id = %q\nmodel_id = %q\n", slot, model)
	out = tomlBlockSplice(out, "[default_model]", dmBlock)

	changes["providers."+slot+".base_url"] = endpoint
	changes["default_model.provider_id"] = slot
	changes["default_model.model_id"] = model
	changes["key_env"] = "set CODVIAN_API_KEY in the environment; whycodes reads <PROVIDER>_API_KEY when api_key is unset"
	return out, changes, nil
}

// --- row 12: pi (Pi agent) ---

// PiConfigManager manages $PI_CODING_AGENT_DIR/models.json or
// ~/.pi/agent/models.json: one providers.codvian entry with baseUrl
// pointing at the router, api "openai-completions", and apiKey
// holding the ENV-VAR NAME reference "$CODVIAN_ROUTER_API_KEY"
// (never the key). The model is added to the provider models list
// with id/contextWindow/maxTokens; the window values are pi own
// documented defaults (pi assumes 128000/16384 when the fields are
// absent), written explicitly so the slot is complete without
// inventing numbers. JSON merge preserves every provider and setting
// the user already has.
type PiConfigManager struct{}

func (p *PiConfigManager) Name() string { return "pi" }

func (p *PiConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("PI_CODING_AGENT_DIR"); custom != "" {
		return filepath.Join(custom, "models.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pi", "agent", "models.json"), nil
}

func (p *PiConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfgMap); err != nil {
			return nil, nil, fmt.Errorf("invalid existing pi models JSON: %w", err)
		}
	}
	changes := make(map[string]any)
	if endpoint == "" {
		endpoint = ga2RouterEndpoint
	}
	if model == "" {
		model = ga2DefaultModel
	}

	providers, _ := cfgMap["providers"].(map[string]any)
	if providers == nil {
		providers = make(map[string]any)
		cfgMap["providers"] = providers
	}
	const slot = "codvian"
	prov, _ := providers[slot].(map[string]any)
	if prov == nil {
		prov = make(map[string]any)
		providers[slot] = prov
	}
	prov["baseUrl"] = endpoint
	prov["api"] = "openai-completions"
	// pi expands a leading $ in apiKey as an environment-variable
	// reference: the env-var NAME is stored, never the key.
	prov["apiKey"] = "$" + ga2KeyEnvVar
	if apiKey != "" {
		changes["apiKey"] = "ignored: pi slot stores the env-var name $" + ga2KeyEnvVar + ", not the key"
	}

	// Add the model unless the user already has an entry with the same id.
	models, _ := prov["models"].([]any)
	found := false
	for _, m := range models {
		if mm, ok := m.(map[string]any); ok && mm["id"] == model {
			found = true
			break
		}
	}
	if !found {
		prov["models"] = append(models, map[string]any{
			"id":            model,
			"contextWindow": 128000,
			"maxTokens":     16384,
		})
		changes["providers."+slot+".models"] = "added " + model + " (contextWindow 128000, maxTokens 16384 — pi own documented defaults)"
	}

	changes["providers."+slot+".baseUrl"] = endpoint
	changes["providers."+slot+".api"] = "openai-completions"
	changes["providers."+slot+".apiKey"] = "$" + ga2KeyEnvVar

	return jsonMarshalSettings(cfgMap), changes, nil
}
