package main

// Tests for the Group B rows (setup_gb.go): copilot env-var persistence,
// letta provider registration on a running server, and the 5dive fleet
// auth-profile shell-out. No test touches a real letta server, a real
// fleet, or the real user home: letta uses httptest, 5dive uses the
// look-path/runner seams, and every runSetupIO pass sets --config-path.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setGBIsolatedHome points UserHomeDir at a temp dir for the duration of
// one test (Windows reads USERPROFILE, Unix reads HOME).
func setGBIsolatedHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HOME", dir)
	return dir
}

// ---------------------------------------------------------------------------
// Row 18 — copilot
// ---------------------------------------------------------------------------

func TestSetupCopilotFreshWriteExportLines(t *testing.T) {
	m := &CopilotConfigManager{}
	out, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "auto/coding", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	want := []string{
		`export COPILOT_PROVIDER_BASE_URL="http://127.0.0.1:20128/v1"`,
		`export COPILOT_MODEL="auto/coding"`,
		`export COPILOT_PROVIDER_TYPE="openai"`,
		`export COPILOT_PROVIDER_API_KEY="${CODVIAN_ROUTER_API_KEY}"`,
	}
	for _, line := range want {
		if !strings.Contains(s, line) {
			t.Errorf("fresh write missing %q in:\n%s", line, s)
		}
	}
	if strings.Contains(s, "crk_") {
		t.Errorf("fresh write must not inline a key: %s", s)
	}
	printed, ok := changes["export_lines"].(string)
	if !ok || !strings.Contains(printed, want[0]) || !strings.Contains(printed, want[3]) {
		t.Errorf("changes map must carry the exact export lines for printing, got %v", changes["export_lines"])
	}
}

func TestSetupCopilotExplicitKeyInlined(t *testing.T) {
	m := &CopilotConfigManager{}
	out, _, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "crk_test_key_123")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if !strings.Contains(string(out), `export COPILOT_PROVIDER_API_KEY="crk_test_key_123"`) {
		t.Errorf("explicit key must be exported inline (the tool reads env vars only):\n%s", out)
	}
}

func TestSetupCopilotMergeKeepsUserSettings(t *testing.T) {
	m := &CopilotConfigManager{}
	existing := "# my own alias\nalias ll='ls -al'\nexport EDITOR=vim\nexport COPILOT_MODEL=\"old-model\"\nexport COPILOT_PROVIDER_BASE_URL=\"http://stale:1/v1\"\n"
	out, _, err := m.ApplyConfig([]byte(existing), "http://127.0.0.1:20128/v1", "auto/coding", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	for _, keep := range []string{"alias ll='ls -al'", "export EDITOR=vim"} {
		if !strings.Contains(s, keep) {
			t.Errorf("user setting %q did not survive the merge:\n%s", keep, s)
		}
	}
	if strings.Contains(s, "old-model") || strings.Contains(s, "http://stale:1/v1") {
		t.Errorf("stale managed values must be replaced:\n%s", s)
	}
	if strings.Count(s, "export COPILOT_MODEL=") != 1 {
		t.Errorf("exactly one managed COPILOT_MODEL export expected:\n%s", s)
	}
}

func TestSetupCopilotDryRunPrintsButWritesNothing(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "copilot-env.sh")
	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, dryRun: true, model: "auto/coding", endpoint: "http://127.0.0.1:20128/v1"}
	code := runSetupIO(opts, []string{"copilot"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("dry-run exit = %d: %s", code, errOut.String())
	}
	o := out.String()
	if !strings.Contains(o, "DRY RUN") {
		t.Errorf("dry-run output must be marked as such: %s", o)
	}
	if !strings.Contains(o, `export COPILOT_PROVIDER_BASE_URL="http://127.0.0.1:20128/v1"`) {
		t.Errorf("dry-run must print the exact export lines: %s", o)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("dry run must not write the export file")
	}
}

func TestSetupCopilotWriteRevertRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "copilot-env.sh")
	userContent := "# user settings\nexport EDITOR=vim\n"
	if err := os.WriteFile(cfgPath, []byte(userContent), 0o600); err != nil {
		t.Fatalf("seed user file: %v", err)
	}

	var out, errOut bytes.Buffer
	opts := options{configPath: cfgPath, model: "auto/coding", endpoint: "http://127.0.0.1:20128/v1"}
	code := runSetupIO(opts, []string{"copilot"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup exit = %d: %s", code, errOut.String())
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	ws := string(written)
	if !strings.Contains(ws, `export COPILOT_PROVIDER_TYPE="openai"`) {
		t.Errorf("written file missing managed exports:\n%s", ws)
	}
	if !strings.Contains(ws, "export EDITOR=vim") {
		t.Errorf("user setting lost on write:\n%s", ws)
	}
	if !strings.Contains(out.String(), "export COPILOT_MODEL=") {
		t.Errorf("setup output must print the exact export lines: %s", out.String())
	}

	// Revert restores the pre-setup bytes.
	var rOut, rErr bytes.Buffer
	code = runSetupIO(options{configPath: cfgPath, revert: true}, []string{"copilot"}, &rOut, &rErr)
	if code != 0 {
		t.Fatalf("revert exit = %d: %s", code, rErr.String())
	}
	back, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read reverted file: %v", err)
	}
	if string(back) != userContent {
		t.Errorf("revert did not restore user content, got:\n%s", back)
	}
}

func TestSetupCopilotDefaultPathUnderHome(t *testing.T) {
	home := setGBIsolatedHome(t)
	m := &CopilotConfigManager{}
	p, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if !strings.HasPrefix(p, home) || !strings.HasSuffix(p, "copilot-env.sh") {
		t.Errorf("unexpected default path %q (home %q)", p, home)
	}
}

// ---------------------------------------------------------------------------
// Row 19 — letta
// ---------------------------------------------------------------------------

// newLettaTestServer captures the provider POST and replies with status.
func newLettaTestServer(t *testing.T, status int) (*httptest.Server, *[]byte) {
	t.Helper()
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/providers" || r.Method != http.MethodPost {
			t.Errorf("unexpected letta call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		gotBody = body
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"id":"provider-1"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &gotBody
}

func TestSetupLettaRegistersProviderOnRunningServer(t *testing.T) {
	srv, gotBody := newLettaTestServer(t, http.StatusOK)
	t.Setenv("CODVIAN_LETTA_SERVER_URL", srv.URL)
	dir := t.TempDir()

	var out, errOut bytes.Buffer
	opts := options{configPath: filepath.Join(dir, "letta-providers.json"), model: "auto/coding", endpoint: "http://127.0.0.1:20128/v1"}
	code := runSetupIO(opts, []string{"letta"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup exit = %d: %s", code, errOut.String())
	}

	var posted map[string]string
	if err := json.Unmarshal(*gotBody, &posted); err != nil {
		t.Fatalf("POST body not JSON: %v (%s)", err, *gotBody)
	}
	if posted["name"] != "codvian-router" || posted["provider_type"] != "openai" {
		t.Errorf("wrong provider identity in POST: %v", posted)
	}
	if posted["base_url"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("base_url must point at the router /v1, got %q", posted["base_url"])
	}

	record, err := os.ReadFile(opts.configPath)
	if err != nil {
		t.Fatalf("record file not written: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(record, &rec); err != nil {
		t.Fatalf("record not JSON: %v", err)
	}
	if rec["model_handle"] != "codvian-router/auto/coding" {
		t.Errorf("record must carry the model handle, got %v", rec["model_handle"])
	}
	if !strings.Contains(out.String(), "codvian-router/auto/coding") {
		t.Errorf("setup output must tell the user the model handle: %s", out.String())
	}
}

func TestSetupLettaKeyFallsBackToRouterEnvVar(t *testing.T) {
	srv, gotBody := newLettaTestServer(t, http.StatusOK)
	t.Setenv("CODVIAN_LETTA_SERVER_URL", srv.URL)
	t.Setenv("CODVIAN_ROUTER_API_KEY", "crk_env_key_456")
	m := &LettaConfigManager{}
	_, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var posted map[string]string
	if err := json.Unmarshal(*gotBody, &posted); err != nil {
		t.Fatalf("POST body not JSON: %v", err)
	}
	if posted["api_key"] != "crk_env_key_456" {
		t.Errorf("router env key must be used as the provider key, got %q", posted["api_key"])
	}
	if changes["api_key"] != "from CODVIAN_ROUTER_API_KEY" {
		t.Errorf("changes must attribute the key source, got %v", changes["api_key"])
	}
}

func TestSetupLettaAlreadyRegisteredIsNotAnError(t *testing.T) {
	srv, _ := newLettaTestServer(t, http.StatusConflict)
	t.Setenv("CODVIAN_LETTA_SERVER_URL", srv.URL)
	m := &LettaConfigManager{}
	_, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "")
	if err != nil {
		t.Fatalf("409 (already registered) must not fail setup: %v", err)
	}
	if registered, _ := changes["registered"].(string); !strings.Contains(registered, "already-registered") {
		t.Errorf("changes must record the already-registered state, got %v", changes["registered"])
	}
}

func TestSetupLettaServerDownPrintsStartCommand(t *testing.T) {
	// Port 1 on loopback: nothing answers, honestly.
	t.Setenv("CODVIAN_LETTA_SERVER_URL", "http://127.0.0.1:1")
	m := &LettaConfigManager{}
	_, _, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "")
	if err == nil {
		t.Fatalf("expected an error when no server answers")
	}
	if !strings.Contains(err.Error(), "letta server") {
		t.Errorf("error must name the exact start command, got: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runSetupIO(options{configPath: filepath.Join(t.TempDir(), "r.json")}, []string{"letta"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("setup must exit non-zero when no letta server answers")
	}
	if !strings.Contains(errOut.String(), "letta server") {
		t.Errorf("stderr must print the exact command to run, got: %s", errOut.String())
	}
}

func TestSetupLettaRecordMergeKeepsUserKeys(t *testing.T) {
	srv, _ := newLettaTestServer(t, http.StatusOK)
	t.Setenv("CODVIAN_LETTA_SERVER_URL", srv.URL)
	m := &LettaConfigManager{}
	existing := []byte(`{"note":"user note","previous_server":"http://old:8283"}`)
	out, _, err := m.ApplyConfig(existing, "http://127.0.0.1:20128/v1", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(out, &rec); err != nil {
		t.Fatalf("record not JSON: %v", err)
	}
	if rec["note"] != "user note" || rec["previous_server"] != "http://old:8283" {
		t.Errorf("existing record keys must survive the merge, got %v", rec)
	}
	if rec["base_url"] != "http://127.0.0.1:20128/v1" {
		t.Errorf("record must be updated with the new base_url, got %v", rec["base_url"])
	}
}

