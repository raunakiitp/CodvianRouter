// Subscription session-limit exclusion (G11).
//
// A plan-limit response from an OAuth coding credential names the
// instant its session or weekly window resets. While that instant is
// ahead the credential cannot serve a request, so dialing it only
// burns the operator's time. The engine therefore RECORDS the reset
// when an upstream limit response carries one (learnRateLimitError)
// and FILTERS the credential out of the chain before any dial —
// mirroring the zero-spend filter: every exclusion lands in the trace
// as "skipped_session_limit" with its reason, and a chain left empty
// fails with the earliest reset named instead of dialing a credential
// that cannot answer.
package router

import (
	"fmt"
	"time"

	"github.com/raunakiitp/codvian-router/internal/adaptive"
)

// sessionLimitSource is the subscription session-limit tracker the
// engine records into and filters with. oauth.SessionLimitTracker
// implements it; the interface keeps the router free of the oauth
// dependency. Nil (the default) disables both sides — no behavior
// change for a build that does not wire it.
type sessionLimitSource interface {
	// RecordLimit notes a limit response for one credential: a
	// non-zero resetAt excludes it until that instant; a zero
	// resetAt earns only a transient cooldown.
	RecordLimit(provider, key string, resetAt time.Time)
	// ResetTime reports the reset instant while the credential is
	// excluded by a stated reset (false once it passes).
	ResetTime(provider, key string, now time.Time) (time.Time, bool)
	// CooldownUntil reports the transient cooldown's end for a
	// limit response that named no reset.
	CooldownUntil(provider, key string, now time.Time) (until time.Time, ok bool)
	// BackoffUntil reports the claim-attempt backoff's end: after a
	// reset-credit claim attempt that could not complete, the
	// credential is excluded for the backoff window (15 minutes)
	// and no further attempt is made until it passes.
	BackoffUntil(provider, key string, now time.Time) (until time.Time, ok bool)
}

// SetSessionLimits installs the tracker. Safe to call before serving;
// later calls replace it.
func (e *Engine) SetSessionLimits(s sessionLimitSource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessionLimits = s
}

// SessionLimitsInstalled reports whether a subscription session-limit
// tracker is installed on this engine. It is the wiring probe: main
// installs the production tracker at startup, and with no tracker
// installed both the recording and the credential filter are no-ops.
func (e *Engine) SessionLimitsInstalled() bool {
	return e.sessionLimitsFor() != nil
}

// sessionLimitsFor returns the installed tracker (nil when none).
func (e *Engine) sessionLimitsFor() sessionLimitSource {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessionLimits
}

// SessionLimitNoCandidateError reports that every candidate's
// credential is inside a subscription session-limit exclusion, so no
// provider was dialed. Earliest is the soonest reset the tracker
// knows; the zero time means only transient cooldowns remain.
type SessionLimitNoCandidateError struct {
	Candidates int
	Earliest   time.Time
}

func (e *SessionLimitNoCandidateError) Error() string {
	if e == nil {
		return "every candidate is inside a subscription session-limit exclusion"
	}
	if !e.Earliest.IsZero() {
		return fmt.Sprintf("every candidate (%d) is inside a subscription session-limit exclusion; the earliest reset is %s",
			e.Candidates, e.Earliest.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("every candidate (%d) is inside a subscription session-limit cooldown", e.Candidates)
}

// filterSessionLimited splits the chain into candidates whose
// credential can be dialed and candidates inside a session-limit
// exclusion. reasons[i] explains dropped[i]. earliest is the soonest
// reset instant among the dropped candidates (zero when they are all
// transient cooldowns, or when no reset was stated for any of them).
func (e *Engine) filterSessionLimited(chain []Attempt, now time.Time) (kept, dropped []Attempt, reasons []string, earliest time.Time) {
	t := e.sessionLimitsFor()
	if t == nil {
		return chain, nil, nil, time.Time{}
	}
	for _, att := range chain {
		if resetAt, excluded := t.ResetTime(att.ProviderID, att.KeyID, now); excluded {
			dropped = append(dropped, att)
			reasons = append(reasons, fmt.Sprintf("session limit: the credential is excluded until %s", resetAt.UTC().Format(time.RFC3339)))
			if earliest.IsZero() || resetAt.Before(earliest) {
				earliest = resetAt
			}
			continue
		}
		if until, cooling := t.CooldownUntil(att.ProviderID, att.KeyID, now); cooling {
			dropped = append(dropped, att)
			reasons = append(reasons, fmt.Sprintf("session limit: a limit response named no reset, so the credential cools down until %s", until.UTC().Format(time.RFC3339)))
			continue
		}
		if until, backingOff := t.BackoffUntil(att.ProviderID, att.KeyID, now); backingOff {
			dropped = append(dropped, att)
			reasons = append(reasons, fmt.Sprintf("session limit: the reset-credit claim attempt could not complete, so the credential backs off until %s", until.UTC().Format(time.RFC3339)))
			if earliest.IsZero() || until.Before(earliest) {
				earliest = until
			}
			continue
		}
		kept = append(kept, att)
	}
	return kept, dropped, reasons, earliest
}

// recordSessionLimit notes the subscription session-limit signal a
// limit response carried, so the credential is filtered out until the
// reset the upstream itself named. A limit response that names no
// reset earns only the tracker's transient cooldown — a reset instant
// is never invented. Recording also triggers the tracker's
// reset-credit claim attempt (profile organization UUID + credit
// listing) off this path; an attempt that cannot complete records
// the 15-minute backoff the filter above enforces.
func (e *Engine) recordSessionLimit(att Attempt, sig *adaptive.RateLimitSignals) {
	if sig == nil {
		return
	}
	if sig.SessionLimitResetAt == nil && sig.SessionLimitStatus == "" && sig.SessionLimitClaim == "" {
		return
	}
	t := e.sessionLimitsFor()
	if t == nil {
		return
	}
	if sig.SessionLimitResetAt != nil {
		t.RecordLimit(att.ProviderID, att.KeyID, *sig.SessionLimitResetAt)
		return
	}
	t.RecordLimit(att.ProviderID, att.KeyID, time.Time{})
}
