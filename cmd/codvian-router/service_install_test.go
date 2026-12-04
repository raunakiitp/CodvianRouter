package main

// A10.4 item 2 tests: the service installer writes the native
// service definition (systemd user unit on linux, launchd agent on
// darwin) so the gateway starts on boot, and uninstall removes it and
// refuses when it is not installed. Nothing here touches a real user
// directory: every writer gets an explicit temp directory (the same
// overridable-unit-path pattern the installer exposes through
// CODVIAN_ROUTER_SERVICE_DIR). The written unit/plist is parsed back
// and the fields are asserted — ExecStart / ProgramArguments, working
// directory, user, and that the service starts the tray supervisor.

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testServiceSpec() serviceSpec {
	return serviceSpec{
		Label:      servicePlistLbl,
		Exec:       "/usr/local/bin/codvian-router",
		Args:       []string{"tray", "--config", "/home/u/.config/codvian-router/config.json"},
		WorkDir:    "/home/u/.config/codvian-router",
		User:       "codvian",
		StdoutPath: "/home/u/.config/codvian-router/router.log",
		StderrPath: "/home/u/.config/codvian-router/router.log",
	}
}

// --- systemd unit ---

func extractUnitField(t *testing.T, unit, key string) string {
	t.Helper()
	for _, line := range strings.Split(unit, "\n") {
		if strings.HasPrefix(line, key+"=") {
			return strings.TrimPrefix(line, key+"=")
		}
	}
	t.Fatalf("unit field %q not found in:\n%s", key, unit)
	return ""
}

func TestRenderSystemdUnitRoundTrip(t *testing.T) {
	spec := testServiceSpec()
	unit := renderSystemdUnit(spec)
	if !strings.Contains(unit, "[Unit]") || !strings.Contains(unit, "[Service]") || !strings.Contains(unit, "[Install]") {
		t.Fatalf("unit is missing the systemd sections:\n%s", unit)
	}
	execStart := extractUnitField(t, unit, "ExecStart")
	want := `/usr/local/bin/codvian-router tray --config /home/u/.config/codvian-router/config.json`
	if execStart != want {
		t.Fatalf("ExecStart = %q, want %q (binary + tray supervisor + config)", execStart, want)
	}
	if !strings.Contains(execStart, " tray ") {
		t.Fatalf("ExecStart %q does not start the tray supervisor — the service must run the tray supervisor, not the gateway directly", execStart)
	}
	if got := extractUnitField(t, unit, "WorkingDirectory"); got != spec.WorkDir {
		t.Fatalf("WorkingDirectory = %q, want %q", got, spec.WorkDir)
	}
	if got := extractUnitField(t, unit, "User"); got != spec.User {
		t.Fatalf("User = %q, want %q", got, spec.User)
	}
	if got := extractUnitField(t, unit, "Restart"); got != "on-failure" {
		t.Fatalf("Restart = %q, want on-failure (a crashed gateway must come back)", got)
	}
	if got := extractUnitField(t, unit, "WantedBy"); got != "default.target" {
		t.Fatalf("WantedBy = %q, want default.target (boot start for the user manager)", got)
	}
	if got := extractUnitField(t, unit, "StandardOutput"); got != "append:"+spec.StdoutPath {
		t.Fatalf("StandardOutput = %q, want append:%s (so `logs` sees a service-started gateway)", got, spec.StdoutPath)
	}
	// Empty user (the real installer's user-scope default): no User=
	// line — systemd user units reject it.
	unitNoUser := renderSystemdUnit(serviceSpec{})
	if strings.Contains(unitNoUser, "User=") {
		t.Fatalf("user-scope unit must not carry a User= line:\n%s", unitNoUser)
	}
	// An Exec argument with spaces is quoted so systemd parses it as
	// one argument.
	quoted := renderSystemdUnit(serviceSpec{Exec: "/usr/local/bin/codvian-router", Args: []string{"tray", "--config", "/home/my user/cfg.json"}})
	if !strings.Contains(quoted, `--config "/home/my user/cfg.json"`) {
		t.Fatalf("ExecStart with spaces in the config path is not quoted:\n%s", quoted)
	}
}

func TestWriteSystemdUnitWritesFile(t *testing.T) {
	dir := t.TempDir()
	path, err := writeSystemdUnit(dir, testServiceSpec())
	if err != nil {
		t.Fatalf("writeSystemdUnit: %v", err)
	}
	if path != filepath.Join(dir, serviceUnitName) {
		t.Fatalf("path = %q, want the unit file in the given directory", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(data) != renderSystemdUnit(testServiceSpec()) {
		t.Fatalf("written unit does not match the renderer output:\n%s", string(data))
	}
}

// --- launchd plist ---

// plistKV parses a plist's top-level <dict> back into a map: string
// values directly, arrays as []string. This is the "parses back
// correctly" leg of the brief for the launchd writer.
func plistKV(t *testing.T, data string) map[string]any {
	t.Helper()
	type anyNode struct {
		XMLName  xml.Name
		Content  string    `xml:",chardata"`
		Children []anyNode `xml:",any"`
	}
	var root struct {
		XMLName xml.Name `xml:"plist"`
		Dict    anyNode  `xml:"dict"`
	}
	if err := xml.Unmarshal([]byte(data), &root); err != nil {
		t.Fatalf("plist does not parse as XML: %v\n%s", err, data)
	}
	dict := root.Dict
	out := map[string]any{}
	i := 0
	for i < len(dict.Children) {
		node := dict.Children[i]
		if node.XMLName.Local != "key" {
			i++
			continue
		}
		key := strings.TrimSpace(node.Content)
		if i+1 >= len(dict.Children) {
			t.Fatalf("plist key %q has no value element", key)
		}
		val := dict.Children[i+1]
		switch val.XMLName.Local {
		case "string":
			out[key] = strings.TrimSpace(val.Content)
		case "array":
			var arr []string
			for _, item := range val.Children {
				if item.XMLName.Local == "string" {
					arr = append(arr, strings.TrimSpace(item.Content))
				}
			}
			out[key] = arr
		case "true":
			out[key] = true
		case "false":
			out[key] = false
		default:
			out[key] = "<" + val.XMLName.Local + ">"
		}
		i += 2
	}
	return out
}

func TestRenderLaunchdPlistRoundTrip(t *testing.T) {
	spec := testServiceSpec()
	kv := plistKV(t, renderLaunchdPlist(spec))
	if kv["Label"] != servicePlistLbl {
		t.Fatalf("Label = %v, want %s", kv["Label"], servicePlistLbl)
	}
	args, ok := kv["ProgramArguments"].([]string)
	if !ok {
		t.Fatalf("ProgramArguments = %v (%T), want a string array", kv["ProgramArguments"], kv["ProgramArguments"])
	}
	want := []string{spec.Exec, "tray", "--config", "/home/u/.config/codvian-router/config.json"}
	if len(args) != len(want) {
		t.Fatalf("ProgramArguments = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("ProgramArguments[%d] = %q, want %q", i, args[i], want[i])
		}
	}
	if args[1] != "tray" {
		t.Fatalf("the service must start the tray supervisor, got ProgramArguments = %v", args)
	}
	if kv["WorkingDirectory"] != spec.WorkDir {
		t.Fatalf("WorkingDirectory = %v, want %s", kv["WorkingDirectory"], spec.WorkDir)
	}
	if kv["UserName"] != spec.User {
		t.Fatalf("UserName = %v, want %s", kv["UserName"], spec.User)
	}
	if kv["RunAtLoad"] != true {
		t.Fatalf("RunAtLoad = %v, want true (start at login)", kv["RunAtLoad"])
	}
	if kv["KeepAlive"] != true {
		t.Fatalf("KeepAlive = %v, want true (restart when it dies)", kv["KeepAlive"])
	}
	if kv["StandardOutPath"] != spec.StdoutPath || kv["StandardErrorPath"] != spec.StderrPath {
		t.Fatalf("stdout/stderr paths = %v/%v, want %s", kv["StandardOutPath"], kv["StandardErrorPath"], spec.StdoutPath)
	}
	kvNoUser := plistKV(t, renderLaunchdPlist(serviceSpec{}))
	if _, ok := kvNoUser["UserName"]; ok {
		t.Fatalf("user-scope agent must not carry a UserName key")
	}
}

func TestWriteLaunchdPlistWritesFile(t *testing.T) {
	dir := t.TempDir()
	path, err := writeLaunchdPlist(dir, testServiceSpec())
	if err != nil {
		t.Fatalf("writeLaunchdPlist: %v", err)
	}
	if path != filepath.Join(dir, servicePlistName) {
		t.Fatalf("path = %q, want %s", path, filepath.Join(dir, servicePlistName))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	kv := plistKV(t, string(data))
	if kv["Label"] != servicePlistLbl {
		t.Fatalf("written plist Label = %v", kv["Label"])
	}
}

// --- install / uninstall lifecycle ---

func TestServiceInstallUninstallLifecycle(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		dir := t.TempDir()
		path, err := installServiceOn(goos, dir, testServiceSpec())
		if err != nil {
			t.Fatalf("%s install: %v", goos, err)
		}
		installed, gotPath, err := serviceInstalledOn(goos, dir)
		if err != nil || !installed || gotPath != path {
			t.Fatalf("%s status after install: installed=%v path=%q err=%v, want installed at %s", goos, installed, gotPath, err, path)
		}
		removed, err := uninstallServiceOn(goos, dir)
		if err != nil || removed != path {
			t.Fatalf("%s uninstall: removed=%q err=%v, want %q removed cleanly", goos, removed, err, path)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: unit %s still exists after uninstall (err=%v)", goos, path, err)
		}
		// Uninstall again must refuse: not installed.
		if _, err := uninstallServiceOn(goos, dir); err == nil || !strings.Contains(err.Error(), "not installed") {
			t.Fatalf("%s uninstall when not installed: err = %v, want a clear refusal", goos, err)
		}
	}
}

func TestServiceStatusNotInstalled(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		installed, path, err := serviceInstalledOn(goos, t.TempDir())
		if err != nil || installed {
			t.Fatalf("%s status without install: installed=%v err=%v, want false with no error", goos, installed, err)
		}
		if path == "" {
			t.Fatalf("%s status without install returned an empty path", goos)
		}
	}
}

// TestServiceNotImplementedOnWindows pins the honest platform
// boundary: Windows is NOT implemented and every service operation
// says so instead of pretending.
func TestServiceNotImplementedOnWindows(t *testing.T) {
	dir := t.TempDir()
	_, err := installServiceOn("windows", dir, testServiceSpec())
	if err == nil || !strings.Contains(err.Error(), "not implemented on windows") {
		t.Fatalf("install on windows: err = %v, want an explicit not-implemented error", err)
	}
	if _, err := uninstallServiceOn("windows", dir); err == nil || !strings.Contains(err.Error(), "not implemented on windows") {
		t.Fatalf("uninstall on windows: err = %v, want an explicit not-implemented error", err)
	}
	if _, _, err := serviceInstalledOn("windows", dir); err == nil || !strings.Contains(err.Error(), "not implemented on windows") {
		t.Fatalf("status on windows: err = %v, want an explicit not-implemented error", err)
	}
	if _, err := serviceUnitDir("windows"); err == nil || !strings.Contains(err.Error(), "not implemented on windows") {
		t.Fatalf("serviceUnitDir(windows): err = %v, want an explicit not-implemented error", err)
	}
}

// TestServiceUnitDirOverride: CODVIAN_ROUTER_SERVICE_DIR overrides the
// platform default (the overridable-unit-path pattern).
func TestServiceUnitDirOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODVIAN_ROUTER_SERVICE_DIR", dir)
	got, err := serviceUnitDir(runtime.GOOS)
	if err != nil {
		t.Fatalf("serviceUnitDir with override: %v", err)
	}
	if got != dir {
		t.Fatalf("serviceUnitDir = %q, want the override %q", got, dir)
	}
}

// TestRunServiceVerb goes through the real CLI entry: unknown
// subcommands are refused, install writes into the overridden unit
// dir, status reports installed, and uninstall removes it and then
// refuses. On Windows the whole verb fails honestly with exit 1.
func TestRunServiceVerb(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODVIAN_ROUTER_SERVICE_DIR", dir)
	cfg := t.TempDir() + "/config.json"

	if code := run([]string{"--config", cfg, "service"}); code != 2 {
		t.Fatalf("service with no subcommand: exit = %d, want 2", code)
	}
	if code := run([]string{"--config", cfg, "service", "bogus"}); code != 2 {
		t.Fatalf("service bogus: exit = %d, want 2", code)
	}

	if runtime.GOOS == "windows" {
		if code := run([]string{"--config", cfg, "service", "install"}); code != 1 {
			t.Fatalf("service install on windows: exit = %d, want 1 (honest not-implemented)", code)
		}
		if code := run([]string{"--config", cfg, "service", "status"}); code != 1 {
			t.Fatalf("service status on windows: exit = %d, want 1", code)
		}
		if code := run([]string{"--config", cfg, "service", "uninstall"}); code != 1 {
			t.Fatalf("service uninstall on windows: exit = %d, want 1", code)
		}
		return
	}

	if code := run([]string{"--config", cfg, "service", "install"}); code != 0 {
		t.Fatalf("service install: exit = %d, want 0", code)
	}
	if code := run([]string{"--config", cfg, "service", "status"}); code != 0 {
		t.Fatalf("service status after install: exit = %d, want 0", code)
	}
	if code := run([]string{"--config", cfg, "service", "uninstall"}); code != 0 {
		t.Fatalf("service uninstall: exit = %d, want 0", code)
	}
	if code := run([]string{"--config", cfg, "service", "status"}); code != 1 {
		t.Fatalf("service status after uninstall: exit = %d, want 1 (not installed)", code)
	}
	if code := run([]string{"--config", cfg, "service", "uninstall"}); code != 1 {
		t.Fatalf("service uninstall when not installed: exit = %d, want 1 (refusal)", code)
	}
}
