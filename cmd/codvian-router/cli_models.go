package main

// `codvian-router models` — list the gateway's models and their
// health from the running gateway, so operators stop curling
// GET /v1/models by hand:
//
//	models          GET /v1/models         the model list
//	models health   GET /v1/models/health  per-model health (provider probe ring)
//
// Both routes require a gateway key with the "models" scope; the CLI
// sends the --key / CODVIAN_ROUTER_GATEWAY_KEY credential and lets the
// gateway's guard answer (a missing or bad key is reported as the
// gateway answered it, never masked).

import (
	"fmt"
	"net/http"
	"os"
)

func runModels(opts options, args []string) int {
	path := "/v1/models"
	verb := "models"
	if len(args) > 0 {
		switch args[0] {
		case "health":
			path = "/v1/models/health"
			verb = "models health"
			args = args[1:]
		default:
			fmt.Fprintf(os.Stderr, "codvian-router: unknown models action %q (want: no argument, or health)\n", args[0])
			return 2
		}
		if len(args) != 0 {
			fmt.Fprintf(os.Stderr, "codvian-router: %s takes no arguments\n", verb)
			return 2
		}
	}
	cli, rc := gatewayClientOrExit(verb, opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, path, nil)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	return reportGatewayAnswer(verb, status, body)
}
