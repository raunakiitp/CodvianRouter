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
	"sync/atomic"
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

// ---------------------------------------------------------------------------
// Row 20 — 5dive
// ---------------------------------------------------------------------------

type fiveDiveFake struct {
	argv     []string
	stdin    []byte
	exitCode int
	output   string
	execErr  error
	lookErr  error
}

func setFiveDiveFake(t *testing.T, fake *fiveDiveFake) {
	t.Helper()
	origLook, origRun := fiveDiveLookPath, fiveDiveRunner
	fiveDiveLookPath = func(name string) (string, error) {
		if fake.lookErr != nil {
			return "", fake.lookErr
		}
		return "C:/fake-bin/" + name, nil
	}
	fiveDiveRunner = func(argv []string, stdin []byte) (int, string, error) {
		fake.argv = argv
		fake.stdin = append([]byte(nil), stdin...)
		return fake.exitCode, fake.output, fake.execErr
	}
	t.Cleanup(func() { fiveDiveLookPath, fiveDiveRunner = origLook, origRun })
}

func TestSetupFiveDiveShellsOutWithSudoAndStdinKey(t *testing.T) {
	fake := &fiveDiveFake{exitCode: 0, output: `{"ok": true, "data": {"profile": "codvian-router"}}`}
	setFiveDiveFake(t, fake)
	dir := t.TempDir()

	var out, errOut bytes.Buffer
	opts := options{
		configPath: filepath.Join(dir, "5dive-auth-profile.json"),
		model:      "auto/coding",
		endpoint:   "http://127.0.0.1:20128/v1",
		apiKey:     "crk_fleet_key_789",
	}
	code := runSetupIO(opts, []string{"5dive"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup exit = %d: %s", code, errOut.String())
	}

	if len(fake.argv) < 8 {
		t.Fatalf("unexpected argv: %v", fake.argv)
	}
	if !strings.HasSuffix(fake.argv[0], "sudo") || fake.argv[1] != "-n" {
		t.Errorf("fleet write must go through non-interactive sudo, got %v", fake.argv[:2])
	}
	wantTail := []string{"agent", "auth", "set", "claude", fiveDiveAPIKeyFlag + fiveDiveFlagJoin + fiveDiveStdinDash, "--auth-profile=codvian-router"}
	for i, want := range wantTail {
		if fake.argv[3+i] != want {
			t.Errorf("argv[%d] = %q, want %q (full: %v)", 3+i, fake.argv[3+i], want, fake.argv)
		}
	}
	if !strings.Contains(strings.Join(fake.argv, " "), "--base-url=http://127.0.0.1:20128/v1") {
		t.Errorf("base URL must be passed to the binary: %v", fake.argv)
	}
	if string(fake.stdin) != "crk_fleet_key_789\n" {
		t.Errorf("the key must ride stdin, got %q", fake.stdin)
	}

	record, err := os.ReadFile(opts.configPath)
	if err != nil {
		t.Fatalf("record file not written: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(record, &rec); err != nil {
		t.Fatalf("record not JSON: %v", err)
	}
	if rec["auth_profile"] != "codvian-router" {
		t.Errorf("profile name must be recorded, got %v", rec["auth_profile"])
	}
	if rec["auth_profile_path"] != "/var/lib/5dive/auth-profiles/codvian-router/combined.env" {
		t.Errorf("record must carry the fleet path, got %v", rec["auth_profile_path"])
	}
	if strings.Contains(string(record), "crk_fleet_key_789") {
		t.Errorf("the key must never be copied into the record file:\n%s", record)
	}
}

func TestSetupFiveDiveBinaryAbsentFailsHonestly(t *testing.T) {
	fake := &fiveDiveFake{lookErr: errFiveDiveNotFound{}}
	setFiveDiveFake(t, fake)

	m := &FiveDiveConfigManager{}
	_, _, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "k")
	if err == nil {
		t.Fatalf("absent binary must fail honestly")
	}
	if !strings.Contains(err.Error(), "5dive binary not found in PATH") {
		t.Errorf("error must say the binary is missing, got: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runSetupIO(options{configPath: filepath.Join(t.TempDir(), "r.json"), apiKey: "k"}, []string{"5dive"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("setup must exit non-zero when the fleet binary is absent")
	}
	if !strings.Contains(errOut.String(), "not found in PATH") {
		t.Errorf("stderr must carry the honest reason, got: %s", errOut.String())
	}
}

type errFiveDiveNotFound struct{}

func (errFiveDiveNotFound) Error() string {
	return "exec: \"5dive\": executable file not found in $PATH"
}

func TestSetupFiveDiveRootUnavailableFailsHonestly(t *testing.T) {
	fake := &fiveDiveFake{
		exitCode: 1,
		execErr:  &fakeExitError{code: 1, msg: "exit status 1"},
		output:   "sudo: a password is required",
	}
	setFiveDiveFake(t, fake)

	m := &FiveDiveConfigManager{}
	_, _, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "k")
	if err == nil {
		t.Fatalf("root unavailable must fail honestly")
	}
	if !strings.Contains(err.Error(), "sudo: a password is required") {
		t.Errorf("the binary/sudo output must be surfaced, got: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runSetupIO(options{configPath: filepath.Join(t.TempDir(), "r.json"), apiKey: "k"}, []string{"5dive"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("setup must exit non-zero when root is unavailable")
	}
	if !strings.Contains(errOut.String(), "failed (exit 1)") {
		t.Errorf("stderr must record the honest failure, got: %s", errOut.String())
	}
}

type fakeExitError struct {
	code int
	msg  string
}

func (e *fakeExitError) Error() string { return e.msg }
func (e *fakeExitError) ExitCode() int { return e.code }

func TestSetupFiveDiveRejectsPlaintextOffBoxEndpoint(t *testing.T) {
	fake := &fiveDiveFake{}
	setFiveDiveFake(t, fake)
	m := &FiveDiveConfigManager{}
	_, _, err := m.ApplyConfig(nil, "http://10.1.2.3:20128/v1", "", "k")
	if err == nil {
		t.Fatalf("plaintext off-box endpoint must be refused up front")
	}
	if !strings.Contains(err.Error(), "plaintext off-box") {
		t.Errorf("error must name the 5dive transport rule, got: %v", err)
	}
	if fake.argv != nil {
		t.Errorf("the binary must not run for a refused endpoint, argv was %v", fake.argv)
	}
}

func TestSetupFiveDiveNoKeyFailsHonestly(t *testing.T) {
	fake := &fiveDiveFake{}
	setFiveDiveFake(t, fake)
	t.Setenv("CODVIAN_ROUTER_API_KEY", "")
	m := &FiveDiveConfigManager{}
	_, _, err := m.ApplyConfig(nil, "http://127.0.0.1:20128/v1", "", "")
	if err == nil {
		t.Fatalf("missing key must fail honestly")
	}
	if !strings.Contains(err.Error(), "no API key available") {
		t.Errorf("error must explain the key requirement, got: %v", err)
	}
	if fake.argv != nil {
		t.Errorf("the binary must not run without a key, argv was %v", fake.argv)
	}
}

func TestSetupFiveDiveRecordMergeKeepsUserKeys(t *testing.T) {
	fake := &fiveDiveFake{exitCode: 0, output: ""}
	setFiveDiveFake(t, fake)
	m := &FiveDiveConfigManager{}
	existing := []byte(`{"note":"from the last fleet run","host":"fleet-01"}`)
	out, _, err := m.ApplyConfig(existing, "http://127.0.0.1:20128/v1", "", "k")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(out, &rec); err != nil {
		t.Fatalf("record not JSON: %v", err)
	}
	if rec["note"] != "from the last fleet run" || rec["host"] != "fleet-01" {
		t.Errorf("existing record keys must survive the merge, got %v", rec)
	}
	if rec["auth_profile"] != "codvian-router" {
		t.Errorf("record must be updated with the profile, got %v", rec["auth_profile"])
	}
}

// ---------------------------------------------------------------------------
// Registry wiring
// ---------------------------------------------------------------------------

func TestSetupGBAliasesRegistered(t *testing.T) {
	for _, alias := range []string{"copilot", "github-copilot", "copilot-cli", "letta", "5dive", "fivedive"} {
		m, ok := lookupExtraAgentManager(alias)
		if !ok {
			t.Errorf("alias %q not registered in the setup registry", alias)
			continue
		}
		switch alias {
		case "copilot", "github-copilot", "copilot-cli":
			if _, ok := m.(*CopilotConfigManager); !ok {
				t.Errorf("alias %q resolved to %T, want *CopilotConfigManager", alias, m)
			}
		case "letta":
			if _, ok := m.(*LettaConfigManager); !ok {
				t.Errorf("alias letta resolved to %T, want *LettaConfigManager", m)
			}
		case "5dive", "fivedive":
			if _, ok := m.(*FiveDiveConfigManager); !ok {
				t.Errorf("alias %q resolved to %T, want *FiveDiveConfigManager", alias, m)
			}
		}
	}
	list := supportedAgentList()
	for _, alias := range []string{"copilot", "letta", "5dive"} {
		found := false
		for _, a := range list {
			if a == alias {
				found = true
			}
		}
		if !found {
			t.Errorf("supportedAgentList() missing %q: %v", alias, list)
		}
	}
}

// TestSetupGBDryRunHasNoLiveSideEffects proves --dry-run never performs the
// live operation for the Group B mechanisms: no HTTP request reaches the
// Letta server and the 5dive binary is never executed.
func TestSetupGBDryRunHasNoLiveSideEffects(t *testing.T) {
	var hit int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hit, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	t.Setenv("CODVIAN_LETTA_SERVER_URL", srv.URL)
	dir := t.TempDir()

	var out, errOut bytes.Buffer
	lettaOpts := options{configPath: filepath.Join(dir, "letta-providers.json"), model: "auto/coding", endpoint: "http://127.0.0.1:20128/v1", dryRun: true}
	if code := runSetupIO(lettaOpts, []string{"letta"}, &out, &errOut); code != 0 {
		t.Fatalf("letta dry-run exit = %d: %s", code, errOut.String())
	}
	if n := atomic.LoadInt32(&hit); n != 0 {
		t.Fatalf("letta dry-run sent %d request(s) to the server; want 0", n)
	}
	if _, err := os.Stat(lettaOpts.configPath); !os.IsNotExist(err) {
		t.Fatalf("letta dry-run wrote the record file; want none")
	}

	fake := &fiveDiveFake{exitCode: 0, output: `{"ok":true}`}
	setFiveDiveFake(t, fake)
	fiveOpts := options{configPath: filepath.Join(dir, "5dive-auth-profile.json"), model: "auto/coding", endpoint: "http://127.0.0.1:20128/v1", dryRun: true}
	out.Reset()
	errOut.Reset()
	if code := runSetupIO(fiveOpts, []string{"5dive"}, &out, &errOut); code != 0 {
		t.Fatalf("5dive dry-run exit = %d: %s", code, errOut.String())
	}
	if fake.argv != nil {
		t.Fatalf("5dive dry-run executed the binary: argv=%v", fake.argv)
	}
	if _, err := os.Stat(fiveOpts.configPath); !os.IsNotExist(err) {
		t.Fatalf("5dive dry-run wrote the record file; want none")
	}
}
