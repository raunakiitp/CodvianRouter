// The launch subsystem (lane G34 item 5): `codvian launch TOOLNAME`
// plus `codvian gateway status|keep|stop`.
//
// launch starts one of the 19 coding tools wired through the router
// gateway with a SHORT-LIVED SESSION TOKEN minted per launch: a real
// gateway key issued for this one launch with an explicit ExpiresAt
// the gateway enforces on every request (VerifyGatewayKeyExpired).
// When no gateway is running, launch starts its own headless gateway
// (which loads the minted token from the config) and stops it when
// the tool exits, revoking the token either way. When a gateway IS
// already running, the token is minted on that live gateway via
// POST /admin/keys (with expires_at) and revoked via
// DELETE /admin/keys/{id} when the tool exits — a stored key's raw
// value cannot be recovered from the config, so reuse needs the
// operator's admin key in CODVIAN_ROUTER_GATEWAY_KEY (or
// CODVIAN_ROUTER_API_KEY).
//
// gateway keep runs the tray supervisor in the foreground (the same
// supervisor `codvian tray` uses, without a GUI); gateway status and
// gateway stop read the same PID file and probe the same /healthz.
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
)

// LaunchTool is one coding tool wired through the router gateway:
// Name is the launch name, Binary the executable looked up on PATH,
// Family the wire dialect the tool speaks (openai / anthropic /
// gemini) — the family decides which environment pair is announced
// and is the unit the launch-smoke tests cover.
type LaunchTool struct {
	Name   string
	Binary string
	Family string
}

// launchTools is the 19-tool surface of this lane: the external
// clients the setup system supports, in the supported list's order.
var launchTools = []LaunchTool{
	{Name: "claude", Binary: "claude", Family: "anthropic"},
	{Name: "continue", Binary: "continue", Family: "openai"},
	{Name: "codex", Binary: "codex", Family: "openai"},
	{Name: "opencode", Binary: "opencode", Family: "openai"},
	{Name: "cursor", Binary: "cursor", Family: "openai"},
	{Name: "cline", Binary: "cline", Family: "openai"},
	{Name: "aider", Binary: "aider", Family: "openai"},
	{Name: "gemini", Binary: "gemini", Family: "gemini"},
	{Name: "qwen", Binary: "qwen", Family: "openai"},
	{Name: "goose", Binary: "goose", Family: "openai"},
	{Name: "roo", Binary: "roo", Family: "openai"},
	{Name: "kilo", Binary: "kilo", Family: "openai"},
	{Name: "zcode", Binary: "zcode", Family: "openai"},
	{Name: "forge", Binary: "forge", Family: "openai"},
	{Name: "jcode", Binary: "jcode", Family: "openai"},
	{Name: "codewhale", Binary: "codewhale", Family: "openai"},
	{Name: "droid", Binary: "droid", Family: "openai"},
	{Name: "smelt", Binary: "smelt", Family: "openai"},
	{Name: "grok-build", Binary: "grok-build", Family: "openai"},
}

// LaunchTools returns the launch tool registry.
func LaunchTools() []LaunchTool {
	out := make([]LaunchTool, len(launchTools))
	copy(out, launchTools)
	return out
}

// launchLookPath resolves a tool binary on PATH; a test can swap it
// (production behavior is exactly exec.LookPath).
var launchLookPath = func(name string) (string, error) { return exec.LookPath(name) }

// launchSelfExecutable resolves this binary for spawning the headless
// gateway; a test can swap it (production behavior is os.Executable).
var launchSelfExecutable = os.Executable

// launchEnv builds the environment a launched tool runs with: the
// router as its base URL and the session token as its key, under the
// OpenAI, Anthropic, Gemini-native and CODVIAN names — the same set
// `codvian run` uses, so every wire family is routed.
func launchEnv(baseURL, rawKey, model string) []string {
	return []string{
		"OPENAI_BASE_URL=" + baseURL,
		"OPENAI_API_KEY=" + rawKey,
		"CODVIAN_ROUTER_BASE_URL=" + baseURL,
		"CODVIAN_ROUTER_API_KEY=" + rawKey,
		"CODVIAN_ROUTER_MODEL=" + model,
		"CODVIAN_API_ENDPOINT=" + baseURL,
		"CODVIAN_API_KEY=" + rawKey,
		"CODVIAN_MODEL=" + model,
		"ANTHROPIC_BASE_URL=" + baseURL,
		"ANTHROPIC_API_KEY=" + rawKey,
		"GOOGLE_GEMINI_BASE_URL=" + baseURL,
		"GEMINI_API_KEY=" + rawKey,
	}
}

// gatewayHealthy probes GET /healthz on 127.0.0.1:<port> (2s timeout —
// a probe, not a wait).
func gatewayHealthy(port int) bool {
	return probeHealthOK(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
}

// consumeGlobalFlags strips --config PATH from args and returns the
// remaining args plus the config path (the internal/cli verbs parse
// their own flags; the global config flag is handled here uniformly).
func consumeGlobalFlags(args []string) (rest []string, configPath string) {
	rest = []string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			configPath = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	return rest, configPath
}

// printLaunchHelp prints the launch usage, listing all 19 tools and
// their families. It runs without a terminal.
func printLaunchHelp(w interface{ Write([]byte) (int, error) }) int {
	fmt.Fprintf(w, `codvian launch — start a coding tool through the router gateway

Usage:
  codvian launch TOOLNAME [--model MODEL] [--ttl DURATION] [-- TOOL-ARGS...]

launch resolves TOOLNAME's binary on PATH, mints a short-lived session
token (a real gateway key with an explicit expiry the gateway
enforces), starts a headless gateway when none is running, and runs
the tool with the router as its base URL under the OpenAI, Anthropic,
Gemini-native and CODVIAN variable names. When the tool exits, the
session token is revoked (and the gateway we started is stopped).

Tools (%d, by wire family):
`, len(launchTools))
	byFam := map[string][]string{}
	var fams []string
	for _, t := range launchTools {
		if _, ok := byFam[t.Family]; !ok {
			fams = append(fams, t.Family)
		}
		byFam[t.Family] = append(byFam[t.Family], t.Name)
	}
	for _, f := range fams {
		fmt.Fprintf(w, "  %-9s %s\n", f+":", strings.Join(byFam[f], ", "))
	}
	fmt.Fprintf(w, "\nGateway lifecycle:\n  codvian gateway status   show whether the gateway is running (PID file + /healthz)\n  codvian gateway keep     keep the gateway running in the foreground (restart on unexpected exit)\n  codvian gateway stop     stop the running gateway (supervisor PID file, or /admin/shutdown with a key)\n")
	return 0
}

// RunLaunch is the `codvian launch TOOLNAME` entry point.
func RunLaunch(opts CLIOptions, args []string) int {
	out := opts.outw()
	errOut := opts.errw()
	rest, configPath := consumeGlobalFlags(args)
	if configPath != "" {
		opts.ConfigPath = configPath
	}
	var model, ttlStr string
	var toolArgs []string
	ttl := time.Hour
	passthrough := false
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if passthrough {
			toolArgs = append(toolArgs, a)
			continue
		}
		switch {
		case a == "--":
			passthrough = true
		case a == "--help" || a == "-h":
			return printLaunchHelp(out)
		case a == "--model":
			i++
			if i >= len(rest) {
				fmt.Fprintln(errOut, "codvian launch: --model needs a value")
				return 2
			}
			model = rest[i]
		case a == "--ttl":
			i++
			if i >= len(rest) {
				fmt.Fprintln(errOut, "codvian launch: --ttl needs a duration (e.g. 30m, 1h)")
				return 2
			}
			ttlStr = rest[i]
		default:
			toolArgs = append(toolArgs, a)
		}
	}
	if ttlStr != "" {
		d, err := time.ParseDuration(ttlStr)
		if err != nil || d <= 0 {
			fmt.Fprintf(errOut, "codvian launch: --ttl %q is not a positive duration\n", ttlStr)
			return 2
		}
		ttl = d
	}
	if len(toolArgs) == 0 {
		fmt.Fprintln(errOut, "codvian launch: needs a tool name — codvian launch TOOLNAME (tools: "+launchToolNames()+"; --help lists them)")
		return 2
	}
	toolName := toolArgs[0]
	toolArgs = toolArgs[1:]
	var tool *LaunchTool
	for i := range launchTools {
		if launchTools[i].Name == toolName {
			tool = &launchTools[i]
			break
		}
	}
	if tool == nil {
		fmt.Fprintf(errOut, "codvian launch: unknown tool %q — launchable tools are: %s\n", toolName, launchToolNames())
		return 2
	}

	binary, err := launchLookPath(tool.Binary)
	if err != nil {
		fmt.Fprintf(errOut, "codvian launch: tool %q binary %q not found on PATH — install it first (nothing was launched)\n", toolName, tool.Binary)
		return 1
	}

	cfg, path, err := LoadResolvedConfig(opts)
	if err != nil {
		fmt.Fprintf(errOut, "codvian launch: cannot load config %s: %v\n", path, err)
		return 1
	}
	port, err := GatewayPort(cfg.Listen)
	if err != nil {
		fmt.Fprintf(errOut, "codvian launch: %v\n", err)
		return 1
	}
	if len(cfg.Providers) == 0 {
		fmt.Fprintf(errOut, "codvian launch: no providers configured — the launched tool's requests would fail; run `codvian init --wizard` first to add one\n")
		return 1
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	baseURL := base + "/v1"

	var rawKey string
	var spawnedGateway bool
	var spawnedCmd *exec.Cmd
	var localTokenID string
	var liveTokenID string

	if gatewayHealthy(port) {
		// Reuse the running gateway: mint the session token on the
		// live process (it will not see a config-file-only key).
		adminKey := gatewayKeyFromEnv()
		if adminKey == "" {
			fmt.Fprintf(errOut, "codvian launch: a gateway is already running on 127.0.0.1:%d; minting a session token on it needs an admin gateway key it knows — set CODVIAN_ROUTER_GATEWAY_KEY (or CODVIAN_ROUTER_API_KEY) and re-run, or stop the gateway first (codvian stop --config %s)\n", port, path)
			return 1
		}
		live := NewGatewayClient(base, adminKey)
		exp := time.Now().Add(ttl).UTC().Format(time.RFC3339)
		body, _ := json.Marshal(map[string]any{
			"name":       "launch-" + toolName,
			"scopes":     []string{"chat", "models"},
			"expires_at": exp,
		})
		resp, err := live.Do("POST", "/admin/keys", body)
		if err != nil {
			fmt.Fprintf(errOut, "codvian launch: cannot mint a session token on the running gateway: %v\n", err)
			return 1
		}
		if resp.Status != 201 {
			fmt.Fprintf(errOut, "codvian launch: session token minting failed: HTTP %d %s\n", resp.Status, strings.TrimSpace(string(resp.Body)))
			return 1
		}
		var created struct {
			KeyID      string `json:"key_id"`
			GatewayKey string `json:"gateway_key"`
		}
		if err := json.Unmarshal(resp.Body, &created); err != nil || created.GatewayKey == "" {
			fmt.Fprintf(errOut, "codvian launch: cannot read the minted session token: %v\n", err)
			return 1
		}
		rawKey = created.GatewayKey
		liveTokenID = created.KeyID
		fmt.Fprintf(out, "session token minted on the running gateway (id %s, expires %s)\n", liveTokenID, exp)
	} else {
		// Fresh gateway: issue the short-lived token locally; the
		// spawned headless gateway loads it from the config.
		key, raw, err := config.IssueKey("launch-"+toolName, []string{"chat", "models"}, 0)
		if err != nil {
			fmt.Fprintf(errOut, "codvian launch: cannot issue session token: %v\n", err)
			return 1
		}
		exp := time.Now().Add(ttl).UTC()
		key.ExpiresAt = &exp
		if err := cfg.AddGatewayKey(key); err != nil {
			fmt.Fprintf(errOut, "codvian launch: %v\n", err)
			return 1
		}
		if err := cfg.Save(path); err != nil {
			fmt.Fprintf(errOut, "codvian launch: cannot save config: %v\n", err)
			return 1
		}
		rawKey = raw
		localTokenID = key.ID
		self, err := launchSelfExecutable()
		if err != nil {
			_ = removeLocalToken(path, localTokenID)
			fmt.Fprintf(errOut, "codvian launch: cannot find own binary: %v\n", err)
			return 1
		}
		cmd := exec.Command(self, "--config", path, "serve", "--headless")
		cmd.Stdout = out
		cmd.Stderr = errOut
		cmd.Stdin = nil
		if err := cmd.Start(); err != nil {
			_ = removeLocalToken(path, localTokenID)
			fmt.Fprintf(errOut, "codvian launch: cannot start headless gateway: %v\n", err)
			return 1
		}
		spawnedGateway = true
		spawnedCmd = cmd
		if !waitGatewayHealthy(port, 15*time.Second) {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			_ = removeLocalToken(path, localTokenID)
			fmt.Fprintf(errOut, "codvian launch: headless gateway did not become healthy on 127.0.0.1:%d within 15s — not launching %q\n", port, toolName)
			return 1
		}
		fmt.Fprintf(out, "headless gateway started on 127.0.0.1:%d (session token %s, expires %s, revoked when %s exits)\n", port, localTokenID, exp.Format(time.RFC3339), toolName)
	}

	fmt.Fprintf(out, "launching %s (family %s) through the router gateway at %s\n", toolName, tool.Family, baseURL)
	cmd := exec.Command(binary, toolArgs...)
	cmd.Env = append(os.Environ(), launchEnv(baseURL, rawKey, model)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
			if exitCode < 0 {
				exitCode = 1
			}
		} else {
			fmt.Fprintf(errOut, "codvian launch: cannot run %q: %v\n", toolName, runErr)
			exitCode = 1
		}
	}

	// Revoke the session token, stop the gateway we started.
	if liveTokenID != "" {
		admin := NewGatewayClient(base, gatewayKeyFromEnv())
		if resp, err := admin.Do("DELETE", "/admin/keys/"+liveTokenID, nil); err != nil || resp.Status != 200 && resp.Status != 204 && resp.Status != 202 {
			status := -1
			if resp != nil {
				status = resp.Status
			}
			fmt.Fprintf(errOut, "codvian launch: WARNING: could not revoke session token %s (HTTP %d: %v) — remove it by hand via the dashboard or DELETE /admin/keys/%s\n", liveTokenID, status, err, liveTokenID)
		} else {
			fmt.Fprintf(out, "session token %s revoked\n", liveTokenID)
		}
	}
	if localTokenID != "" {
		if err := removeLocalToken(path, localTokenID); err != nil {
			fmt.Fprintf(errOut, "codvian launch: WARNING: could not revoke the session token %s: %v — remove it by hand\n", localTokenID, err)
		} else {
			fmt.Fprintf(out, "session token %s revoked\n", localTokenID)
		}
	}
	if spawnedCmd != nil {
		_ = terminateProcess(spawnedCmd.Process)
		_, _ = spawnedCmd.Process.Wait()
	}
	if spawnedGateway {
		stopSpawnedGateway(port)
	}
	return exitCode
}

// launchToolNames joins the tool names for messages.
func launchToolNames() string {
	names := make([]string, 0, len(launchTools))
	for _, t := range launchTools {
		names = append(names, t.Name)
	}
	return strings.Join(names, ", ")
}

// removeLocalToken removes a config-file session token by ID.
func removeLocalToken(path, keyID string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	kept := cfg.GatewayKeys[:0]
	removed := false
	for _, k := range cfg.GatewayKeys {
		if k.ID == keyID {
			removed = true
			continue
		}
		kept = append(kept, k)
	}
	if !removed {
		return fmt.Errorf("session token %s was already gone", keyID)
	}
	cfg.GatewayKeys = kept
	return cfg.Save(path)
}

// waitGatewayHealthy polls /healthz up to timeout.
func waitGatewayHealthy(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if gatewayHealthy(port) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return gatewayHealthy(port)
}

// stopSpawnedGateway terminates a gateway this process started (best
// effort; Windows has no cross-process graceful signal).
func stopSpawnedGateway(port int) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && gatewayHealthy(port) {
		time.Sleep(100 * time.Millisecond)
	}
	if gatewayHealthy(port) {
		fmt.Fprintf(os.Stderr, "codvian launch: WARNING: the headless gateway on 127.0.0.1:%d is still running after the launch — stop it with codvian stop\n", port)
	}
}

// signalProcess terminates a process by pid; the platform file
// defines the actual mechanism (SIGTERM on unix, TerminateProcess on
// windows).
func signalProcessByPID(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid pid %d", pid)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return terminateProcess(p)
}
