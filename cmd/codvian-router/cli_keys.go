package main

// `codvian-router keys` — gateway-key management via the running
// gateway's HTTP API (never a parallel implementation of the key
// rules):
//
//	keys list              GET  /dashboard/keys            gateway-key facts (never the secret)
//	keys add <name>        POST /admin/keys                mint one key (raw key shown once)
//	keys rotate <id>       POST /admin/keys/{id}/rotate    regenerate one key (raw key shown once)
//	keys revoke <id>       DELETE /admin/keys/{id}         permanently revoke one key
//
// The plaintext secret is returned by the gateway exactly once, at
// add/rotate. With --key-file it is persisted to that path (0600,
// atomic — the same writeKeyFile pattern `init` uses); otherwise it
// is printed to stdout once, exactly like `init`. The key value is
// never logged and never written anywhere else.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func runKeys(opts options, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "codvian-router: keys requires an action: list, add, rotate, revoke")
		return 2
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: keys list")
			return 2
		}
		return runKeysList(opts)
	case "add":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: keys add <name> [--scopes chat,models] [--budget USD] [--key-file PATH]")
			return 2
		}
		return runKeysAdd(opts, args[1])
	case "rotate":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: keys rotate <id> [--key-file PATH]")
			return 2
		}
		return runKeysRotate(opts, args[1])
	case "revoke":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "codvian-router: usage: keys revoke <id>")
			return 2
		}
		return runKeysRevoke(opts, args[1])
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: unknown keys action %q (want list, add, rotate, revoke)\n", args[0])
		return 2
	}
}

// runKeysList lists the gateway keys from GET /dashboard/keys: id,
// name, scopes, created, budget, expiry, disabled and the masked
// fingerprint — never the secret. The route is auth-exempt, so a key
// is sent only when the caller supplied one.
func runKeysList(opts options) int {
	cli, rc := gatewayClientOrExit("keys list", opts)
	if cli == nil {
		return rc
	}
	status, body, err := cli.do(http.MethodGet, "/dashboard/keys", nil)
	if err != nil {
		return gatewayUnreachable("keys list", cli.base, err)
	}
	return reportGatewayAnswer("keys list", status, body)
}

// runKeysAdd mints one gateway key via POST /admin/keys. Scopes come
// from --scopes (comma-separated); an absent list lets the gateway
// apply its own default (chat + models). The raw key is shown once.
func runKeysAdd(opts options, name string) int {
	cli, rc := gatewayClientOrExit("keys add", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("keys add", cli.key); rc != 0 {
		return rc
	}
	body := map[string]any{"name": name}
	if scopes := splitCSV(opts.scopes); len(scopes) > 0 {
		body["scopes"] = scopes
	}
	if opts.keyBudgetUSD > 0 {
		body["budget_usd"] = opts.keyBudgetUSD
	}
	payload, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: keys add: %v\n", err)
		return 1
	}
	status, respBody, err := cli.do(http.MethodPost, "/admin/keys", payload)
	if err != nil {
		return gatewayUnreachable("keys add", cli.base, err)
	}
	return finishKeySecret("keys add", opts.keyFile, status, respBody)
}

// runKeysRotate regenerates one key via POST /admin/keys/{id}/rotate;
// scopes/budget/limits are inherited by the gateway (rotation
// replaces the credential, never the policy). The raw key is shown
// once.
func runKeysRotate(opts options, id string) int {
	cli, rc := gatewayClientOrExit("keys rotate", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("keys rotate", cli.key); rc != 0 {
		return rc
	}
	status, respBody, err := cli.do(http.MethodPost, "/admin/keys/"+urlPathEscape(id)+"/rotate", []byte("{}"))
	if err != nil {
		return gatewayUnreachable("keys rotate", cli.base, err)
	}
	return finishKeySecret("keys rotate", opts.keyFile, status, respBody)
}

// runKeysRevoke permanently revokes one key via DELETE
// /admin/keys/{id}. The route requires the typed confirmation phrase
// "DELETE <id>" in the body; the CLI derives it from the id the
// operator typed on the command line, so a replayed body cannot
// revoke a different key.
func runKeysRevoke(opts options, id string) int {
	cli, rc := gatewayClientOrExit("keys revoke", opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit("keys revoke", cli.key); rc != 0 {
		return rc
	}
	payload, err := json.Marshal(map[string]any{"confirm": "DELETE " + id})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: keys revoke: %v\n", err)
		return 1
	}
	status, body, err := cli.do(http.MethodDelete, "/admin/keys/"+urlPathEscape(id), payload)
	if err != nil {
		return gatewayUnreachable("keys revoke", cli.base, err)
	}
	return reportGatewayAnswer("keys revoke", status, body)
}

// splitCSV splits a comma-separated flag value into trimmed,
// non-empty parts.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// urlPathEscape escapes a path segment (a key id) for use in a URL
// path, so an id with a slash or space cannot reshape the request.
// net/url.PathEscape percent-encodes exactly what a path segment
// needs; a plain id (gk_...) passes through unchanged.
func urlPathEscape(s string) string {
	return url.PathEscape(s)
}
