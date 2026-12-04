package main

// Tests for the Group A rows 1-6 setup managers (setup_ga1.go). Each
// manager gets a FRESH WRITE test (no existing file) and a MERGE test
// (pre-existing user setting survives while the router keys land).
// Tests never touch the real user home: DefaultConfigPath tests run
// under a temp HOME/USERPROFILE, and the end-to-end dry-run/revert
// tests drive runSetupIO with an explicit --config path in a temp dir.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ga1IsolateHome points the user-home lookup at a temp dir for the test.
func ga1IsolateHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	return dir
}

// --- Row 1: zcode ---

func TestSetupGA1ZcodeFreshWrite(t *testing.T) {
	out, _, err := (&ZcodeConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	model, _ := cfg["model"].(map[string]any)
	if model == nil || model["main"] != "codvian-router/auto/coding" {
		t.Fatalf("model.main = %v, want codvian-router/auto/coding", model)
	}
	providers, _ := cfg["provider"].(map[string]any)
	if providers == nil {
		t.Fatalf("provider map missing in output:\n%s", out)
	}
	slot, _ := providers["codvian-router"].(map[string]any)
	if slot == nil {
		t.Fatalf("custom provider slot codvian-router missing: %v", providers)
	}
	opts, _ := slot["options"].(map[string]any)
	if opts == nil {
		t.Fatalf("provider slot options missing: %v", slot)
	}
	if opts["baseURL"] != "http://127.0.0.1:20128/v1" {
		t.Fatalf("options.baseURL = %v, want the router endpoint", opts["baseURL"])
	}
	if opts["apiKey"] != "CODVIAN_ROUTER_API_KEY" {
		t.Fatalf("options.apiKey = %v, want the env-var NAME", opts["apiKey"])
	}
	if slot["source"] != "custom" {
		t.Fatalf("slot source = %v, want custom", slot["source"])
	}
	models, _ := slot["models"].(map[string]any)
	if _, ok := models["auto/coding"]; !ok {
		t.Fatalf("slot models missing the model id: %v", models)
	}
}

func TestSetupGA1ZcodeMerge(t *testing.T) {
	existing := []byte(`{
  "model": {"lite": "zai/GLM-5.3"},
  "provider": {
    "zai": {"kind": "openai", "options": {"baseURL": "https://api.z.ai/api/coding/paas/v4", "apiKey": "zk-user"}}
  },
  "mcpServers": {"fs": {"command": "fs-mcp"}}
}`)
	out, _, err := (&ZcodeConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("merged output is not valid JSON: %v", err)
	}
	model, _ := cfg["model"].(map[string]any)
	if model["lite"] != "zai/GLM-5.3" {
		t.Fatalf("user model.lite did not survive: %v", model)
	}
	if model["main"] != "codvian-router/auto/coding" {
		t.Fatalf("model.main = %v, want the router slot", model["main"])
	}
	providers, _ := cfg["provider"].(map[string]any)
	zai, _ := providers["zai"].(map[string]any)
	zaiOpts, _ := zai["options"].(map[string]any)
	if zaiOpts == nil || zaiOpts["baseURL"] != "https://api.z.ai/api/coding/paas/v4" || zaiOpts["apiKey"] != "zk-user" {
		t.Fatalf("user zai slot did not survive: %v", zai)
	}
	mcp, _ := cfg["mcpServers"].(map[string]any)
	fs, _ := mcp["fs"].(map[string]any)
	if fs == nil || fs["command"] != "fs-mcp" {
		t.Fatalf("user mcpServers did not survive: %v", mcp)
	}
	if _, ok := providers["codvian-router"]; !ok {
		t.Fatalf("router slot missing after merge: %v", providers)
	}
}

func TestSetupGA1ZcodeExplicitKeyWritten(t *testing.T) {
	out, _, err := (&ZcodeConfigManager{}).ApplyConfig(nil, "", "auto/coding", "sk-explicit-123")
	if err != nil {
		t.Fatalf("ApplyConfig error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	slot := cfg["provider"].(map[string]any)["codvian-router"].(map[string]any)
	opts := slot["options"].(map[string]any)
	if opts["apiKey"] != "sk-explicit-123" {
		t.Fatalf("explicit apiKey = %v, want it written to the inline slot", opts["apiKey"])
	}
}

// --- Row 2: forge ---

func TestSetupGA1ForgeFreshWrite(t *testing.T) {
	out, _, err := (&ForgeConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"[[providers]]",
		"id = \"codvian-router\"",
		"url = \"http://127.0.0.1:20128/v1/chat/completions\"",
		"models = \"http://127.0.0.1:20128/v1/models\"",
		"api_key_vars = \"CODVIAN_ROUTER_API_KEY\"",
		"response_type = \"OpenAI\"",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("fresh forge config missing %q:\n%s", want, s)
		}
	}
}

func TestSetupGA1ForgeNeverWritesInlineKey(t *testing.T) {
	out, _, err := (&ForgeConfigManager{}).ApplyConfig(nil, "", "", "sk-explicit-123")
	if err != nil {
		t.Fatalf("ApplyConfig error: %v", err)
	}
	if strings.Contains(string(out), "sk-explicit-123") {
		t.Fatalf("forge format has no inline key slot but the key was written:\n%s", out)
	}
	if !strings.Contains(string(out), "api_key_vars = \"CODVIAN_ROUTER_API_KEY\"") {
		t.Fatalf("api_key_vars env var name missing:\n%s", out)
	}
}

func TestSetupGA1ForgeMerge(t *testing.T) {
	existing := []byte(`# user gateway
[[providers]]
id = "staging-gateway"
url = "https://staging-llm.internal/v1/chat/completions"
api_key_vars = "STAGING_LLM_KEY"
response_type = "OpenAI"

[other]
flag = true
`)
	out, _, err := (&ForgeConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "staging-gateway") ||
		!strings.Contains(s, "url = \"https://staging-llm.internal/v1/chat/completions\"") ||
		!strings.Contains(s, "api_key_vars = \"STAGING_LLM_KEY\"") {
		t.Fatalf("user provider block did not survive:\n%s", s)
	}
	if !strings.Contains(s, "[other]\nflag = true") {
		t.Fatalf("user [other] table did not survive:\n%s", s)
	}
	if got := strings.Count(s, "[[providers]]"); got != 2 {
		t.Fatalf("[[providers]] count = %d, want 2:\n%s", got, s)
	}
	if !strings.Contains(s, "id = \"codvian-router\"") {
		t.Fatalf("router provider block missing after merge:\n%s", s)
	}
}

func TestSetupGA1ForgeReapplyReplacesOwnBlock(t *testing.T) {
	once, _, err := (&ForgeConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("first ApplyConfig error: %v", err)
	}
	twice, _, err := (&ForgeConfigManager{}).ApplyConfig(once, "", "", "")
	if err != nil {
		t.Fatalf("second ApplyConfig error: %v", err)
	}
	s := string(twice)
	if got := strings.Count(s, "id = \"codvian-router\""); got != 1 {
		t.Fatalf("re-apply duplicated the router provider (count %d):\n%s", got, s)
	}
}

func TestSetupGA1ForgeDefaultPathLegacyFallback(t *testing.T) {
	ga1IsolateHome(t)
	m := &ForgeConfigManager{}
	p, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath error: %v", err)
	}
	if !strings.HasSuffix(p, filepath.Join(".forge", ".forge.toml")) {
		t.Fatalf("primary path = %s, want ~/.forge/.forge.toml", p)
	}
	t.Setenv("CODVIAN_ROUTER_FORGE_LEGACY", "1")
	p2, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath error: %v", err)
	}
	if !strings.HasSuffix(p2, filepath.Join(".forge", "config.toml")) {
		t.Fatalf("fallback path = %s, want ~/.forge/config.toml", p2)
	}
}

func TestSetupGA1ForgeLegacyOpenAITableMerge(t *testing.T) {
	t.Setenv("CODVIAN_ROUTER_FORGE_LEGACY", "1")
	existing := []byte("[openai]\nmodel = \"local\"\ntemperature = 0.2\n")
	out, _, err := (&ForgeConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "temperature = 0.2") {
		t.Fatalf("user key did not survive:\n%s", s)
	}
	if !strings.Contains(s, "base_url = \"http://127.0.0.1:20128/v1\"") {
		t.Fatalf("router base_url missing:\n%s", s)
	}
	if !strings.Contains(s, "api_key = \"CODVIAN_ROUTER_API_KEY\"") {
		t.Fatalf("api_key env name missing:\n%s", s)
	}
}

// --- wiring: the rows answer to their aliases through the registry ---

func TestSetupGA1ManagersRegistered(t *testing.T) {
	aliases := []string{"zcode", "forge", "forgecode", "jcode", "codewhale", "deepseek-tui", "droid", "smelt"}
	for _, a := range aliases {
		m, err := getAgentManager(a)
		if err != nil || m == nil {
			t.Fatalf("getAgentManager(%q) = %v, %v; want a manager", a, m, err)
		}
	}
	list := supportedAgentList()
	seen := map[string]bool{}
	for _, a := range list {
		seen[a] = true
	}
	for _, a := range aliases {
		if !seen[a] {
			t.Fatalf("supportedAgentList() missing %q: %v", a, list)
		}
	}
}

// --- end-to-end: dry-run prints without writing, revert restores ---

func TestSetupGA1DryRunDoesNotWrite(t *testing.T) {
	cases := []string{"zcode", "forge", "jcode", "codewhale", "droid", "smelt"}
	for _, agent := range cases {
		dir := t.TempDir()
		target := filepath.Join(dir, "config")
		var out, errOut bytes.Buffer
		code := runSetupIO(options{configPath: target, dryRun: true}, []string{agent}, &out, &errOut)
		if code != 0 {
			t.Fatalf("dry-run setup %s exit = %d, err: %s", agent, code, errOut.String())
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("dry-run for %s wrote %s", agent, target)
		}
		if !strings.Contains(out.String(), "DRY RUN") {
			t.Fatalf("dry-run for %s did not announce itself: %q", agent, out.String())
		}
	}
}

func TestSetupGA1WriteThenRevertRestoresUserConfig(t *testing.T) {
	cases := []string{"zcode", "forge", "jcode", "codewhale", "droid", "smelt"}
	for _, agent := range cases {
		dir := t.TempDir()
		target := filepath.Join(dir, "config")
		user := ga1SeedConfig(agent)
		if err := os.WriteFile(target, []byte(user), 0o600); err != nil {
			t.Fatalf("seed config: %v", err)
		}
		var out, errOut bytes.Buffer
		code := runSetupIO(options{configPath: target}, []string{agent}, &out, &errOut)
		if code != 0 {
			t.Fatalf("setup %s exit = %d, err: %s", agent, code, errOut.String())
		}
		written, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read written config: %v", err)
		}
		if strings.Contains(string(written), "keep_me") == false {
			t.Fatalf("user setting lost for %s:\n%s", agent, written)
		}
		var out2, errOut2 bytes.Buffer
		code = runSetupIO(options{configPath: target, revert: true}, []string{agent}, &out2, &errOut2)
		if code != 0 {
			t.Fatalf("revert %s exit = %d, err: %s", agent, code, errOut2.String())
		}
		restored, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read restored config: %v", err)
		}
		if string(restored) != user {
			t.Fatalf("revert for %s did not restore the original:\n%s", agent, restored)
		}
	}
}

// ga1SeedConfig returns a valid user config for one agent in in that agent native
// format, used to seed the revert test.
func ga1SeedConfig(agent string) string {
	switch agent {
	case "zcode", "droid":
		return "{\"keep_me\": true}\n"
	case "smelt":
		return "-- user settings\n-- keep_me = true\n"
	default:
		return "# user settings\nkeep_me = true\n"
	}
}

// --- Row 3: jcode ---

func TestSetupGA1JcodeFreshWrite(t *testing.T) {
	out, _, err := (&JcodeConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"[providers.codvian-router]",
		"type = \"openai-compatible\"",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"api_key_env = \"CODVIAN_ROUTER_API_KEY\"",
		"default_model = \"auto/coding\"",
		"[[providers.codvian-router.models]]",
		"id = \"auto/coding\"",
		"[provider]",
		"default_provider = \"codvian-router\"",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("fresh jcode config missing %q:\n%s", want, s)
		}
	}
}

func TestSetupGA1JcodeNeverWritesInlineKey(t *testing.T) {
	out, _, err := (&JcodeConfigManager{}).ApplyConfig(nil, "", "", "sk-explicit-123")
	if err != nil {
		t.Fatalf("ApplyConfig error: %v", err)
	}
	if strings.Contains(string(out), "sk-explicit-123") {
		t.Fatalf("jcode config.toml has no inline key slot but the key was written:\n%s", out)
	}
}

func TestSetupGA1JcodeMerge(t *testing.T) {
	existing := []byte(`[provider]
default_provider = "my-api"
default_model = "my-model"

[providers.my-api]
type = "openai-compatible"
base_url = "https://llm.example.com/v1"
api_key_env = "MY_API_KEY"

[[providers.my-api.models]]
id = "my-model"
`)
	out, _, err := (&JcodeConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "default_provider = \"my-api\"") {
		t.Fatalf("user default_provider did not survive:\n%s", s)
	}
	if !strings.Contains(s, "base_url = \"https://llm.example.com/v1\"") ||
		!strings.Contains(s, "api_key_env = \"MY_API_KEY\"") {
		t.Fatalf("user provider block did not survive:\n%s", s)
	}
	if !strings.Contains(s, "[providers.codvian-router]") {
		t.Fatalf("router provider block missing after merge:\n%s", s)
	}
}

func TestSetupGA1JcodeReapplyReplacesOwnBlock(t *testing.T) {
	once, _, err := (&JcodeConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("first ApplyConfig error: %v", err)
	}
	twice, _, err := (&JcodeConfigManager{}).ApplyConfig(once, "", "", "")
	if err != nil {
		t.Fatalf("second ApplyConfig error: %v", err)
	}
	s := string(twice)
	if got := strings.Count(s, "[providers.codvian-router]"); got != 1 {
		t.Fatalf("re-apply duplicated the router provider (count %d):\n%s", got, s)
	}
	if got := strings.Count(s, "[provider]"); got != 1 {
		t.Fatalf("re-apply duplicated the [provider] defaults (count %d):\n%s", got, s)
	}
}

// --- Row 4: codewhale ---

func TestSetupGA1CodewhaleFreshWrite(t *testing.T) {
	out, _, err := (&CodewhaleConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"[openai]",
		"api_key = \"CODVIAN_ROUTER_API_KEY\"",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"model = \"auto/coding\"",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("fresh codewhale config missing %q:\n%s", want, s)
		}
	}
}

func TestSetupGA1CodewhaleMerge(t *testing.T) {
	existing := []byte(`[openai]
api_key = "sk-user-legacy"
base_url = "https://api.deepseek.example"
model = "deepseek-chat"
stream = true

[display]
theme = "dark"
`)
	out, _, err := (&CodewhaleConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "stream = true") {
		t.Fatalf("user key inside [openai] did not survive:\n%s", s)
	}
	if !strings.Contains(s, "[display]\ntheme = \"dark\"") {
		t.Fatalf("user [display] section did not survive:\n%s", s)
	}
	if !strings.Contains(s, "base_url = \"http://127.0.0.1:20128/v1\"") ||
		!strings.Contains(s, "model = \"auto/coding\"") {
		t.Fatalf("router keys missing after merge:\n%s", s)
	}
}

func TestSetupGA1CodewhaleExplicitKeyWritten(t *testing.T) {
	out, _, err := (&CodewhaleConfigManager{}).ApplyConfig(nil, "", "", "sk-explicit-123")
	if err != nil {
		t.Fatalf("ApplyConfig error: %v", err)
	}
	if !strings.Contains(string(out), "api_key = \"sk-explicit-123\"") {
		t.Fatalf("explicit apiKey not written to the inline slot:\n%s", out)
	}
}

// --- Row 5: droid ---

func TestSetupGA1DroidFreshWrite(t *testing.T) {
	out, _, err := (&DroidConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	entries, _ := cfg["customModels"].([]any)
	if len(entries) != 1 {
		t.Fatalf("customModels = %v, want exactly one entry", cfg["customModels"])
	}
	e := entries[0].(map[string]any)
	if e["model"] != "auto/coding" {
		t.Fatalf("entry model = %v, want auto/coding", e["model"])
	}
	if e["baseUrl"] != "http://127.0.0.1:20128/v1" {
		t.Fatalf("entry baseUrl = %v, want the router endpoint", e["baseUrl"])
	}
	if e["apiKey"] != "${CODVIAN_ROUTER_API_KEY}" {
		t.Fatalf("entry apiKey = %v, want the env-var reference", e["apiKey"])
	}
	if e["provider"] != "generic-chat-completion-api" {
		t.Fatalf("entry provider = %v, want generic-chat-completion-api", e["provider"])
	}
	if e["displayName"] != "Codvian Router - auto/coding" {
		t.Fatalf("entry displayName = %v", e["displayName"])
	}
}

func TestSetupGA1DroidMerge(t *testing.T) {
	existing := []byte(`{
  "cloudSessionSync": false,
  "customModels": [
    {
      "model": "glm-5.4",
      "displayName": "GLM [Z.AI Coding Plan] - Openai",
      "baseUrl": "https://api.z.ai/api/coding/paas/v4",
      "apiKey": "user-key",
      "provider": "generic-chat-completion-api"
    }
  ]
}`)
	out, _, err := (&DroidConfigManager{}).ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("merged output is not valid JSON: %v", err)
	}
	if cfg["cloudSessionSync"] != false {
		t.Fatalf("user cloudSessionSync did not survive: %v", cfg["cloudSessionSync"])
	}
	entries, _ := cfg["customModels"].([]any)
	if len(entries) != 2 {
		t.Fatalf("customModels = %v, want 2 entries (user + router)", cfg["customModels"])
	}
	user := entries[0].(map[string]any)
	if user["apiKey"] != "user-key" || user["baseUrl"] != "https://api.z.ai/api/coding/paas/v4" {
		t.Fatalf("user customModels entry did not survive: %v", user)
	}
	ours := entries[1].(map[string]any)
	if ours["provider"] != "generic-chat-completion-api" || ours["baseUrl"] != "http://127.0.0.1:20128/v1" {
		t.Fatalf("router entry wrong: %v", ours)
	}
}

func TestSetupGA1DroidReapplyReplacesOwnEntry(t *testing.T) {
	once, _, err := (&DroidConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("first ApplyConfig error: %v", err)
	}
	twice, _, err := (&DroidConfigManager{}).ApplyConfig(once, "", "", "")
	if err != nil {
		t.Fatalf("second ApplyConfig error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(twice, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	entries, _ := cfg["customModels"].([]any)
	if len(entries) != 1 {
		t.Fatalf("re-apply duplicated the router entry: %v", cfg["customModels"])
	}
}

func TestSetupGA1DroidExplicitKeyWritten(t *testing.T) {
	out, _, err := (&DroidConfigManager{}).ApplyConfig(nil, "", "", "sk-explicit-123")
	if err != nil {
		t.Fatalf("ApplyConfig error: %v", err)
	}
	if !strings.Contains(string(out), "sk-explicit-123") {
		t.Fatalf("explicit apiKey not written:\n%s", out)
	}
}

// --- Row 6: smelt ---

func TestSetupGA1SmeltFreshWrite(t *testing.T) {
	out, _, err := (&SmeltConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(nil) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"smelt.provider.register(\"codvian-router\", {",
		"type = \"openai-compatible\"",
		"api_base = \"http://127.0.0.1:20128/v1\"",
		"api_key_env = \"CODVIAN_ROUTER_API_KEY\"",
		"models = { \"auto/coding\" }",
		"})",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("fresh smelt block missing %q:\n%s", want, s)
		}
	}
}

func TestSetupGA1SmeltMergeUserRegistrationSurvives(t *testing.T) {
	user := "-- my local ollama provider\nsmelt.provider.register(\"my-local\", {\n  type = \"openai-compatible\",\n  api_base = \"http://127.0.0.1:11434/v1\",\n  models = { \"qwen3-coder\" },\n})\n"
	out, _, err := (&SmeltConfigManager{}).ApplyConfig([]byte(user), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(existing) error: %v", err)
	}
	s := string(out)
	if !strings.HasPrefix(s, user) {
		t.Fatalf("user init.lua prefix was modified:\n--- want prefix ---\n%s\n--- got ---\n%s", user, s)
	}
	if !strings.Contains(s, "api_key_env = \"CODVIAN_ROUTER_API_KEY\"") {
		t.Fatalf("router registration block missing after append:\n%s", s)
	}
	if !strings.Contains(s, "smelt.provider.register(\"my-local\"") {
		t.Fatalf("user registration did not survive:\n%s", s)
	}
}

func TestSetupGA1SmeltAppendOnlyOnce(t *testing.T) {
	once, _, err := (&SmeltConfigManager{}).ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("first ApplyConfig error: %v", err)
	}
	twice, _, err := (&SmeltConfigManager{}).ApplyConfig(once, "", "", "")
	if err != nil {
		t.Fatalf("second ApplyConfig error: %v", err)
	}
	if got := strings.Count(string(twice), "smelt.provider.register(\"codvian-router\""); got != 1 {
		t.Fatalf("registration count = %d, want 1:\n%s", got, twice)
	}
	if string(twice) != string(once) {
		t.Fatalf("re-apply changed the file:\n%s", twice)
	}
}
