// Wiring for the lane G34 CLI-breadth verbs in the codvian binary:
// completion, repl, tui, api, launch, gateway, and the setup-* family.
//
// These verbs parse their own flags, so they are intercepted before
// the shared parseArgs pass. The setup-* commands resolve their real
// agent config managers through cli.SetupClientLookup, registered
// here against the built-in manager registry (no manager logic is
// duplicated).
package main

import (
	"strings"

	"github.com/raunakiitp/codvian-router/internal/cli"
)

// g34Verbs is the intercepted verb set (each parses its own flags).
var g34Verbs = map[string]bool{
	"completion": true,
	"repl":       true,
	"tui":        true,
	"api":        true,
	"launch":     true,
	"gateway":    true,
}

// registerSetupClientLookup wires the real manager registry into the
// internal/cli setup-* surface.
func registerSetupClientLookup() {
	cli.SetupClientLookup = func(alias string) (mgr cli.SetupManager, found bool, refused bool, refusal string) {
		if reason, isRefused := setupRefusalFor(alias); isRefused {
			return nil, true, true, reason
		}
		m, err := getAgentManager(alias)
		if err != nil {
			return nil, false, false, ""
		}
		return m, true, false, ""
	}
}

// g34Verb returns the intercepted verb and its raw argument tail, if
// the first positional token of args is one of the lane G34 verbs or
// a setup-* command.
func g34Verb(args []string) (string, []string, bool) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			i++
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			continue
		}
		verb := args[i]
		if g34Verbs[verb] || strings.HasPrefix(verb, "setup-") {
			return verb, args[i+1:], true
		}
		return "", nil, false
	}
	return "", nil, false
}

// dispatchG34Verb runs one intercepted verb through internal/cli.
func dispatchG34Verb(verb string, rest []string) int {
	registerSetupClientLookup()
	switch {
	case verb == "completion":
		return cli.RunCompletion(cli.CLIOptions{}, rest)
	case verb == "repl":
		return cli.RunRepl(cli.ReplOptions{Dispatch: run})
	case verb == "tui":
		return cli.RunTUI(cli.CLIOptions{}, rest)
	case verb == "api":
		return cli.RunAPI(cli.CLIOptions{}, rest)
	case verb == "launch":
		return cli.RunLaunch(cli.CLIOptions{}, rest)
	case verb == "gateway":
		return cli.RunGateway(cli.CLIOptions{}, rest)
	case strings.HasPrefix(verb, "setup-"):
		return cli.RunSetupClient(cli.CLIOptions{}, strings.TrimPrefix(verb, "setup-"), rest)
	}
	return 2
}
