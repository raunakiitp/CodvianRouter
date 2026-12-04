package main

// Tests for the Group A rows 7-12 setup managers (setup_ga2.go):
// grok-build, crush, openclaude, zed, whycodes and pi. Every manager
// gets a FRESH WRITE test and a MERGE test (a pre-existing user
// setting must survive while the router keys land), plus shared
// table-driven dry-run, revert, default-path and registration tests.
// All writes go through the real setup entry point runSetupIO with
// config paths under t.TempDir(); HOME and the documented dir env
// overrides are pointed at temp dirs so the real user home is never
// touched.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ga2Aliases lists the six row 7-12 aliases in registration order.
var ga2Aliases = []string{"grok-build", "crush", "openclaude", "zed", "whycodes", "pi"}

// ga2IsolateHome points the user home at dir for the duration of the
// test (os.UserHomeDir reads USERPROFILE on Windows, HOME elsewhere).
func ga2IsolateHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func TestSetupGrokBuildFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"grok-build"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"[model.codvian]",
		"model = \"gpt-5\"",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"env_key = \"CODVIAN_ROUTER_API_KEY\"",
		"api_backend = \"responses\"",
		"default = \"codvian\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("grok-build config missing %q, got:\n%s", want, content)
		}
	}
	if strings.Contains(content, "api_key =") {
		t.Errorf("grok-build config must use env_key, not an inline api_key, got:\n%s", content)
	}
	if strings.Contains(content, "context_window") {
		t.Errorf("grok-build config must not invent a context_window value, got:\n%s", content)
	}
}

func TestSetupGrokBuildMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	existing := "[models]\ndefault = \"grok-4.7\"\nweb_search = \"grok-4.7\"\n\n[model.grok-4.7]\nmodel = \"grok-4.7\"\nbase_url = \"https://api.x.ai/v1\"\nenv_key = \"XAI_API_KEY\"\ncontext_window = 500000\n"
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"grok-build"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	// User settings survive.
	for _, want := range []string{
		"web_search = \"grok-4.7\"",
		"[model.grok-4.7]",
		"env_key = \"XAI_API_KEY\"",
		"context_window = 500000",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("grok-build merge lost user setting %q, got:\n%s", want, content)
		}
	}
	// Router keys land, and our slot replaced its own previous block.
	for _, want := range []string{
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"api_backend = \"responses\"",
		"default = \"codvian\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("grok-build merge missing %q, got:\n%s", want, content)
		}
	}
}

func TestSetupGrokBuildDefaultPathHonoursGrokHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GROK_HOME", dir)
	m := &GrokBuildConfigManager{}
	got, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "config.toml"); got != want {
		t.Errorf("DefaultConfigPath with GROK_HOME = %q, want %q", got, want)
	}
	fallback := t.TempDir()
	ga2IsolateHome(t, fallback)
	t.Setenv("GROK_HOME", "")
	got, err = m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(fallback, ".grok", "config.toml"); got != want {
		t.Errorf("DefaultConfigPath without GROK_HOME = %q, want %q", got, want)
	}
}

func TestSetupCrushFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "crush.json")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"crush"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	providers, ok := parsed["providers"].(map[string]any)
	if !ok {
		t.Fatalf("expected providers map, got %v", parsed["providers"])
	}
	codvian, ok := providers["codvian"].(map[string]any)
	if !ok {
		t.Fatalf("expected codvian provider, got %v", providers["codvian"])
	}
	if codvian["type"] != "openai-compat" {
		t.Errorf("crush provider type = %v, want openai-compat", codvian["type"])
	}
	if codvian["base_url"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("crush base_url = %v, want http://127.0.0.1:20128/v1", codvian["base_url"])
	}
	if codvian["api_key"] != "$CODVIAN_ROUTER_API_KEY" {
		t.Errorf("crush api_key = %v, want $CODVIAN_ROUTER_API_KEY (env-var reference, never inline)", codvian["api_key"])
	}
	models, ok := codvian["models"].([]any)
	if !ok || len(models) != 1 {
		t.Fatalf("expected one model entry, got %v", codvian["models"])
	}
	m0, _ := models[0].(map[string]any)
	if m0["id"] != "gpt-5" {
		t.Errorf("crush model id = %v, want gpt-5", m0["id"])
	}
	if _, hasName := m0["name"]; !hasName {
		t.Errorf("crush model entry missing required name field")
	}
}

func TestSetupCrushMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "crush.json")
	existing := map[string]any{
		"options": map[string]any{"disable_provider_auto_update": true},
		"providers": map[string]any{
			"anthropic": map[string]any{
				"type":    "anthropic",
				"api_key": "$ANTHROPIC_API_KEY",
			},
		},
	}
	initialBytes, _ := json.Marshal(existing)
	if err := os.WriteFile(cfgPath, initialBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1", apiKey: "crk_test_key_123"}
	if code := runSetupIO(opts, []string{"crush"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(data, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	// User settings survive.
	opts_, ok := merged["options"].(map[string]any)
	if !ok || opts_["disable_provider_auto_update"] != true {
		t.Errorf("crush merge lost user options block: %v", merged["options"])
	}
	providers := merged["providers"].(map[string]any)
	anthropic, ok := providers["anthropic"].(map[string]any)
	if !ok || anthropic["api_key"] != "$ANTHROPIC_API_KEY" {
		t.Errorf("crush merge lost user anthropic provider: %v", providers["anthropic"])
	}
	// Router slot present with env-var key, explicit key in env map.
	codvian := providers["codvian"].(map[string]any)
	if codvian["api_key"] != "$CODVIAN_ROUTER_API_KEY" {
		t.Errorf("crush merged api_key = %v, want $CODVIAN_ROUTER_API_KEY", codvian["api_key"])
	}
	envMap, ok := merged["env"].(map[string]any)
	if !ok || envMap["CODVIAN_ROUTER_API_KEY"] != "crk_test_key_123" {
		t.Errorf("crush merge missing explicit key in env map: %v", merged["env"])
	}
}

func TestSetupOpenClaudeFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "env.sh")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1", apiKey: "crk_test_key_123"}
	if code := runSetupIO(opts, []string{"openclaude"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading env file: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"export CLAUDE_CODE_USE_OPENAI=1",
		`export OPENAI_API_KEY="crk_test_key_123"`,
		`export OPENAI_BASE_URL="http://127.0.0.1:20128/v1"`,
		`export OPENAI_MODEL="gpt-5"`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("openclaude env file missing %q, got:\n%s", want, content)
		}
	}
	// The exact export lines are printed to the user.
	for _, want := range []string{
		"export CLAUDE_CODE_USE_OPENAI=1",
		"export OPENAI_BASE_URL=\"http://127.0.0.1:20128/v1\"",
		"export OPENAI_MODEL=\"gpt-5\"",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("setup output missing export line %q, got:\n%s", want, out.String())
		}
	}
}

func TestSetupOpenClaudeMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "env.sh")
	existing := "# my settings\nexport WEB_SEARCH_PROVIDER=ddg\nexport OPENAI_MODEL=\"old-model\"\n"
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"openclaude"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	// User settings survive.
	if !strings.Contains(content, "export WEB_SEARCH_PROVIDER=ddg") {
		t.Errorf("openclaude merge lost user setting, got:\n%s", content)
	}
	// Router variables land; OPENAI_MODEL replaced in place (no duplicate).
	for _, want := range []string{
		"export CLAUDE_CODE_USE_OPENAI=1",
		`export OPENAI_MODEL="gpt-5"`,
		`export OPENAI_BASE_URL="http://127.0.0.1:20128/v1"`,
		`export OPENAI_API_KEY="${CODVIAN_ROUTER_API_KEY:-}"`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("openclaude merge missing %q, got:\n%s", want, content)
		}
	}
	if strings.Contains(content, `"old-model"`) || strings.Contains(content, "old-model") {
		t.Errorf("openclaude merge left stale OPENAI_MODEL value, got:\n%s", content)
	}
	if n := strings.Count(content, "export OPENAI_MODEL="); n != 1 {
		t.Errorf("openclaude merge produced %d OPENAI_MODEL lines, want 1:\n%s", n, content)
	}
}

func TestSetupOpenClaudeDefaultPathHonoursConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENCLAUDE_CONFIG_DIR", dir)
	m := &OpenClaudeConfigManager{}
	got, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "env.sh"); got != want {
		t.Errorf("DefaultConfigPath with OPENCLAUDE_CONFIG_DIR = %q, want %q", got, want)
	}
	fallback := t.TempDir()
	ga2IsolateHome(t, fallback)
	t.Setenv("OPENCLAUDE_CONFIG_DIR", "")
	got, err = m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(fallback, ".openclaude", "env.sh"); got != want {
		t.Errorf("DefaultConfigPath without OPENCLAUDE_CONFIG_DIR = %q, want %q", got, want)
	}
}

func TestSetupZedFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.json")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1", apiKey: "crk_test_key_123"}
	if code := runSetupIO(opts, []string{"zed"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading settings: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	lm := parsed["language_models"].(map[string]any)
	oc := lm["openai_compatible"].(map[string]any)
	prov, ok := oc["codvian-router"].(map[string]any)
	if !ok {
		t.Fatalf("expected codvian-router slot, got %v", oc["codvian-router"])
	}
	if prov["api_url"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("zed api_url = %v, want http://127.0.0.1:20128/v1", prov["api_url"])
	}
	models, ok := prov["available_models"].([]any)
	if !ok || len(models) != 1 {
		t.Fatalf("expected one available model, got %v", prov["available_models"])
	}
	m0, _ := models[0].(map[string]any)
	if m0["name"] != "gpt-5" {
		t.Errorf("zed model name = %v, want gpt-5", m0["name"])
	}
	// Zed stores keys in the environment, never in settings.json.
	if strings.Contains(string(data), "crk_test_key_123") || strings.Contains(string(data), "api_key") {
		t.Errorf("zed settings.json must not contain an API key, got:\n%s", string(data))
	}
}

func TestSetupZedMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.json")
	existing := map[string]any{
		"theme": "One Dark",
		"language_models": map[string]any{
			"anthropic": map[string]any{
				"api_url": "https://api.anthropic.com",
			},
		},
	}
	initialBytes, _ := json.Marshal(existing)
	if err := os.WriteFile(cfgPath, initialBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"zed"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(data, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	// User settings survive.
	if merged["theme"] != "One Dark" {
		t.Errorf("zed merge lost user theme: %v", merged["theme"])
	}
	lm := merged["language_models"].(map[string]any)
	anthropic, ok := lm["anthropic"].(map[string]any)
	if !ok || anthropic["api_url"] != "https://api.anthropic.com" {
		t.Errorf("zed merge lost user anthropic block: %v", lm["anthropic"])
	}
	oc := lm["openai_compatible"].(map[string]any)
	prov := oc["codvian-router"].(map[string]any)
	if prov["api_url"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("zed merged api_url = %v, want http://127.0.0.1:20128/v1", prov["api_url"])
	}
	models := prov["available_models"].([]any)
	if len(models) != 1 {
		t.Fatalf("expected one available model, got %v", models)
	}
	m0 := models[0].(map[string]any)
	if m0["name"] != "gpt-5" {
		t.Errorf("zed merged model name = %v, want gpt-5", m0["name"])
	}
}

func TestSetupWhyCodesFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"whycodes"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"[providers.codvian]",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"[default_model]",
		"provider_id = \"codvian\"",
		"model_id = \"gpt-5\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("whycodes config missing %q, got:\n%s", want, content)
		}
	}
	if strings.Contains(content, "api_key") {
		t.Errorf("whycodes config must not write an inline api_key, got:\n%s", content)
	}
}

func TestSetupWhyCodesMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	existing := "[providers.openrouter]\napi_key = \"sk-user-openrouter\"\nbase_url = \"https://openrouter.ai/api/v1\"\n\n[default_model]\nprovider_id = \"openrouter\"\nmodel_id = \"anthropic/claude-sonnet-4.5\"\n"
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"whycodes"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	// User provider and its key survive.
	for _, want := range []string{
		"[providers.openrouter]",
		"api_key = \"sk-user-openrouter\"",
		"base_url = \"https://openrouter.ai/api/v1\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("whycodes merge lost user setting %q, got:\n%s", want, content)
		}
	}
	// Router provider and default land; only one default_model table.
	for _, want := range []string{
		"[providers.codvian]",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"provider_id = \"codvian\"",
		"model_id = \"gpt-5\"",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("whycodes merge missing %q, got:\n%s", want, content)
		}
	}
	if n := strings.Count(content, "[default_model]"); n != 1 {
		t.Errorf("whycodes merge produced %d [default_model] tables, want 1:\n%s", n, content)
	}
	if strings.Contains(content, "sk-user-openrouter\"\n\n[default_model]\nprovider_id = \"openrouter\"") {
		t.Errorf("whycodes merge left a stale duplicate default_model block, got:\n%s", content)
	}
}

func TestSetupWhyCodesDefaultPathHonoursHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WHYCODES_HOME", dir)
	m := &WhyCodesConfigManager{}
	got, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "config.toml"); got != want {
		t.Errorf("DefaultConfigPath with WHYCODES_HOME = %q, want %q", got, want)
	}
	fallback := t.TempDir()
	ga2IsolateHome(t, fallback)
	t.Setenv("WHYCODES_HOME", "")
	got, err = m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(fallback, ".whycodes", "config.toml"); got != want {
		t.Errorf("DefaultConfigPath without WHYCODES_HOME = %q, want %q", got, want)
	}
}

func TestSetupPiFreshWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "models.json")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1", apiKey: "crk_test_key_123"}
	if code := runSetupIO(opts, []string{"pi"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading models.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	providers, ok := parsed["providers"].(map[string]any)
	if !ok {
		t.Fatalf("expected providers map, got %v", parsed["providers"])
	}
	codvian, ok := providers["codvian"].(map[string]any)
	if !ok {
		t.Fatalf("expected codvian provider, got %v", providers["codvian"])
	}
	if codvian["baseUrl"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("pi baseUrl = %v, want http://127.0.0.1:20128/v1", codvian["baseUrl"])
	}
	if codvian["api"] != "openai-completions" {
		t.Errorf("pi api = %v, want openai-completions", codvian["api"])
	}
	if codvian["apiKey"] != "$CODVIAN_ROUTER_API_KEY" {
		t.Errorf("pi apiKey = %v, want $CODVIAN_ROUTER_API_KEY (env-var name, never the key)", codvian["apiKey"])
	}
	models, ok := codvian["models"].([]any)
	if !ok || len(models) != 1 {
		t.Fatalf("expected one model entry, got %v", codvian["models"])
	}
	m0, _ := models[0].(map[string]any)
	if m0["id"] != "gpt-5" {
		t.Errorf("pi model id = %v, want gpt-5", m0["id"])
	}
	if m0["contextWindow"] != float64(128000) || m0["maxTokens"] != float64(16384) {
		t.Errorf("pi model window values = %v/%v, want pi documented defaults 128000/16384", m0["contextWindow"], m0["maxTokens"])
	}
	// The passed key must never land in the file.
	if strings.Contains(string(data), "crk_test_key_123") {
		t.Errorf("pi models.json must not contain the inline API key, got:\n%s", string(data))
	}
}

func TestSetupPiMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "models.json")
	existing := map[string]any{
		"providers": map[string]any{
			"local": map[string]any{
				"baseUrl": "http://localhost:8080/v1",
				"api":     "openai-completions",
				"apiKey":  "sk-local-user",
				"models": []any{
					map[string]any{"id": "qwen-local", "contextWindow": float64(32768), "maxTokens": float64(8192)},
				},
			},
		},
	}
	initialBytes, _ := json.Marshal(existing)
	if err := os.WriteFile(cfgPath, initialBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
	if code := runSetupIO(opts, []string{"pi"}, &out, &errOut); code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(data, &merged); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	providers := merged["providers"].(map[string]any)
	// User provider survives untouched.
	local, ok := providers["local"].(map[string]any)
	if !ok || local["apiKey"] != "sk-local-user" {
		t.Errorf("pi merge lost user local provider: %v", providers["local"])
	}
	localModels := local["models"].([]any)
	if len(localModels) != 1 || localModels[0].(map[string]any)["id"] != "qwen-local" {
		t.Errorf("pi merge lost user model entries: %v", localModels)
	}
	// Router provider present with env-var apiKey.
	codvian := providers["codvian"].(map[string]any)
	if codvian["apiKey"] != "$CODVIAN_ROUTER_API_KEY" || codvian["baseUrl"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("pi merged codvian provider wrong: %v", codvian)
	}
	models := codvian["models"].([]any)
	if len(models) != 1 || models[0].(map[string]any)["id"] != "gpt-5" {
		t.Errorf("pi merged models wrong: %v", models)
	}
}

func TestSetupPiDefaultPathHonoursAgentDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	m := &PiConfigManager{}
	got, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "models.json"); got != want {
		t.Errorf("DefaultConfigPath with PI_CODING_AGENT_DIR = %q, want %q", got, want)
	}
	fallback := t.TempDir()
	ga2IsolateHome(t, fallback)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	got, err = m.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(fallback, ".pi", "agent", "models.json"); got != want {
		t.Errorf("DefaultConfigPath without PI_CODING_AGENT_DIR = %q, want %q", got, want)
	}
}

// --- shared dry-run / revert / registration coverage for all six rows ---
// Dry-run and revert already work through the shared runSetupIO path;
// these tests verify that per manager, through the real entry point.

func TestSetupGA2DryRunAll(t *testing.T) {
	for _, alias := range ga2Aliases {
		t.Run(alias, func(t *testing.T) {
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "cfgfile")
			var out, errOut bytes.Buffer
			opts := options{configPath: cfgPath, dryRun: true, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
			if code := runSetupIO(opts, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
			}
			if !strings.Contains(out.String(), "DRY RUN") {
				t.Errorf("dry-run output missing DRY RUN header, got:\n%s", out.String())
			}
			if !strings.Contains(out.String(), "http://127.0.0.1:20128/v1") {
				t.Errorf("dry-run output missing router endpoint, got:\n%s", out.String())
			}
			if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
				t.Fatalf("dry run must not create the config file on disk")
			}
		})
	}
}

func TestSetupGA2RevertAll(t *testing.T) {
	for _, alias := range ga2Aliases {
		t.Run(alias, func(t *testing.T) {
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "cfgfile")
			// Per-format original content so the JSON managers accept it.
			original := map[string]string{
				"grok-build": "user_setting = \"keep-me\"\n",
				"crush":      "{\"user_setting\": \"keep-me\"}\n",
				"openclaude": "export USER_SETTING=keep-me\n",
				"zed":        "{\"user_setting\": \"keep-me\"}\n",
				"whycodes":   "user_setting = \"keep-me\"\n",
				"pi":         "{\"user_setting\": \"keep-me\"}\n",
			}[alias]
			if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			opts := options{configPath: cfgPath, model: "gpt-5", endpoint: "http://127.0.0.1:20128/v1"}
			if code := runSetupIO(opts, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("setup failed: %s", errOut.String())
			}
			if _, err := os.Stat(cfgPath + ".bak"); err != nil {
				t.Fatalf("setup did not create a backup at %s.bak", cfgPath)
			}
			out.Reset()
			errOut.Reset()
			revertOpts := options{configPath: cfgPath, revert: true}
			if code := runSetupIO(revertOpts, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("revert failed: %s", errOut.String())
			}
			restored, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(restored) != original {
				t.Errorf("revert restored %q, want original %q", string(restored), original)
			}
		})
	}
}

func TestSetupGA2RegisteredAliases(t *testing.T) {
	for _, alias := range ga2Aliases {
		m, err := getAgentManager(alias)
		if err != nil {
			t.Errorf("getAgentManager(%q) failed: %v", alias, err)
			continue
		}
		if m == nil {
			t.Errorf("getAgentManager(%q) returned nil", alias)
			continue
		}
		found := false
		for _, a := range supportedAgentList() {
			if a == alias {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("supportedAgentList() missing registered alias %q", alias)
		}
	}
	// The pi manager must not answer for the omp or prime-agent tools
	// (rows 16/17 are different products with different home dirs): each
	// resolves to its OWN manager, never to the pi-family one.
	if m, err := getAgentManager("omp"); err != nil {
		t.Errorf("getAgentManager(omp) failed: %v", err)
	} else if _, ok := m.(*OmpConfigManager); !ok {
		t.Errorf("getAgentManager(omp) = %T; want *OmpConfigManager (pi must not answer for omp)", m)
	}
	if m, err := getAgentManager("prime-agent"); err != nil {
		t.Errorf("getAgentManager(prime-agent) failed: %v", err)
	} else if _, ok := m.(*PrimeAgentConfigManager); !ok {
		t.Errorf("getAgentManager(prime-agent) = %T; want *PrimeAgentConfigManager", m)
	}
}
