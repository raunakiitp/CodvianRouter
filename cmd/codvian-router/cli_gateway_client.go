package main

// Shared transport for the §A10.5 gateway-management CLI verbs
// (keys, budgets, models, cache, db export). Each verb is a thin
// client of the SAME HTTP routes the dashboard and the HTTP API
// already use — the authoritative table is the guard-tier table in
// internal/server/guard.go. The CLI never re-implements a rule: it
// sends one request and prints exactly what the gateway answered.
//
// The verbs run in a separate process from the gateway, so the key
// comes from --key (options.releaseKey — the same field the mcp
// control verbs read) else CODVIAN_ROUTER_GATEWAY_KEY, exactly like
// the lifecycle/mcp control commands. The key is never hardcoded and
// never persisted. When no gateway is reachable the verb fails
// honestly (non-zero, naming the command that starts one); it never
// falls back to a fake local success.
//
// The target gateway resolves exactly like the lifecycle commands:
// --remote/--host wins, otherwise the local gateway on --port / the
// config listen port / 20128.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// gatewayCLI is a resolved client for the running gateway: the base
// URL (local or --remote) plus the gateway credential (may be empty
// for the auth-exempt read routes).
type gatewayCLI struct {
	base string
	key  string
}

// newGatewayCLI resolves the target gateway and credential exactly
// like the lifecycle / mcp control verbs.
func newGatewayCLI(opts options) (*gatewayCLI, error) {
	configPath, err := resolveConfigPath(opts.configPath)
	if err != nil {
		return nil, err
	}
	tgt, err := resolveRemoteTarget(opts, configPath)
	if err != nil {
		return nil, err
	}
	return &gatewayCLI{base: tgt.base(), key: gatewayCredential(opts)}, nil
}

// gatewayClientOrExit resolves the client and prints the resolution
// error to stderr (exit 1) when it cannot.
func gatewayClientOrExit(verb string, opts options) (*gatewayCLI, int) {
	cli, err := newGatewayCLI(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		return nil, 1
	}
	return cli, 0
}

// do performs one request. body==nil sends no body and no
// Content-Type. It returns the status code and the (bounded)
// response body. A transport error (nothing listening, TLS, …) is
// returned as-is so the caller can report it honestly.
func (g *gatewayCLI) do(method, path string, body []byte) (int, string, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, g.base+path, rdr)
	if err != nil {
		return 0, "", err
	}
	if g.key != "" {
		req.Header.Set("Authorization", "Bearer "+g.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, strings.TrimSpace(string(data)), nil
}

// gatewayUnreachable reports a transport failure honestly: it names
// the exact command that starts a gateway and returns a non-zero
// exit code. It never falls back to a fake local success.
func gatewayUnreachable(verb, base string, err error) int {
	fmt.Fprintf(os.Stderr, "codvian-router: %s: cannot reach the gateway at %s: %v\n", verb, base, err)
	fmt.Fprintln(os.Stderr, "no gateway is running there — start one with:  codvian-router serve")
	return 1
}

// reportGatewayAnswer prints the gateway's response body (so an
// error body is visible) and maps the status to an exit code:
// 2xx -> 0, anything else -> 1 with a one-line note naming the status.
func reportGatewayAnswer(verb string, status int, body string) int {
	if body != "" {
		fmt.Println(body)
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d\n", verb, status)
		return 1
	}
	return 0
}

// requireGatewayKeyOrExit returns the resolved key or prints the
// usage error (exit 2) when a mutating route needs one and none was
// supplied. The message matches the mcp control verbs.
func requireGatewayKeyOrExit(verb, key string) int {
	if key == "" {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: gateway key required (pass --key or set CODVIAN_ROUTER_GATEWAY_KEY)\n", verb)
		return 2
	}
	return 0
}

// finishKeySecret handles a key mint/rotate response. On success:
// with --key-file it writes the once-only raw key to that path
// (0600, atomic, refuses to overwrite — the same writeKeyFile pattern
// init uses) and prints the key id only, so a scripted install never
// leaks the secret into a log; without --key-file it prints the whole
// response (the once-only key included) exactly like init's stdout
// path. On a gateway error it prints the body and exits 1.
func finishKeySecret(verb, keyFile string, status int, body string) int {
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d\n", verb, status)
		return 1
	}
	if keyFile == "" {
		fmt.Println(body)
		fmt.Fprintln(os.Stderr, "note: the raw gateway key above is shown ONCE and cannot be recovered — save it now (or re-run with --key-file).")
		return 0
	}
	var resp struct {
		KeyID      string `json:"key_id"`
		GatewayKey string `json:"gateway_key"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil || resp.GatewayKey == "" {
		// Cannot parse the once-only key out of the response: never
		// silently drop it — show the body so it is not lost.
		fmt.Println(body)
		fmt.Fprintf(os.Stderr, "codvian-router: %s: could not read the once-only key from the response to write %s (shown above instead)\n", verb, keyFile)
		return 1
	}
	if err := writeKeyFile(keyFile, resp.GatewayKey); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		fmt.Println(body) // the once-only key would otherwise be lost
		return 1
	}
	fmt.Printf("%s: key %s created; the raw key was written ONCE to %s (0600) — save it now, it cannot be recovered.\n", verb, resp.KeyID, keyFile)
	return 0
}
