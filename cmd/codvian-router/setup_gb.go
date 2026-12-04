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
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	if custom := os.Getenv("CODEVN_COPILOT_ENV_FILE"); custom != "" {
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
// Registry wiring (setup_registry.go seam — setup.go untouched)
// ---------------------------------------------------------------------------

func init() {
	registerAgentManager(&CopilotConfigManager{}, "copilot", "github-copilot", "copilot-cli")
}

