package main

// `codvian-router provider login` — account login for a provider,
// driven through the running gateway's HTTP API against the SAME
// flows/endpoints the dashboard and the HTTP API already expose. The
// CLI holds no flow of its own: it asks the provider registry
// (internal/oauth/providers) which interactive flow a provider has, then
// drives the matching gateway route.
//
//	provider login openrouter            POST /admin/provider/login  (+ GET /admin/provider/login/callback)
//	provider login <code-flow-provider>  POST /dashboard/oauth/providers/{id}/start   then .../complete
//	provider login <device-provider>     POST /dashboard/oauth/providers/{id}/device/start then .../device/complete
//
// A provider with NO login flow is refused honestly, naming the
// provider and stating that no login flow exists (non-zero exit):
//
//   - paste-token-import providers (antigravity, agy) connect through the
//     import route, not an interactive login;
//   - the honestly-unimplemented catalog OAuth providers carry the
//     registry's documented reason;
//   - anything else is not a catalog OAuth provider at all.
//
// The per-provider table is the registry's own (internal/oauth/providers):
// openrouter + the implemented interactive handlers below have a login
// flow; the import-only and unimplemented providers do not.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/oauth/providers"
)

// providerLoginDeviceTimeout bounds a device-flow poll loop when the
// provider does not declare an expiry.
const providerLoginDeviceTimeout = 15 * time.Minute

// providerLoginDeviceDefaultInterval is the poll interval when the
// provider reports none (RFC 8628 recommends at least 5 seconds).
const providerLoginDeviceDefaultInterval = 5 * time.Second

// runProviderLoginVerb dispatches `provider login <catalog-id>
// [redirect-uri]`. openrouter is handled through the providerlogin
// route (/admin/provider/login); every other provider is resolved
// against the catalog OAuth registry, which names the flow (or the
// honest reason there is none).
func runProviderLoginVerb(opts options, args []string) int {
	if len(args) == 0 || len(args) > 2 {
		fmt.Fprintln(os.Stderr, "codvian-router: usage: provider login <catalog-id> [redirect-uri]")
		return 2
	}
	catalogID := strings.ToLower(strings.TrimSpace(args[0]))
	redirectURI := ""
	if len(args) == 2 {
		redirectURI = strings.TrimSpace(args[1])
	}
	if catalogID == "" {
		fmt.Fprintln(os.Stderr, "codvian-router: usage: provider login <catalog-id> [redirect-uri]")
		return 2
	}
	if catalogID == "openrouter" {
		if redirectURI != "" {
			fmt.Fprintln(os.Stderr, "codvian-router: provider login openrouter: a redirect URI is not used (the gateway's own callback handles the redirect); omit it")
			return 2
		}
		return runProviderLoginOpenRouter(opts)
	}
	h, err := providers.Get(catalogID)
	if err != nil {
		return providerLoginNoFlow(catalogID, err)
	}
	switch h.Info().Flow {
	case providers.FlowPKCE, providers.FlowBrowserSignIn:
		return runProviderLoginCode(opts, catalogID, redirectURI)
	case providers.FlowDeviceCode:
		if redirectURI != "" {
			fmt.Fprintf(os.Stderr, "codvian-router: provider login %s: this provider uses a device-code flow, so a redirect URI is not used\n", catalogID)
			return 2
		}
		return runProviderLoginDevice(opts, catalogID)
	default:
		return providerLoginNoFlow(catalogID, fmt.Errorf("provider %q has no interactive login flow (flow %q)", catalogID, h.Info().Flow))
	}
}

// providerLoginNoFlow reports honestly that a provider has no login
// flow, naming the provider and the exact reason. Import-only providers
// are pointed at the import route they do have; unimplemented and
// unknown providers get the registry's own explanation.
func providerLoginNoFlow(providerID string, err error) int {
	switch {
	case errors.Is(err, providers.ErrImportOnly):
		fmt.Fprintf(os.Stderr, "codvian-router: provider login %s: no login flow exists for this provider; it connects through the paste-token import route (POST /dashboard/oauth/providers/%s/import with the credential blob its own tooling exports)\n", providerID, providerID)
	case errors.Is(err, providers.ErrNotImplemented):
		fmt.Fprintf(os.Stderr, "codvian-router: provider login %s: no login flow exists for this provider: %v\n", providerID, err)
	default:
		fmt.Fprintf(os.Stderr, "codvian-router: provider login %s: no login flow exists for this provider (it is not a catalog OAuth provider)\n", providerID)
	}
	return 1
}

// runProviderLoginOpenRouter starts the OpenRouter PKCE login through
// POST /admin/provider/login, prints the authorization URL, reads the
// pasted single-use code and hands it back to the gateway callback
// (GET /admin/provider/login/callback?state=...&code=...), which
// exchanges and stores the credential. Nothing is stored by the CLI.
func runProviderLoginOpenRouter(opts options) int {
	const verb = "provider login openrouter"
	cli, rc := gatewayClientOrExit(verb, opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit(verb, cli.key); rc != 0 {
		return rc
	}
	payload, err := json.Marshal(map[string]any{
		"provider":  "openrouter",
		"mode":      "headless",
		"key_label": "Codvian Router",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		return 1
	}
	status, body, err := cli.do(http.MethodPost, "/admin/provider/login", payload)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d starting the login\n", verb, status)
		return 1
	}
	var started struct {
		AuthorizationURL string `json:"authorization_url"`
		State            string `json:"state"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.AuthorizationURL == "" {
		fmt.Println(body)
		fmt.Fprintf(os.Stderr, "codvian-router: %s: could not read the authorization URL from the gateway response\n", verb)
		return 1
	}
	fmt.Println("Open this URL in a browser, sign in to OpenRouter and authorize:")
	fmt.Println()
	fmt.Println("  " + started.AuthorizationURL)
	fmt.Println()
	fmt.Println("After authorizing, the page displays a single-use code (expires in 10 minutes).")
	code, rc := providerLoginPromptCode()
	if rc != 0 {
		return rc
	}
	cb := "/admin/provider/login/callback?state=" + url.QueryEscape(started.State) + "&code=" + url.QueryEscape(code)
	status, body, err = cli.do(http.MethodGet, cb, nil)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d at the callback\n", verb, status)
		return 1
	}
	fmt.Println("provider login openrouter: the gateway exchanged the code and stored the credential.")
	return 0
}

// runProviderLoginCode drives a catalog code-flow (PKCE or browser
// sign-in) login: POST .../{id}/start returns the authorize URL and the
// PKCE verifier; the CLI prints the URL, reads the pasted code (a raw
// code or the whole redirect URL) and POSTs .../{id}/complete with the
// code, redirect URI and verifier. The gateway performs the exchange and
// stores the tokens; the CLI never sees them.
func runProviderLoginCode(opts options, providerID, redirectURI string) int {
	verb := "provider login " + providerID
	cli, rc := gatewayClientOrExit(verb, opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit(verb, cli.key); rc != 0 {
		return rc
	}
	base := "/dashboard/oauth/providers/" + urlPathEscape(providerID)
	startBody := map[string]any{}
	if redirectURI != "" {
		startBody["redirect_uri"] = redirectURI
	}
	payload, err := json.Marshal(startBody)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		return 1
	}
	status, body, err := cli.do(http.MethodPost, base+"/start", payload)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d starting the login\n", verb, status)
		return 1
	}
	var started struct {
		AuthorizeURL string `json:"authorize_url"`
		State        string `json:"state"`
		Verifier     string `json:"verifier"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.AuthorizeURL == "" {
		fmt.Println(body)
		fmt.Fprintf(os.Stderr, "codvian-router: %s: could not read the authorize URL from the gateway response\n", verb)
		return 1
	}
	fmt.Printf("Open this URL in a browser, sign in to %s and authorize:\n\n  %s\n\n", providerID, started.AuthorizeURL)
	fmt.Println("After authorizing, paste the displayed code (or the full redirect URL).")
	code, rc := providerLoginPromptCode()
	if rc != 0 {
		return rc
	}
	completeBody := map[string]any{"code": code, "redirect_uri": redirectURI, "verifier": started.Verifier}
	payload, err = json.Marshal(completeBody)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: %s: %v\n", verb, err)
		return 1
	}
	status, body, err = cli.do(http.MethodPost, base+"/complete", payload)
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d completing the login\n", verb, status)
		return 1
	}
	fmt.Printf("provider login %s: connected; the gateway stored the credential in its encrypted connection store.\n", providerID)
	return 0
}

// runProviderLoginDevice drives a catalog device-code-flow login: POST
// .../{id}/device/start returns the device code, user code and
// verification URI; the CLI prints them and polls .../{id}/device/
// complete (honouring the reported interval) until the gateway reports
// status "connected" or the flow expires.
func runProviderLoginDevice(opts options, providerID string) int {
	verb := "provider login " + providerID
	cli, rc := gatewayClientOrExit(verb, opts)
	if cli == nil {
		return rc
	}
	if rc := requireGatewayKeyOrExit(verb, cli.key); rc != 0 {
		return rc
	}
	base := "/dashboard/oauth/providers/" + urlPathEscape(providerID)
	status, body, err := cli.do(http.MethodPost, base+"/device/start", []byte("{}"))
	if err != nil {
		return gatewayUnreachable(verb, cli.base, err)
	}
	if status < 200 || status >= 300 {
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d starting the device flow\n", verb, status)
		return 1
	}
	var started struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.DeviceCode == "" {
		fmt.Println(body)
		fmt.Fprintf(os.Stderr, "codvian-router: %s: could not read the device code from the gateway response\n", verb)
		return 1
	}
	uri := started.VerificationURIComplete
	if uri == "" {
		uri = started.VerificationURI
	}
	fmt.Printf("To authorize %s, visit:\n\n  %s\n\nand enter the code: %s\n\n", providerID, uri, started.UserCode)
	interval := time.Duration(started.Interval) * time.Second
	if interval <= 0 {
		interval = providerLoginDeviceDefaultInterval
	}
	deadline := time.Now().Add(providerLoginDeviceTimeout)
	if started.ExpiresIn > 0 {
		deadline = time.Now().Add(time.Duration(started.ExpiresIn) * time.Second)
	}
	for {
		payload, _ := json.Marshal(map[string]any{"device_code": started.DeviceCode})
		status, body, err = cli.do(http.MethodPost, base+"/device/complete", payload)
		if err != nil {
			return gatewayUnreachable(verb, cli.base, err)
		}
		if status >= 200 && status < 300 {
			var poll struct {
				Status string `json:"status"`
			}
			if json.Unmarshal([]byte(body), &poll) == nil && poll.Status == "connected" {
				fmt.Printf("provider login %s: connected; the gateway stored the credential in its encrypted connection store.\n", providerID)
				return 0
			}
			if poll.Status == "pending" {
				if time.Now().After(deadline) {
					fmt.Fprintf(os.Stderr, "codvian-router: %s: timed out waiting for device authorization\n", verb)
					return 1
				}
				fmt.Println("Waiting for authorization (approve in the browser, then this poll continues)...")
				time.Sleep(interval)
				continue
			}
		}
		if body != "" {
			fmt.Println(body)
		}
		fmt.Fprintf(os.Stderr, "codvian-router: %s: the gateway answered HTTP %d completing the device flow\n", verb, status)
		return 1
	}
}

// providerLoginPromptCode reads one pasted value from stdin and extracts
// the authorization code: a pasted redirect URL yields its code query
// parameter, a bare code is used as-is. An empty/EOF read is an honest
// non-zero failure.
func providerLoginPromptCode() (string, int) {
	fmt.Print("Paste the authorization code: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		fmt.Fprintf(os.Stderr, "codvian-router: cannot read the authorization code: %v\n", err)
		return "", 1
	}
	v := strings.TrimSpace(line)
	if v == "" {
		fmt.Fprintln(os.Stderr, "codvian-router: no authorization code entered; nothing was stored")
		return "", 1
	}
	return providerLoginCodeFromInput(v), 0
}

// providerLoginCodeFromInput accepts either a raw authorization code or
// the whole redirect URL the browser landed on (its code query
// parameter is extracted).
func providerLoginCodeFromInput(v string) string {
	if u, err := url.Parse(v); err == nil && u.Scheme != "" {
		if c := u.Query().Get("code"); c != "" {
			return c
		}
	}
	return v
}
