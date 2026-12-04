package main

// Group A rows 13-17 (setup breadth): config-file managers registered
// through the extra-manager registry seam (setup_registry.go). setup.go and
// setup_registry.go are NOT touched; each manager registers itself in init().
//
// Row 13 hermes       — ~/.hermes/config.yaml (Windows: %LOCALAPPDATA%\hermes\config.yaml)
//                       Providers entries (base_url, key_env, model, discover_models,
//                       models map) plus the top-level model block (default, api_mode
//                       chat_completions, provider). Schema verified against the config
//                       written by the installed Hermes binary, which has no inline
//                       api_key field — provider keys are read through key_env only.
// Row 14 openclaw     — ~/.openclaw/openclaw.json (JSON5: comments, trailing
//                       commas, single-quoted strings and unquoted keys are
//                       tolerated on read); models.providers.<name> with
//                       apiKey stored as ${VAR} and agents.defaults.model.primary.
// Row 15 interpreter  — ~/.openinterpreter/config.toml (Rust build):
//                       [model_providers.<name>] (base_url, env_key, wire_api="chat")
//                       plus top-level model_provider and model.
// Row 16 omp          — ~/.omp/agent/models.yml (pi fork, OWN dir; never
//                       ~/.pi/agent/): providers.<name> (baseUrl, api, apiKey
//                       as env-var NAME, models[] list).
// Row 17 prime-agent  — ~/.prime/agent/models.json (pi fork, OWN dir;
//                       PRIME_AGENT_CODING_AGENT_DIR overrides the dir):
//                       same provider shape as pi.
//
// Every ApplyConfig MERGES: user settings in `existing` survive untouched
// except for the router keys listed in the returned changes map. Keys are
// stored as env-var NAMES wherever the tool supports one (hermes, openclaw,
// interpreter, omp, prime-agent all do), never inline.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

func init() {
	registerAgentManager(&HermesConfigManager{}, "hermes", "hermes-agent")
	registerAgentManager(&OpenClawConfigManager{}, "openclaw")
	registerAgentManager(&InterpreterConfigManager{}, "interpreter")
	registerAgentManager(&OmpConfigManager{}, "omp")
	registerAgentManager(&PrimeAgentConfigManager{}, "prime-agent")
}

const (
	ga3DefaultEndpoint = "http://127.0.0.1:20128/v1"
	ga3DefaultModel    = "auto/coding"
	ga3KeyEnvVar       = "CODVIAN_ROUTER_API_KEY"
	ga3ProviderName    = "codvian"
	ga3WireOpenAI      = "openai-completions"
)

// ga3Quote renders s as a double-quoted scalar for YAML/TOML output.
func ga3Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString("\\\"")
		case '\\':
			b.WriteString("\\\\")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// --- shared JSON map helpers -------------------------------------------------

func ga3AsMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// --- row 13: hermes -----------------------------------------------------------

// HermesConfigManager manages ~/.hermes/config.yaml for the Hermes Agent
// (one product answering to the catalog aliases hermes and hermes-agent).
// Windows path is %LOCALAPPDATA%\hermes\config.yaml per the installed binary.
type HermesConfigManager struct{}

func (h *HermesConfigManager) Name() string { return "hermes" }

func (h *HermesConfigManager) DefaultConfigPath() (string, error) {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "hermes", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".hermes", "config.yaml"), nil
}

func (h *HermesConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga3DefaultEndpoint
	}
	if model == "" {
		model = ga3DefaultModel
	}
	out, err := ga3ApplyHermesYAML(existing, endpoint, model)
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]any{
		"providers." + ga3ProviderName + ".base_url": endpoint,
		"providers." + ga3ProviderName + ".key_env":  ga3KeyEnvVar,
		"providers." + ga3ProviderName + ".model":    model,
		"model.default":  model,
		"model.api_mode": "chat_completions",
		"model.provider": ga3ProviderName,
	}
	if apiKey != "" {
		// Hermes reads provider keys only through key_env (the installed
		// binary's config has no inline api_key field), so an inline key is
		// never written; it must go into the key env var instead.
		changes["api_key"] = "[ignored: hermes reads provider keys through key_env only]"
	}
	return out, changes, nil
}

// --- shared YAML line-editing helpers (no yaml dependency in this tree) -------
//
// The editors below work line-by-line and surgically: they locate top-level
// and child mapping blocks by indentation, replace only the values of the
// router keys, and insert missing blocks — every other line of the user's
// file (comments, blank lines, unknown keys) is preserved verbatim.

func ga3YAMLLines(existing []byte) []string {
	raw := strings.Split(string(existing), "\n")
	lines := make([]string, len(raw))
	for i, l := range raw {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// ga3YAMLIndent returns the column of the first non-space byte, or -1 when
// the line is blank/whitespace-only.
func ga3YAMLIndent(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	if n == len(line) {
		return -1
	}
	return n
}

func ga3YAMLIndentAll(lines []string, n int) []string {
	pad := strings.Repeat(" ", n)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = pad + l
	}
	return out
}

// ga3YAMLBlockEndFrom returns the last line of the mapping block that starts
// at `start` (a `key:` line at some indent), never extending past maxEnd.
// A later non-blank line at indent <= the start line's indent ends the block.
func ga3YAMLBlockEndFrom(lines []string, start, maxEnd int) int {
	startIndent := ga3YAMLIndent(lines[start])
	end := maxEnd
	for j := start + 1; j <= maxEnd; j++ {
		ind := ga3YAMLIndent(lines[j])
		if ind < 0 {
			continue
		}
		if ind <= startIndent {
			end = j - 1
			break
		}
	}
	for end > start && strings.TrimSpace(lines[end]) == "" {
		end--
	}
	return end
}

// ga3YAMLTopBlock finds the top-level `key:` block. found=true with
// start==end marks either an inline scalar (`key: value`) or an empty block.
func ga3YAMLTopBlock(lines []string, key string) (start, end int, found bool) {
	prefix := key + ":"
	for i, l := range lines {
		if !strings.HasPrefix(l, prefix) || ga3YAMLIndent(l) != 0 {
			continue
		}
		rest := strings.TrimSpace(l[len(prefix):])
		if rest != "" {
			return i, i, true
		}
		return i, ga3YAMLBlockEndFrom(lines, i, len(lines)-1), true
	}
	return 0, 0, false
}

// ga3YAMLPlaceChild ensures the mapping block lines[bstart..bend] (keys at
// bindent) contains a child mapping named `name`.
//   - child exists as a mapping      -> returns its bounds (inserted=false)
//   - child missing                  -> blockLines are inserted (relative
//     indented, first line at the child indent) and its bounds returned
//   - child exists inline (`n: val`) -> the line is replaced by blockLines
func ga3YAMLPlaceChild(lines []string, bstart, bend, bindent int, name string, blockLines []string) (out []string, cstart, cend, cindent int, inserted bool) {
	childIndent := -1
	for j := bstart + 1; j <= bend; j++ {
		ind := ga3YAMLIndent(lines[j])
		if ind > bindent {
			childIndent = ind
			break
		}
	}
	if childIndent < 0 {
		childIndent = bindent + 2
	}
	prefix := name + ":"
	for j := bstart + 1; j <= bend; j++ {
		ind := ga3YAMLIndent(lines[j])
		if ind != childIndent {
			continue
		}
		t := strings.TrimSpace(lines[j])
		if t != prefix && !strings.HasPrefix(t, prefix+" ") {
			continue
		}
		if strings.TrimSpace(t[len(prefix):]) != "" {
			// inline child: replace the single line with the block
			repl := ga3YAMLIndentAll(blockLines, childIndent)
			out = make([]string, 0, len(lines)+len(repl)-1)
			out = append(out, lines[:j]...)
			out = append(out, repl...)
			out = append(out, lines[j+1:]...)
			return out, j, j + len(repl) - 1, childIndent, true
		}
		return lines, j, ga3YAMLBlockEndFrom(lines, j, bend), childIndent, false
	}
	repl := ga3YAMLIndentAll(blockLines, childIndent)
	out = make([]string, 0, len(lines)+len(repl))
	out = append(out, lines[:bend+1]...)
	out = append(out, repl...)
	out = append(out, lines[bend+1:]...)
	return out, bend + 1, bend + len(repl), childIndent, true
}

// ga3YAMLSetKey sets `key: value` inside the mapping block
// lines[bstart..bend] (keys at bindent). The key's own indent is taken from
// the block's first child, falling back to bindent+2. Missing keys are
// appended at the end of the block. Returns the new block end.
func ga3YAMLSetKey(lines []string, bstart, bend, bindent int, key, value string) ([]string, int) {
	keyIndent := -1
	for j := bstart + 1; j <= bend; j++ {
		ind := ga3YAMLIndent(lines[j])
		if ind > bindent {
			keyIndent = ind
			break
		}
	}
	if keyIndent < 0 {
		keyIndent = bindent + 2
	}
	line := strings.Repeat(" ", keyIndent) + key + ": " + value
	// Replace an existing key line, or remember the position after the last
	// scalar key of the block so a missing key is inserted next to its
	// siblings (never after a nested block header, which would break the
	// child block).
	insertAt := bstart + 1
	for j := bstart + 1; j <= bend; j++ {
		if ga3YAMLIndent(lines[j]) != keyIndent {
			continue
		}
		t := strings.TrimSpace(lines[j])
		if t == key+":" || strings.HasPrefix(t, key+": ") {
			lines[j] = line
			return lines, bend
		}
		if ci := strings.Index(t, ":"); ci >= 0 && strings.TrimSpace(t[ci+1:]) != "" {
			insertAt = j + 1
		}
	}
	return ga3YAMLInsertAt(lines, insertAt, line), bend + 1
}

func ga3YAMLInsertAt(lines []string, pos int, line string) []string {
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:pos]...)
	out = append(out, line)
	out = append(out, lines[pos:]...)
	return out
}

func ga3YAMLAppendTop(lines []string, blockLines []string) []string {
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "")
	}
	return append(lines, blockLines...)
}

func ga3YAMLFinish(lines []string) []byte {
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out)
}

// ga3YAMLMapKeyOf normalizes a mapping-entry line inside a `models:` map
// block to its bare key (`"auto/coding": {}` -> `auto/coding`).
func ga3YAMLMapKeyOf(line string) string {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "- ") {
		return ""
	}
	s = strings.TrimSuffix(s, ": {}")
	s = strings.TrimSuffix(s, ":")
	return strings.Trim(strings.TrimSpace(s), `"`)
}

// ga3YAMLListIDOf returns the `id:` value of a `- id: x` list item line.
func ga3YAMLListIDOf(line string) string {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(s, "- ") {
		return ""
	}
	rest := strings.TrimSpace(s[2:])
	if !strings.HasPrefix(rest, "id:") {
		return ""
	}
	return strings.Trim(strings.TrimSpace(rest[len("id:"):]), `"`)
}

func ga3ApplyHermesYAML(existing []byte, endpoint, model string) ([]byte, error) {
	if len(strings.TrimSpace(string(existing))) == 0 {
		return []byte(ga3HermesFreshYAML(endpoint, model)), nil
	}
	lines := ga3YAMLLines(existing)

	// Provider body, relative to the provider name line.
	bodyRel := []string{
		"name: Codvian Router",
		"base_url: " + ga3Quote(endpoint),
		"key_env: " + ga3Quote(ga3KeyEnvVar),
		"model: " + ga3Quote(model),
		"discover_models: true",
		"models:",
		"  " + ga3Quote(model) + ": {}",
	}

	pstart, pend, pfound := ga3YAMLTopBlock(lines, "providers")
	if pfound {
		blockLines := append([]string{ga3ProviderName + ":"}, ga3YAMLIndentAll(bodyRel, 2)...)
		var cstart, cend, cind int
		var inserted bool
		lines, cstart, cend, cind, inserted = ga3YAMLPlaceChild(lines, pstart, pend, 0, ga3ProviderName, blockLines)
		if !inserted {
			// Existing codvian provider: overwrite only the router keys.
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "name", ga3Quote("Codvian Router"))
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "base_url", ga3Quote(endpoint))
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "key_env", ga3Quote(ga3KeyEnvVar))
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "model", ga3Quote(model))
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "discover_models", "true")
			mBlock := []string{"models:", "  " + ga3Quote(model) + ": {}"}
			var mstart, mend, mind int
			var mInserted bool
			lines, mstart, mend, mind, mInserted = ga3YAMLPlaceChild(lines, cstart, cend, cind, "models", mBlock)
			if !mInserted {
				present := false
				for j := mstart + 1; j <= mend; j++ {
					if ga3YAMLMapKeyOf(lines[j]) == model {
						present = true
						break
					}
				}
				if !present {
					lines = ga3YAMLInsertAt(lines, mend+1, strings.Repeat(" ", mind+2)+ga3Quote(model)+": {}")
				}
			}
		}
	} else {
		top := append([]string{"providers:", "  " + ga3ProviderName + ":"}, ga3YAMLIndentAll(bodyRel, 4)...)
		lines = ga3YAMLAppendTop(lines, top)
	}

	// Top-level model block: default model, chat_completions wire, provider.
	mstart, mend, mfound := ga3YAMLTopBlock(lines, "model")
	mBlock := []string{
		"model:",
		"  default: " + ga3Quote(model),
		"  api_mode: chat_completions",
		"  provider: " + ga3ProviderName,
	}
	if mfound {
		if mstart == mend {
			// inline scalar (`model: name`): replace with the mapping block
			out := make([]string, 0, len(lines)+len(mBlock)-1)
			out = append(out, lines[:mstart]...)
			out = append(out, mBlock...)
			out = append(out, lines[mstart+1:]...)
			lines = out
		} else {
			lines, _ = ga3YAMLSetKey(lines, mstart, mend, 0, "default", ga3Quote(model))
			lines, _ = ga3YAMLSetKey(lines, mstart, mend, 0, "api_mode", "chat_completions")
			lines, _ = ga3YAMLSetKey(lines, mstart, mend, 0, "provider", ga3ProviderName)
		}
	} else {
		lines = ga3YAMLAppendTop(lines, mBlock)
	}
	return ga3YAMLFinish(lines), nil
}

func ga3HermesFreshYAML(endpoint, model string) string {
	return strings.Join([]string{
		"providers:",
		"  " + ga3ProviderName + ":",
		"    name: Codvian Router",
		"    base_url: " + ga3Quote(endpoint),
		"    key_env: " + ga3Quote(ga3KeyEnvVar),
		"    model: " + ga3Quote(model),
		"    discover_models: true",
		"    models:",
		"      " + ga3Quote(model) + ": {}",
		"model:",
		"  default: " + ga3Quote(model),
		"  api_mode: chat_completions",
		"  provider: " + ga3ProviderName,
	}, "\n") + "\n"
}

// --- row 14: openclaw ----------------------------------------------------------

// OpenClawConfigManager manages ~/.openclaw/openclaw.json. The file is
// JSON5: comments, trailing commas, single-quoted strings and unquoted keys
// are tolerated on read (converted before json.Unmarshal). On write the
// merged config is emitted as strict JSON (still valid JSON5); comments from
// the source file are not carried over.
type OpenClawConfigManager struct{}

func (o *OpenClawConfigManager) Name() string { return "openclaw" }

func (o *OpenClawConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".openclaw", "openclaw.json"), nil
}

func (o *OpenClawConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga3DefaultEndpoint
	}
	if model == "" {
		model = ga3DefaultModel
	}
	cfg, err := ga3UnmarshalJSON5(existing)
	if err != nil {
		return nil, nil, err
	}
	modelsMap := ga3AsMap(cfg["models"])
	if modelsMap == nil {
		modelsMap = map[string]any{}
		cfg["models"] = modelsMap
	}
	providers := ga3AsMap(modelsMap["providers"])
	if providers == nil {
		providers = map[string]any{}
		modelsMap["providers"] = providers
	}
	entry := ga3AsMap(providers[ga3ProviderName])
	if entry == nil {
		entry = map[string]any{}
	}
	entry["baseUrl"] = endpoint
	// openclaw stores the key reference as ${VAR} — never an inline key.
	entry["apiKey"] = "${" + ga3KeyEnvVar + "}"
	entry["auth"] = "api-key"
	entry["api"] = ga3WireOpenAI
	mlist, _ := entry["models"].([]any)
	ours := map[string]any{"id": model}
	replaced := false
	for idx, it := range mlist {
		if im := ga3AsMap(it); im != nil && im["id"] == model {
			mlist[idx] = ours
			replaced = true
			break
		}
	}
	if !replaced {
		mlist = append([]any{ours}, mlist...)
	}
	entry["models"] = mlist
	providers[ga3ProviderName] = entry

	agents := ga3AsMap(cfg["agents"])
	if agents == nil {
		agents = map[string]any{}
		cfg["agents"] = agents
	}
	defaults := ga3AsMap(agents["defaults"])
	if defaults == nil {
		defaults = map[string]any{}
		agents["defaults"] = defaults
	}
	modelSel := ga3AsMap(defaults["model"])
	if modelSel == nil {
		modelSel = map[string]any{}
		defaults["model"] = modelSel
	}
	modelSel["primary"] = ga3ProviderName + "/" + model

	changes := map[string]any{
		"models.providers." + ga3ProviderName: "configured " + endpoint + " (key via ${" + ga3KeyEnvVar + "})",
		"agents.defaults.model.primary":       ga3ProviderName + "/" + model,
	}
	if apiKey != "" {
		changes["api_key"] = "[ignored: openclaw stores the key reference as ${" + ga3KeyEnvVar + "}]"
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return out, changes, nil
}

// ga3UnmarshalJSON5 parses `existing` as JSON5 (comments, trailing commas,
// single-quoted strings, unquoted object keys) into a generic map.
func ga3UnmarshalJSON5(existing []byte) (map[string]any, error) {
	cfg := map[string]any{}
	if len(strings.TrimSpace(string(existing))) == 0 {
		return cfg, nil
	}
	js, err := ga3StripJSON5(string(existing))
	if err != nil {
		return nil, fmt.Errorf("invalid existing openclaw JSON5 config: %w", err)
	}
	if err := json.Unmarshal([]byte(js), &cfg); err != nil {
		return nil, fmt.Errorf("invalid existing openclaw JSON5 config: %w", err)
	}
	return cfg, nil
}

func ga3JSON5IsIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func ga3JSON5IsIdentChar(c byte) bool {
	return ga3JSON5IsIdentStart(c) || (c >= '0' && c <= '9')
}

// ga3StripJSON5 converts a JSON5 document to strict JSON text. It removes
// // and /* */ comments, drops trailing commas, converts single-quoted
// strings to double-quoted, and quotes unquoted object keys. Bare literals
// true/false/null are passed through; any other bare word is an error.
func ga3StripJSON5(src string) (string, error) {
	var b strings.Builder
	n := len(src)
	i := 0
	lastSig := byte(0) // last significant char seen outside whitespace/comments

	// peekNS returns the next non-whitespace, non-comment byte at/after j
	// without consuming (0 at end of input).
	peekNS := func(j int) byte {
		for j < n {
			c := src[j]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				j++
				continue
			}
			if c == '/' && j+1 < n && src[j+1] == '/' {
				for j < n && src[j] != '\n' {
					j++
				}
				continue
			}
			if c == '/' && j+1 < n && src[j+1] == '*' {
				j += 2
				for j+1 < n && !(src[j] == '*' && src[j+1] == '/') {
					j++
				}
				if j+1 >= n {
					return 0
				}
				j += 2
				continue
			}
			return c
		}
		return 0
	}

	for i < n {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			b.WriteByte(c)
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			j := i + 2
			for j+1 < n && !(src[j] == '*' && src[j+1] == '/') {
				j++
			}
			if j+1 >= n {
				return "", errors.New("unterminated block comment")
			}
			i = j + 2
		case c == '"' || c == '\'':
			quote := c
			b.WriteByte('"')
			i++
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					nx := src[i+1]
					switch nx {
					case '\'':
						b.WriteByte('\'')
					case '"':
						b.WriteString("\\\"")
					case '\n':
						// line continuation: drop the escape and the newline
					default:
						b.WriteByte(ch)
						b.WriteByte(nx)
					}
					if nx != '\n' {
						i += 2
					} else {
						i += 2
					}
					continue
				}
				if ch == '\n' {
					return "", errors.New("raw newline inside JSON5 string")
				}
				if ch == quote {
					closed = true
					i++
					break
				}
				if ch == '"' {
					b.WriteString("\\\"")
					i++
					continue
				}
				b.WriteByte(ch)
				i++
			}
			if !closed {
				return "", errors.New("unterminated string")
			}
			b.WriteByte('"')
			lastSig = '"'
		default:
			if ga3JSON5IsIdentStart(c) {
				j := i
				for j < n && ga3JSON5IsIdentChar(src[j]) {
					j++
				}
				ident := src[i:j]
				switch {
				case ident == "true" || ident == "false" || ident == "null":
					b.WriteString(ident)
				case lastSig == '{' || lastSig == ',':
					if peekNS(j) != ':' {
						return "", fmt.Errorf("unexpected bare word %q", ident)
					}
					b.WriteString(ga3Quote(ident))
				default:
					return "", fmt.Errorf("unexpected bare word %q", ident)
				}
				lastSig = 'v'
				i = j
				continue
			}
			if c == ',' {
				if nx := peekNS(i + 1); nx == '}' || nx == ']' {
					// trailing comma: drop it
					i++
					continue
				}
			}
			b.WriteByte(c)
			lastSig = c
			i++
		}
	}
	return b.String(), nil
}

// --- row 15: interpreter ---------------------------------------------------------

// InterpreterConfigManager manages ~/.openinterpreter/config.toml for the
// Rust build of Open Interpreter: [model_providers.<name>] (base_url,
// env_key, wire_api="chat") plus top-level model_provider and model. The
// editor is surgical: user sections and unknown top-level keys survive.
type InterpreterConfigManager struct{}

func (in *InterpreterConfigManager) Name() string { return "interpreter" }

func (in *InterpreterConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".openinterpreter", "config.toml"), nil
}

func (in *InterpreterConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga3DefaultEndpoint
	}
	if model == "" {
		model = ga3DefaultModel
	}
	out := ga3ApplyInterpreterTOML(existing, endpoint, model)
	changes := map[string]any{
		"model_provider": ga3ProviderName,
		"model":          model,
		"model_providers." + ga3ProviderName + ".base_url": endpoint,
		"model_providers." + ga3ProviderName + ".env_key":  ga3KeyEnvVar,
		"model_providers." + ga3ProviderName + ".wire_api": "chat",
	}
	if apiKey != "" {
		changes["api_key"] = "[ignored: interpreter reads the key through env_key only]"
	}
	return out, changes, nil
}

func ga3TOMLLines(existing []byte) []string {
	raw := strings.Split(string(existing), "\n")
	lines := make([]string, len(raw))
	for i, l := range raw {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// ga3TOMLFirstSection returns the index of the first [section] header line.
func ga3TOMLFirstSection(lines []string) int {
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			return i
		}
	}
	return len(lines)
}

// ga3TOMLSetTop sets a top-level (pre-section) key = value, replacing the
// existing line or prepending one.
func ga3TOMLSetTop(lines []string, limit int, key, value string) []string {
	re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	for i := 0; i < limit && i < len(lines); i++ {
		if re.MatchString(lines[i]) {
			lines[i] = key + " = " + value
			return lines
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, key+" = "+value)
	out = append(out, lines...)
	return out
}

// ga3TOMLSetInSection sets key = value inside lines[sstart..send] (a TOML
// table body), replacing the existing line or inserting after the header.
func ga3TOMLSetInSection(lines []string, sstart, send int, key, value string) []string {
	re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	for j := sstart + 1; j <= send && j < len(lines); j++ {
		if re.MatchString(lines[j]) {
			lines[j] = key + " = " + value
			return lines
		}
	}
	return ga3YAMLInsertAt(lines, sstart+1, key+" = "+value)
}

func ga3ApplyInterpreterTOML(existing []byte, endpoint, model string) []byte {
	if len(strings.TrimSpace(string(existing))) == 0 {
		return []byte(strings.Join([]string{
			"model_provider = " + ga3Quote(ga3ProviderName),
			"model = " + ga3Quote(model),
			"",
			"[model_providers." + ga3ProviderName + "]",
			"base_url = " + ga3Quote(endpoint),
			"env_key = " + ga3Quote(ga3KeyEnvVar),
			"wire_api = " + ga3Quote("chat"),
		}, "\n") + "\n")
	}
	lines := ga3TOMLLines(existing)
	first := ga3TOMLFirstSection(lines)
	lines = ga3TOMLSetTop(lines, first, "model_provider", ga3Quote(ga3ProviderName))
	// recompute: insertion above can shift the section index
	first = ga3TOMLFirstSection(lines)
	lines = ga3TOMLSetTop(lines, first, "model", ga3Quote(model))
	first = ga3TOMLFirstSection(lines)

	section := "[model_providers." + ga3ProviderName + "]"
	secStart := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == section {
			secStart = i
			break
		}
	}
	if secStart >= 0 {
		secEnd := len(lines) - 1
		for j := secStart + 1; j < len(lines); j++ {
			if t := strings.TrimSpace(lines[j]); strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
				secEnd = j - 1
				break
			}
		}
		for secEnd > secStart && strings.TrimSpace(lines[secEnd]) == "" {
			secEnd--
		}
		lines = ga3TOMLSetInSection(lines, secStart, secEnd, "base_url", ga3Quote(endpoint))
		lines = ga3TOMLSetInSection(lines, secStart, secEnd, "env_key", ga3Quote(ga3KeyEnvVar))
		lines = ga3TOMLSetInSection(lines, secStart, secEnd, "wire_api", ga3Quote("chat"))
	} else {
		lines = append(lines,
			"",
			section,
			"base_url = "+ga3Quote(endpoint),
			"env_key = "+ga3Quote(ga3KeyEnvVar),
			"wire_api = "+ga3Quote("chat"),
		)
	}
	return ga3YAMLFinish(lines)
}

// --- row 16: omp -----------------------------------------------------------------

// OmpConfigManager manages ~/.omp/agent/models.yml for Oh My Pi (a pi fork
// with its OWN home directory; this manager never writes ~/.pi/agent/).
// No directory env override is documented for omp, so none is honoured.
type OmpConfigManager struct{}

func (o *OmpConfigManager) Name() string { return "omp" }

func (o *OmpConfigManager) DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".omp", "agent", "models.yml"), nil
}

func (o *OmpConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga3DefaultEndpoint
	}
	if model == "" {
		model = ga3DefaultModel
	}
	out, err := ga3ApplyOmpYAML(existing, endpoint, model)
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]any{
		"providers." + ga3ProviderName + ".baseUrl": endpoint,
		"providers." + ga3ProviderName + ".api":     ga3WireOpenAI,
		"providers." + ga3ProviderName + ".apiKey":  ga3KeyEnvVar + " (env-var name)",
		"providers." + ga3ProviderName + ".models":  "ensured id " + model,
	}
	if apiKey != "" {
		changes["api_key"] = "[ignored: omp models.json stores the env-var name in apiKey]"
	}
	return out, changes, nil
}

func ga3ApplyOmpYAML(existing []byte, endpoint, model string) ([]byte, error) {
	if len(strings.TrimSpace(string(existing))) == 0 {
		return []byte(ga3OmpFreshYAML(endpoint, model)), nil
	}
	lines := ga3YAMLLines(existing)

	bodyRel := []string{
		"baseUrl: " + ga3Quote(endpoint),
		"api: " + ga3WireOpenAI,
		"apiKey: " + ga3Quote(ga3KeyEnvVar),
		"models:",
		"  - id: " + ga3Quote(model),
	}

	pstart, pend, pfound := ga3YAMLTopBlock(lines, "providers")
	if pfound {
		blockLines := append([]string{ga3ProviderName + ":"}, ga3YAMLIndentAll(bodyRel, 2)...)
		var cstart, cend, cind int
		var inserted bool
		lines, cstart, cend, cind, inserted = ga3YAMLPlaceChild(lines, pstart, pend, 0, ga3ProviderName, blockLines)
		if !inserted {
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "baseUrl", ga3Quote(endpoint))
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "api", ga3WireOpenAI)
			lines, cend = ga3YAMLSetKey(lines, cstart, cend, cind, "apiKey", ga3Quote(ga3KeyEnvVar))
			mBlock := []string{"models:", "  - id: " + ga3Quote(model)}
			var mstart, mend, mind int
			var mInserted bool
			lines, mstart, mend, mind, mInserted = ga3YAMLPlaceChild(lines, cstart, cend, cind, "models", mBlock)
			if !mInserted {
				present := false
				for j := mstart + 1; j <= mend; j++ {
					if ga3YAMLListIDOf(lines[j]) == model {
						present = true
						break
					}
				}
				if !present {
					lines = ga3YAMLInsertAt(lines, mend+1, strings.Repeat(" ", mind+2)+"- id: "+ga3Quote(model))
				}
			}
		}
	} else {
		top := append([]string{"providers:", "  " + ga3ProviderName + ":"}, ga3YAMLIndentAll(bodyRel, 4)...)
		lines = ga3YAMLAppendTop(lines, top)
	}
	return ga3YAMLFinish(lines), nil
}

func ga3OmpFreshYAML(endpoint, model string) string {
	return strings.Join([]string{
		"providers:",
		"  " + ga3ProviderName + ":",
		"    baseUrl: " + ga3Quote(endpoint),
		"    api: " + ga3WireOpenAI,
		"    apiKey: " + ga3Quote(ga3KeyEnvVar),
		"    models:",
		"      - id: " + ga3Quote(model),
	}, "\n") + "\n"
}

// --- row 17: prime-agent -----------------------------------------------------------

// PrimeAgentConfigManager manages ~/.prime/agent/models.json for Prime Agent
// (a pi fork: same models.json provider shape as pi, different directory).
// PRIME_AGENT_CODING_AGENT_DIR overrides the agent directory. This manager
// never writes ~/.pi/agent/.
type PrimeAgentConfigManager struct{}

func (p *PrimeAgentConfigManager) Name() string { return "prime-agent" }

func (p *PrimeAgentConfigManager) DefaultConfigPath() (string, error) {
	if dir := os.Getenv("PRIME_AGENT_CODING_AGENT_DIR"); dir != "" {
		return filepath.Join(dir, "models.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".prime", "agent", "models.json"), nil
}

func (p *PrimeAgentConfigManager) ApplyConfig(existing []byte, endpoint, model, apiKey string) ([]byte, map[string]any, error) {
	if endpoint == "" {
		endpoint = ga3DefaultEndpoint
	}
	if model == "" {
		model = ga3DefaultModel
	}
	cfg := map[string]any{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &cfg); err != nil {
			return nil, nil, fmt.Errorf("invalid existing prime-agent models JSON: %w", err)
		}
	}
	providers := ga3AsMap(cfg["providers"])
	if providers == nil {
		providers = map[string]any{}
		cfg["providers"] = providers
	}
	entry := ga3AsMap(providers[ga3ProviderName])
	if entry == nil {
		entry = map[string]any{}
	}
	entry["baseUrl"] = endpoint
	entry["api"] = ga3WireOpenAI
	// pi-shaped models.json stores the env-var NAME in apiKey.
	entry["apiKey"] = ga3KeyEnvVar
	mlist, _ := entry["models"].([]any)
	ours := map[string]any{"id": model}
	replaced := false
	for idx, it := range mlist {
		if im := ga3AsMap(it); im != nil && im["id"] == model {
			mlist[idx] = ours
			replaced = true
			break
		}
	}
	if !replaced {
		mlist = append([]any{ours}, mlist...)
	}
	entry["models"] = mlist
	providers[ga3ProviderName] = entry

	changes := map[string]any{
		"providers." + ga3ProviderName + ".baseUrl": endpoint,
		"providers." + ga3ProviderName + ".api":     ga3WireOpenAI,
		"providers." + ga3ProviderName + ".apiKey":  ga3KeyEnvVar + " (env-var name)",
		"providers." + ga3ProviderName + ".models":  "ensured id " + model,
	}
	if apiKey != "" {
		changes["api_key"] = "[ignored: prime-agent models.json stores the env-var name in apiKey]"
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return out, changes, nil
}
