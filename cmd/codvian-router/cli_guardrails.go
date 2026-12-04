package main

// `codvian-router guardrails` — read and toggle the built-in blocking
// guardrails through the running gateway's HTTP API. The CLI holds no
// guardrail rule of its own: it reads GET /dashboard/guardrails, flips
// the named toggle, and POSTs the result back to the SAME route the
// dashboard uses (the authoritative path list is the guard-tier table
// in internal/server/guard.go).
//
//	guardrails status            GET  /dashboard/guardrails
//	guardrails enable <name>     POST /dashboard/guardrails  (admin key)
//	guardrails disable <name>    POST /dashboard/guardrails  (admin key)
//
// <name> is one of the three built-in blocking guardrails: pii,
// secret, injection (with the usual aliases).
//
// The injection guard can NEVER be disabled by any channel: the
// request-level disable channels re-add it (guardrails.ApplyDisables),
// so `guardrails disable injection` is refused here — before any
// request is sent — with a non-zero exit, exactly as the platform
// never lets injection be turned off.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// guardrailToggles maps a CLI guardrail name to the POST
// /dashboard/guardrails config field it controls. Aliases match
// guardrails.NormalizeDisableNames so the CLI and the API agree on the
// names (underscore/space forms are normalised before lookup).
var guardrailToggles = map[string]string{
	"pii":           "block_pii",
	"personal-data": "block_pii",
	"secret":        "block_secrets",
	"secrets":       "block_secrets",
	"credential":    "block_secrets",
	"injection":     "block_injection",
}

// guardrailToggleFields are the three blocking toggles the POST body
// carries; the server decodes the body into the CURRENT config, so a
// body with exactly these keys preserves any configured external
// guardrails and per-type selection.
var guardrailToggleFields = []string{"block_pii", "block_secrets", "block_injection"}

func runGuardrails(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: guardrails requires an action: status, enable, disable")
		return 2
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: guardrails status")
			return 2
		}
		return runGuardrailsStatus(opts)
	case "enable":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: guardrails enable <name> (name: pii, secret, injection)")
			return 2
		}
		return runGuardrailsToggle(opts, args[1], true)
	case "disable":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: guardrails disable <name> (name: pii, secret; injection cannot be disabled)")
			return 2
		}
		return runGuardrailsToggle(opts, args[1], false)
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown guardrails action %q (want status, enable, disable)\n", args[0])
		return 2
	}
}

// guardrailNormalize lowercases and maps underscores/spaces to dashes,
// the same normalisation the guardrails package applies to disable
// names, so "personal_data" and "personal data" both resolve.
func guardrailNormalize(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

// runGuardrailsStatus prints the live guardrail feed (GET
// /dashboard/guardrails): the blocking toggles, counters and the
// per-key scoping — whatever the gateway reports, verbatim.
func runGuardrailsStatus(opts options) int {
	cli, rc := gatewayClientOrExit("guardrails status", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/dashboard/guardrails", nil)
	if err != nil {
		return gatewayUnreachable("guardrails status", cli.base, err)
	}
	return reportGatewayAnswer("guardrails status", status, body)
}

// runGuardrailsToggle enables (enable=true) or disables (enable=false) a
// named built-in guardrail by reading the current blocking config and
// re-posting it with the named toggle flipped. Disabling injection is
// refused before any request is sent.
func runGuardrailsToggle(opts options, name string, enable bool) int {
	verb := "guardrails disable"
	if enable {
		verb = "guardrails enable"
	}
	toggle, ok := guardrailToggles[guardrailNormalize(name)]
	if !ok {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: unknown guardrail %q (known: pii, secret, injection)\n", verb, name)
		return 2
	}
	if toggle == "block_injection" && !enable {
		fmt.Fprintln(os.Stderr, "codvian-router: guardrails disable injection: the injection guard can never be disabled by any channel; it is always enforced. No request was sent.")
		return 1
	}
	cli, rc := gatewayClientOrExit(verb, opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit(verb, cli.key); rc != 0 {
		return rc
	}
	// Read the current blocking config so the flip preserves the other
	// toggles (the same GET /dashboard/guardrails the dashboard reads).
	status, body, err := cli.do(http.MethodGet, "/dashboard/guardrails", nil)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d reading the guardrail state\n", verb, status)
		return 1
	}
	next := map[string]bool{}
	var feed struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal([]byte(body), &feed); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: could not read the guardrail config: %v\n", verb, err)
		return 1
	}
	for _, k := range guardrailToggleFields {
		if v, ok := feed.Config[k].(bool); ok {
			next[k] = v
		}
	}
	next[toggle] = enable
	payload, err := json.Marshal(map[string]any{
		"block_pii":       next["block_pii"],
		"block_secrets":   next["block_secrets"],
		"block_injection": next["block_injection"],
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		return 1
	}
	status, resp, err := cli.do(http.MethodPost, "/dashboard/guardrails", payload)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	return reportGatewayAnswer(verb, status, resp)
}
