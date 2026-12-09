// Persistent terminal credential states (Lane G8).
//
// A dead credential — a revoked/banned key, an expired key/token, or
// an account whose credits are exhausted — fails IDENTICALLY on every
// model: the failure is a property of the (provider, key) credential,
// not of any one model. The per-model lockout (lockout.go) and the
// per-(provider,key) cooldown (cooldown.go) both expire: after their
// cooldowns end the engine retries the dead credential, burns an
// attempt on every request, and relearns the same death. That is the
// gap this store closes: a terminal credential state is PERSISTENT —
// it survives restarts and cooldown expiry, and the engine excludes
// the credential from candidate selection for EVERY model until the
// credential actually changes (key rotation / re-add) or an operator
// clears it explicitly.
//
// Scope and deliberate limits (honest, matching the codebase style):
//   - Keyed by (provider, key) — the credential identity, not a
//     model. KeyID "" is a provider-wide legacy key.
//   - Persisted beside the breaker store (Config.TerminalStateStorePath,
//     the same atomic tmp+rename JSON pattern as breaker_store.go):
//     reloaded at engine start, so a restart does not hand a dead
//     credential a clean slate. "" disables persistence exactly like
//     BreakerStorePath.
//   - Classification is at the attempt-failure site, beside
//     lockoutRecord: 402 / quota / credits-exhausted -> credits_exhausted;
//     a 401/403 auth error whose body says revoked/banned/suspended ->
//     banned; an expired key/token -> expired; a PLAIN 401/403 with no
//     such signal is NOT terminal (the lockout/cooldown owns it — a
//     bare auth failure can be a request-scoped rejection, not proof
//     the credential is dead forever).
//   - Cleared only by a credential change (the provider-key-changed
//     hook calls ClearTerminalCredentialsForProvider on rotation/add/
//     remove) or an explicit operator clear via the API. A success NEVER
//     clears it: the credential was classified terminal precisely
//     because it cannot succeed.
package router

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/raunakiitp/codvian-router/internal/provider"
)

// Terminal credential state values. Stable machine-readable slugs the
// dashboard and the API render verbatim.
const (
	// TerminalStateBanned is a credential the upstream says is revoked,
	// banned, suspended, deactivated or otherwise deauthorized. The
	// account/key can never serve again as it stands.
	TerminalStateBanned = "banned"
	// TerminalStateExpired is a credential (or its token) the upstream
	// says has expired: it must be rotated/re-minted, never retried.
	TerminalStateExpired = "expired"
	// TerminalStateCreditsExhausted is an account/key whose credits or
	// quota are exhausted (402 / insufficient_quota / billing): retrying
	// the same credential cannot help until the balance is restored.
	TerminalStateCreditsExhausted = "credits_exhausted"
)

// terminalStoreVersion is the on-disk schema version. A file with any
// other version is ignored (treated as absent) rather than misread —
// durability only, a version skew must never fail engine start.
const terminalStoreVersion = 1

// CredentialTerminalState is one dead credential: which (provider, key)
// it is, why it is dead, and when it was classified. It is the row the
// dashboard lists and the API returns.
type CredentialTerminalState struct {
	ProviderID string    `json:"provider_id"`
	KeyID      string    `json:"key_id"`
	State      string    `json:"state"`
	Reason     string    `json:"reason,omitempty"`
	Since      time.Time `json:"since"`
}

// terminalKey is one credential identity: (provider, key). KeyID "" is
// a provider-wide legacy key.
type terminalKey struct {
	provider string
	keyID    string
}

// terminalEntry is one credential's live terminal state. Guarded by
// e.mu alongside the breaker table.
type terminalEntry struct {
	state  string
	reason string
	since  time.Time
}

// terminalStoreRecord is one entry's durable form.
type terminalStoreRecord struct {
	State  string    `json:"state"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since"`
}

// terminalStoreFile is the whole on-disk document.
type terminalStoreFile struct {
	Version int                            `json:"version"`
	Entries map[string]terminalStoreRecord `json:"entries"`
}

// terminalStoreKey builds the JSON map key for one (provider, key). The
// NUL separator cannot appear in a provider ID or a client key ID (see
// ClientKey / lockoutKey for the same construction).
func terminalStoreKey(providerID, keyID string) string {
	return providerID + "\x00" + keyID
}

// splitTerminalStoreKey reverses terminalStoreKey.
func splitTerminalStoreKey(k string) (providerID, keyID string) {
	if i := strings.IndexByte(k, 0); i >= 0 {
		return k[:i], k[i+1:]
	}
	return k, ""
}

// terminalReasonFor is the human reason recorded for a state. It is a
// stable phrase, never the raw upstream body (a body can echo request
// content; the state slug already carries the machine verdict).
func terminalReasonFor(state string) string {
	switch state {
	case TerminalStateBanned:
		return "credential revoked or banned upstream"
	case TerminalStateExpired:
		return "credential expired upstream"
	case TerminalStateCreditsExhausted:
		return "upstream credits/quota exhausted"
	}
	return ""
}

// markCredentialTerminal classifies one attempt failure and records a
// terminal state on the (provider, key) credential when the failure
// proves the credential itself is dead. It is called beside
// lockoutRecord at every attempt-failure site. Self-guarding: a nil
// engine, a nil error, a cancellation, or a failure that is not a
// credential-death signal records nothing — callers never branch on it.
func (e *Engine) markCredentialTerminal(att Attempt, err error) {
	if e == nil || err == nil {
		return
	}
	state := terminalStateOf(err)
	if state == "" {
		return
	}
	e.mu.Lock()
	if e.terminalStates == nil {
		e.terminalStates = make(map[terminalKey]*terminalEntry)
	}
	e.terminalStates[terminalKey{provider: att.ProviderID, keyID: att.KeyID}] = &terminalEntry{
		state:  state,
		reason: terminalReasonFor(state),
		since:  time.Now(),
	}
	e.mu.Unlock()
	// Persist outside e.mu (save takes it briefly for the snapshot),
	// so disk I/O never blocks the request path.
	e.saveTerminalStore()
}

// terminalStateFor reports the terminal state of one credential, if
// any. It takes e.mu, so callers must NOT already hold it (the attempt
// loops don't; preScreenAttempts does and uses terminalStateLocked).
func (e *Engine) terminalStateFor(providerID, keyID string) (CredentialTerminalState, bool) {
	if e == nil {
		return CredentialTerminalState{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ent := e.terminalStates[terminalKey{provider: providerID, keyID: keyID}]
	if ent == nil {
		return CredentialTerminalState{}, false
	}
	return CredentialTerminalState{ProviderID: providerID, KeyID: keyID, State: ent.state, Reason: ent.reason, Since: ent.since}, true
}

// terminalStateLocked reports whether one credential is terminal. Caller
// holds e.mu.
func (e *Engine) terminalStateLocked(providerID, keyID string) bool {
	return e.terminalStates[terminalKey{provider: providerID, keyID: keyID}] != nil
}

// TerminalCredentialStates returns every live terminal credential state,
// in (provider, key) order. Empty when no credential is dead.
func (e *Engine) TerminalCredentialStates() []CredentialTerminalState {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]CredentialTerminalState, 0, len(e.terminalStates))
	for k, ent := range e.terminalStates {
		if ent == nil {
			continue
		}
		out = append(out, CredentialTerminalState{ProviderID: k.provider, KeyID: k.keyID, State: ent.state, Reason: ent.reason, Since: ent.since})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ProviderID != out[j].ProviderID {
			return out[i].ProviderID < out[j].ProviderID
		}
		return out[i].KeyID < out[j].KeyID
	})
	return out
}

// ClearTerminalCredential clears one credential's terminal state (the
// operator's explicit clear). Reports whether anything was cleared, so
// the API can answer 404 honestly when nothing was dead.
func (e *Engine) ClearTerminalCredential(providerID, keyID string) bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	_, had := e.terminalStates[terminalKey{provider: providerID, keyID: keyID}]
	delete(e.terminalStates, terminalKey{provider: providerID, keyID: keyID})
	e.mu.Unlock()
	if had {
		e.saveTerminalStore()
	}
	return had
}

// ClearTerminalCredentialsForProvider clears every terminal state on one
// provider's keys. This is the credential-change path: a key rotation,
// re-add or removal re-proves the provider's pool, so a previously dead
// credential must get a fresh chance. Reports how many entries cleared.
func (e *Engine) ClearTerminalCredentialsForProvider(providerID string) int {
	if e == nil || providerID == "" {
		return 0
	}
	e.mu.Lock()
	n := 0
	for k := range e.terminalStates {
		if k.provider == providerID {
			delete(e.terminalStates, k)
			n++
		}
	}
	e.mu.Unlock()
	if n > 0 {
		e.saveTerminalStore()
	}
	return n
}

// ClearAllTerminalCredentials clears every terminal credential state
// (operator "clear all"). Reports how many entries cleared.
func (e *Engine) ClearAllTerminalCredentials() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	n := len(e.terminalStates)
	if n > 0 {
		e.terminalStates = make(map[terminalKey]*terminalEntry)
	}
	e.mu.Unlock()
	if n > 0 {
		e.saveTerminalStore()
	}
	return n
}

// saveTerminalStore snapshots the live terminal table and writes it to
// Config.TerminalStateStorePath (atomic tmp+rename). No-op when no path
// is configured. Errors are dropped (durability only, never a request
// failure — the breaker-store / RateLimitStore pattern).
func (e *Engine) saveTerminalStore() {
	path := e.cfg.TerminalStateStorePath
	if path == "" {
		return
	}
	e.terminalStoreMu.Lock()
	defer e.terminalStoreMu.Unlock()
	e.mu.Lock()
	doc := terminalStoreFile{
		Version: terminalStoreVersion,
		Entries: make(map[string]terminalStoreRecord, len(e.terminalStates)),
	}
	for k, ent := range e.terminalStates {
		if ent == nil {
			continue
		}
		doc.Entries[terminalStoreKey(k.provider, k.keyID)] = terminalStoreRecord{State: ent.state, Reason: ent.reason, Since: ent.since}
	}
	e.mu.Unlock()
	raw, err := json.Marshal(doc)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = renameTerminalStoreFile(tmp, path)
}

// renameTerminalStoreFile moves tmp over path, retrying briefly for the
// same Windows transient-lock reason renameBreakerStoreFile does (a
// scanner briefly holding the destination open). Errors stay dropped.
func renameTerminalStoreFile(tmp, path string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// loadTerminalStore restores terminal credential state from
// Config.TerminalStateStorePath into the live table. Called once from
// NewEngine. A missing, unreadable, or wrong-version file is treated as
// "no prior state" — the engine starts clean rather than failing to
// start over a durability file.
func (e *Engine) loadTerminalStore() {
	path := e.cfg.TerminalStateStorePath
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc terminalStoreFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != terminalStoreVersion {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.terminalStates == nil {
		e.terminalStates = make(map[terminalKey]*terminalEntry)
	}
	for k, rec := range doc.Entries {
		providerID, keyID := splitTerminalStoreKey(k)
		if providerID == "" || rec.State == "" {
			continue
		}
		e.terminalStates[terminalKey{provider: providerID, keyID: keyID}] = &terminalEntry{
			state:  rec.State,
			reason: rec.Reason,
			since:  rec.Since,
		}
	}
}

// terminalStateOf classifies one attempt error into a terminal
// credential state, or "" when the failure does not prove the credential
// itself is dead. Rules (Lane G8):
//
//   - 402, or a typed quota/billing error -> credits_exhausted.
//   - A 401/403 auth error whose text says revoked/banned/suspended/
//     deactivated -> banned.
//   - A 401/403 auth error whose text says expired -> expired.
//   - A plain 401/403 with no such signal -> "" (NOT terminal: the
//     lockout/cooldown owns a bare auth failure).
//
// Rate limits, cancellations, content refusals, and every other status
// (5xx, 404, 400, transport) are never terminal credential states.
func terminalStateOf(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ""
	}
	// A rate limit is transient by definition — never a dead credential,
	// even when its body mentions quota.
	var rle *provider.RateLimitError
	if errors.As(err, &rle) {
		return ""
	}
	// A content refusal is the content, not the credential.
	var cre *provider.ContentRefusalError
	if errors.As(err, &cre) {
		return ""
	}
	// A typed quota error is the credential's billing state.
	var qe *provider.QuotaError
	if errors.As(err, &qe) {
		return TerminalStateCreditsExhausted
	}
	cls := provider.ClassifyError(err, provider.EndpointChatCompletions)
	if cls.ContentRefusal {
		return ""
	}
	text := strings.ToLower(terminalErrorText(err))
	switch cls.Status {
	case 402:
		return TerminalStateCreditsExhausted
	case 401, 403:
		if hasExpiredSignal(text) {
			return TerminalStateExpired
		}
		if hasBannedSignal(text) {
			return TerminalStateBanned
		}
		// A plain 401/403 with no signal is NOT terminal.
		return ""
	}
	// A quota/credits phrase on a non-402 status (some providers report
	// exhausted credits as a 400/429-shaped UpstreamError) is still a
	// dead-credential verdict.
	if hasCreditsSignal(text) {
		return TerminalStateCreditsExhausted
	}
	return ""
}

// terminalErrorText gathers every text field an error carries (the
// Error() string plus the typed body/message fields) for signal
// matching.
func terminalErrorText(err error) string {
	if err == nil {
		return ""
	}
	parts := []string{err.Error()}
	var ue *provider.UpstreamError
	if errors.As(err, &ue) {
		parts = append(parts, ue.Body)
	}
	var qe *provider.QuotaError
	if errors.As(err, &qe) {
		parts = append(parts, qe.Message, qe.Body)
	}
	var rle *provider.RateLimitError
	if errors.As(err, &rle) {
		parts = append(parts, rle.Body)
	}
	return strings.Join(parts, " ")
}

// hasBannedSignal reports whether text says the credential was revoked,
// banned, suspended or deauthorized (the terminal "banned" signals).
func hasBannedSignal(text string) bool {
	for _, s := range []string{"revoked", "banned", "suspended", "deactivated", "deauthorized", "account disabled", "key disabled"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// hasExpiredSignal reports whether text says the credential/token
// expired (the terminal "expired" signal).
func hasExpiredSignal(text string) bool {
	for _, s := range []string{"expired", "expiry"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// hasCreditsSignal reports whether text says the credential's credits or
// quota are exhausted (the terminal "credits_exhausted" signal).
func hasCreditsSignal(text string) bool {
	for _, s := range []string{
		"credits exhausted",
		"credit balance",
		"insufficient_quota",
		"insufficient quota",
		"quota exceeded",
		"quota exhausted",
		"exceeded your current quota",
	} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}
