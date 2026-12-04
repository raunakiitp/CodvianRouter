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
