package main

// `codvian-router strategies` — list the routing strategies and set the
// active one through the running gateway's HTTP API (the routes in
// internal/server/guard.go). The CLI validates a strategy name with the
// SAME strategy package the gateway uses, so a typo is a usage error
// here and never a wasted round trip.
//
//	strategies list           GET  /dashboard/strategies
//	strategies set <name>     POST /dashboard/strategies  (admin key)
//
// `strategies set` writes the global strategy (global_strategy); an
// empty name clears back to the configured default.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/raunakiitp/codvian-router/internal/strategy"
)

func runStrategies(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: strategies requires an action: list, set")
		return 2
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: strategies list")
			return 2
		}
		return runStrategiesList(opts)
	case "set":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: strategies set <name>")
			return 2
		}
		return runStrategiesSet(opts, args[1])
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown strategies action %q (want list, set)\n", args[0])
		return 2
	}
}

// runStrategiesList prints the live routing feed from
// GET /dashboard/strategies (strategies, weights, global strategy,
// per-chain overrides, the last routing decision).
func runStrategiesList(opts options) int {
	cli, rc := gatewayClientOrExit("strategies list", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/dashboard/strategies", nil)
	if err != nil {
		return gatewayUnreachable("strategies list", cli.base, err)
	}
	return reportGatewayAnswer("strategies list", status, body)
}

// runStrategiesSet sets the global strategy via POST
// /dashboard/strategies. The name is checked with strategy.IsValid (the
// same parser the gateway applies), so an unknown name is a usage error
// before any request; the gateway still re-validates and answers 400 on
// an unknown name it rejects.
func runStrategiesSet(opts options, name string) int {
	name = strings.TrimSpace(name)
	if !strategy.IsValid(name) {
		fmt.Fprintf(os.Stderr, "codvian-router: strategies set: unknown strategy %q (run `strategies list` for the names)\n", name)
		return 2
	}
	cli, rc := gatewayClientOrExit("strategies set", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("strategies set", cli.key); rc != 0 {
		return rc
	}
	payload, err := json.Marshal(map[string]any{"global_strategy": name})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: strategies set: %v\n", err)
		return 1
	}
	status, body, err := cli.do(http.MethodPost, "/dashboard/strategies", payload)
	if err != nil {
		return gatewayUnreachable("strategies set", cli.base, err)
	}
	return reportGatewayAnswer("strategies set", status, body)
}
