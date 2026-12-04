package main

// Tests for the Group A rows 13-17 setup managers (setup_ga3.go). Fresh-write
// and merge tests obtain each manager through the registry seam
// (getAgentManager), so removing a manager from the init() registration makes
// its test fail (recorded removal runs).

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func ga3ManagerFor(t *testing.T, alias string) AgentConfigManager {
	t.Helper()
	m, err := getAgentManager(alias)
	if err != nil {
		t.Fatalf("getAgentManager(%q): %v", alias, err)
	}
	return m
}

func ga3CountLine(s, line string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if l == line {
			n++
		}
	}
	return n
}

func ga3MustContain(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Fatalf("output missing %q:\n%s", w, got)
		}
	}
}

func TestSetupGA3Registrations(t *testing.T) {
	cases := []struct{ alias, name string }{
		{"hermes", "hermes"},
		{"hermes-agent", "hermes"},
		{"openclaw", "openclaw"},
		{"interpreter", "interpreter"},
		{"omp", "omp"},
		{"prime-agent", "prime-agent"},
	}
	for _, tc := range cases {
		m, err := getAgentManager(tc.alias)
		if err != nil {
			t.Fatalf("getAgentManager(%q): %v", tc.alias, err)
		}
		if m.Name() != tc.name {
			t.Fatalf("alias %q manager Name() = %q, want %q", tc.alias, m.Name(), tc.name)
		}
	}
	list := supportedAgentList()
	pos := -1
	for _, w := range []string{"hermes", "hermes-agent", "openclaw", "interpreter", "omp", "prime-agent"} {
		idx := -1
		for i, a := range list {
			if a == w {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("supportedAgentList() missing %q: %v", w, list)
		}
		if idx <= pos {
			t.Fatalf("alias %q out of registration order: %v", w, list)
		}
		pos = idx
	}
}

// --- row 13: hermes -----------------------------------------------------------

func TestSetupGA3HermesFreshWrite(t *testing.T) {
	m := ga3ManagerFor(t, "hermes")
	out, changes, err := m.ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	ga3MustContain(t, string(out),
		"providers:\n",
		"  codvian:\n",
		"    base_url: \"http://127.0.0.1:20128/v1\"\n",
		"    key_env: \"CODVIAN_ROUTER_API_KEY\"\n",
		"    model: \"auto/coding\"\n",
		"    discover_models: true\n",
		"      \"auto/coding\": {}\n",
		"model:\n",
		"  default: \"auto/coding\"\n",
		"  api_mode: chat_completions\n",
		"  provider: codvian\n",
	)
	if strings.Contains(string(out), "api_key:") {
		t.Fatalf("hermes config must not carry an inline api_key field:\n%s", out)
	}
	if _, ok := changes["providers.codvian.key_env"]; !ok {
		t.Fatalf("changes missing providers.codvian.key_env: %v", changes)
	}
	if _, ok := changes["model.default"]; !ok {
		t.Fatalf("changes missing model.default: %v", changes)
	}
}

func TestSetupGA3HermesInlineKeyNeverWritten(t *testing.T) {
	m := ga3ManagerFor(t, "hermes")
	out, changes, err := m.ApplyConfig(nil, "http://127.0.0.1:9/v1", "glm-x", "sk-SECRET-INLINE")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	if strings.Contains(s, "sk-SECRET-INLINE") {
		t.Fatalf("inline key leaked into the config:\n%s", s)
	}
	if strings.Contains(s, "api_key:") {
		t.Fatalf("inline api_key field written:\n%s", s)
	}
	ga3MustContain(t, s,
		"    base_url: \"http://127.0.0.1:9/v1\"\n",
		"    model: \"glm-x\"\n",
		"    key_env: \"CODVIAN_ROUTER_API_KEY\"\n",
	)
	if note, ok := changes["api_key"]; !ok {
		t.Fatalf("inline key must be recorded as ignored: %v", changes)
	} else if !strings.Contains(note.(string), "ignored") {
		t.Fatalf("ignored note malformed: %v", note)
	}
}

func TestSetupGA3HermesMergeKeepsUserSettings(t *testing.T) {
	m := ga3ManagerFor(t, "hermes")
	existing := strings.Join([]string{
		"# user config",
		"providers:",
		"  acme:",
		"    name: Acme Cloud",
		"    base_url: \"https://acme.example/v1\"",
		"    key_env: \"ACME_KEY\"",
		"    models:",
		"      \"acme-large\": {}",
		"model:",
		"  default: \"acme-large\"",
		"  base_url: \"https://keep.example/v1\"",
		"",
	}, "\n")
	out, _, err := m.ApplyConfig([]byte(existing), "http://127.0.0.1:20128/v1", "auto/coding", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	ga3MustContain(t, s,
		"# user config",
		"  acme:",
		"    name: Acme Cloud",
		"    base_url: \"https://acme.example/v1\"",
		"    key_env: \"ACME_KEY\"",
		"      \"acme-large\": {}",
		"  base_url: \"https://keep.example/v1\"",
		"  codvian:",
		"    base_url: \"http://127.0.0.1:20128/v1\"",
		"    key_env: \"CODVIAN_ROUTER_API_KEY\"",
		"  default: \"auto/coding\"",
		"  api_mode: chat_completions",
		"  provider: codvian",
	)
	if n := ga3CountLine(s, "providers:"); n != 1 {
		t.Fatalf("providers: appears %d times, want 1:\n%s", n, s)
	}
	if n := ga3CountLine(s, "model:"); n != 1 {
		t.Fatalf("model: appears %d times, want 1:\n%s", n, s)
	}
	if n := ga3CountLine(s, "  default: \"acme-large\""); n != 0 {
		t.Fatalf("old default model survived the setup overwrite:\n%s", s)
	}
}

func TestSetupGA3HermesDefaultPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "lapp"))
	m := ga3ManagerFor(t, "hermes")
	p, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	want := filepath.Join(dir, ".hermes", "config.yaml")
	if runtime.GOOS == "windows" {
		want = filepath.Join(dir, "lapp", "hermes", "config.yaml")
	}
	if p != want {
		t.Fatalf("DefaultConfigPath = %q, want %q", p, want)
	}
}

// --- row 14: openclaw ---------------------------------------------------------

func TestSetupGA3OpenClawFreshWrite(t *testing.T) {
	m := ga3ManagerFor(t, "openclaw")
	out, changes, err := m.ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("openclaw output is not valid JSON/JSON5: %v\n%s", err, out)
	}
	prov := ga3AsMap(ga3AsMap(ga3AsMap(cfg["models"])["providers"])["codvian"])
	if prov == nil {
		t.Fatalf("models.providers.codvian missing: %s", out)
	}
	checks := map[string]string{
		"baseUrl": "http://127.0.0.1:20128/v1",
		"apiKey":  "${CODVIAN_ROUTER_API_KEY}",
		"auth":    "api-key",
		"api":     "openai-completions",
	}
	for k, want := range checks {
		if prov[k] != want {
			t.Fatalf("models.providers.codvian.%s = %v, want %q", k, prov[k], want)
		}
	}
	ms, _ := prov["models"].([]any)
	if len(ms) != 1 || ga3AsMap(ms[0])["id"] != "auto/coding" {
		t.Fatalf("codvian models list = %v, want one entry id auto/coding", prov["models"])
	}
	prim := ga3AsMap(ga3AsMap(ga3AsMap(cfg["agents"])["defaults"])["model"])["primary"]
	if prim != "codvian/auto/coding" {
		t.Fatalf("agents.defaults.model.primary = %v, want codvian/auto/coding", prim)
	}
	if _, ok := changes["agents.defaults.model.primary"]; !ok {
		t.Fatalf("changes missing agents.defaults.model.primary: %v", changes)
	}
}

func TestSetupGA3OpenClawMergeJSON5KeepsUserSettings(t *testing.T) {
	m := ga3ManagerFor(t, "openclaw")
	existing := strings.Join([]string{
		"{",
		"  // user config",
		"  models: {",
		"    providers: {",
		"      acme: {",
		"        baseUrl: 'https://acme.example/v1', // user provider",
		"        apiKey: \"ACME\",",
		"        api: \"openai-completions\",",
		"        models: [{ id: 'acme-large', contextWindow: 128000, maxTokens: 8192 },],",
		"      },",
		"    },",
		"  },",
		"}",
	}, "\n")
	out, _, err := m.ApplyConfig([]byte(existing), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig on JSON5 input: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("merged output is not valid JSON/JSON5: %v\n%s", err, out)
	}
	providers := ga3AsMap(ga3AsMap(cfg["models"])["providers"])
	acme := ga3AsMap(providers["acme"])
	if acme == nil {
		t.Fatalf("user provider acme was destroyed: %s", out)
	}
	if acme["baseUrl"] != "https://acme.example/v1" {
		t.Fatalf("user baseUrl lost: %v", acme["baseUrl"])
	}
	am, _ := acme["models"].([]any)
	if len(am) != 1 || ga3AsMap(am[0])["contextWindow"] != float64(128000) {
		t.Fatalf("user model entry lost: %v", acme["models"])
	}
	if providers["codvian"] == nil {
		t.Fatalf("codvian provider missing after merge: %s", out)
	}
}

func TestSetupGA3OpenClawRejectsBrokenJSON5(t *testing.T) {
	m := ga3ManagerFor(t, "openclaw")
	if _, _, err := m.ApplyConfig([]byte("{ not json5 "), "", "", ""); err == nil {
		t.Fatal("expected an error for unparseable existing config")
	}
}

// --- row 15: interpreter --------------------------------------------------------

func TestSetupGA3InterpreterFreshWrite(t *testing.T) {
	m := ga3ManagerFor(t, "interpreter")
	out, changes, err := m.ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	ga3MustContain(t, string(out),
		"model_provider = \"codvian\"\n",
		"model = \"auto/coding\"\n",
		"[model_providers.codvian]\n",
		"base_url = \"http://127.0.0.1:20128/v1\"\n",
		"env_key = \"CODVIAN_ROUTER_API_KEY\"\n",
		"wire_api = \"chat\"\n",
	)
	if _, ok := changes["model_providers.codvian.env_key"]; !ok {
		t.Fatalf("changes missing model_providers.codvian.env_key: %v", changes)
	}
}

func TestSetupGA3InterpreterMergeKeepsUserTOML(t *testing.T) {
	m := ga3ManagerFor(t, "interpreter")
	existing := strings.Join([]string{
		"# user config",
		"model_provider = \"acme\"",
		"model = \"acme-large\"",
		"",
		"[model_providers.acme]",
		"base_url = \"https://acme.example/v1\"",
		"env_key = \"ACME_KEY\"",
		"wire_api = \"chat\"",
		"",
		"[model_providers.acme.extra]",
		"flag = true",
		"",
	}, "\n")
	out, _, err := m.ApplyConfig([]byte(existing), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	ga3MustContain(t, s,
		"# user config",
		"model_provider = \"codvian\"",
		"model = \"auto/coding\"",
		"[model_providers.acme]",
		"base_url = \"https://acme.example/v1\"",
		"env_key = \"ACME_KEY\"",
		"[model_providers.acme.extra]",
		"flag = true",
		"[model_providers.codvian]",
		"env_key = \"CODVIAN_ROUTER_API_KEY\"",
	)
	if n := ga3CountLine(s, "model_provider = \"acme\""); n != 0 {
		t.Fatalf("old model_provider survived:\n%s", s)
	}
}

// --- row 16: omp -----------------------------------------------------------------

func TestSetupGA3OmpFreshWrite(t *testing.T) {
	m := ga3ManagerFor(t, "omp")
	out, changes, err := m.ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	ga3MustContain(t, string(out),
		"providers:\n",
		"  codvian:\n",
		"    baseUrl: \"http://127.0.0.1:20128/v1\"\n",
		"    api: openai-completions\n",
		"    apiKey: \"CODVIAN_ROUTER_API_KEY\"\n",
		"      - id: \"auto/coding\"\n",
	)
	if _, ok := changes["providers.codvian.apiKey"]; !ok {
		t.Fatalf("changes missing providers.codvian.apiKey: %v", changes)
	}
}

func TestSetupGA3OmpMergeKeepsUserProviders(t *testing.T) {
	m := ga3ManagerFor(t, "omp")
	existing := strings.Join([]string{
		"providers:",
		"  acme:",
		"    baseUrl: \"https://acme.example/v1\"",
		"    apiKey: \"ACME_KEY\"",
		"    models:",
		"      - id: \"acme-large\"",
		"        contextWindow: 128000",
		"        maxTokens: 8192",
		"",
	}, "\n")
	out, _, err := m.ApplyConfig([]byte(existing), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	ga3MustContain(t, s,
		"  acme:",
		"    baseUrl: \"https://acme.example/v1\"",
		"    apiKey: \"ACME_KEY\"",
		"      - id: \"acme-large\"",
		"        contextWindow: 128000",
		"        maxTokens: 8192",
		"  codvian:",
		"    baseUrl: \"http://127.0.0.1:20128/v1\"",
	)
	if n := ga3CountLine(s, "providers:"); n != 1 {
		t.Fatalf("providers: appears %d times, want 1:\n%s", n, s)
	}
	if strings.Count(s, "- id: \"auto/coding\"") != 1 {
		t.Fatalf("router model id not present exactly once:\n%s", s)
	}
}

func TestSetupGA3OmpExistingRouterProviderMerged(t *testing.T) {
	m := ga3ManagerFor(t, "omp")
	existing := strings.Join([]string{
		"providers:",
		"  codvian:",
		"    baseUrl: \"https://old.example/v1\"",
		"    models:",
		"      - id: \"old-model\"",
		"        contextWindow: 4096",
		"",
	}, "\n")
	out, _, err := m.ApplyConfig([]byte(existing), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	s := string(out)
	ga3MustContain(t, s,
		"    baseUrl: \"http://127.0.0.1:20128/v1\"",
		"    api: openai-completions",
		"    apiKey: \"CODVIAN_ROUTER_API_KEY\"",
		"      - id: \"old-model\"",
		"        contextWindow: 4096",
		"- id: \"auto/coding\"",
	)
	if strings.Count(s, "baseUrl:") != 1 {
		t.Fatalf("baseUrl duplicated:\n%s", s)
	}
}

func TestSetupGA3OmpDefaultPath(t *testing.T) {
	home := isolateUserDirs(t)
	m := ga3ManagerFor(t, "omp")
	p, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	want := filepath.Join(home, ".omp", "agent", "models.yml")
	if p != want {
		t.Fatalf("DefaultConfigPath = %q, want %q", p, want)
	}
}

// --- row 17: prime-agent ----------------------------------------------------------

func TestSetupGA3PrimeAgentFreshWrite(t *testing.T) {
	m := ga3ManagerFor(t, "prime-agent")
	out, changes, err := m.ApplyConfig(nil, "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("prime-agent output is not valid JSON: %v\n%s", err, out)
	}
	prov := ga3AsMap(ga3AsMap(cfg["providers"])["codvian"])
	if prov == nil {
		t.Fatalf("providers.codvian missing: %s", out)
	}
	if prov["baseUrl"] != "http://127.0.0.1:20128/v1" {
		t.Fatalf("baseUrl = %v", prov["baseUrl"])
	}
	if prov["api"] != "openai-completions" {
		t.Fatalf("api = %v", prov["api"])
	}
	if prov["apiKey"] != "CODVIAN_ROUTER_API_KEY" {
		t.Fatalf("apiKey must be the env-var name, got %v", prov["apiKey"])
	}
	ms, _ := prov["models"].([]any)
	if len(ms) != 1 || ga3AsMap(ms[0])["id"] != "auto/coding" {
		t.Fatalf("models list = %v", prov["models"])
	}
	if _, ok := changes["providers.codvian.apiKey"]; !ok {
		t.Fatalf("changes missing providers.codvian.apiKey: %v", changes)
	}
}

func TestSetupGA3PrimeAgentMergeKeepsUserProviders(t *testing.T) {
	m := ga3ManagerFor(t, "prime-agent")
	existing := `{"providers":{"acme":{"baseUrl":"https://acme.example/v1","api":"openai-completions","apiKey":"ACME_KEY","models":[{"id":"acme-large","contextWindow":128000,"maxTokens":8192}]}}}`
	out, _, err := m.ApplyConfig([]byte(existing), "", "", "")
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("merged output invalid JSON: %v", err)
	}
	providers := ga3AsMap(cfg["providers"])
	acme := ga3AsMap(providers["acme"])
	if acme == nil || acme["baseUrl"] != "https://acme.example/v1" || acme["apiKey"] != "ACME_KEY" {
		t.Fatalf("user provider acme damaged: %v", providers["acme"])
	}
	am, _ := acme["models"].([]any)
	if len(am) != 1 || ga3AsMap(am[0])["contextWindow"] != float64(128000) {
		t.Fatalf("user model entry damaged: %v", acme["models"])
	}
	if providers["codvian"] == nil {
		t.Fatalf("codvian provider missing: %s", out)
	}
}

func TestSetupGA3PrimeAgentPaths(t *testing.T) {
	home := isolateUserDirs(t)
	t.Setenv("PRIME_AGENT_CODING_AGENT_DIR", "")
	m := ga3ManagerFor(t, "prime-agent")
	p, err := m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if want := filepath.Join(home, ".prime", "agent", "models.json"); p != want {
		t.Fatalf("DefaultConfigPath = %q, want %q", p, want)
	}
	override := t.TempDir()
	t.Setenv("PRIME_AGENT_CODING_AGENT_DIR", override)
	p, err = m.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath with override: %v", err)
	}
	if want := filepath.Join(override, "models.json"); p != want {
		t.Fatalf("DefaultConfigPath with PRIME_AGENT_CODING_AGENT_DIR = %q, want %q", p, want)
	}
}

// --- cross-cutting: pi fork managers must never touch ~/.pi/agent/ ----------------

func TestSetupGA3PiForksNeverWritePiDir(t *testing.T) {
	for _, alias := range []string{"omp", "prime-agent"} {
		t.Run(alias, func(t *testing.T) {
			home := isolateUserDirs(t)
			t.Setenv("PRIME_AGENT_CODING_AGENT_DIR", "")
			var out, errOut bytes.Buffer
			if code := runSetupIO(options{}, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("runSetupIO(%s) exit %d: %s", alias, code, errOut.String())
			}
			piDir := filepath.Join(home, ".pi", "agent")
			if _, err := os.Stat(piDir); !os.IsNotExist(err) {
				t.Fatalf("%s setup touched %s", alias, piDir)
			}
			p, err := ga3ManagerFor(t, alias).DefaultConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(p, home) {
				t.Fatalf("%s config path %q escapes the isolated home %q", alias, p, home)
			}
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("%s setup did not write %s: %v", alias, p, err)
			}
		})
	}
}

// --- shared entry-point checks: dry-run writes nothing, revert restores ----------

func TestSetupGA3DryRunWritesNothing(t *testing.T) {
	for _, alias := range []string{"hermes", "openclaw", "interpreter", "omp", "prime-agent"} {
		t.Run(alias, func(t *testing.T) {
			home := isolateUserDirs(t)
			t.Setenv("LOCALAPPDATA", filepath.Join(home, "lapp"))
			t.Setenv("PRIME_AGENT_CODING_AGENT_DIR", "")
			var out, errOut bytes.Buffer
			if code := runSetupIO(options{dryRun: true}, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("dry-run exit %d: %s", code, errOut.String())
			}
			if !strings.Contains(out.String(), "DRY RUN") {
				t.Fatalf("dry-run banner missing:\n%s", out.String())
			}
			p, err := ga3ManagerFor(t, alias).DefaultConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("dry-run wrote %s", p)
			}
		})
	}
}

func TestSetupGA3RevertRestoresBackup(t *testing.T) {
	seeds := map[string]string{
		"hermes":      "# user config\nproviders:\n  acme:\n    base_url: \"https://acme.example/v1\"\n    key_env: \"ACME_KEY\"\n",
		"openclaw":    "{\n  // user config\n  models: { providers: { acme: { baseUrl: \"https://acme.example/v1\" }, }, },\n}\n",
		"interpreter": "# user config\nmodel_provider = \"acme\"\n\n[model_providers.acme]\nbase_url = \"https://acme.example/v1\"\n",
		"omp":         "providers:\n  acme:\n    baseUrl: \"https://acme.example/v1\"\n    models:\n      - id: \"acme-large\"\n",
		"prime-agent": "{\"providers\":{\"acme\":{\"baseUrl\":\"https://acme.example/v1\",\"api\":\"openai-completions\",\"apiKey\":\"ACME_KEY\",\"models\":[{\"id\":\"acme-large\"}]}}}\n",
	}
	for alias, seed := range seeds {
		t.Run(alias, func(t *testing.T) {
			home := isolateUserDirs(t)
			t.Setenv("LOCALAPPDATA", filepath.Join(home, "lapp"))
			t.Setenv("PRIME_AGENT_CODING_AGENT_DIR", "")
			p, err := ga3ManagerFor(t, alias).DefaultConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(seed), 0o600); err != nil {
				t.Fatal(err)
			}

			var out, errOut bytes.Buffer
			if code := runSetupIO(options{}, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("setup exit %d: %s", code, errOut.String())
			}
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) == seed {
				t.Fatalf("setup changed nothing in %s", p)
			}
			bak, err := os.ReadFile(p + ".bak")
			if err != nil {
				t.Fatalf("backup missing: %v", err)
			}
			if string(bak) != seed {
				t.Fatalf("backup mismatch:\n%s", bak)
			}

			out.Reset()
			errOut.Reset()
			if code := runSetupIO(options{revert: true}, []string{alias}, &out, &errOut); code != 0 {
				t.Fatalf("revert exit %d: %s", code, errOut.String())
			}
			got, err = os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != seed {
				t.Fatalf("revert did not restore the user config:\n%s", got)
			}
		})
	}
}
