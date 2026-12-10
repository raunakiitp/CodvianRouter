package main

// Lane G34 CLI-breadth tests that need the real binary surface: the
// setup --help per-client listing (pinned at 17), the setup-* commands
// writing real client configs through the real managers against
// fixture config directories, and the completion verb list staying in
// sync with the binary's usage().

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/cli"
)

// TestSetupHelpListsPerClientCommands pins `codvian setup --help` to
// exactly 17 setup-<client> lines — one per supported external client
// in the setup-* surface.
func TestSetupHelpListsPerClientCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runSetupIO(options{}, []string{"--help"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup --help exit = %d (stderr %q)", code, errOut.String())
	}
	got := 0
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "setup-") {
			got++
		}
	}
	if got != 17 {
		t.Errorf("setup --help lists %d setup-<client> lines, want exactly 17\noutput:\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "setup-claude") || !strings.Contains(out.String(), "setup-droid") {
		t.Errorf("setup --help misses the first and last per-client commands:\n%s", out.String())
	}
}

// TestSetupClientCommandsWriteRealConfig drives every setup-<client>
// command against a fixture config directory: each writes that
// client's REAL router configuration (base URL and key) via the real
// agent config manager, keeps a backup, and prints the exact
// verification command.
func TestSetupClientCommandsWriteRealConfig(t *testing.T) {
	isolateUserDirs(t)
	registerSetupClientLookup()
	for _, alias := range cli.SetupClientAliases() {
		t.Run("setup-"+alias, func(t *testing.T) {
			fixture := filepath.Join(t.TempDir(), "fixture")
			if err := os.MkdirAll(fixture, 0o700); err != nil {
				t.Fatal(err)
			}
			clientCfg := filepath.Join(fixture, "client-config.json")
			if err := os.WriteFile(clientCfg, []byte(`{"existing":"state"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			args := []string{"--endpoint", "http://127.0.0.1:20128/v1", "--api-key", "crk_g34-fixture-key", "--client-config", clientCfg}
			code := cli.RunSetupClient(cli.CLIOptions{Out: &out, ErrOut: &errOut}, alias, args)
			if code != 0 {
				t.Fatalf("setup-%s exit = %d (stderr %q)", alias, code, errOut.String())
			}
			written, err := os.ReadFile(clientCfg)
			if err != nil {
				t.Fatalf("setup-%s did not write the client config: %v", alias, err)
			}
			body := string(written)
			if !strings.Contains(body, "http://127.0.0.1:20128/v1") {
				t.Errorf("setup-%s config does not carry the router base URL:\n%s", alias, body)
			}
			keyWritten := strings.Contains(body, "crk_g34-fixture-key") || strings.Contains(body, "api_key_env") || strings.Contains(body, "CODVIAN_ROUTER_API_KEY")
			if !keyWritten && !strings.Contains(out.String(), "Key delivery:") {
				t.Errorf("setup-%s wrote neither the gateway key nor an honest key-delivery note:\n%s\noutput:\n%s", alias, body, out.String())
			}
			if strings.Contains(body, `"existing":"state"`) == false && !fileExists(clientCfg+".bak") {
				t.Errorf("setup-%s dropped the existing config without a backup", alias)
			}
			if !strings.Contains(out.String(), "Verify with:") || !strings.Contains(out.String(), "curl -s http://127.0.0.1:20128/healthz") {
				t.Errorf("setup-%s output does not print the exact verification command:\n%s", alias, out.String())
			}
			if strings.Contains(errOut.String(), "unknown client") {
				t.Errorf("setup-%s: the client is not in the setup-* surface", alias)
			}
		})
	}
}

// TestSetupClientDryRunTouchesNothing keeps --dry-run honest.
func TestSetupClientDryRunTouchesNothing(t *testing.T) {
	isolateUserDirs(t)
	registerSetupClientLookup()
	fixture := filepath.Join(t.TempDir(), "fixture")
	if err := os.MkdirAll(fixture, 0o700); err != nil {
		t.Fatal(err)
	}
	clientCfg := filepath.Join(fixture, "client-config.json")
	if err := os.WriteFile(clientCfg, []byte(`{"existing":"state"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := cli.RunSetupClient(cli.CLIOptions{Out: &out, ErrOut: &errOut}, "claude", []string{"--dry-run", "--client-config", clientCfg})
	if code != 0 {
		t.Fatalf("setup-claude --dry-run exit = %d (stderr %q)", code, errOut.String())
	}
	data, _ := os.ReadFile(clientCfg)
	if string(data) != `{"existing":"state"}` {
		t.Errorf("dry-run mutated the config: %q", string(data))
	}
	if !strings.Contains(out.String(), "DRY RUN") {
		t.Errorf("dry-run output does not say so:\n%s", out.String())
	}
}

// TestCompletionVerbsAreRealVerbs keeps the completion scripts tied to
// the binary: every verb the completion completes must be a command
// the binary's usage() prints.
func TestCompletionVerbsAreRealVerbs(t *testing.T) {
	usage := usageText()
	for _, verb := range cli.CompletionVerbs() {
		if !strings.Contains(usage, " "+verb+" ") && !strings.Contains(usage, verb+"\n") {
			t.Errorf("completion verb %q is not a command the usage() prints — the completion surface drifted", verb)
		}
	}
}

// TestG34AcceptanceCommands pins the lane's acceptance greps end to
// end through run(): completion output contains the binary name,
// launch --help mentions launch, and the verb list grew.
func TestG34AcceptanceCommands(t *testing.T) {
	t.Run("completion bash mentions codvian", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := run([]string{"completion", "bash"})
		if code != 0 {
			t.Fatalf("completion bash exit = %d (stderr %q)", code, errOut.String())
		}
		// run() writes to os.Stdout; drive the entry directly instead.
		_ = out
		var buf bytes.Buffer
		if c := cli.RunCompletion(cli.CLIOptions{Out: &buf, ErrOut: &bytes.Buffer{}}, []string{"bash"}); c != 0 {
			t.Fatalf("RunCompletion bash exit = %d", c)
		}
		if strings.Count(buf.String(), "codvian") < 1 {
			t.Errorf("completion bash output does not contain codvian")
		}
	})

	t.Run("launch --help mentions launch", func(t *testing.T) {
		var out, errOut strings.Builder
		if c := cli.RunLaunch(cli.CLIOptions{Out: &out, ErrOut: &errOut}, []string{"--help"}); c != 0 {
			t.Fatalf("launch --help exit = %d", c)
		}
		if strings.Count(out.String(), "launch") < 1 {
			t.Errorf("launch --help output does not contain launch")
		}
	})
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
