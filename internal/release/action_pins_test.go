package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeGH is a stub for the GitHub CLI, used by the pin-resolution
// tests below. It behaves like the real CLI in the two ways the pin
// script depends on: `gh auth status` succeeds only when a token is
// exported (GH_TOKEN / GITHUB_TOKEN), and `gh api .../commits/<ref>`
// succeeds only for the ref named in FAKE_GH_KNOWN_SHA. Every other
// ref is "not found" — exactly how a fabricated 40-hex pin looks to
// the real API.
const fakeGH = `#!/usr/bin/env bash
case "$1" in
  auth)
    if [ -n "${GH_TOKEN:-}" ] || [ -n "${GITHUB_TOKEN:-}" ]; then exit 0; fi
    exit 1
    ;;
  api)
    ref="${2##*/}"
    if [ "$ref" = "$FAKE_GH_KNOWN_SHA" ]; then
      echo '{"commit":{"message":"known pin"}}'
      exit 0
    fi
    exit 1
    ;;
esac
exit 1
`

// bashFor returns a bash that actually runs on this host. The PATH
// entry is probed rather than trusted: a packaged Git Bash can be
// present but not executable by the test process (a Windows Store
// install, for one), and a script that cannot run must skip loudly
// rather than pass silently.
func bashFor(t *testing.T) string {
	t.Helper()
	candidates := []string{}
	if p, err := exec.LookPath("bash"); err == nil {
		candidates = append(candidates, p)
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\Program Files\Git\bin\bash.exe`,
			`C:\Program Files\Git\usr\bin\bash.exe`,
		)
	}
	for _, c := range candidates {
		if err := exec.Command(c, "-c", "exit 0").Run(); err == nil {
			return c
		}
	}
	t.Skip("no usable bash on this host: the pin script is bash-only")
	return ""
}

// runVerifyActionPins runs the real scripts/verify-action-pins.sh over
// the given workflows directory, with the stub gh first on PATH. withToken
// decides whether the run has a token at all: that is the only thing that
// separates "the pin resolves" from "the pin is skipped".
func runVerifyActionPins(t *testing.T, workflowsDir string, withToken bool) (string, int) {
	t.Helper()
	bash := bashFor(t)
	binDir := t.TempDir()
	gh := filepath.Join(binDir, "gh")
	if err := os.WriteFile(gh, []byte(fakeGH), 0o755); err != nil {
		t.Fatalf("write stub gh: %v", err)
	}
	known := strings.Repeat("a", 40)
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GH_TOKEN=") || strings.HasPrefix(kv, "GITHUB_TOKEN=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_GH_KNOWN_SHA="+known,
	)
	if withToken {
		env = append(env, "GH_TOKEN=stub-token")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	script := filepath.Join(root, "scripts", "verify-action-pins.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("stat %s: %v", script, err)
	}
	cmd := exec.Command(bash, filepath.ToSlash(script), filepath.ToSlash(workflowsDir))
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running %s: %v", script, err)
		}
		code = exitErr.ExitCode()
	}
	return string(out), code
}

// writePinWorkflow writes a workflows directory holding one `uses:`
// entry pinned to the given 40-hex ref.
func writePinWorkflow(t *testing.T, ref string) string {
	t.Helper()
	dir := t.TempDir()
	yml := "jobs:\n  fixture:\n    steps:\n      - uses: example-org/example-action@" + ref + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pins.yml"), []byte(yml), 0o644); err != nil {
		t.Fatalf("write fixture workflow: %v", err)
	}
	return dir
}

// TestVerifyActionPinsResolvesPinsWithGHToken proves the pin script
// really resolves a pin when a token is present: a ref the API knows
// passes, and a ref the API does not know FAILS the sweep. Without
// the token the same unknown ref is skipped (the next test), so this
// test is what shows the resolution path is exercised at all.
func TestVerifyActionPinsResolvesPinsWithGHToken(t *testing.T) {
	known := strings.Repeat("a", 40)
	unknown := strings.Repeat("b", 40)

	out, code := runVerifyActionPins(t, writePinWorkflow(t, known), true)
	if code != 0 {
		t.Fatalf("a resolvable pin must pass the sweep, exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "OK") {
		t.Errorf("output must report the pin as resolved:\n%s", out)
	}

	out, code = runVerifyActionPins(t, writePinWorkflow(t, unknown), true)
	if code == 0 {
		t.Fatalf("an unresolvable pin must fail the sweep when a token is present:\n%s", out)
	}
	if !strings.Contains(out, "FAIL: commit not found via GitHub API") {
		t.Errorf("output must name the unresolvable pin:\n%s", out)
	}
}

// TestVerifyActionPinsSkipsResolutionWithoutGHToken pins the other
// half of the script's contract: with no token exported there is no
// authenticated API call, so the script SKIPS the resolution and the
// sweep passes on a ref that does not exist. The nightly sweep
// therefore has to export GH_TOKEN for its "every pin resolves"
// claim to mean anything — and this test keeps that dependency
// visible instead of leaving it to a comment.
func TestVerifyActionPinsSkipsResolutionWithoutGHToken(t *testing.T) {
	unknown := strings.Repeat("b", 40)
	out, code := runVerifyActionPins(t, writePinWorkflow(t, unknown), false)
	if code != 0 {
		t.Fatalf("without a token the pin check is skipped, so the sweep must pass, exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "SKIP") {
		t.Errorf("output must say the API check was skipped:\n%s", out)
	}
	if strings.Contains(out, "OK (") {
		t.Errorf("no pin may be reported as resolved without a token:\n%s", out)
	}
}

// TestVerifyActionPinsRejectsUnpinnedRef proves the format check is
// independent of the API check: a tag or a short ref is refused on its
// face, with or without a token.
func TestVerifyActionPinsRejectsUnpinnedRef(t *testing.T) {
	for _, withToken := range []bool{true, false} {
		out, code := runVerifyActionPins(t, writePinWorkflow(t, "v1.2.3"), withToken)
		if code == 0 {
			t.Fatalf("withToken=%v: an unpinned ref must fail the sweep:\n%s", withToken, out)
		}
		if !strings.Contains(out, "no valid SHA ref") {
			t.Errorf("withToken=%v: output must name the bad ref:\n%s", withToken, out)
		}
	}
}
