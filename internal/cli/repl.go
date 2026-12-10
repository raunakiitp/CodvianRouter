// The interactive REPL (lane G34 item 2): `codvian repl`.
//
// The repl accepts exactly the same commands as the CLI: every line
// is split into words and dispatched through the same entry the
// command line uses (cmd/codvian-router wires its run() in as the
// Dispatch callback), so a command typed in the repl behaves
// identically to the same command typed in a shell. `exit`/`quit`
// (or EOF) leaves the repl; `help` lists the top-level verbs.
package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

// ReplOptions wires the repl into the host binary: Dispatch runs one
// command line exactly as the CLI would (argv without the binary
// name) and returns its exit code.
type ReplOptions struct {
	Dispatch func(args []string) int
	In       io.Reader
	Out      io.Writer
	ErrOut   io.Writer
	Prompt   string
}

// RunRepl runs the interactive prompt loop and returns the exit code
// of the last dispatched command (0 on clean exit via exit/quit/EOF).
func RunRepl(o ReplOptions) int {
	if o.Dispatch == nil {
		errW := io.Writer(o.ErrOut)
		if errW == nil {
			errW = os.Stderr
		}
		fmt.Fprintln(errW, "repl: no dispatcher wired — the repl cannot run without the CLI command dispatch")
		return 1
	}
	prompt := o.Prompt
	if prompt == "" {
		prompt = "codvian> "
	}
	out := io.Writer(o.Out)
	if out == nil {
		out = os.Stdout
	}
	errOut := io.Writer(o.ErrOut)
	if errOut == nil {
		errOut = os.Stderr
	}
	in := io.Reader(o.In)
	if in == nil {
		in = os.Stdin
	}
	fmt.Fprintf(out, "codvian repl — type a command exactly as you would on the command line (e.g. `status`, `provider list`, `models`). `help` lists verbs, `exit` leaves the repl.\n")
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	last := 0
	for {
		fmt.Fprint(out, prompt)
		if !sc.Scan() {
			fmt.Fprintln(out)
			return last
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := replSplit(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "exit", "quit":
			return last
		case "help", "?":
			fmt.Fprintf(out, "top-level verbs: %s\n", strings.Join(CompletionVerbs(), " "))
			fmt.Fprintf(out, "every command is the same one the CLI accepts — e.g. `keys list`, `setup-claude`, `completion bash`, `launch --help`, `gateway status`.\n")
			continue
		}
		last = o.Dispatch(fields)
		fmt.Fprintf(out, "(exit %d)\n", last)
	}
}

// replSplit splits one repl line into argv, honouring single and
// double quotes so a quoted argument arrives as one word.
func replSplit(line string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble, started := false, false, false
	for _, r := range line {
		switch {
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			started = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			started = true
		case (r == ' ' || r == '\t') && !inSingle && !inDouble:
			if started || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
