package main

// A10.1 CLI-level tests for the untested leaf commands (lane L4).
//
// Item 1 - keygen: prints a fresh unstored gateway key + note to
// stderr, through the REAL CLI entry (run()). The key differs
// between two runs and nothing is written anywhere: the isolated
// user tree is walked before and after and no file appears.
//
// Item 3 - validate: accepts a valid config (exit 0, names the
// file), refuses an invalid one with a clear error and non-zero
// exit, and refuses a missing config the same way.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// a10CaptureOutput runs f with os.Stdout and os.Stderr redirected to
// pipes and returns both streams' content. runKeygen prints the raw
// key to stdout and its note to stderr, so both must be captured.
func a10CaptureOutput(t *testing.T, f func()) (string, string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	doneOut := make(chan string, 1)
	doneErr := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rOut)
		doneOut <- buf.String()
	}()
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rErr)
		doneErr <- buf.String()
	}()
	f()
	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-doneOut, <-doneErr
}

// a10WalkFiles lists every file under root (relative paths, sorted)
// so a test can prove nothing appeared or vanished.
func a10WalkFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Walk %s: %v", root, err)
	}
	return files
}

// TestRunKeygenFreshUnstoredKey proves: exit 0; a key-shaped line on
// stdout; the note on stderr (stdout alone is raw-key capturable);
// two runs produce different keys; and no file is created anywhere
// in the isolated user tree - the key is unstored.
func TestRunKeygenFreshUnstoredKey(t *testing.T) {
	home := isolateUserDirs(t)
	before := a10WalkFiles(t, home)

	var out, errOut string
	var code int
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"keygen"})
	})
	if code != 0 {
		t.Fatalf("keygen exit = %d, want 0 (stderr %q)", code, errOut)
	}
	if !strings.Contains(errOut, "not stored anywhere") {
		t.Errorf("keygen stderr %q does not carry the not-stored note", errOut)
	}
	key1, rest, _ := strings.Cut(out, "\n")
	if key1 == "" {
		t.Fatalf("keygen stdout %q has no key line", out)
	}
	if !strings.HasPrefix(key1, config.GatewayKeyPrefix) {
		t.Errorf("keygen key %q does not carry the gateway key prefix %q", key1, config.GatewayKeyPrefix)
	}
	if rest != "" {
		t.Errorf("keygen stdout after the key line = %q, want nothing (stdout must be raw-key-only capturable)", rest)
	}

	// A second run produces a different key.
	out2, _ := a10CaptureOutput(t, func() {
		if c := run([]string{"keygen"}); c != 0 {
			t.Errorf("second keygen exit = %d, want 0", c)
		}
	})
	key2, _, _ := strings.Cut(out2, "\n")
	if key2 == "" || key2 == key1 {
		t.Fatalf("two keygen runs produced the same or empty key: %q vs %q", key1, key2)
	}

	// Nothing was written anywhere: no config, no data dir, no file
	// of any kind appeared under the isolated user tree.
	after := a10WalkFiles(t, home)
	if len(after) != len(before) {
		t.Fatalf("keygen created files: before %v, after %v", before, after)
	}
	for i := range after {
		if after[i] != before[i] {
			t.Fatalf("keygen changed the file tree: before %v, after %v", before, after)
		}
	}

	// The key cannot authenticate against a config - none exists, so
	// a saved key would have shown up as a file above. Belt and
	// braces: the config path itself must not exist.
	cfgPath, err := config.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Errorf("keygen left a config at %s (err %v) - the key must be unstored", cfgPath, err)
	}
}

// TestRunValidateAcceptsAndRefuses proves the real CLI entry: a valid
// config exits 0 naming the file; a syntactically broken config is
// refused with a clear error and exit 1; a missing config is refused
// the same way.
func TestRunValidateAcceptsAndRefuses(t *testing.T) {
	isolateUserDirs(t)

	// No config at all: refused before anything is validated.
	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"validate"})
	})
	if code == 0 {
		t.Fatalf("validate with no config exit = 0, want non-zero (stdout %q)", out)
	}
	if !strings.Contains(errOut, "codvian-router") {
		t.Errorf("validate with no config stderr %q is not a CLI error line", errOut)
	}

	// A valid config: init writes one, validate accepts it.
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"validate"})
	})
	if code != 0 {
		t.Fatalf("validate of a fresh config exit = %d, want 0 (stderr %q)", code, errOut)
	}
	path, err := config.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if !strings.Contains(out, path) {
		t.Errorf("validate stdout %q does not name the validated config %s", out, path)
	}
	if !strings.Contains(out, "config OK") {
		t.Errorf("validate stdout %q does not say config OK", out)
	}

	// A syntactically broken config: clear error, non-zero exit.
	isolateUserDirs(t)
	if c := run([]string{"init"}); c != 0 {
		t.Fatalf("init exit = %d, want 0", c)
	}
	brokenPath, err := config.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if err := os.WriteFile(brokenPath, []byte("{ not json at all"), 0o600); err != nil {
		t.Fatalf("WriteFile broken config: %v", err)
	}
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"validate"})
	})
	if code == 0 {
		t.Fatalf("validate of a broken config exit = 0, want non-zero")
	}
	if !strings.Contains(errOut, "invalid config") {
		t.Errorf("validate of a broken config stderr %q does not say invalid config", errOut)
	}
}
