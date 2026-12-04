package main

// setup_ga1.go — Group A rows 1-6 of the setup-breadth tool table:
// zcode, forge, jcode, codewhale, droid, smelt. Each manager registers
// itself through the registry seam (setup_registry.go) from the init()
// below, so setup.go and setup_registry.go stay untouched.
//
// Every ApplyConfig MERGES: user settings outside the router keys
// survive. JSON managers unmarshal into a map and only set the router
// keys; TOML managers edit line-based and surgically (never a blind
// rewrite; multi-line values are refused rather than corrupted); the
// Lua manager appends a registration block and never touches the rest
// of the file.
//
// API keys are stored as env-var NAMES wherever the tool supports one
// (forge api_key_vars, jcode api_key_env, smelt api_key_env, droid
// ${VAR} reference). zcode options.apiKey and codewhale api_key are
// inline fields, so an explicitly provided key is written there;
// otherwise the router key env-var name is recorded, following the
// existing Continue-manager convention.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	ga1DefaultEndpoint = "http://127.0.0.1:20128/v1"
	ga1DefaultModel    = "auto/coding"
	ga1RouterKeyEnv    = "CODVIAN_ROUTER_API_KEY"
	ga1ProviderID      = "codvian-router"
)

func init() {
	registerAgentManager(&ZcodeConfigManager{}, "zcode")
	registerAgentManager(&ForgeConfigManager{}, "forge", "forgecode")
	registerAgentManager(&JcodeConfigManager{}, "jcode")
	registerAgentManager(&CodewhaleConfigManager{}, "codewhale", "deepseek-tui")
	registerAgentManager(&DroidConfigManager{}, "droid")
	registerAgentManager(&SmeltConfigManager{}, "smelt")
}

// --- shared TOML surgery helpers (line-based, conservative) ---

// ga1TomlHeaderRe matches strict TOML section headers ([x], [[x]]). It
// deliberately rejects anything with spaces or commas so array-value
// continuation lines are never mistaken for headers.
var ga1TomlHeaderRe = regexp.MustCompile(`^\[\[?[A-Za-z0-9_.-]+\]\]?$`)

// ga1TomlIDLine extracts the id = "..." value of a table entry.
var ga1TomlIDLine = regexp.MustCompile(`^id\s*=\s*"([^"]*)"`)

// ga1TomlSectionSpan returns the [start,end) line span of the section
// with exactly the given header (found=false when absent). end is the
// index of the next header line or len(lines).
func ga1TomlSectionSpan(lines []string, header string) (int, int, bool) {
	start := -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if !ga1TomlHeaderRe.MatchString(t) {
			continue
		}
		if start >= 0 {
			return start, i, true
		}
		if t == header {
			start = i
		}
	}
	if start >= 0 {
		return start, len(lines), true
	}
	return -1, -1, false
}

// ga1CheckSingleLine refuses values that span multiple lines (open
// bracket, brace or quote left open), so the surgical editors fail loud
// instead of corrupting a complex file.
func ga1CheckSingleLine(val string) error {
	t := strings.TrimSpace(val)
	depth := 0
	var quote byte
	for i := 0; i < len(t); i++ {
		c := t[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
	}
	if depth != 0 || quote != 0 {
		return fmt.Errorf("multi-line or unterminated TOML value %q", t)
	}
	return nil
}

func ga1SortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ga1TomlUpsertSectionKeys sets key=value pairs inside one flat TOML
// section ([section]). Existing keys are replaced in place, missing
// keys are inserted directly under the header, and every other line of
// the file is preserved byte-for-byte. A missing section is appended.
func ga1TomlUpsertSectionKeys(src, section string, updates map[string]string) (string, error) {
	header := "[" + section + "]"
	lines := strings.Split(src, "\n")
	start, end, found := ga1TomlSectionSpan(lines, header)
	if !found {
		var b strings.Builder
		if strings.TrimSpace(src) != "" {
			b.WriteString(strings.TrimRight(src, "\n"))
			b.WriteString("\n\n")
		}
		b.WriteString(header + "\n")
		for _, k := range ga1SortedKeys(updates) {
			b.WriteString(k + " = " + updates[k] + "\n")
		}
		return b.String(), nil
	}
	inserted := map[string]bool{}
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		eq := strings.Index(t, "=")
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(t[:eq])
		if val, ok := updates[key]; ok {
			if err := ga1CheckSingleLine(t[eq+1:]); err != nil {
				return "", fmt.Errorf("[%s] key %q: %w", section, key, err)
			}
			lines[i] = key + " = " + val
			inserted[key] = true
		}
	}
	var missing []string
	for _, k := range ga1SortedKeys(updates) {
		if !inserted[k] {
			missing = append(missing, k+" = "+updates[k])
		}
	}
	if len(missing) > 0 {
		grown := make([]string, 0, len(lines)+len(missing))
		grown = append(grown, lines[:start+1]...)
		grown = append(grown, missing...)
		grown = append(grown, lines[start+1:]...)
		lines = grown
	}
	return strings.Join(lines, "\n"), nil
}

// ga1TomlAppendBlock appends a block to TOML source, keeping at most one
// separating blank line and trimming trailing whitespace runs.
func ga1TomlAppendBlock(src string, block []string) string {
	var b strings.Builder
	if strings.TrimSpace(src) != "" {
		b.WriteString(strings.TrimRight(src, "\n"))
		b.WriteString("\n\n")
	}
	b.WriteString(strings.Join(block, "\n"))
	b.WriteString("\n")
	return b.String()
}

// --- Row 1: zcode (z.ai native CLI, GLM Coding Plan) ---
// ~/.zcode/cli/config.json — model.main plus provider slots. The preset
// zai/bigmodel slots point at z.ai's own endpoints and are left
// untouched; the router goes into a custom-provider slot
// (provider["codvian-router"], kind openai, source custom), and
// model.main references it as "codvian-router/<model>". Shape verified
// against zcode config docs: provider.<id>.models.<model-id> keys form
// the runtime reference and options carries apiKey/baseURL.

type ZcodeConfigManager struct{}

func (z *ZcodeConfigManager) Name() string { return "zcode" }

func (z *ZcodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".zcode", "cli", "config.json"), nil
}

func (z *ZcodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfg := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfg); err != nil {
			return nil, nil, fmt.Errorf("invalid existing zcode config JSON: %w", err)
		}
	}
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	if model == "" {
		model = ga1DefaultModel
	}
	changes := map[string]any{}

	providers, _ := cfg["provider"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		cfg["provider"] = providers
	}
	opts := map[string]any{"baseURL": endpoint}
	if apiKey != "" {
		opts["apiKey"] = apiKey
		changes["provider."+ga1ProviderID+".options.apiKey"] = "[set]"
	} else {
		opts["apiKey"] = ga1RouterKeyEnv
		changes["provider."+ga1ProviderID+".options.apiKey"] = ga1RouterKeyEnv
	}
	providers[ga1ProviderID] = map[string]any{
		"kind":    "openai",
		"options": opts,
		"models":  map[string]any{model: map[string]any{}},
		"source":  "custom",
	}
	changes["provider."+ga1ProviderID] = "custom provider slot -> " + endpoint

	modelCfg, _ := cfg["model"].(map[string]any)
	if modelCfg == nil {
		modelCfg = map[string]any{}
		cfg["model"] = modelCfg
	}
	modelCfg["main"] = ga1ProviderID + "/" + model
	changes["model.main"] = ga1ProviderID + "/" + model

	out, err := json.MarshalIndent(cfg, "", "  ")
	return out, changes, err
}

// --- Row 2: forge (ForgeCode agent) ---
// PROBE-FIRST row: neither forge nor forgecode is installed on this
// host, so the binary probe was NOT DONE (recorded in the lane report).
// The primary path is the documented one — ~/.forge/.forge.toml with
// [[providers]] blocks (id, url, models, api_key_vars, response_type),
// confirmed against the forgecode config docs. The alternate
// ~/.forge/config.toml [openai] table named by a second source is kept
// as a documented fallback, switchable with CODVIAN_ROUTER_FORGE_LEGACY=1.
// forge reads the API key from an env var (api_key_vars), so no key is
// ever written inline.

type ForgeConfigManager struct{}

func (f *ForgeConfigManager) Name() string { return "forge" }

func (f *ForgeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if os.Getenv("CODVIAN_ROUTER_FORGE_LEGACY") == "1" {
		return filepath.Join(home, ".forge", "config.toml"), nil
	}
	return filepath.Join(home, ".forge", ".forge.toml"), nil
}

func (f *ForgeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	endpoint = strings.TrimRight(endpoint, "/")
	changes := map[string]any{
		"api_key_vars": ga1RouterKeyEnv + " (forge reads the key from the environment; never written inline)",
	}
	if os.Getenv("CODVIAN_ROUTER_FORGE_LEGACY") == "1" {
		// Fallback shape from the second source; unverified against a
		// real binary because none is installed on this host.
		apiKeyVal := ga1RouterKeyEnv
		if apiKey != "" {
			apiKeyVal = apiKey
			changes["openai.api_key"] = "[set]"
		} else {
			changes["openai.api_key"] = ga1RouterKeyEnv
		}
		out, err := ga1TomlUpsertSectionKeys(string(existing), "openai", map[string]string{
			"api_key":  strconv.Quote(apiKeyVal),
			"base_url": strconv.Quote(endpoint),
			"model":    strconv.Quote(ga1ModelOrDefault(model)),
		})
		changes["openai.base_url"] = endpoint
		changes["openai.model"] = ga1ModelOrDefault(model)
		return []byte(out), changes, err
	}
	block := []string{
		"[[providers]]",
		"id = " + strconv.Quote(ga1ProviderID),
		"url = " + strconv.Quote(endpoint+"/chat/completions"),
		"models = " + strconv.Quote(endpoint+"/models"),
		"api_key_vars = " + strconv.Quote(ga1RouterKeyEnv),
		"response_type = " + strconv.Quote("OpenAI"),
		"auth_methods = [\"api_key\"]",
		"",
	}
	out, err := ga1ForgeUpsertProviderBlock(string(existing), block)
	changes["providers.id="+ga1ProviderID] = "url=" + endpoint + "/chat/completions models=" + endpoint + "/models response_type=OpenAI"
	return []byte(out), changes, err
}

// ga1ForgeUpsertProviderBlock replaces the [[providers]] entry whose id
// matches the router provider id, or appends the block when absent. All
// other provider entries are preserved verbatim.
func ga1ForgeUpsertProviderBlock(src string, block []string) (string, error) {
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "[[providers]]" {
			continue
		}
		j := i + 1
		for ; j < len(lines); j++ {
			tj := strings.TrimSpace(lines[j])
			if ga1TomlHeaderRe.MatchString(tj) {
				break
			}
		}
		for k := i + 1; k < j; k++ {
			tk := strings.TrimSpace(lines[k])
			if tk == "" || strings.HasPrefix(tk, "#") {
				continue
			}
			m := ga1TomlIDLine.FindStringSubmatch(tk)
			if m == nil {
				continue
			}
			if m[1] == ga1ProviderID {
				out := append([]string{}, lines[:i]...)
				out = append(out, block...)
				out = append(out, lines[j:]...)
				return strings.Join(out, "\n"), nil
			}
			break
		}
		i = j - 1
	}
	return ga1TomlAppendBlock(src, block), nil
}

func ga1ModelOrDefault(model string) string {
	if model == "" {
		return ga1DefaultModel
	}
	return model
}

func ga1EndpointOrDefault(endpoint string) string {
	if endpoint == "" {
		return ga1DefaultEndpoint
	}
	return endpoint
}

// --- Row 3: jcode (jcode agent) ---
// ~/.jcode/config.toml - [providers.<name>] blocks (type, base_url,
// api_key_env, default_model) plus a [[providers.<name>.models]] entry,
// and [provider] default_provider/default_model. Shape verified against
// the jcode agent docs (jcode provider add writes exactly this shape).
// The key is stored as an env-var NAME (api_key_env); config.toml never
// carries an inline key. An existing user default_provider is left
// untouched. MCP servers live in ~/.jcode/mcp.json and are out of
// scope for this manager (config.toml only).

type JcodeConfigManager struct{}

func (j *JcodeConfigManager) Name() string { return "jcode" }

func (j *JcodeConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".jcode", "config.toml"), nil
}

func (j *JcodeConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	model = ga1ModelOrDefault(model)
	changes := map[string]any{
		"api_key_env": ga1RouterKeyEnv + " (jcode keys come from an env var; never inline)",
	}
	block := []string{
		"[providers." + ga1ProviderID + "]",
		"type = \"openai-compatible\"",
		"base_url = " + strconv.Quote(endpoint),
		"api_key_env = " + strconv.Quote(ga1RouterKeyEnv),
		"default_model = " + strconv.Quote(model),
		"",
		"[[providers." + ga1ProviderID + ".models]]",
		"id = " + strconv.Quote(model),
		"",
	}
	out, err := ga1JcodeUpsertProviderBlock(string(existing), block)
	changes["providers."+ga1ProviderID] = "type=openai-compatible base_url=" + endpoint + " default_model=" + model
	if err == nil && !ga1TomlHasKey(out, "default_provider") {
		out = ga1TomlAppendBlock(out, []string{
			"[provider]",
			"default_provider = " + strconv.Quote(ga1ProviderID),
			"default_model = " + strconv.Quote(model),
		})
		changes["provider.default_provider"] = ga1ProviderID
	}
	return []byte(out), changes, err
}

// ga1JcodeUpsertProviderBlock replaces the whole router provider block
// (header plus any [[providers.<id>...]] continuation tables) or
// appends it. Other provider blocks survive verbatim.
func ga1JcodeUpsertProviderBlock(src string, block []string) (string, error) {
	lines := strings.Split(src, "\n")
	own := "[providers." + ga1ProviderID + "]"
	cont := "[[providers." + ga1ProviderID
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != own {
			continue
		}
		j := i + 1
		for ; j < len(lines); j++ {
			tj := strings.TrimSpace(lines[j])
			if !ga1TomlHeaderRe.MatchString(tj) {
				continue
			}
			if strings.HasPrefix(tj, cont) {
				continue
			}
			break
		}
		out := append([]string{}, lines[:i]...)
		out = append(out, block...)
		out = append(out, lines[j:]...)
		return strings.Join(out, "\n"), nil
	}
	return ga1TomlAppendBlock(src, block), nil
}

// ga1TomlHasKey reports whether any non-comment line defines key.
func ga1TomlHasKey(src, key string) bool {
	re := regexp.MustCompile("^" + regexp.QuoteMeta(key) + "\\s*=")
	for _, ln := range strings.Split(src, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			continue
		}
		if re.MatchString(t) {
			return true
		}
	}
	return false
}

// --- Row 4: codewhale (deepseek-tui renamed; one product, one manager) ---
// Current path ~/.codewhale/config.toml [openai] (api_key, base_url,
// model). The legacy ~/.deepseek/config.toml is only read by the old
// binary, so this manager always writes the CURRENT path and the
// legacy auto-update is NOT implemented: the shared runSetupIO path
// writes exactly one config file per invocation and the
// AgentConfigManager interface has no second-target hook, so there is
// no safe place to also update the legacy file. Users of the old
// binary can run setup codewhale --config <path> to write
// ~/.deepseek/config.toml explicitly. Recorded as a limitation in the
// lane report, not faked.

type CodewhaleConfigManager struct{}

func (c *CodewhaleConfigManager) Name() string { return "codewhale" }

func (c *CodewhaleConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codewhale", "config.toml"), nil
}

func (c *CodewhaleConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	model = ga1ModelOrDefault(model)
	apiKeyVal := ga1RouterKeyEnv
	changes := map[string]any{}
	if apiKey != "" {
		apiKeyVal = apiKey
		changes["openai.api_key"] = "[set]"
	} else {
		changes["openai.api_key"] = ga1RouterKeyEnv
	}
	out, err := ga1TomlUpsertSectionKeys(string(existing), "openai", map[string]string{
		"api_key":  strconv.Quote(apiKeyVal),
		"base_url": strconv.Quote(endpoint),
		"model":    strconv.Quote(model),
	})
	changes["openai.base_url"] = endpoint
	changes["openai.model"] = model
	return []byte(out), changes, err
}

// --- Row 5: droid (Factory Droid) ---
// ~/.factory/settings.json - customModels[] entries with model,
// displayName, baseUrl, apiKey and provider "generic-chat-completion-api"
// (verified against the Factory BYOK docs). apiKey supports an env-var
// reference, so the router key is stored as ${CODVIAN_ROUTER_API_KEY}
// unless an explicit key is given. The entry is matched by displayName
// and replaced on re-run; every other settings key and every foreign
// customModels entry survives untouched.

type DroidConfigManager struct{}

func (d *DroidConfigManager) Name() string { return "droid" }

func (d *DroidConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".factory", "settings.json"), nil
}

// ga1DroidEntryName is the displayName that identifies the router entry.
func ga1DroidEntryName(model string) string {
	return "Codvian Router - " + model
}

func (d *DroidConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	cfg := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfg); err != nil {
			return nil, nil, fmt.Errorf("invalid existing droid settings JSON: %w", err)
		}
	}
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	if model == "" {
		model = ga1DefaultModel
	}
	changes := map[string]any{}

	keyVal := "${" + ga1RouterKeyEnv + "}"
	if apiKey != "" {
		keyVal = apiKey
		changes["customModels.apiKey"] = "[set]"
	} else {
		changes["customModels.apiKey"] = "${" + ga1RouterKeyEnv + "}"
	}
	entry := map[string]any{
		"model":       model,
		"displayName": ga1DroidEntryName(model),
		"baseUrl":     endpoint,
		"apiKey":      keyVal,
		"provider":    "generic-chat-completion-api",
	}

	entries, _ := cfg["customModels"].([]any)
	replaced := false
	for i, e := range entries {
		em, _ := e.(map[string]any)
		if em == nil || em["displayName"] != ga1DroidEntryName(model) {
			continue
		}
		entries[i] = entry
		replaced = true
		break
	}
	if !replaced {
		entries = append(entries, entry)
	}
	cfg["customModels"] = entries
	changes["customModels"] = ga1DroidEntryName(model) + " -> " + endpoint

	out, err := json.MarshalIndent(cfg, "", "  ")
	return out, changes, err
}

// --- Row 6: smelt (Smelt agent) ---
// ~/.config/smelt/init.lua - provider registrations via
// smelt.provider.register("name", {...}). LUA file: APPEND the
// registration block, never rewrite the rest of init.lua. A block is
// appended only when no registration for the router provider name
// already exists; an existing user registration for any other provider
// is left byte-for-byte intact.

type SmeltConfigManager struct{}

// ga1SmeltRegisteredRe matches a registration call for the router
// provider name, tolerating flexible whitespace and either quote char.
var ga1SmeltRegisteredRe = regexp.MustCompile(`smelt\s*\.\s*provider\s*\.\s*register\s*\(\s*["\x27]codvian-router["\x27]`)

func (s *SmeltConfigManager) Name() string { return "smelt" }

func (s *SmeltConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "smelt", "init.lua"), nil
}

func (s *SmeltConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga1DefaultEndpoint
	}
	model = ga1ModelOrDefault(model)
	changes := map[string]any{
		"api_key_env": ga1RouterKeyEnv + " (smelt reads the key from an env var; never inline)",
	}
	src := string(existing)
	if ga1SmeltRegisteredRe.MatchString(src) {
		changes["provider"] = "codvian-router already registered; block left untouched"
		return existing, changes, nil
	}
	block := []string{
		"-- added by codvian-router setup (safe to remove)",
		"smelt.provider.register(\"" + ga1ProviderID + "\", {",
		"  type = \"openai-compatible\",",
		"  api_base = \"" + endpoint + "\",",
		"  api_key_env = \"" + ga1RouterKeyEnv + "\",",
		"  models = { \"" + model + "\" },",
		"})",
	}
	out := ga1TomlAppendBlock(src, block)
	changes["provider"] = "appended smelt.provider.register(" + ga1ProviderID + ", ...) api_base=" + endpoint
	return []byte(out), changes, nil
}
