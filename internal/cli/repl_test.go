package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestReplRunsTheSameCommandsAsTheCLI proves the repl dispatches each
// line through the same entry the CLI uses, honours exit/quit and EOF,
// and reports the exit code of the last dispatched command.
func TestReplRunsTheSameCommandsAsTheCLI(t *testing.T) {
	var dispatched [][]string
	codes := map[string]int{"provider list": 0, "status": 3}
	dispatch := func(args []string) int {
		dispatched = append(dispatched, args)
		return codes[strings.Join(args, " ")]
	}
	in := strings.NewReader("provider list\n\n  status  \nhelp\nquit\nstatus\n")
	var out, errOut bytes.Buffer
	code := RunRepl(ReplOptions{Dispatch: dispatch, In: in, Out: &out, ErrOut: &errOut})
	if code != 3 {
		t.Fatalf("repl exit = %d, want the last dispatched command's 3", code)
	}
	if len(dispatched) != 2 {
		t.Fatalf("dispatched %d commands, want 2 (help must not dispatch, quit must not dispatch): %v", len(dispatched), dispatched)
	}
	if strings.Join(dispatched[0], " ") != "provider list" || strings.Join(dispatched[1], " ") != "status" {
		t.Errorf("dispatched commands wrong: %v", dispatched)
	}
	outStr := out.String()
	if !strings.Contains(outStr, "(exit 3)") {
		t.Errorf("repl output does not report the exit code: %q", outStr)
	}
	if !strings.Contains(outStr, "top-level verbs") {
		t.Errorf("repl help does not list the verbs: %q", outStr)
	}
}

// TestReplQuoting keeps quoted arguments intact, the same way a shell
// would pass them to the CLI.
func TestReplQuoting(t *testing.T) {
	var got []string
	dispatch := func(args []string) int { got = args; return 0 }
	in := strings.NewReader("provider add \"my base url\" 'sec ret'\nexit\n")
	RunRepl(ReplOptions{Dispatch: dispatch, In: in, Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}})
	if len(got) != 4 || got[0] != "provider" || got[1] != "add" || got[2] != "my base url" || got[3] != "sec ret" {
		t.Errorf("quoted arguments were split wrong: %v", got)
	}
}

// TestReplRequiresDispatch proves the repl refuses to run without a
// dispatcher instead of silently doing nothing.
func TestReplRequiresDispatch(t *testing.T) {
	var errOut bytes.Buffer
	code := RunRepl(ReplOptions{In: strings.NewReader("status\n"), Out: &bytes.Buffer{}, ErrOut: &errOut})
	if code != 1 {
		t.Errorf("repl without dispatcher exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "no dispatcher wired") {
		t.Errorf("stderr %q does not explain the refusal", errOut.String())
	}
}
