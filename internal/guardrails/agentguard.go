// Package guardrails agent guard: detects and classifies the calling
// client from its identity headers — the User-Agent plus the SDK/app
// headers — and applies one of four operator-selected modes.
//
// Two detection mechanisms, both config driven:
//
//   - Client classification (the client-guardrail family). The request's
//     User-Agent product tokens and SDK header values are matched,
//     EXACTLY and case-insensitively, against a checked-in list of this
//     product's own client identifiers (official) and a checked-in list
//     of known third-party agent-client identifiers. A client matching
//     neither is "unidentified". Exact token equality — never a
//     substring or regex pattern — is what keeps the classifier from
//     false-positiving an ordinary client.
//   - Operator patterns (the original agent guard). The operator supplies
//     a case-insensitive substring list matched against the same headers;
//     this package ships NO default patterns, so no competing product
//     name is baked into the pattern detector.
//
// Modes (config driven, default off):
//
//   - off     — no checks at all: no header is read and no
//     classification runs.
//   - monitor — classify and record, never refuse.
//   - block   — refuse known third-party agent clients (HTTP 403, typed
//     error code); pass official and unidentified clients.
//   - strict  — refuse known third-party AND unidentified clients; pass
//     official clients only.
//
// Honesty: every header this guard reads (User-Agent, X-Codvian-App and
// the other SDK headers) is supplied by the caller and is therefore
// forgeable. This guard is OBSERVATION and DETERRENCE, not access
// control: a determined client can present an official-looking header.
// It is a policy signal for an honest client population, never a
// security boundary — client identity is not authentication.
package guardrails

import (
	"strings"
	"sync"
)

// AgentGuardMode is the operating mode of an AgentGuard.
type AgentGuardMode string

const (
	// AgentGuardOff disables the guard entirely (the default).
	AgentGuardOff AgentGuardMode = "off"
	// AgentGuardMonitor classifies and records matches but allows the
	// request.
	AgentGuardMonitor AgentGuardMode = "monitor"
	// AgentGuardBlock refuses known third-party agent clients with
	// HTTP 403; official and unidentified clients pass.
	AgentGuardBlock AgentGuardMode = "block"
	// AgentGuardStrict refuses known third-party AND unidentified
	// clients with HTTP 403; only official clients pass.
	AgentGuardStrict AgentGuardMode = "strict"
)

// ClientClass is the classifier's verdict for the calling client.
type ClientClass string

const (
	// ClientOfficial names a client whose identity token exactly
	// matches one of this product's own client identifiers.
	ClientOfficial ClientClass = "official"
	// ClientThirdParty names a client whose identity token exactly
	// matches a known third-party agent-client identifier.
	ClientThirdParty ClientClass = "third_party"
	// ClientUnidentified names a client that matched neither list.
	// It is never silently treated as official.
	ClientUnidentified ClientClass = "unidentified"
)

// Typed refusal codes: the machine-readable reason on a 403 refusal.
// They let a client tell an agent-guard refusal from any other policy
// refusal without parsing a message string.
const (
	// RefusalThirdPartyClient is a known third-party agent client
	// refused in block or strict mode.
	RefusalThirdPartyClient = "agent_guard_third_party_client"
	// RefusalUnidentifiedClient is an unidentified client refused in
	// strict mode.
	RefusalUnidentifiedClient = "agent_guard_unidentified_client"
	// RefusalPatternMatch is a refusal driven by an operator-supplied
	// substring pattern.
	RefusalPatternMatch = "agent_guard_pattern_match"
)

// agentHeader is the request header naming the calling application/tool.
// It is the strongest identity signal and is consulted alongside the
// User-Agent.
const agentHeader = "X-Codvian-App"

// sdkHeaderNames are the request headers consulted (besides the
// User-Agent) for a client/SDK identifier, in priority order. They are
// the conventional client-identification headers an SDK or CLI sends.
var sdkHeaderNames = []string{
	agentHeader,
	"X-Sdk-Name",
	"X-Client-Name",
	"X-Api-Client",
	"X-App-Name",
	"X-Application",
}

// SDKHeaderNames returns the request headers the classifier consults
// besides the User-Agent, in priority order. Callers use it to build the
// header map they pass to Classify/Evaluate.
func SDKHeaderNames() []string {
	return append([]string(nil), sdkHeaderNames...)
}

// defaultOfficialClients is the checked-in, EXPLICIT list of this
// product's own client identifiers. It is an allowlist: a client is
// official only when an identity token exactly equals one of these
// (case-insensitive). No entry is a substring rule, so an unrelated
// client can never be classified official by accident.
var defaultOfficialClients = []string{
	"codvian",
	"codvian-router",
	"codvian-cli",
	"codvian-tray",
	"codvian-desktop",
	"codvian-vscode",
	"codvian-sdk",
	"codvian-agent",
}

// defaultThirdPartyClients is the checked-in list of known third-party
// agent-client identifiers — the same client families the setup/launch
// surfaces already name. Matching is exact, case-insensitive token
// equality, never a substring/regex pattern, so an ordinary client is
// never misclassified. The list is explicit and reviewable; operators
// may replace it in config.
var defaultThirdPartyClients = []string{
	"claude", "continue", "codex", "opencode", "cursor", "cline",
	"aider", "gemini", "qwen", "goose", "roo", "kilo",
	"zcode", "forge", "jcode", "codewhale", "droid", "smelt",
	"grok-build", "devin", "openhands",
}

// DefaultOfficialClients returns a copy of the checked-in official
// client identifiers.
func DefaultOfficialClients() []string {
	return append([]string(nil), defaultOfficialClients...)
}

// DefaultThirdPartyClients returns a copy of the checked-in known
// third-party agent-client identifiers.
func DefaultThirdPartyClients() []string {
	return append([]string(nil), defaultThirdPartyClients...)
}

// ClientClassification is the classifier's verdict for one request.
// Matched is the identifier that matched (a listed token, never a raw
// header value); Source names where it was found ("user-agent" or
// "sdk-header:<name>"), and is empty for an unidentified client.
type ClientClassification struct {
	Class   ClientClass
	Matched string
	Source  string
}

// AgentDecision is the full outcome of one guard evaluation.
type AgentDecision struct {
	// Mode is the mode that produced this decision.
	Mode AgentGuardMode
	// Class is the client classification (unidentified when off).
	Class ClientClass
	// Matched is the classification identifier that matched, if any.
	Matched string
	// Pattern is the operator pattern label that matched, if any.
	Pattern string
	// Source names where a match was found.
	Source string
	// Blocked reports whether the request must be refused.
	Blocked bool
	// Code is the typed refusal code when Blocked.
	Code string
}

// AgentGuard detects and classifies the calling client by identity
// headers. A nil guard permits everything.
type AgentGuard struct {
	mu sync.Mutex

	// Mode is the static operating mode. When ModeSource is set it
	// supplies the effective mode for every evaluation instead, so a
	// config change applies with no restart.
	Mode AgentGuardMode
	// ModeSource, when non-nil, returns the mode to apply for the
	// current request. It is read on EVERY evaluation.
	ModeSource func() AgentGuardMode
	// Patterns is the operator-supplied case-insensitive substring list
	// matched against the identity headers. Empty means the pattern
	// detector never matches.
	Patterns []string
	// OfficialClients is the explicit allowlist of this product's own
	// client identifiers (empty = the checked-in default list).
	OfficialClients []string
	// ThirdPartyClients is the explicit list of known third-party
	// agent-client identifiers (empty = the checked-in default list).
	ThirdPartyClients []string

	// monitored counts monitor-mode observations (allowed but recorded).
	monitored int
	// blocked counts block/strict-mode refusals.
	blocked int
	// classification counters, observed in every non-off mode.
	officialObs     int
	thirdPartyObs   int
	unidentifiedObs int
}

// NewAgentGuard builds a guard in the given mode with the operator-supplied
// pattern list and the checked-in official / third-party client lists.
func NewAgentGuard(mode AgentGuardMode, patterns []string) *AgentGuard {
	return &AgentGuard{
		Mode:              mode,
		Patterns:          patterns,
		OfficialClients:   DefaultOfficialClients(),
		ThirdPartyClients: DefaultThirdPartyClients(),
	}
}

// ResolveMode returns the mode to apply for the current evaluation: the
// live ModeSource when set, else the guard's static Mode. An unknown or
// empty mode resolves to off.
func (g *AgentGuard) ResolveMode() AgentGuardMode {
	if g == nil {
		return AgentGuardOff
	}
	if g.ModeSource != nil {
		if m := g.ModeSource(); m != "" {
			return m
		}
	}
	if g.Mode == "" {
		return AgentGuardOff
	}
	return g.Mode
}

// Check evaluates one request's identity headers. It reports whether the
// request must be blocked and, when a pattern matched, the matched
// pattern label (never the raw header value). It delegates to Evaluate
// with only the app header, keeping the original guard contract.
func (g *AgentGuard) Check(userAgent, appHeader string) (blocked bool, reason string) {
	hdrs := map[string]string{}
	if appHeader != "" {
		hdrs[strings.ToLower(agentHeader)] = appHeader
	}
	d := g.Evaluate(userAgent, hdrs)
	return d.Blocked, d.Pattern
}

// Evaluate classifies one request and applies the guard's resolved mode.
func (g *AgentGuard) Evaluate(userAgent string, sdkHeaders map[string]string) AgentDecision {
	return g.EvaluateMode(g.ResolveMode(), userAgent, sdkHeaders)
}

// EvaluateMode applies an explicit mode to one request. This is the
// full decision surface: it classifies the client, records the
// observation, and decides whether to refuse. An off mode classifies
// nothing and reads no header.
func (g *AgentGuard) EvaluateMode(mode AgentGuardMode, userAgent string, sdkHeaders map[string]string) AgentDecision {
	if g == nil || mode == AgentGuardOff || mode == "" {
		return AgentDecision{Mode: AgentGuardOff, Class: ClientUnidentified}
	}
	d := AgentDecision{Mode: mode}
	cls := g.Classify(userAgent, sdkHeaders)
	d.Class = cls.Class
	d.Matched = cls.Matched
	d.Source = cls.Source
	g.recordClass(cls.Class)

	// The legacy substring-pattern signal is only meaningful with a
	// present User-Agent (an empty UA is never blocked, whatever an
	// operator pattern would say about the app header).
	pattern := ""
	if userAgent != "" {
		pattern = g.match(userAgent, sdkHeaders[strings.ToLower(agentHeader)])
	}
	d.Pattern = pattern

	switch mode {
	case AgentGuardMonitor:
		if cls.Class == ClientThirdParty || pattern != "" {
			g.observeMonitor()
		}
		return d
	case AgentGuardBlock:
		if userAgent == "" {
			return d
		}
		if cls.Class == ClientOfficial {
			return d
		}
		if cls.Class == ClientThirdParty {
			d.Blocked, d.Code = true, RefusalThirdPartyClient
			g.observeBlock()
			return d
		}
		if pattern != "" {
			d.Blocked, d.Code, d.Source = true, RefusalPatternMatch, "pattern"
			g.observeBlock()
		}
		return d
	case AgentGuardStrict:
		if cls.Class == ClientOfficial {
			return d
		}
		if cls.Class == ClientThirdParty {
			d.Blocked, d.Code = true, RefusalThirdPartyClient
		} else {
			d.Blocked, d.Code = true, RefusalUnidentifiedClient
		}
		g.observeBlock()
		return d
	}
	return d
}

// Classify names the calling client from its identity headers. SDK header
// values are the strongest signal and are consulted first, then the
// User-Agent product tokens. Matching is exact, case-insensitive token
// equality against the official and third-party lists; an official match
// anywhere wins, otherwise a third-party match is returned, otherwise the
// client is unidentified.
func (g *AgentGuard) Classify(userAgent string, sdkHeaders map[string]string) ClientClassification {
	official := lowerSet(g.effectiveOfficial())
	third := lowerSet(g.effectiveThirdParty())

	type cand struct{ tok, src string }
	cands := make([]cand, 0, 8)
	for _, name := range sdkHeaderNames {
		v := ""
		if sdkHeaders != nil {
			v = strings.TrimSpace(sdkHeaders[strings.ToLower(name)])
		}
		if v == "" {
			continue
		}
		cands = append(cands, cand{v, "sdk-header:" + name})
		for _, tok := range uaTokens(v) {
			cands = append(cands, cand{tok, "sdk-header:" + name})
		}
	}
	for _, tok := range uaTokens(userAgent) {
		cands = append(cands, cand{tok, "user-agent"})
	}

	var thirdMatch ClientClassification
	for _, c := range cands {
		l := strings.ToLower(strings.TrimSpace(c.tok))
		if l == "" {
			continue
		}
		if official[l] {
			return ClientClassification{Class: ClientOfficial, Matched: l, Source: c.src}
		}
		if thirdMatch.Class == "" && third[l] {
			thirdMatch = ClientClassification{Class: ClientThirdParty, Matched: l, Source: c.src}
		}
	}
	if thirdMatch.Class != "" {
		return thirdMatch
	}
	return ClientClassification{Class: ClientUnidentified}
}

// match returns the first operator pattern found (case-insensitive,
// substring) in either identity header, or "" when none match.
func (g *AgentGuard) match(userAgent, appHeader string) string {
	ual := strings.ToLower(userAgent)
	apl := strings.ToLower(appHeader)
	for _, p := range g.Patterns {
		if p == "" {
			continue
		}
		pl := strings.ToLower(p)
		if strings.Contains(ual, pl) || strings.Contains(apl, pl) {
			return p
		}
	}
	return ""
}

// effectiveOfficial returns the configured official list, or the
// checked-in default when none is configured.
func (g *AgentGuard) effectiveOfficial() []string {
	if len(g.OfficialClients) > 0 {
		return g.OfficialClients
	}
	return defaultOfficialClients
}

// effectiveThirdParty returns the configured third-party list, or the
// checked-in default when none is configured.
func (g *AgentGuard) effectiveThirdParty() []string {
	if len(g.ThirdPartyClients) > 0 {
		return g.ThirdPartyClients
	}
	return defaultThirdPartyClients
}

// uaTokens splits a User-Agent (or header value) into candidate product
// tokens: whitespace-separated fields, parenthesised comments dropped,
// each field truncated at "/" to its product name.
func uaTokens(ua string) []string {
	if strings.TrimSpace(ua) == "" {
		return nil
	}
	fields := strings.Fields(ua)
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if strings.HasPrefix(field, "(") {
			continue
		}
		tok := field
		if i := strings.IndexByte(tok, '/'); i >= 0 {
			tok = tok[:i]
		}
		tok = strings.TrimRight(tok, ";,)")
		tok = strings.TrimSpace(tok)
		if tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

// lowerSet builds a set of lowercased, trimmed identifiers.
func lowerSet(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" {
			out[s] = true
		}
	}
	return out
}

func (g *AgentGuard) recordClass(c ClientClass) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch c {
	case ClientOfficial:
		g.officialObs++
	case ClientThirdParty:
		g.thirdPartyObs++
	default:
		g.unidentifiedObs++
	}
}

func (g *AgentGuard) observeMonitor() {
	g.mu.Lock()
	g.monitored++
	g.mu.Unlock()
}

func (g *AgentGuard) observeBlock() {
	g.mu.Lock()
	g.blocked++
	g.mu.Unlock()
}

// Monitored returns the number of monitor-mode observations recorded so
// far (a third-party classification or a pattern match).
func (g *AgentGuard) Monitored() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.monitored
}

// Blocked returns the number of block/strict-mode refusals so far.
func (g *AgentGuard) Blocked() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blocked
}

// Classified returns how many requests have been classified into each
// class since the guard started (all zero while the mode is off).
func (g *AgentGuard) Classified() (official, thirdParty, unidentified int) {
	if g == nil {
		return 0, 0, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.officialObs, g.thirdPartyObs, g.unidentifiedObs
}
