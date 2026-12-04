package main

// Tests for Lane L5e: Group C rows 21-22 (antigravity, warp) and
// Group D rows 23-25 refusals (cursor-cli, kiro, agent-deck).
//
// Per the lane hard requirements, every manager gets a FRESH WRITE
// test and a MERGE test (a user setting must survive), plus dry-run
// and revert verification through the real runSetupIO entry point.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Row 21: antigravity ---

func TestSetupGCAntigravityFreshWrite(t *testing.T) {
	m := &AntigravityConfigManager{}
	if m.Name() != "Google Antigravity CLI (agy)" {
		t.Fatalf("Name() = %q", m.Name())
	}
	out, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "sk-secret-value")
	if err != nil {
		t.Fatalf("ApplyConfig(fresh) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if cfg["modelProvider"] != "gemini" {
		t.Fatalf("modelProvider = %v, want gemini", cfg["modelProvider"])
	}
	if len(cfg) != 1 {
		t.Fatalf("settings.json must hold only modelProvider (no invented fields, no key inline), got: %s", out)
	}
	if strings.Contains(string(out), "sk-secret-value") {
		t.Fatalf("API key written inline to settings.json: %s", out)
	}
	if got, _ := changes["env.GEMINI_API_KEY"].(string); !strings.Contains(got, "GEMINI_API_KEY") {
		t.Fatalf("changes[env.GEMINI_API_KEY] = %v, want the env-var name", changes["env.GEMINI_API_KEY"])
	}
	if got, _ := changes["env.GOOGLE_GEMINI_BASE_URL"].(string); got != "http://127.0.0.1:20128/v1" {
		t.Fatalf("changes[env.GOOGLE_GEMINI_BASE_URL] = %v", changes["env.GOOGLE_GEMINI_BASE_URL"])
	}
	limit, _ := changes["limitation"].(string)
	if !strings.Contains(limit, "endpoint protocol not served by the router") {
		t.Fatalf("limitation not stated in plain words: %q", limit)
	}
}

func TestSetupGCAntigravityMerge(t *testing.T) {
	m := &AntigravityConfigManager{}
	existing := []byte("{\n  \"editorFontSize\": 14\n}")
	out, changes, err := m.ApplyConfig(existing, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig(merge) error: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("merged output is not JSON: %v\n%s", err, out)
	}
	if cfg["editorFontSize"] != float64(14) {
		t.Fatalf("user setting editorFontSize destroyed: %v", cfg["editorFontSize"])
	}
	if cfg["modelProvider"] != "gemini" {
		t.Fatalf("modelProvider = %v, want gemini", cfg["modelProvider"])
	}
	if got, _ := changes["env.GOOGLE_GEMINI_BASE_URL"].(string); got != "http://127.0.0.1:20128/v1" {
		t.Fatalf("default endpoint not applied: %v", got)
	}
}

func TestSetupGCAntigravityDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.json")
	var out, errOut bytes.Buffer
	opts := options{
		configPath: cfgPath,
		dryRun:     true,
		endpoint:   "http://127.0.0.1:20128/v1",
		model:      "auto/coding",
	}
	code := runSetupIO(opts, []string{"antigravity"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("dry-run exit = %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "modelProvider") {
		t.Fatalf("dry-run output missing proposed config: %s", out.String())
	}
	if !strings.Contains(out.String(), "endpoint protocol not served by the router") {
		t.Fatalf("dry-run output missing the limitation: %s", out.String())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote a file at %s", cfgPath)
	}
}

func TestSetupGCAntigravityRevert(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.json")
	bakPath := cfgPath + ".bak"
	original := "{\n  \"editorFontSize\": 14\n}"
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := options{configPath: cfgPath, endpoint: "http://127.0.0.1:20128/v1"}
	var out, errOut bytes.Buffer
	if code := runSetupIO(opts, []string{"antigravity"}, &out, &errOut); code != 0 {
		t.Fatalf("setup exit = %d: %s", code, errOut.String())
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "modelProvider") || !strings.Contains(string(written), "editorFontSize") {
		t.Fatalf("written config missing merge content: %s", written)
	}
	if code := runSetupIO(options{configPath: cfgPath, revert: true}, []string{"antigravity"}, &out, &errOut); code != 0 {
		t.Fatalf("revert exit = %d: %s", code, errOut.String())
	}
	restored, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(restored), "modelProvider") {
		t.Fatalf("revert left router keys behind: %s", restored)
	}
	bak, err := os.ReadFile(bakPath)
	if err != nil || string(bak) != original {
		t.Fatalf("backup missing or wrong: %v %q", err, bak)
	}
}

// --- Row 22: warp ---

func TestSetupGCWarpFreshWrite(t *testing.T) {
	m := &WarpConfigManager{}
	if m.Name() != "Warp terminal" {
		t.Fatalf("Name() = %q", m.Name())
	}
	out, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "auto/coding", "sk-secret-value")
	if err != nil {
		t.Fatalf("ApplyConfig(fresh) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"[agents.custom_endpoints.codvian-router]",
		"base_url = \"http://127.0.0.1:20128/v1\"",
		"schema = \"openai_chat_completions\"",
		"[[agents.custom_endpoints.codvian-router.models]]",
		"name = \"auto/coding\"",
		"config_key = \"",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("fresh TOML missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "sk-secret-value") {
		t.Fatalf("API key written to settings.toml (belongs in the system keychain): %s", s)
	}
	limit, _ := changes["limitation"].(string)
	if !strings.Contains(limit, "public URL") {
		t.Fatalf("limitation not stated in plain words: %q", limit)
	}
	if key, _ := changes["api_key"].(string); !strings.Contains(key, "keychain") {
		t.Fatalf("api_key change must point at the system keychain: %q", key)
	}
}

func TestSetupGCWarpMerge(t *testing.T) {
	m := &WarpConfigManager{}
	existing := "[appearance]\n" +
		"font_size = 13\n" +
		"\n" +
		"[agents.custom_endpoints.acme]\n" +
		"name = \"Acme\"\n" +
		"base_url = \"https://acme.example/v1\"\n" +
		"schema = \"openai_chat_completions\"\n" +
		"\n" +
		"[[agents.custom_endpoints.acme.models]]\n" +
		"name = \"m1\"\n" +
		"alias = \"Acme m1\"\n" +
		"config_key = \"11111111-1111-4111-8111-111111111111\"\n"
	out, _, err := m.ApplyConfig([]byte(existing), "http://127.0.0.1:20128/v1", "glm-test", "")
	if err != nil {
		t.Fatalf("ApplyConfig(merge) error: %v", err)
	}
	s := string(out)
	for _, want := range []string{"[appearance]", "font_size = 13", "[agents.custom_endpoints.acme]",
		"config_key = \"11111111-1111-4111-8111-111111111111\"",
		"base_url = \"http://127.0.0.1:20128/v1\""} {
		if !strings.Contains(s, want) {
			t.Fatalf("merged TOML missing %q:\n%s", want, s)
		}
	}
	if got := strings.Count(s, "[agents.custom_endpoints.codvian-router]"); got != 1 {
		t.Fatalf("our table appears %d times, want 1:\n%s", got, s)
	}
	if got := strings.Count(s, "[[agents.custom_endpoints.codvian-router.models]]"); got != 1 {
		t.Fatalf("our models table appears %d times, want 1:\n%s", got, s)
	}
	// Re-running must stay idempotent and valid.
	out2, _, err := m.ApplyConfig(out, "http://127.0.0.1:20128/v1", "glm-test", "")
	if err != nil {
		t.Fatalf("ApplyConfig(idempotent) error: %v", err)
	}
	s2 := string(out2)
	if got := strings.Count(s2, "[agents.custom_endpoints.codvian-router]"); got != 1 {
		t.Fatalf("after re-run our table appears %d times, want 1:\n%s", got, s2)
	}
	if !strings.Contains(s2, "font_size = 13") {
		t.Fatalf("re-run destroyed user settings:\n%s", s2)
	}
}

func TestSetupGCWarpDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.toml")
	var out, errOut bytes.Buffer
	opts := options{
		configPath: cfgPath,
		dryRun:     true,
		endpoint:   "http://127.0.0.1:20128/v1",
		model:      "auto/coding",
	}
	code := runSetupIO(opts, []string{"warp"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("dry-run exit = %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "custom_endpoints.codvian-router") {
		t.Fatalf("dry-run output missing proposed config: %s", out.String())
	}
	if !strings.Contains(out.String(), "public URL") {
		t.Fatalf("dry-run output missing the limitation: %s", out.String())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote a file at %s", cfgPath)
	}
}

func TestSetupGCWarpRevert(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.toml")
	bakPath := cfgPath + ".bak"
	original := "[appearance]\nfont_size = 13\n"
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := options{configPath: cfgPath, endpoint: "http://127.0.0.1:20128/v1"}
	var out, errOut bytes.Buffer
	if code := runSetupIO(opts, []string{"warp"}, &out, &errOut); code != 0 {
		t.Fatalf("setup exit = %d: %s", code, errOut.String())
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "custom_endpoints.codvian-router") || !strings.Contains(string(written), "font_size = 13") {
		t.Fatalf("written config missing merge content: %s", written)
	}
	if code := runSetupIO(options{configPath: cfgPath, revert: true}, []string{"warp"}, &out, &errOut); code != 0 {
		t.Fatalf("revert exit = %d: %s", code, errOut.String())
	}
	restored, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(restored), "custom_endpoints.codvian-router") {
		t.Fatalf("revert left router keys behind: %s", restored)
	}
	bak, err := os.ReadFile(bakPath)
	if err != nil || string(bak) != original {
		t.Fatalf("backup missing or wrong: %v %q", err, bak)
	}
}

// --- Group D rows 23-25: refusals ---

func TestSetupGCRefusalsExitNonZeroWithoutWriting(t *testing.T) {
	cases := []struct {
		alias          string
		reasonFragment string
	}{
		{"cursor-cli", "no BYOK, no custom base URL"},
		{"kiro", "no config surface for a third-party endpoint"},
		{"agent-deck", "terminal session manager, not a coding agent"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "never-written.json")
		var out, errOut bytes.Buffer
		code := runSetupIO(options{configPath: cfgPath}, []string{tc.alias}, &out, &errOut)
		if code == 0 {
			t.Fatalf("%s: setup exit = 0, want non-zero refusal", tc.alias)
		}
		if !strings.Contains(errOut.String(), tc.reasonFragment) {
			t.Fatalf("%s: refusal reason not printed (want %q): %q", tc.alias, tc.reasonFragment, errOut.String())
		}
		if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
			t.Fatalf("%s: setup wrote a file at %s despite refusing", tc.alias, cfgPath)
		}
		reason, ok := setupRefusalFor(tc.alias)
		if !ok || !strings.Contains(reason, tc.reasonFragment) {
			t.Fatalf("%s: setupRefusalFor = %q, %v", tc.alias, reason, ok)
		}
	}
}

// --- Registration seam wiring for this file ---

func TestSetupGCRegistrations(t *testing.T) {
	for _, alias := range []string{"antigravity", "agy", "warp", "warp-terminal"} {
		m, ok := lookupExtraAgentManager(alias)
		if !ok || m == nil {
			t.Fatalf("alias %q not registered in the extra-manager registry", alias)
		}
	}
	list := supportedAgentList()
	for _, alias := range []string{"antigravity", "agy", "warp", "warp-terminal"} {
		found := false
		for _, a := range list {
			if a == alias {
				found = true
			}
		}
		if !found {
			t.Fatalf("supportedAgentList() missing %q: %v", alias, list)
		}
	}
	dir := isolateUserDirs(t)
	agPath, err := (&AntigravityConfigManager{}).DefaultConfigPath()
	if err != nil {
		t.Fatalf("antigravity DefaultConfigPath error: %v", err)
	}
	if want := filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json"); agPath != want {
		t.Fatalf("antigravity DefaultConfigPath = %q, want %q", agPath, want)
	}
	warpPath, err := (&WarpConfigManager{}).DefaultConfigPath()
	if err != nil {
		t.Fatalf("warp DefaultConfigPath error: %v", err)
	}
	if want := filepath.Join(dir, ".warp", "settings.toml"); warpPath != want {
		t.Fatalf("warp DefaultConfigPath = %q, want %q", warpPath, want)
	}
	// Two distinct config_keys for two distinct models on the same endpoint.
	if warpConfigKey("http://x/v1", "a") == warpConfigKey("http://x/v1", "b") {
		t.Fatalf("warpConfigKey not unique across models")
	}
	if warpConfigKey("http://x/v1", "a") != warpConfigKey("http://x/v1", "a") {
		t.Fatalf("warpConfigKey not deterministic")
	}
}
