// Model lockout (M4.3, the sector baseline modelLockoutSettings.ts).
//
// A dead model retried first on every request burns an attempt on
// every request: the provider answers fine, only the model is dead
// at that (provider, connection, model). The lockout remembers that
// triple: after a lockout-eligible failure the triple is locked for
// a cooldown, and the engine skips it (trace: skipped_model_lockout)
// until the cooldown ends — the next target serves instead.
//
// Defaults are the sector-typical verbatim (modelLockoutSettings.ts):
// OFF by default (enabled: false), error codes 403/404/429/502/503/504,
// base cooldown 120 s, max 30 min, max 10 backoff steps, exponential
// backoff. The cooldown for the Nth consecutive eligible failure is
// min(base * 2^(N-1), max), capped at maxSteps steps. A success on
// the triple clears it — a recovered model serves again at once.
// A 500 is deliberately NOT in the code list (the sector-typical list has
// no 500 either): a 500 is a provider failure, and the breaker
// already owns provider failures; the lockout owns per-model ones.
package router

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// LockoutConfig is the operator's model-lockout setting. Zero value
// means OFF (Enabled false) — the engine behaves exactly as before.
type LockoutConfig struct {
	// Enabled turns the lockout on. Default false (the sector-typical
	// default: the feature is off until the operator opts in).
	Enabled bool
	// ErrorCodes are the statuses that lock the triple. Empty
	// means the default list (403/404/429/502/503/504).
	ErrorCodes []int
	// BaseCooldown is the first lockout (default 120 s). 0 means
	// the default. Must be > 0 when Enabled.
	BaseCooldown time.Duration
	// MaxCooldown caps the exponential growth (default 30 min).
	// 0 means the default.
	MaxCooldown time.Duration
	// MaxSteps caps the exponential ladder (default 10). 0 means
	// the default.
	MaxSteps int
}

// DefaultModelLockoutCodes are the statuses that lock a
// (provider, key, model) triple (the sector baseline DEFAULT_MODEL_LOCKOUT_SETTINGS).
var DefaultModelLockoutCodes = []int{403, 404, 429, 502, 503, 504}

// DefaultQuotaFamilyLockoutCodes are the statuses that lock the whole
// QUOTA FAMILY of a model, not just the one triple: 402 (payment
// required), 403 (forbidden) and 429 (rate limited) are account- or
// pool-level failures — every model that shares the quota pool is
// dying the same death, so locking only the one triple would just
// burn attempts on its siblings. 404 (unknown model) is model-specific
// and stays a bare-model lock; 502/503/504 are transport failures and
// stay exact-triple locks; 500 stays out entirely (the breaker owns
// provider failures).
var DefaultQuotaFamilyLockoutCodes = []int{402, 403, 429}

// FamilyOf reports the quota family of a model: the pool of models
// that share one upstream quota bucket. The deterministic rule strips
// the dated/preview variants that providers hang off one base quota
// ("-20241120", "-2024-11-20", "-latest", "-preview", "-exp", "-beta",
// "-rc"); anything else is its own family, which keeps the behaviour
// conservative — an unusual name never widens the lock.
func FamilyOf(model string) string {
	m := model
	for {
		trimmed := false
		for _, suffix := range []string{"-latest", "-preview", "-exp", "-beta", "-rc"} {
			if len(m) > len(suffix) && m[len(m)-len(suffix):] == suffix {
				m = m[:len(m)-len(suffix)]
				trimmed = true
			}
		}
		// Trailing date stamps: 8 digits, or a -YYYY-MM-DD tail.
		if n := len(m); n > 9 && allDigits(m[n-8:]) {
			m = m[:n-9] // drop the '-' too
			trimmed = true
		} else if n > 11 && m[n-11] == '-' && allDigits(m[n-10:n-6]) && m[n-6] == '-' && allDigits(m[n-5:n-3]) && m[n-3] == '-' && allDigits(m[n-2:]) {
			m = m[:n-11]
			trimmed = true
		}
		if !trimmed {
			break
		}
	}
	return m
}

// providerFamilyScope is one row of the per-provider family scope
// table. It overrides the global name-suffix heuristic (FamilyOf)
// for every model of one provider: the provider's own documentation
// names a single family scope all its models share, so a
// quota-family failure on any model locks all of them instead of
// the heuristic's per-model buckets.
// source cites where the scope was recorded — the catalog's
// verified-from-docs entry for the provider plus the provider's own
// documentation URL — so every row is traceable to real metadata,
// never a guess.
type providerFamilyScope struct {
	providerID string
	family     string
	// models, when non-empty, restricts this row to the listed models:
	// qwen-cloud hosts several families, so its rows are per-family with an
	// explicit model list taken from the catalog. Empty means every model
	// of the provider shares the documented family scope.
	models []string
	source string
}

// providerFamilyScopes is the per-provider family scope table. Rows
// are real provider metadata from internal/catalog (each verified
// against the provider's own docs), not guesses: the provider id,
// the single family scope all its models share, and the source of
// that fact. The global heuristic strips model-name suffixes
// ("-latest", "-preview", dated variants ...) and deliberately
// never widens a lock (anything else is its own family). The table
// widens it where the provider documents one shared family: a
// quota-family failure on any model of these providers locks every
// model of the provider.
var providerFamilyScopes = []providerFamilyScope{
	{
		providerID: "yi",
		family:     "yi",
		// internal/catalog/verified.go entry "yi"
		// (VerificationDocs, verified 2026-11-27 against 01.AI's
		// own platform docs): "OpenAI-compatible chat for the Yi
		// family; two documented bases (api.01.ai and the
		// Lingyiwanwu platform)."
		// https://platform.01.ai/docs
		source: "internal/catalog/verified.go entry \"yi\" (verified from provider docs): \"OpenAI-compatible chat for the Yi family\" — https://platform.01.ai/docs",
	},
	{
		providerID: "bigmodel",
		family:     "glm",
		// internal/catalog/verified.go entry "bigmodel"
		// (VerificationDocs, verified 2026-11-27 against Zhipu's
		// own BigModel docs): "General API base
		// https://open.bigmodel.cn/api/paas/v4 hosting the GLM
		// family".
		// https://docs.bigmodel.cn/cn/guide/develop/http/introduction
		source: "internal/catalog/verified.go entry \"bigmodel\" (verified from provider docs): \"...hosting the GLM family\" — https://docs.bigmodel.cn/cn/guide/develop/http/introduction",
	},
	{
		// item C6/G7-1: qwen-cloud does NOT have one family. The catalog's
		// static model list (internal/catalog/providers_models.go entry
		// "qwen-cloud", models.dev snapshot 2026-12-09) lists 49 models:
		// 35 Qwen and 14 non-Qwen — GLM, DeepSeek, Kimi and Macaron. The
		// single "qwen" row bucketed every model as Qwen, so a kimi-k3 429
		// wrongly widened the lock to qwen-max. Split the row by the actual
		// model family instead.
		providerID: "qwen-cloud",
		family:     "glm",
		models:     []string{"ZHIPU/GLM-5.2", "ZHIPU/GLM-5.3", "glm-5.2", "glm-5.3-prime", "glm-5.4"},
		source:     "internal/catalog/verified.go entry qwen-cloud (verified 2026-11-27 against Alibaba's Model Studio docs, https://help.aliyun.com/en/model-studio/base-url) plus static model list internal/catalog/providers_models.go entry qwen-cloud: ZHIPU/GLM-5.2, ZHIPU/GLM-5.3, glm-5.2, glm-5.3-prime and glm-5.4 belong to the GLM family",
	},
	{
		providerID: "qwen-cloud",
		family:     "deepseek",
		models:     []string{"deepseek-v4-flash-0731"},
		source:     "internal/catalog/verified.go entry qwen-cloud plus static model list internal/catalog/providers_models.go entry qwen-cloud: deepseek-v4-flash-0731 belongs to the DeepSeek family",
	},
	{
		providerID: "qwen-cloud",
		family:     "kimi",
		models:     []string{"kimi-k3", "kimi-k3.1-pro", "kimi-k3.1-pro-prime", "kimi/kimi-k3"},
		source:     "internal/catalog/verified.go entry qwen-cloud plus static model list internal/catalog/providers_models.go entry qwen-cloud: kimi-k3, kimi-k3.1-pro, kimi-k3.1-pro-prime and kimi/kimi-k3 belong to the Kimi family",
	},
	{
		providerID: "qwen-cloud",
		family:     "macaron",
		models:     []string{"mindlab/macaron-v1-tall", "mindlab/macaron-v1.1-coding-venti", "mindlab/macaron-v1.1-venti", "mindlab/macaron-v1.1-venti-pro"},
		source:     "internal/catalog/verified.go entry qwen-cloud plus static model list internal/catalog/providers_models.go entry qwen-cloud: mindlab/macaron-v1-tall, mindlab/macaron-v1.1-coding-venti, mindlab/macaron-v1.1-venti and mindlab/macaron-v1.1-venti-pro belong to the Macaron family",
	},
	{
		providerID: "qwen-cloud",
		family:     "qwen",
		// item C6/G7-1: the Qwen models of qwen-cloud keep the documented
		// Qwen family scope (qwen-max, qwen-plus, ...). Only the models
		// listed here map to "qwen"; GLM/Kimi/DeepSeek/Macaron models map
		// to their own rows above.
		models: []string{"qwen-flash", "qwen-flash-character", "qwen-max", "qwen-mt-flash", "qwen-mt-lite", "qwen-mt-plus", "qwen-plus", "qwen-plus-character", "qwen-plus-character-ja", "qwen-vl-ocr", "qwen3-asr-flash", "qwen3-coder-flash", "qwen3-omni-flash", "qwen3-vl-30b-a3b", "qwen3-vl-plus", "qwen3.5-122b-a10b", "qwen3.5-27b", "qwen3.5-35b-a3b", "qwen3.5-397b-a17b", "qwen3.5-flash", "qwen3.5-omni-flash", "qwen3.5-omni-plus", "qwen3.5-plus", "qwen3.6-27b", "qwen3.6-35b-a3b", "qwen3.6-flash", "qwen3.6-plus", "qwen3.7-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.8-flash", "qwen3.8-max", "qwen3.8-omni-flash", "qwen4-35b-a3b", "qwen4-max"},
		source: "internal/catalog/verified.go entry qwen-cloud (verified 2026-11-27 against Alibaba's Model Studio docs): OpenAI-compatible chat/embeddings for the Qwen family — https://help.aliyun.com/en/model-studio/base-url; static model list internal/catalog/providers_models.go entry qwen-cloud: qwen-max, qwen-plus and the other qwen-* models belong to the Qwen family",
	},
	{
		// item C6/G7-2: evidenced typhoon row. internal/catalog/verified.go
		// entry "typhoon" (verified 2026-11-27 against OpenTyphoon's own
		// docs): OpenAI-compatible chat completions at
		// api.opentyphoon.ai/v1 for the Typhoon Thai-language family.
		// https://docs.opentyphoon.ai/en/quickstart/
		providerID: "typhoon",
		family:     "typhoon",
		source:     "internal/catalog/verified.go entry typhoon (verified 2026-11-27 against OpenTyphoon's own docs): OpenAI-compatible chat completions at api.opentyphoon.ai/v1 for the Typhoon Thai-language family — https://docs.opentyphoon.ai/en/quickstart/",
	},
	{
		providerID: "maritalk",
		family:     "sabia",
		// internal/catalog/verified.go entry "maritalk"
		// (VerificationDocs, verified 2026-11-27 against Maritaca's
		// own OpenAI-compat docs): "OpenAI-compatible client base
		// https://chat.maritaca.ai/api for the Sabia family".
		// https://docs.maritaca.ai/en/api/openai-compatibility
		source: "internal/catalog/verified.go entry \"maritalk\" (verified from provider docs): \"...for the Sabia family\" — https://docs.maritaca.ai/en/api/openai-compatibility",
	},
}

// familyScope reports the quota family scope for one model of one
// provider: the per-provider table wins when the provider is listed.
// A row whose models list is non-empty covers only those models
// (qwen-cloud hosts several families); a row with an empty models list
// names the single family scope every model of the provider shares.
// Providers absent from the table keep the global name-suffix heuristic
// FamilyOf(model) — the conservative rule that never widens a lock on
// a guess — so the heuristic is retained for the 648 providers without
// evidenced catalog family data.
func familyScope(providerID, model string) string {
	for _, e := range providerFamilyScopes {
		if e.providerID != providerID {
			continue
		}
		if len(e.models) > 0 {
			covered := false
			for _, m := range e.models {
				if m == model {
					covered = true
					break
				}
			}
			if !covered {
				continue
			}
		}
		return e.family
	}
	return FamilyOf(model)
}

// allDigits reports whether s is a non-empty run of ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// DefaultModelLockoutBase is the first lockout cooldown (120 s).
const DefaultModelLockoutBase = 120 * time.Second

// DefaultModelLockoutMax is the lockout cooldown cap (30 min).
const DefaultModelLockoutMax = 30 * time.Minute

// DefaultModelLockoutSteps is the exponential ladder cap (10).
const DefaultModelLockoutSteps = 10

// lockoutKey is one (provider, key, model) triple. The NUL separator
// cannot appear in a provider ID, a key ID, or a model name the
// engine routes (see ClientKey for the same construction).
type lockoutKey struct {
	provider string
	keyID    string
	model    string
}

// lockoutEntry is one triple's live lockout: how many consecutive
// eligible failures built it, and when the lock ends.
type lockoutEntry struct {
	failures int
	until    time.Time
}

// quotaFamilyKey is one quota family: (provider, key, family). A
// 402/403/429 on any member locks the family — every member shares
// the same upstream quota bucket, so they are dying the same death.
type quotaFamilyKey struct {
	provider string
	keyID    string
	family   string
}

// ModelLockout is the live per-triple lockout table. The zero value
// is unusable — build it with NewModelLockout. Safe for concurrent use.
type ModelLockout struct {
	mu       sync.Mutex
	cfg      LockoutConfig
	codes    map[int]bool
	famCodes map[int]bool
	entries  map[lockoutKey]*lockoutEntry
	families map[quotaFamilyKey]*lockoutEntry
}

// NewModelLockout builds a lockout table from cfg, filling defaults
// for every unset field. A disabled cfg still returns a usable
// table — every method is a no-op until Enabled is true, so callers
// never branch on it.
func NewModelLockout(cfg LockoutConfig) *ModelLockout {
	if len(cfg.ErrorCodes) == 0 {
		cfg.ErrorCodes = DefaultModelLockoutCodes
	}
	if cfg.BaseCooldown <= 0 {
		cfg.BaseCooldown = DefaultModelLockoutBase
	}
	if cfg.MaxCooldown <= 0 {
		cfg.MaxCooldown = DefaultModelLockoutMax
	}
	if cfg.MaxCooldown < cfg.BaseCooldown {
		cfg.MaxCooldown = cfg.BaseCooldown
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = DefaultModelLockoutSteps
	}
	codes := make(map[int]bool, len(cfg.ErrorCodes))
	for _, c := range cfg.ErrorCodes {
		codes[c] = true
	}
	famCodes := make(map[int]bool, len(DefaultQuotaFamilyLockoutCodes))
	for _, c := range DefaultQuotaFamilyLockoutCodes {
		famCodes[c] = true
	}
	return &ModelLockout{cfg: cfg, codes: codes, famCodes: famCodes, entries: map[lockoutKey]*lockoutEntry{}, families: map[quotaFamilyKey]*lockoutEntry{}}
}

// Enabled reports whether the lockout is on.
func (m *ModelLockout) Enabled() bool {
	return m != nil && m.cfg.Enabled
}

// cooldownFor is the cooldown for the Nth consecutive eligible
// failure (N >= 1): base * 2^(N-1), capped at maxSteps steps and
// at MaxCooldown.
func (m *ModelLockout) cooldownFor(n int) time.Duration {
	steps := n - 1
	if steps > m.cfg.MaxSteps-1 {
		steps = m.cfg.MaxSteps - 1
	}
	if steps < 0 {
		steps = 0
	}
	d := m.cfg.BaseCooldown * time.Duration(1<<uint(steps))
	if d <= 0 || d > m.cfg.MaxCooldown {
		return m.cfg.MaxCooldown
	}
	return d
}

// Record notes one failure on the triple. It returns (locked, until):
// locked is true when the triple is locked after this failure, until
// is when the lock ends. It is a no-op returning (false, zero) when
// the lockout is off, when the status is not lockout-eligible, or
// when the error is nil.
func (m *ModelLockout) Record(providerID, keyID, model string, status int) (bool, time.Time) {
	if !m.Enabled() || (!m.codes[status] && !m.famCodes[status]) {
		return false, time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	// Quota-family statuses lock every model sharing the family's
	// quota bucket: the sibling triples did not fail yet, but they
	// are the same dead pool, and the engine consults the family
	// lock before dialing any of them.
	if m.famCodes[status] {
		fk := quotaFamilyKey{providerID, keyID, familyScope(providerID, model)}
		fe := m.families[fk]
		if fe == nil {
			fe = &lockoutEntry{}
			m.families[fk] = fe
		}
		if !fe.until.IsZero() && now.After(fe.until) {
			fe.failures = 0
		}
		fe.failures++
		fe.until = now.Add(m.cooldownFor(fe.failures))
		return true, fe.until
	}
	// 404 and the transport codes stay exact-triple locks: an
	// unknown model is one name, a transport blip is one endpoint.
	k := lockoutKey{providerID, keyID, model}
	e := m.entries[k]
	if e == nil {
		e = &lockoutEntry{}
		m.entries[k] = e
	}
	// A lock that already expired restarts the ladder: the model
	// recovered, failed again, and earns the base cooldown — not
	// the rung it died on last time.
	if !e.until.IsZero() && now.After(e.until) {
		e.failures = 0
	}
	e.failures++
	e.until = now.Add(m.cooldownFor(e.failures))
	return true, e.until
}

// Clear removes any lockout on the triple AND its quota family (a
// success on the model proves the pool is alive again).
func (m *ModelLockout) Clear(providerID, keyID, model string) {
	if !m.Enabled() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, lockoutKey{providerID, keyID, model})
	delete(m.families, quotaFamilyKey{providerID, keyID, familyScope(providerID, model)})
}

// ReEnable removes every lock on one model manually: the triple lock
// and the quota-family lock. This is the operator's re-enable button —
// a cooldown believed wrong (upstream fixed early) ends now. Reports
// whether anything was actually removed.
func (m *ModelLockout) ReEnable(providerID, keyID, model string) bool {
	if !m.Enabled() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, hadTriple := m.entries[lockoutKey{providerID, keyID, model}]
	fk := quotaFamilyKey{providerID, keyID, familyScope(providerID, model)}
	_, hadFamily := m.families[fk]
	delete(m.entries, lockoutKey{providerID, keyID, model})
	delete(m.families, fk)
	return hadTriple || hadFamily
}

// Locked reports whether the triple is locked right now — either by
// its own record or by a quota-family lock on any sibling model — and
// until when. An expired lock reports unlocked (and is pruned).
func (m *ModelLockout) Locked(providerID, keyID, model string) (time.Time, bool) {
	if !m.Enabled() {
		return time.Time{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	until := time.Time{}
	locked := false
	if e := m.entries[lockoutKey{providerID, keyID, model}]; e != nil && !e.until.IsZero() {
		if now.After(e.until) {
			delete(m.entries, lockoutKey{providerID, keyID, model})
		} else {
			until, locked = e.until, true
		}
	}
	fam := quotaFamilyKey{providerID, keyID, familyScope(providerID, model)}
	if fe := m.families[fam]; fe != nil && !fe.until.IsZero() {
		if now.After(fe.until) {
			delete(m.families, fam)
		} else if !locked || fe.until.After(until) {
			until, locked = fe.until, true
		}
	}
	return until, locked
}

// LockoutStatus is one triple's live lockout, for observability.
type LockoutStatus struct {
	ProviderID string
	KeyID      string
	Model      string
	Failures   int
	Until      time.Time
}

// Locks returns every live (unexpired) lockout, in no particular
// order. Empty when the lockout is off or nothing is locked.
func (m *ModelLockout) Locks() []LockoutStatus {
	if !m.Enabled() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := make([]LockoutStatus, 0, len(m.entries)+len(m.families))
	for k, e := range m.entries {
		if e.until.IsZero() || now.After(e.until) {
			continue
		}
		out = append(out, LockoutStatus{ProviderID: k.provider, KeyID: k.keyID, Model: k.model, Failures: e.failures, Until: e.until})
	}
	for k, e := range m.families {
		if e.until.IsZero() || now.After(e.until) {
			continue
		}
		out = append(out, LockoutStatus{ProviderID: k.provider, KeyID: k.keyID, Model: k.family, Failures: e.failures, Until: e.until})
	}
	return out
}

// lockoutRecord notes one attempt failure on the model lockout
// (M4.3): a lockout-eligible status on a real call locks the
// (provider, key, model) triple. Self-guarding: a nil engine, a
// disabled lockout, a cancellation, or a status outside the code
// list records nothing — callers never branch on it.
func (e *Engine) lockoutRecord(att Attempt, err error) {
	if e == nil || e.lockouts == nil || err == nil {
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	e.lockouts.Record(att.ProviderID, att.KeyID, att.Model, lockoutStatusOf(err))
}

// lockoutClear clears any lockout on the triple (a success on it).
func (e *Engine) lockoutClear(att Attempt) {
	if e == nil || e.lockouts == nil {
		return
	}
	e.lockouts.Clear(att.ProviderID, att.KeyID, att.Model)
}

// lockoutLocked reports whether the attempt's triple is locked right
// now, and until when. False when the lockout is off.
func (e *Engine) lockoutLocked(att Attempt) (time.Time, bool) {
	if e == nil || e.lockouts == nil {
		return time.Time{}, false
	}
	return e.lockouts.Locked(att.ProviderID, att.KeyID, att.Model)
}

// ReEnableModelLockout is the operator's re-enable button: removes
// the triple lock and the quota-family lock on one model. Reports
// whether a lock was actually removed (false means nothing was
// locked — the API layer answers 404 on that).
func (e *Engine) ReEnableModelLockout(providerID, keyID, model string) bool {
	if e == nil || e.lockouts == nil {
		return false
	}
	return e.lockouts.ReEnable(providerID, keyID, model)
}

// ModelLockouts returns every live (unexpired) model lockout, for
// observability. Empty when the lockout is off or nothing is locked.
func (e *Engine) ModelLockouts() []LockoutStatus {
	if e == nil || e.lockouts == nil {
		return nil
	}
	return e.lockouts.Locks()
}

// lockoutStatusOf classifies an attempt error for the lockout: the
// HTTP status when the error carries one, or 0 when it does not
// (transport errors, cancellations, empty streams have no status
// and never lock). Cancellations report 0 — a cancelled call is
// not a failure of the model.
func lockoutStatusOf(err error) int {
	if err == nil {
		return 0
	}
	cls := provider.ClassifyError(err, provider.EndpointChatCompletions)
	return cls.Status
}
