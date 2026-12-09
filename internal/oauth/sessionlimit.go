// Claude OAuth session-limit resets.
//
// When a Claude OAuth credential hits a session limit, the limit
// response may carry a reset time. The pair (provider, key) is then
// excluded until that time and re-enabled automatically once it passes
// — no manual step. A limit response without a reset time only earns a
// transient cooldown: a reset time is never invented.
//
// This package owns the record-keeping; the router's exclusion and the
// dashboard's "excluded until" feed consume it through ResetTime /
// CooldownUntil, and traces use SessionLimitResetTrace.
package oauth

import (
	"sync"
	"time"
)

// SessionLimitResetTrace is the trace event name for a Claude OAuth
// session-limit exclusion. Traces emit it with the reset time as an
// attribute ("reset_at"), so an exclusion is observable down to the
// instant the credential re-enables.
const SessionLimitResetTrace = "session-limit-reset"

// transientCooldown is the exclusion applied when a limit response
// carries no reset time: short, fixed, and never mistaken for a reset.
const transientCooldown = 30 * time.Second

// sessionLimitKey names one (provider, credential) pair. The NUL
// separator cannot appear in a provider ID or an OAuth credential ID,
// so the keyed map cannot collide.
type sessionLimitKey struct {
	provider string
	key      string
}

// SessionLimitReset is one recorded exclusion: the reset time the limit
// response named (zero when it named none — transient cooldown only).
type SessionLimitReset struct {
	Provider string
	Key      string
	ResetAt  time.Time
}

// TraceAttrs returns the trace attributes for this exclusion: the event
// name "session-limit-reset" plus the reset time in RFC3339.
func (r SessionLimitReset) TraceAttrs() map[string]string {
	return map[string]string{
		"event":    SessionLimitResetTrace,
		"reset_at": r.ResetAt.UTC().Format(time.RFC3339),
	}
}

// SessionLimitTracker records Claude OAuth session-limit resets and
// answers whether a credential is still excluded. Safe for concurrent
// use. Build with NewSessionLimitTracker.
type SessionLimitTracker struct {
	mu     sync.Mutex
	resets map[sessionLimitKey]time.Time // reset time; zero value = not excluded
	cool   map[sessionLimitKey]time.Time // transient cooldown until
}

// NewSessionLimitTracker builds a usable tracker.
func NewSessionLimitTracker() *SessionLimitTracker {
	return &SessionLimitTracker{
		resets: make(map[sessionLimitKey]time.Time),
		cool:   make(map[sessionLimitKey]time.Time),
	}
}

// RecordLimit notes a limit response for one credential:
//   - resetAt non-zero: the credential is excluded until resetAt and
//     re-enables automatically once it passes (no manual step).
//   - resetAt zero: no reset time was named — only a transient
//     cooldown applies; a reset time is never invented.
//
// A later real reset replaces a transient cooldown; a transient cooldown
// never disturbs an already-recorded reset time.
func (t *SessionLimitTracker) RecordLimit(provider, key string, resetAt time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sessionLimitKey{provider: provider, key: key}
	if resetAt.IsZero() {
		if _, ok := t.resets[k]; ok {
			// A real reset is already recorded: keep it.
			return
		}
		t.cool[k] = time.Now().Add(transientCooldown)
		return
	}
	delete(t.cool, k)
	t.resets[k] = resetAt
}

// ResetTime reports the reset time while the credential is excluded,
// and false once it is not. Past resets are cleared automatically, so
// the credential re-enables with no manual step. When there is no
// reset (only a transient cooldown, or nothing at all) it reports false.
func (t *SessionLimitTracker) ResetTime(provider, key string, now time.Time) (resetAt time.Time, excluded bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sessionLimitKey{provider: provider, key: key}
	reset, ok := t.resets[k]
	if !ok {
		return time.Time{}, false
	}
	if !now.Before(reset) {
		// The reset time passed: the credential re-enables itself.
		delete(t.resets, k)
		return time.Time{}, false
	}
	return reset, true
}

// CooldownUntil reports the transient cooldown's end for a credential
// whose limit response carried no reset time, and false once it ends
// or was never recorded.
func (t *SessionLimitTracker) CooldownUntil(provider, key string, now time.Time) (until time.Time, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sessionLimitKey{provider: provider, key: key}
	until, ok = t.cool[k]
	if !ok || !now.Before(until) {
		delete(t.cool, k)
		return time.Time{}, false
	}
	return until, true
}
