package main

// Lane L5e — Group C rows 21-22 (antigravity, warp) and Group D rows
// 23-25 (cursor-cli, kiro, agent-deck) refusals.
//
// Group C: config exists but the tool has a hard limitation, so setup
// writes the config and states the limitation in plain words in the
// changes map (which the shared runSetupIO path prints both in dry-run
// and after applying).
//
// Group D: no manager; setup refuses with an explicit reason (the
// refusal registry is checked first by runSetupIO).

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	// Group C — configured, with recorded limitations.
	registerAgentManager(&AntigravityConfigManager{}, "antigravity", "agy")
	registerAgentManager(&WarpConfigManager{}, "warp", "warp-terminal")

	// Group D — refuse with the exact reasons; no manager, no config.
	registerSetupRefusal("cursor-cli",
		"Cursor Agent CLI talks only to Cursor Cloud under a Cursor account: no BYOK, no custom base URL, and no config file for a third-party endpoint (~/.cursor/cli-config.json holds model/privacy/network/auth summary only). Traffic-interception wrappers are forbidden.")
	registerSetupRefusal("kiro",
		"Kiro CLI has no custom backend: kiro-cli login uses Kiro's own auth and there is no config surface for a third-party endpoint.")
	registerSetupRefusal("agent-deck",
		"agent-deck is a terminal session manager, not a coding agent: its config.toml has no provider/model field (models come from the CLIs it spawns, which are covered by their own setup). Not applicable: covered by inheritance, nothing to configure here.")
}

// --- Row 21: antigravity (Google Antigravity CLI, agy) ---
//
// Configured via ~/.gemini/antigravity-cli/settings.json with
// modelProvider "gemini"; the key goes in the GEMINI_API_KEY environment
// variable and the custom endpoint in GOOGLE_GEMINI_BASE_URL (both are
// env vars — nothing but modelProvider is stored in the file, and the
// key is never written inline).
//
// LIMITATION (recorded in plain words in the changes map): a custom
// GOOGLE_GEMINI_BASE_URL must speak the Gemini-native protocol; this
// router serves OpenAI-compatible and Anthropic wires only. So setup
// configures the CLI honestly but calls are NOT routed by this router.

// AntigravityConfigManager manages the Gemini API-key mode of the
// Google Antigravity CLI (agy).
type AntigravityConfigManager struct{}

func (a *AntigravityConfigManager) Name() string { return "Google Antigravity CLI (agy)" }

func (a *AntigravityConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), nil
}

func (a *AntigravityConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfgMap := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfgMap); err != nil {
			return nil, nil, fmt.Errorf("invalid existing Antigravity settings.json: %w", err)
		}
	}
	changes := make(map[string]any)

	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}

	// The only verified settings.json field for API-key mode.
	cfgMap["modelProvider"] = "gemini"
	changes["modelProvider"] = "gemini"

	// Key and endpoint live in environment variables, never in the
	// file and never inline: store/point at the env-var names only.
	changes["env.GEMINI_API_KEY"] = "set GEMINI_API_KEY in the environment (the API key is never written to settings.json)"
	changes["env.GOOGLE_GEMINI_BASE_URL"] = endpoint
	changes["model"] = fmt.Sprintf("%s (pass via agy --model; the model is not a settings.json field)", model)
	changes["limitation"] = "configured, endpoint protocol not served by the router: GOOGLE_GEMINI_BASE_URL must speak the Gemini-native API, but this router serves OpenAI-compatible and Anthropic wires only — calls are NOT routed by this router"

	out, err := json.MarshalIndent(cfgMap, "", "  ")
	return out, changes, err
}

// --- Row 22: warp (Warp terminal) ---
//
// Non-secret custom inference endpoint definitions live in
// ~/.warp/settings.toml under [agents.custom_endpoints.<name>] with
// name, base_url, schema "openai_chat_completions" and
// [[agents.custom_endpoints.<name>.models]] entries (name, alias,
// config_key). The API key is NOT in this file: Warp keeps endpoint
// credentials in the system keychain, entered via Warp Settings.
//
// LIMITATION (recorded in plain words in the changes map): Warp routes
// requests through its own servers, so the endpoint must be reachable
// at a PUBLIC URL — localhost and private addresses are rejected. This
// works only when the router is exposed at a public URL.
//
// TOML is merged, not rewritten: any existing content survives and a
// previous Codvian Router section is removed surgically before the
// fresh block is appended, so re-running stays valid TOML.

// WarpConfigManager manages the custom inference endpoint of the Warp
// terminal in ~/.warp/settings.toml.
type WarpConfigManager struct{}

func (w *WarpConfigManager) Name() string { return "Warp terminal" }

func (w *WarpConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".warp", "settings.toml"), nil
}

// warpEndpointKey is the TOML table key this manager owns inside
// agents.custom_endpoints. It must never collide with a user endpoint.
const warpEndpointKey = "codvian-router"

// warpSectionPrefix matches every table header this manager owns
// ([agents.custom_endpoints.codvian-router] and its
// [[...codvian-router.models]] array tables).
const warpSectionPrefix = "agents.custom_endpoints." + warpEndpointKey

// warpConfigKey derives a deterministic unique config_key for one
// (endpoint, model) pair. Warp accepts any identifier the user chooses
// as long as it is unique across the endpoint's models; a hash-derived
// UUID keeps the value stable across runs without inventing random data.
func warpConfigKey(endpoint, model string) string {
	sum := sha256.Sum256([]byte(warpEndpointKey + "\x00" + endpoint + "\x00" + model))
	h := sum[:16]
	h[6] = (h[6] & 0x0f) | 0x40
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// stripWarpSection removes this manager's previous section (the
// [agents.custom_endpoints.<key>] table and every [[...<key>.*]]
// array table under it) from existing TOML text, leaving all other
// content byte-for-byte intact. Returns the trimmed existing text.
func stripWarpSection(existing string) string {
	if !strings.Contains(existing, warpSectionPrefix) {
		return existing
	}
	var kept []string
	skipping := false
	for _, line := range strings.Split(existing, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			// A table header: ours if it starts with the owned prefix.
			if strings.HasPrefix(trimmed, "["+warpSectionPrefix+"]") ||
				strings.HasPrefix(trimmed, "[["+warpSectionPrefix+".") {
				skipping = true
				continue
			}
			skipping = false
		}
		if !skipping {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func (w *WarpConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}

	changes := map[string]any{
		"agents.custom_endpoints." + warpEndpointKey + ".base_url": endpoint,
		"agents.custom_endpoints." + warpEndpointKey + ".schema":   "openai_chat_completions",
		"agents.custom_endpoints." + warpEndpointKey + ".models":   model,
		"api_key":    "enter in Warp Settings; Warp stores it in the system keychain, never in settings.toml",
		"limitation": "works only when the router is exposed at a public URL: Warp routes requests through its servers and rejects localhost and private network addresses",
	}

	// Merge: keep every existing byte except our own previous section.
	base := stripWarpSection(string(existing))
	base = strings.TrimRight(base, "\n")

	var b strings.Builder
	if strings.TrimSpace(base) != "" {
		b.WriteString(base)
		b.WriteString("\n\n")
	}
	b.WriteString("# Codvian Router custom inference endpoint (non-secret details only;\n")
	b.WriteString("# the API key lives in the system keychain via Warp Settings)\n")
	b.WriteString("[" + warpSectionPrefix + "]\n")
	b.WriteString(fmt.Sprintf("name = %q\n", "Codvian Router"))
	b.WriteString(fmt.Sprintf("base_url = %q\n", endpoint))
	b.WriteString("schema = \"openai_chat_completions\"\n")
	b.WriteString("\n[[" + warpSectionPrefix + ".models]]\n")
	b.WriteString(fmt.Sprintf("name = %q\n", model))
	b.WriteString(fmt.Sprintf("alias = %q\n", "Codvian Router ("+model+")"))
	b.WriteString(fmt.Sprintf("config_key = %q\n", warpConfigKey(endpoint, model)))

	return []byte(b.String()), changes, nil
}
