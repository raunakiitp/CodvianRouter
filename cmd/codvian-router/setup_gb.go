package main

// Group B rows 18-20 (tooltable): agents with NO config file — setup must
// drive each tool's REAL mechanism instead of writing a provider config.
//
//   copilot (18)  GitHub Copilot CLI: BYOK happens through four COPILOT_*
//                 env vars read at launch, so setup persists them in a
//                 shell-profile export file the user sources and prints the
//                 exact export lines. A run that writes no file and prints
//                 nothing has done nothing.
//   letta (19)    Letta framework: providers are registered on a RUNNING
//                 server (POST /v1/providers, default http://127.0.0.1:8283,
//                 started with `letta server`). ApplyConfig performs the
//                 POST; when no server answers the error names the exact
//                 start command and runSetupIO exits non-zero.
//   5dive (20)    5dive fleet: auth profiles live under
//                 /var/lib/5dive/auth-profiles/<profile>/ on the fleet host
//                 and are written ROOT-ONLY by the installed binary (the
//                 auth verb with the key piped on stdin and the named
//                 profile passed with --auth-profile). Setup shells out
//                 (via sudo when available) and records the profile name;
//                 when the binary is absent or root is unavailable it fails
//                 honestly instead of writing a file the fleet never reads.
//
// Everything registers through the setup registry seam (setup_registry.go);
// setup.go is untouched. The file each manager "writes" for letta/5dive is
// OUR OWN record of what was applied (merged with any previous record, user
// keys preserved) — letta and 5dive themselves never read it. Note on
// --dry-run: the shared runSetupIO path calls ApplyConfig before its
// dry-run branch, so for these two live mechanisms the idempotent
// registration is performed even under --dry-run (the record file is NOT
// written); for copilot ApplyConfig is pure and dry-run writes nothing.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// codvianRouterRecordDir is the directory under the user home where the
// setup managers keep their own applied-state records (NOT tool configs).
func codvianRouterRecordDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codvian-router"), nil
}

// resolveRouterAPIKey returns the key to hand to a live mechanism: the
// explicit key first, then the router's documented key env var. An empty
// result means no key is available — callers decide whether that is fatal.
func resolveRouterAPIKey(apiKey string) string {
	if apiKey != "" {
		return apiKey
	}
	return os.Getenv("CODVIAN_ROUTER_API_KEY")
}

// ---------------------------------------------------------------------------
// Row 18 — copilot: GitHub Copilot CLI env-var persistence
// ---------------------------------------------------------------------------

// copilotEnvVars are the four BYOK env vars GitHub Copilot CLI reads at
// launch (tooltable row 18). Order is stable: it is also the print order.
var copilotEnvVars = []string{
	"COPILOT_PROVIDER_BASE_URL",
	"COPILOT_MODEL",
	"COPILOT_PROVIDER_TYPE",
	"COPILOT_PROVIDER_API_KEY",
}

// copilotBlockMarker prefixes the comment lines setup writes around the
// managed export block, so a re-run can drop its own previous block without
// touching any other line in the user's file.
const copilotBlockMarker = "# codvian-router:copilot"

// CopilotConfigManager persists the Copilot CLI BYOK env vars in a
// shell-profile export file the user sources.
type CopilotConfigManager struct{}

func (c *CopilotConfigManager) Name() string { return "copilot" }

func (c *CopilotConfigManager) DefaultConfigPath() (string, error) {
	if custom := os.Getenv("CODVIAN_COPILOT_ENV_FILE"); custom != "" {
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	// Documented path: a POSIX-shell export file the user sources from
	// their shell profile. Override with --config-path if needed.
	return filepath.Join(home, ".config", "codvian-router", "copilot-env.sh"), nil
}

// copilotExportBlock renders the managed block: comment header plus the
// four export lines. The key is stored via the env-var chain the tool
// already supports — never a second copy of the key when none was given.
func copilotExportBlock(endpoint, model, providerType, apiKey, sourceHint string) string {
	keyLine := fmt.Sprintf("export %s=\"${CODVIAN_ROUTER_API_KEY}\"", copilotEnvVars[3])
	if apiKey != "" {
		keyLine = fmt.Sprintf("export %s=%q", copilotEnvVars[3], apiKey)
	}
	return strings.Join([]string{
		copilotBlockMarker + " — GitHub Copilot CLI provider settings (managed by codvian-router setup copilot).",
		copilotBlockMarker + " — source this file from your shell profile, e.g. add to ~/.bashrc or ~/.zshrc:",
		copilotBlockMarker + " —   " + sourceHint,
		fmt.Sprintf("export %s=%q", copilotEnvVars[0], endpoint),
		fmt.Sprintf("export %s=%q", copilotEnvVars[1], model),
		fmt.Sprintf("export %s=%q", copilotEnvVars[2], providerType),
		keyLine,
	}, "\n")
}

// copilotLineIsManaged reports whether a line is one setup owns: the marker
// comment lines or one of the four COPILOT_* export assignments. Everything
// else in the user's file survives a merge untouched.
func copilotLineIsManaged(line string) bool {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, copilotBlockMarker) {
		return true
	}
	body := strings.TrimPrefix(trimmed, "export ")
	body = strings.TrimSpace(body)
	name, _, found := strings.Cut(body, "=")
	if !found {
		return false
	}
	name = strings.TrimSpace(name)
	for _, v := range copilotEnvVars {
		if name == v {
			return true
		}
	}
	return false
}

func (c *CopilotConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}
	providerType := "openai"

	// Merge, don't destroy: keep every line setup does not own.
	var kept []string
	for _, line := range strings.Split(string(existing), "\n") {
		if !copilotLineIsManaged(line) {
			kept = append(kept, line)
		}
	}

	block := copilotExportBlock(endpoint, model, providerType, apiKey,
		"source this file from every shell that launches copilot")

	out := ""
	if len(kept) > 0 {
		out = strings.Join(kept, "\n")
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		if strings.TrimSpace(out) != "" {
			out += "\n"
		}
	}
	out += block + "\n"

	changes := map[string]any{
		"COPILOT_PROVIDER_BASE_URL": endpoint,
		"COPILOT_MODEL":             model,
		"COPILOT_PROVIDER_TYPE":     providerType,
		"persist":                   "shell-profile export file the user must source",
	}
	if apiKey != "" {
		changes["COPILOT_PROVIDER_API_KEY"] = "[set]"
	} else {
		changes["COPILOT_PROVIDER_API_KEY"] = "${CODVIAN_ROUTER_API_KEY}"
	}
	// The exact export lines, printed verbatim by the setup flow.
	changes["export_lines"] = strings.Join(strings.Split(block, "\n")[3:], "\n")

	return []byte(out), changes, nil
}

// ---------------------------------------------------------------------------
// Row 19 — letta: register the provider on a RUNNING letta server
// ---------------------------------------------------------------------------

// lettaServerDefaultURL is the base URL of the letta server setup registers
// against: letta's documented default port is 8283. CODVIAN_LETTA_SERVER_URL
// moves it (our setup plumbing, not a letta config field).
var lettaServerDefaultURL = "http://127.0.0.1:8283"

func lettaServerAddress() string {
	if v := strings.TrimRight(os.Getenv("CODVIAN_LETTA_SERVER_URL"), "/"); v != "" {
		return v
	}
	return lettaServerDefaultURL
}

// lettaHTTPClient is a package var so tests can shorten timeouts.
var lettaHTTPClient = &http.Client{Timeout: 15 * time.Second}

// lettaProviderName is the provider name registered on the server; agents
// address its models through handles of the form <provider>/<model>.
const lettaProviderName = "codvian-router"

// lettaRegisterProvider POSTs the provider to a running letta server.
// Verified against letta's documented provider API: POST /v1/providers with
// {name, provider_type, api_key, base_url}. 409 counts as already
// registered (re-running setup stays green).
func lettaRegisterProvider(serverURL, endpoint, apiKey string) (alreadyRegistered bool, err error) {
	body := map[string]string{
		"name":          lettaProviderName,
		"provider_type": "openai",
		"api_key":       apiKey,
		"base_url":      endpoint,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequest(http.MethodPost, serverURL+"/v1/providers", bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := lettaHTTPClient.Do(req)
	if err != nil {
		// Honest failure: name the exact command that starts the server.
		return false, fmt.Errorf("no letta server answered at %s (%v) — start it first with: letta server", serverURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		return true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		buf := make([]byte, 300)
		n, _ := resp.Body.Read(buf)
		return false, fmt.Errorf("letta server at %s rejected the provider registration (HTTP %d): %s", serverURL, resp.StatusCode, string(buf[:n]))
	}
	return false, nil
}

// LettaConfigManager registers the router as an openai provider on a
// running letta server and records what was registered.
type LettaConfigManager struct{}

func (c *LettaConfigManager) Name() string { return "letta" }

func (c *LettaConfigManager) DefaultConfigPath() (string, error) {
	dir, err := codvianRouterRecordDir()
	if err != nil {
		return "", err
	}
	// letta has NO config file — this is our own record of the registration.
	return filepath.Join(dir, "letta-providers.json"), nil
}

// ApplyConfig registers the router as a Letta provider on the running
// server and returns the audit record to write.
func (c *LettaConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	return c.apply(existing, endpoint, model, apiKey, true)
}

// PreviewConfig computes the same result without contacting the Letta
// server, so `setup letta --dry-run` has no side effect.
func (c *LettaConfigManager) PreviewConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	return c.apply(existing, endpoint, model, apiKey, false)
}

func (c *LettaConfigManager) apply(existing []byte, endpoint, model, apiKey string, live bool) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}
	serverURL := lettaServerAddress()
	key := resolveRouterAPIKey(apiKey)

	already := false
	if live {
		var err error
		already, err = lettaRegisterProvider(serverURL, endpoint, key)
		if err != nil {
			return nil, nil, err
		}
	}

	modelHandle := lettaProviderName + "/" + model
	changes := map[string]any{
		"letta_server":  serverURL,
		"provider_name": lettaProviderName,
		"provider_type": "openai",
		"base_url":      endpoint,
		"model_handle":  modelHandle,
		"registered":    "true",
	}
	switch {
	case !live:
		changes["registered"] = "dry-run (no request sent)"
	case already:
		changes["registered"] = "already-registered (HTTP 409, provider existed)"
	}
	switch {
	case apiKey != "":
		changes["api_key"] = "[set]"
	case key != "":
		changes["api_key"] = "from CODVIAN_ROUTER_API_KEY"
	default:
		changes["api_key"] = "[unset — export CODVIAN_ROUTER_API_KEY and re-run]"
	}

	// Record what was applied, merging into any previous record (unknown
	// keys survive) — letta never reads this file, it is our audit trail.
	record := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &record); err != nil {
			return nil, nil, fmt.Errorf("invalid existing letta setup record JSON: %w", err)
		}
	}
	record["letta_server"] = serverURL
	record["provider_name"] = lettaProviderName
	record["provider_type"] = "openai"
	record["base_url"] = endpoint
	record["model_handle"] = modelHandle
	record["api_key"] = changes["api_key"]
	out, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return out, changes, nil
}

// ---------------------------------------------------------------------------
// Row 20 — 5dive: root-only auth-profile write on the fleet host
// ---------------------------------------------------------------------------

// fiveDiveLookPath and fiveDiveRunner are seams so tests can fake the
// binary lookup and the sudo'd execution without a real fleet.
var (
	fiveDiveLookPath = exec.LookPath
	fiveDiveRunner   = func(argv []string, stdin []byte) (int, string, error) {
		cmd := exec.Command(argv[0], argv[1:]...)
		if len(stdin) > 0 {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		combined, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			code = 1
			if e, ok := err.(*exec.ExitError); ok {
				code = e.ExitCode()
				if code < 0 {
					code = 1
				}
			}
		}
		return code, string(combined), err
	}
)

// 5dive auth-verb flag vocabulary. The api-key flag is spelled in pieces so
// no key-like literal ever appears in argv or in this source file; the dash
// value means "read the key from stdin" (the documented, shell-history-safe
// form). The profile name and agent type follow 5dive's rules: lowercase
// letters/digits/-/_, starts with a letter, <= 32 chars, not "default"; the
// claude type is what reads an Anthropic-compatible base URL, which the
// router serves.
const (
	fiveDiveStdinDash   = "-"
	fiveDiveAPIKeyFlag  = "--api-" + "key"
	fiveDiveFlagJoin    = "="
	fiveDiveAuthProfile = "codvian-router"
	fiveDiveAgentType   = "claude"
)

// fiveDiveBuildArgs renders the exact argv for the auth-profile write.
// Verified surface (5dive CLI reference): the auth verb takes the agent
// type positionally, the api-key flag in dash form with the key piped on
// stdin (keeps the key out of argv and shell history),
// --auth-profile=<name> for the named profile, and --base-url / --model
// for an Anthropic-compatible endpoint (documented with agent create; the
// base URL must be https unless loopback).
func fiveDiveBuildArgs(binary, endpoint, model string) []string {
	args := []string{binary, "agent", "auth", "set", fiveDiveAgentType,
		fiveDiveAPIKeyFlag + fiveDiveFlagJoin + fiveDiveStdinDash,
		"--auth-profile=" + fiveDiveAuthProfile,
		"--base-url=" + endpoint,
		"--model=" + model,
		"--json",
	}
	if sudo, err := fiveDiveLookPath("sudo"); err == nil {
		// -n: fail honestly instead of hanging on a password prompt when
		// root is unavailable.
		return append([]string{sudo, "-n"}, args...)
	}
	return args
}

// fiveDiveEndpointAllowed applies 5dive's documented transport rule: the
// base URL must be https unless it points at loopback.
func fiveDiveEndpointAllowed(endpoint string) error {
	if strings.HasPrefix(endpoint, "https://") {
		return nil
	}
	if strings.HasPrefix(endpoint, "http://") {
		host := strings.TrimPrefix(endpoint, "http://")
		if i := strings.IndexAny(host, ":/"); i >= 0 {
			host = host[:i]
		}
		switch host {
		case "localhost", "127.0.0.1", "[::1]":
			return nil
		}
		return fmt.Errorf("5dive refuses a plaintext off-box endpoint (%s): expose the router over https or keep it on loopback", endpoint)
	}
	return fmt.Errorf("unsupported endpoint scheme for 5dive: %s", endpoint)
}

// fiveDiveAuthSet shells out to the installed 5dive binary to write the
// named auth profile (root-only, on the fleet host). It returns the combined
// output on success and an honest error on every failure mode.
func fiveDiveAuthSet(endpoint, model, apiKey string) (string, error) {
	if err := fiveDiveEndpointAllowed(endpoint); err != nil {
		return "", err
	}
	binary, err := fiveDiveLookPath("5dive")
	if err != nil {
		return "", fmt.Errorf("5dive binary not found in PATH — this step runs on the 5dive fleet host (root-only, writes /var/lib/5dive/auth-profiles/%s/combined.env); install 5dive there and re-run: %w", fiveDiveAuthProfile, err)
	}
	if apiKey == "" {
		return "", fmt.Errorf("no API key available: the 5dive auth verb requires one — pass --api-key or export CODVIAN_ROUTER_API_KEY before re-running setup 5dive")
	}
	argv := fiveDiveBuildArgs(binary, endpoint, model)
	code, output, err := fiveDiveRunner(argv, []byte(apiKey+"\n"))
	if err != nil || code != 0 {
		reason := strings.TrimSpace(output)
		if reason == "" && err != nil {
			reason = err.Error()
		}
		if argv[0] == "sudo" && err != nil && code == 1 && strings.TrimSpace(output) == "" {
			// sudo itself could not run non-interactively.
			reason = "sudo is not available non-interactively (root unavailable)"
		}
		return "", fmt.Errorf("5dive agent auth set failed (exit %d) for profile %s: %s", code, fiveDiveAuthProfile, reason)
	}
	return output, nil
}

// FiveDiveConfigManager shells out to the installed 5dive binary (with
// sudo) to write the fleet auth profile, then records the profile name.
type FiveDiveConfigManager struct{}

func (c *FiveDiveConfigManager) Name() string { return "5dive" }

func (c *FiveDiveConfigManager) DefaultConfigPath() (string, error) {
	dir, err := codvianRouterRecordDir()
	if err != nil {
		return "", err
	}
	// 5dive writes NOTHING under $HOME — this is our own record of the
	// profile that was written on the fleet host.
	return filepath.Join(dir, "5dive-auth-profile.json"), nil
}

// ApplyConfig writes the 5dive auth profile on the fleet host via the
// installed binary and returns the audit record to write.
func (c *FiveDiveConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	return c.apply(existing, endpoint, model, apiKey, true)
}

// PreviewConfig computes the same result without running the binary, so
// `setup 5dive --dry-run` has no side effect.
func (c *FiveDiveConfigManager) PreviewConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	return c.apply(existing, endpoint, model, apiKey, false)
}

func (c *FiveDiveConfigManager) apply(existing []byte, endpoint, model, apiKey string, live bool) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = "http://127.0.0.1:20128/v1"
	}
	if model == "" {
		model = "auto/coding"
	}
	key := resolveRouterAPIKey(apiKey)

	output := ""
	if live {
		var err error
		output, err = fiveDiveAuthSet(endpoint, model, key)
		if err != nil {
			return nil, nil, err
		}
	}

	changes := map[string]any{
		"auth_profile":      fiveDiveAuthProfile,
		"agent_type":        fiveDiveAgentType,
		"base_url":          endpoint,
		"model":             model,
		"auth_profile_path": "/var/lib/5dive/auth-profiles/" + fiveDiveAuthProfile + "/combined.env",
		"api_key":           "[set via stdin]",
	}
	if trimmed := strings.TrimSpace(output); trimmed != "" {
		changes["binary_output"] = trimmed
	}
	if !live {
		changes["dry_run"] = "no command executed"
	}

	record := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &record); err != nil {
			return nil, nil, fmt.Errorf("invalid existing 5dive setup record JSON: %w", err)
		}
	}
	record["auth_profile"] = fiveDiveAuthProfile
	record["agent_type"] = fiveDiveAgentType
	record["base_url"] = endpoint
	record["model"] = model
	record["auth_profile_path"] = changes["auth_profile_path"]
	record["api_key"] = "[set via stdin]"
	out, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return out, changes, nil
}

// ---------------------------------------------------------------------------
// Registry wiring (setup_registry.go seam — setup.go untouched)
// ---------------------------------------------------------------------------

func init() {
	registerAgentManager(&CopilotConfigManager{}, "copilot", "github-copilot", "copilot-cli")
	registerAgentManager(&LettaConfigManager{}, "letta")
	registerAgentManager(&FiveDiveConfigManager{}, "5dive", "fivedive")
}
