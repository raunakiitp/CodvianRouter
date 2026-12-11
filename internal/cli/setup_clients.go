// Per-client setup commands (lane G34 item 4): `codvian setup-<client>`.
//
// One command per supported external client (17 in this lane's
// surface). Each command writes that client's REAL router
// configuration — base URL and key — by delegating to the same agent
// config manager `codvian setup <client>` uses (registered by
// cmd/codvian-router through RegisterSetupLookup; no manager logic is
// duplicated here), then prints the exact verification command.
//
// The client's config path comes from the manager's DefaultConfigPath
// and can be overridden with --client-config PATH (also how tests
// point the commands at a fixture config directory).
package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SetupManager is the structural seam the host binary's agent config
// managers satisfy (Name / DefaultConfigPath / ApplyConfig — the same
// three methods the built-in managers implement).
type SetupManager interface {
	Name() string
	DefaultConfigPath() (string, error)
	ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error)
}

// SetupClientLookup resolves one client alias to its real config
// manager. found=false means the alias is unknown; refused=true means
// setup explicitly refuses this alias (refusal names the reason).
// cmd/codvian-router registers the real lookup at startup.
var SetupClientLookup func(alias string) (mgr SetupManager, found bool, refused bool, refusal string)

// setupClientAliases is the 17-client setup-* surface of this lane:
// the built-in external clients, then the registered extras, in the
// order the host binary's supported list reports them.
var setupClientAliases = []string{
	"claude", "continue", "codex", "opencode", "cursor", "cline",
	"aider", "gemini", "qwen", "goose", "roo", "kilo",
	"zcode", "forge", "jcode", "codewhale", "droid",
}

// SetupClientAliases returns the setup-* command surface.
func SetupClientAliases() []string {
	out := make([]string, len(setupClientAliases))
	copy(out, setupClientAliases)
	return out
}

// setupClientEndpoint resolves the router endpoint for the client
// config: --endpoint wins, then the running config's listen port,
// then the documented default.
func setupClientEndpoint(opts CLIOptions, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if cfg, _, err := LoadResolvedConfig(opts); err == nil && cfg.Listen != "" {
		if port, err := GatewayPort(cfg.Listen); err == nil {
			return fmt.Sprintf("http://127.0.0.1:%d/v1", port)
		}
	}
	return "http://127.0.0.1:20128/v1"
}

// RunSetupClient executes `codvian setup-<client>`. client is the
// alias after the "setup-" prefix; args are the flags. Every flag is
// parsed here (the host binary passes them through untouched).
func RunSetupClient(opts CLIOptions, client string, args []string) int {
	out := opts.outw()
	errOut := opts.errw()
	args, configPath := consumeGlobalFlags(args)
	if configPath != "" {
		opts.ConfigPath = configPath
	}
	var model, endpoint, apiKey, apiKeyEnv, clientCfg string
	dryRun := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-h":
			printSetupClientHelp(out, client)
			return 0
		case a == "--model":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian setup-"+client+": --model needs a value")
				return 2
			}
			model = args[i]
		case a == "--endpoint":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian setup-"+client+": --endpoint needs a value")
				return 2
			}
			endpoint = args[i]
		case a == "--api-key":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian setup-"+client+": --api-key needs a value")
				return 2
			}
			apiKey = args[i]
		case a == "--api-key-env":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian setup-"+client+": --api-key-env needs the NAME of an environment variable")
				return 2
			}
			apiKeyEnv = args[i]
		case a == "--client-config":
			i++
			if i >= len(args) {
				fmt.Fprintln(errOut, "codvian setup-"+client+": --client-config needs a path")
				return 2
			}
			clientCfg = args[i]
		case a == "--dry-run":
			dryRun = true
		default:
			fmt.Fprintf(errOut, "codvian setup-%s: unknown argument %q (supported: --model, --endpoint, --api-key, --api-key-env, --client-config, --dry-run, --help)\n", client, a)
			return 2
		}
	}
	if apiKey == "" && apiKeyEnv != "" {
		apiKey = os.Getenv(apiKeyEnv)
		if apiKey == "" {
			fmt.Fprintf(errOut, "codvian setup-%s: environment variable %s is empty — set it to the gateway key this client should use\n", client, apiKeyEnv)
			return 1
		}
	}
	if SetupClientLookup == nil {
		fmt.Fprintln(errOut, "codvian setup-"+client+": no setup manager lookup is wired — the host binary must call RegisterSetupLookup first")
		return 1
	}
	mgr, found, refused, refusal := SetupClientLookup(client)
	if !found {
		fmt.Fprintf(errOut, "codvian setup-%s: unknown client — the setup-* surface is: %s\n", client, strings.Join(setupClientAliases, ", "))
		return 2
	}
	if refused {
		fmt.Fprintf(errOut, "codvian setup-%s: %s cannot be configured by this command: %s\n", client, client, refusal)
		return 2
	}

	cfgTarget := opts.ClientConfig
	if clientCfg != "" {
		cfgTarget = clientCfg
	}
	if cfgTarget == "" {
		p, err := mgr.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(errOut, "codvian setup-%s: cannot resolve config path for %s: %v\n", client, mgr.Name(), err)
			return 1
		}
		cfgTarget = p
	}

	ep := setupClientEndpoint(opts, endpoint)

	var existing []byte
	if data, err := os.ReadFile(cfgTarget); err == nil {
		existing = data
	}

	merged, changes, err := mgr.ApplyConfig(existing, ep, model, apiKey)
	if err != nil {
		fmt.Fprintf(errOut, "codvian setup-%s: cannot generate configuration: %v\n", client, err)
		return 1
	}

	if dryRun {
		fmt.Fprintf(out, "=== DRY RUN: %s configuration (%s) ===\n", mgr.Name(), cfgTarget)
		fmt.Fprintf(out, "Proposed changes:\n")
		for _, k := range sortedKeys(changes) {
			fmt.Fprintf(out, "  + %s: %v\n", k, changes[k])
		}
		fmt.Fprintf(out, "\nProposed config contents:\n%s\n", string(merged))
		return 0
	}

	// Back up an existing client config before overwriting, exactly
	// like `codvian setup` does.
	if len(existing) > 0 {
		bak := cfgTarget + ".bak"
		_ = os.WriteFile(bak, existing, 0o600)
		stamp := fmt.Sprintf("%s.%d", bak, time.Now().Unix())
		_ = os.WriteFile(stamp, existing, 0o600)
	}
	if err := os.MkdirAll(filepath.Dir(cfgTarget), 0o700); err != nil {
		fmt.Fprintf(errOut, "codvian setup-%s: cannot create config directory: %v\n", client, err)
		return 1
	}
	if err := os.WriteFile(cfgTarget, merged, 0o600); err != nil {
		fmt.Fprintf(errOut, "codvian setup-%s: cannot write configuration to %s: %v\n", client, cfgTarget, err)
		return 1
	}

	fmt.Fprintf(out, "Successfully configured %s to use Codvian Router!\n", mgr.Name())
	fmt.Fprintf(out, "Config file: %s\n", cfgTarget)
	if len(existing) > 0 {
		fmt.Fprintf(out, "Backup created: %s.bak\n", cfgTarget)
	}
	fmt.Fprintf(out, "Applied settings:\n")
	for _, k := range sortedKeys(changes) {
		fmt.Fprintf(out, "  - %s: %v\n", k, changes[k])
	}
	base := strings.TrimSuffix(ep, "/v1")
	if apiKey != "" && !strings.Contains(string(merged), apiKey) && !strings.Contains(string(merged), "api_key_env") {
		// The manager keeps the key outside its config file (env-var
		// delivery); say so instead of implying the file carries it.
		fmt.Fprintf(out, "Key delivery: the %s manager stores the gateway key outside its config file — set it in the client's environment (e.g. export CODVIAN_API_KEY=<gateway key>)\n", mgr.Name())
	}
	fmt.Fprintf(out, "\nVerify with:\n")
	fmt.Fprintf(out, "  curl -s %s/healthz\n", base)
	fmt.Fprintf(out, "  curl -s -H \"Authorization: Bearer $CODVIAN_API_KEY\" %s/v1/models\n", base)
	fmt.Fprintf(out, "or run: codvian health\n")
	return 0
}

// printSetupClientHelp prints the per-command help.
func printSetupClientHelp(out interface{ Write([]byte) (int, error) }, client string) {
	fmt.Fprintf(out, "codvian setup-%s — write the real router configuration (base URL and key) for the %s client\n", client, client)
	fmt.Fprintf(out, "\nUsage:\n  codvian setup-%s [--model M] [--endpoint E] [--api-key KEY | --api-key-env NAME] [--client-config PATH] [--dry-run]\n", client)
	fmt.Fprintf(out, "\nThe client config path defaults to the manager's own default; --client-config overrides it.\n")
}

// sortedKeys returns the map keys in stable order so output is
// deterministic.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// RunSetupHelp is the `codvian setup --help` path: it prints the
// setup usage with one line per setup-<client> command in the 17-client
// surface. The cmd/codvian-router test pins the exact count.
func RunSetupHelp(opts CLIOptions) int {
	out := opts.outw()
	fmt.Fprintf(out, "codvian setup — one-command guided configuration for an AI coding agent\n")
	fmt.Fprintf(out, "\nUsage:\n  codvian setup [agent] [--model M] [--endpoint E] [--dry-run] [--revert]\n\nPer-client commands (each writes that client's real router configuration and prints the verification command):\n")
	for _, alias := range setupClientAliases {
		fmt.Fprintf(out, "  setup-%s\n", alias)
	}
	fmt.Fprintf(out, "\nEvery command accepts: --model M, --endpoint E, --api-key KEY | --api-key-env NAME, --client-config PATH, --dry-run.\n")
	fmt.Fprintf(out, "`codvian setup <agent>` supports the full agent list (`setup --list`); the per-client commands above are the dedicated surface.\n")
	return 0
}
