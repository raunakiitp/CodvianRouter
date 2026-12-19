// Shell completion for the codvian CLI (lane G34 item 1).
//
// Each script is emitted for the shell named on the command line
// (`codvian completion bash|zsh|fish`) and completes the real current
// top-level verb list. The list is the single cliVerbs slice here —
// the cmd/codvian-router test suite asserts every entry is a real
// verb the binary's usage() prints, so the scripts can never drift
// into completing verbs that do not exist.
package cli

import (
	"fmt"
	"io"
	"strings"
)

// cliVerbs is the real top-level verb list of the codvian binary.
// Keep in sync with cmd/codvian-router's usage(): the wiring test in
// cmd/codvian-router fails the build when an entry here is not a real
// verb (and docs/CLI.md documents the rest).
var cliVerbs = []string{
	"serve", "init", "wizard", "run", "keygen", "eval", "eval-feedback",
	"validate", "tray", "doctor", "configure", "setup", "completion",
	"repl", "tui", "api", "launch", "gateway", "desktop", "service", "mcp",
	"provider", "catalog", "verify-release", "release", "db", "keys",
	"orgs", "guardrails", "webhooks", "strategies", "budgets", "models",
	"cache", "status", "stop", "restart", "logs", "health", "update",
	"clients", "help", "version",
}

// CompletionShells lists the shells a completion script exists for.
func CompletionShells() []string { return []string{"bash", "zsh", "fish"} }

// CompletionVerbs returns the real top-level verb list the scripts
// complete.
func CompletionVerbs() []string {
	out := make([]string, len(cliVerbs))
	copy(out, cliVerbs)
	return out
}

// WriteCompletion emits a working completion script for shell (bash,
// zsh or fish) into w. An unknown shell is an error naming the
// supported shells — never a silent empty script.
func WriteCompletion(shell string, w io.Writer) error {
	switch shell {
	case "bash":
		return writeBashCompletion(w)
	case "zsh":
		return writeZshCompletion(w)
	case "fish":
		return writeFishCompletion(w)
	default:
		return fmt.Errorf("completion: unknown shell %q — supported shells: %s", shell, strings.Join(CompletionShells(), ", "))
	}
}

// RunCompletion is the `codvian completion <shell>` entry point.
func RunCompletion(opts CLIOptions, args []string) int {
	out := opts.outw()
	args, _ = consumeGlobalFlags(args)
	if len(args) == 0 {
		fmt.Fprintf(opts.errw(), "completion needs a shell: codvian completion %s\n", strings.Join(CompletionShells(), "|"))
		return 2
	}
	shell := args[0]
	if err := WriteCompletion(shell, out); err != nil {
		fmt.Fprintf(opts.errw(), "codvian: %v\n", err)
		return 2
	}
	return 0
}

func writeBashCompletion(w io.Writer) error {
	verbs := strings.Join(cliVerbs, " ")
	_, err := fmt.Fprintf(w, `# bash completion for codvian (Codvian Router CLI).
# Source it or install it to your bash completion dir:
#   source <(codvian completion bash)
_codvian_completions() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    local verbs="%s"
    COMPREPLY=($(compgen -W "$verbs" -- "$cur"))
}
complete -F _codvian_completions codvian
complete -F _codvian_completions codvian-router
`, verbs)
	return err
}

func writeZshCompletion(w io.Writer) error {
	verbs := strings.Join(cliVerbs, " ")
	_, err := fmt.Fprintf(w, `#compdef codvian codvian-router
# zsh completion for codvian (Codvian Router CLI).
# Source it to register the completion for the current session:
#   source <(codvian completion zsh)
_codvian() {
    local -a verbs
    verbs=(%s)
    _describe 'codvian command' verbs
}
# Register even when sourced instead of installed into fpath.
if ! compdef _codvian codvian 2>/dev/null; then
    autoload -Uz compinit && compinit
    compdef _codvian codvian
    compdef _codvian codvian-router
fi
`, verbs)
	return err
}

func writeFishCompletion(w io.Writer) error {
	var b strings.Builder
	b.WriteString("# fish completion for codvian (Codvian Router CLI).\n")
	b.WriteString("# Install it into your fish_complete_path:\n")
	b.WriteString("#   codvian completion fish > ~/.config/fish/completions/codvian.fish\n")
	b.WriteString("complete -c codvian -f\n")
	b.WriteString("complete -c codvian-router -f\n")
	for _, v := range cliVerbs {
		fmt.Fprintf(&b, "complete -c codvian -f -a %s -d '%s'\n", v, v)
		fmt.Fprintf(&b, "complete -c codvian-router -f -a %s -d '%s'\n", v, v)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
