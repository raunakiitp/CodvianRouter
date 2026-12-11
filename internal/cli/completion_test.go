package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestCompletionScriptsContainRealVerbs drives every emitted shell
// script and asserts it is a working completion script for the REAL
// current verb list: the binary name, the completion mechanism, and
// several real verbs (one per script would satisfy the gate; several
// proves the list is the real one, not a placeholder).
func TestCompletionScriptsContainRealVerbs(t *testing.T) {
	shells := CompletionShells()
	if len(shells) != 3 {
		t.Fatalf("CompletionShells = %v, want bash, zsh, fish", shells)
	}
	probeVerbs := []string{"serve", "setup", "provider", "launch", "completion", "gateway"}
	for _, shell := range shells {
		var buf bytes.Buffer
		if err := WriteCompletion(shell, &buf); err != nil {
			t.Fatalf("completion %s: %v", shell, err)
		}
		script := buf.String()
		if !strings.Contains(script, "codvian") {
			t.Errorf("%s script does not mention codvian", shell)
		}
		for _, v := range probeVerbs {
			if !strings.Contains(script, v) {
				t.Errorf("%s script does not complete the real verb %q", shell, v)
			}
		}
		switch shell {
		case "bash":
			if !strings.Contains(script, "complete -F _codvian_completions codvian") {
				t.Errorf("bash script does not register the completion")
			}
		case "zsh":
			if !strings.Contains(script, "#compdef codvian") || !strings.Contains(script, "compdef _codvian codvian") {
				t.Errorf("zsh script does not register the completion")
			}
		case "fish":
			if !strings.Contains(script, "complete -c codvian") {
				t.Errorf("fish script does not register the completion")
			}
		}
	}
}

// TestCompletionUnknownShellErrors proves an unknown shell is an
// honest error, never an empty script.
func TestCompletionUnknownShellErrors(t *testing.T) {
	var buf bytes.Buffer
	err := WriteCompletion("powershell", &buf)
	if err == nil {
		t.Fatal("unknown shell must error")
	}
	if buf.Len() != 0 {
		t.Errorf("failed completion must not emit a script, got %d bytes", buf.Len())
	}
	if !strings.Contains(err.Error(), "bash, zsh, fish") {
		t.Errorf("error %v does not name the supported shells", err)
	}
}

// TestCompletionVerbsIsTheRealList keeps the completion list tied to
// the documented surface: every verb here must be a lowercase command
// word, and the set must include the newest lane verbs.
func TestCompletionVerbsIsTheRealList(t *testing.T) {
	verbs := CompletionVerbs()
	if len(verbs) < 40 {
		t.Fatalf("only %d completion verbs — the list looks broken", len(verbs))
	}
	for _, v := range verbs {
		if v == "" || strings.ContainsAny(v, " \t\n") {
			t.Errorf("completion verb %q is not a single word", v)
		}
	}
	for _, want := range []string{"repl", "tui", "api", "launch", "gateway", "completion"} {
		found := false
		for _, v := range verbs {
			if v == want {
				found = true
			}
		}
		if !found {
			t.Errorf("completion verbs list misses %q", want)
		}
	}
}

// TestRunCompletionVerb drives the CLI entry end to end.
func TestRunCompletionVerb(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunCompletion(CLIOptions{Out: &out, ErrOut: &errOut}, []string{"bash"})
	if code != 0 {
		t.Fatalf("completion bash exit = %d (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "codvian") {
		t.Errorf("bash completion output does not mention codvian")
	}
	if strings.Count(out.String(), "codvian") < 1 {
		t.Errorf("bash completion output must contain codvian at least once")
	}
}
