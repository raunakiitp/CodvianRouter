// Claude OAuth session-limit resets.
//
// When a Claude OAuth credential hits a session limit, the limit
// response may carry a reset time. The pair (provider, key) is then
// excluded until that time and re-enabled automatically once it passes
// — no manual step. A limit response without a reset time only earns a
// transient cooldown: a reset time is never invented.
//
// Claim half: recording a limit also triggers a reset-credit claim
// attempt (AttemptSessionLimitReset, when a fetcher is installed —
// see sessionlimit_claim.go). The attempt reads the credential's
// profile organization UUID and its reset-credit listing from the
// upstream account endpoints and memoises both here, so an operator
// surface can show that a free reset is available for the limited
// credential. An attempt that cannot complete records a 15-minute
// backoff: the credential stays excluded for that window and no
// further attempt is made until it passes. The attempt is read-only —
// spending a credit is an irreversible upstream action whose request
// body shape is not reproducibly public, so the router surfaces the
// claimable credit and its organization instead of spending it
// automatically; the spend itself stays a first-party operator action
// (claude.ai Settings > Usage).
//
// This package owns the record-keeping; the router's exclusion and the
// operator listing surface consume it through ResetTime /
// CooldownUntil / BackoffUntil / Status, and traces use
// SessionLimitResetTrace.
package oauth

import (
	"context"
	"errors"
	"fmt"
	"sort"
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

// resetBackoff is the exclusion applied after a reset-credit claim
// attempt that cannot be completed: long enough that a failing
// account endpoint is not hammered on every limit response, short
// enough that the credential is retried well inside a typical session
// window. It also gates the next claim attempt.
const resetBackoff = 15 * time.Minute

// claimAttemptTimeout bounds one profile+usage claim attempt triggered
// off the limit-record path. The attempt runs off the request path, so
// a slow account endpoint never delays the request that hit the limit.
const claimAttemptTimeout = 10 * time.Second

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

// ResetCredit is one reset-credit grant the upstream account endpoint
// reported for a credential: a free session-limit reset the operator
// may spend. Every field is the upstream's own value; a grant the
// upstream did not report is never invented here.
type ResetCredit struct {
	// Program is the upstream grant programme name the listing
	// carried the grant under (for example "cedar_ember").
	Program string `json:"program"`
	// Eligible is the programme-level eligibility the listing
	// reported for this credential.
	Eligible bool `json:"eligible"`
	// ResetsLeft / ResetsTotal are the grant's remaining and total
	// free resets.
	ResetsLeft  int `json:"resets_left"`
	ResetsTotal int `json:"resets_total"`
	// StartsAt / EndsAt bound the grant's validity window; a zero
	// EndsAt means the listing named no end.
	StartsAt time.Time `json:"starts_at,omitempty"`
	EndsAt   time.Time `json:"ends_at,omitempty"`
	// Paused is the listing's pause flag: a paused grant cannot be
	// spent even with resets left.
	Paused bool `json:"paused"`
}

// Available reports whether the grant can be spent at now: eligible,
// not paused, resets remaining, and inside its validity window.
func (c ResetCredit) Available(now time.Time) bool {
	if !c.Eligible || c.Paused || c.ResetsLeft <= 0 {
		return false
	}
	if !c.StartsAt.IsZero() && now.Before(c.StartsAt) {
		return false
	}
	if !c.EndsAt.IsZero() && !now.Before(c.EndsAt) {
		return false
	}
	return true
}

// SessionLimitClaimFetcher reads one credential's profile
// organization UUID and reset-credit listing from the upstream
// account endpoints. It returns ErrNoSessionLimitClaimCredential
// when the credential is not a Claude OAuth credential the claim
// half applies to — that is not a failure and earns no backoff. Any
// other error means the attempt could not complete.
type SessionLimitClaimFetcher func(ctx context.Context, provider, key string) (orgUUID string, credits []ResetCredit, err error)

// ErrNoSessionLimitClaimCredential marks a credential the claim half
// does not apply to (not a Claude OAuth credential, or no stored
// credential to read the account endpoints with).
var ErrNoSessionLimitClaimCredential = errors.New("oauth: no Claude OAuth credential for session-limit claim attempt")

// ErrSessionLimitClaimBackoff marks a claim attempt refused because
// the credential is inside its backoff window. The attempt's
// BackoffUntil names when the next attempt may run.
var ErrSessionLimitClaimBackoff = errors.New("oauth: session-limit claim attempt is inside its backoff window")

// ClaimAttempt is the outcome of one reset-credit claim attempt: the
// profile organization UUID and listing it read (or had memoised),
// whether a credit is claimable for the currently limited credential,
// and the backoff window when one is active.
type ClaimAttempt struct {
	OrgUUID      string
	Credits      []ResetCredit
	Claimable    bool
	Program      string // programme of the first claimable credit; empty when none
	BackoffUntil time.Time
}

// SessionLimitStatus is one credential's session-limit state at a
// moment: exclusion, cooldown, claim backoff, memoised organization
// UUID and reset-credit listing. It is the operator listing surface's
// read model.
type SessionLimitStatus struct {
	Provider        string
	Key             string
	ResetAt         time.Time // zero when no stated reset is recorded
	Excluded        bool      // a stated reset is still ahead
	CooldownUntil   time.Time // zero when no transient cooldown is active
	BackoffUntil    time.Time // zero when no claim backoff is active
	OrgUUID         string    // empty when no profile has been read yet
	Credits         []ResetCredit
	AvailableResets int  // sum of resets_left over credits available at now
	Claimable       bool // an available credit exists while the credential is limited
}

// SessionLimitTracker records Claude OAuth session-limit resets and
// answers whether a credential is still excluded. Safe for concurrent
// use. Build with NewSessionLimitTracker.
type SessionLimitTracker struct {
	mu         sync.Mutex
	resets     map[sessionLimitKey]time.Time // reset time; zero value = not excluded
	cool       map[sessionLimitKey]time.Time // transient cooldown until
	orgUUIDs   map[sessionLimitKey]string    // memoised profile organization UUID
	backoff    map[sessionLimitKey]time.Time // claim-attempt backoff until
	credits    map[sessionLimitKey][]ResetCredit
	attempting map[sessionLimitKey]chan struct{} // closed when the in-flight attempt finishes
	lastErr    map[sessionLimitKey]error         // last attempt's error; nil after a success
	fetcher    SessionLimitClaimFetcher
}

// NewSessionLimitTracker builds a usable tracker.
func NewSessionLimitTracker() *SessionLimitTracker {
	return &SessionLimitTracker{
		resets:     make(map[sessionLimitKey]time.Time),
		cool:       make(map[sessionLimitKey]time.Time),
		orgUUIDs:   make(map[sessionLimitKey]string),
		backoff:    make(map[sessionLimitKey]time.Time),
		credits:    make(map[sessionLimitKey][]ResetCredit),
		attempting: make(map[sessionLimitKey]chan struct{}),
		lastErr:    make(map[sessionLimitKey]error),
	}
}

// SetClaimFetcher installs the reset-credit claim attempt the
// limit-record path triggers. Nil (the default) disables the claim
// half: limits still record and exclude exactly as before.
func (t *SessionLimitTracker) SetClaimFetcher(f SessionLimitClaimFetcher) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fetcher = f
}

// ClaimFetcherInstalled reports whether a claim fetcher is installed.
// It is the wiring probe for the claim half's production call site.
func (t *SessionLimitTracker) ClaimFetcherInstalled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fetcher != nil
}

// RecordLimit notes a limit response for one credential:
//   - resetAt non-zero: the credential is excluded until resetAt and
//     re-enables automatically once it passes (no manual step).
//   - resetAt zero: no reset time was named — only a transient
//     cooldown applies; a reset time is never invented.
//
// A later real reset replaces a transient cooldown; a transient cooldown
// never disturbs an already-recorded reset time. Recording also
// triggers the claim half off this path (async, deduplicated,
// backoff-gated): the credential's organization UUID and reset-credit
// listing are learned while the limit is fresh.
func (t *SessionLimitTracker) RecordLimit(provider, key string, resetAt time.Time) {
	t.mu.Lock()
	k := sessionLimitKey{provider: provider, key: key}
	if resetAt.IsZero() {
		if _, ok := t.resets[k]; !ok {
			t.cool[k] = time.Now().Add(transientCooldown)
		}
		// A real reset already recorded is kept; either way the
		// claim attempt below still runs off this limit record.
	} else {
		delete(t.cool, k)
		t.resets[k] = resetAt
	}
	t.mu.Unlock()
	t.triggerClaimAttempt(provider, key)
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

// MemoOrgUUID records the profile organization UUID for one
// credential, so the credential's organization can be addressed (for
// example by an operator-spent reset) without re-reading the profile.
// An empty UUID records nothing: an organization is never invented.
func (t *SessionLimitTracker) MemoOrgUUID(provider, key, orgUUID string) {
	if orgUUID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.orgUUIDs[sessionLimitKey{provider: provider, key: key}] = orgUUID
}

// OrgUUID returns the memoised profile organization UUID for one
// credential, and false when none has been read yet.
func (t *SessionLimitTracker) OrgUUID(provider, key string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	uuid, ok := t.orgUUIDs[sessionLimitKey{provider: provider, key: key}]
	return uuid, ok
}

// RecordBackoff excludes one credential for the reset backoff window
// starting at now and gates the next claim attempt until it passes.
// It is recorded when an attempt cannot be completed, so a failing
// account endpoint is retried at most once per window.
func (t *SessionLimitTracker) RecordBackoff(provider, key string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.backoff[sessionLimitKey{provider: provider, key: key}] = now.Add(resetBackoff)
}

// BackoffUntil reports the backoff window's end for one credential,
// and false once it passes or was never recorded. Expired backoffs
// clear automatically.
func (t *SessionLimitTracker) BackoffUntil(provider, key string, now time.Time) (until time.Time, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sessionLimitKey{provider: provider, key: key}
	until, ok = t.backoff[k]
	if !ok || !now.Before(until) {
		delete(t.backoff, k)
		return time.Time{}, false
	}
	return until, true
}

// RecordResetCredits replaces one credential's whole reset-credit
// listing with the listing just read upstream. An empty listing is
// recorded as empty: the upstream reporting no grant is information,
// not an error, and stale grants must not survive it.
func (t *SessionLimitTracker) RecordResetCredits(provider, key string, credits []ResetCredit) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sessionLimitKey{provider: provider, key: key}
	if len(credits) == 0 {
		delete(t.credits, k)
		return
	}
	stored := make([]ResetCredit, len(credits))
	copy(stored, credits)
	t.credits[k] = stored
}

// ListResetCredits returns one credential's recorded reset-credit
// listing, ordered by programme then grant start. The slice is a
// copy; mutating it cannot disturb the tracker. No listing read yet
// (or an upstream listing with no grants) returns empty — never an
// invented grant.
func (t *SessionLimitTracker) ListResetCredits(provider, key string) []ResetCredit {
	t.mu.Lock()
	defer t.mu.Unlock()
	return sortedCredits(t.credits[sessionLimitKey{provider: provider, key: key}])
}

func sortedCredits(stored []ResetCredit) []ResetCredit {
	out := make([]ResetCredit, len(stored))
	copy(out, stored)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Program != out[j].Program {
			return out[i].Program < out[j].Program
		}
		return out[i].StartsAt.Before(out[j].StartsAt)
	})
	return out
}

// Status reports one credential's full session-limit state at now.
// Claimable means an available credit exists while the credential is
// currently limited (stated reset ahead or transient cooldown
// active): upstream grants are spendable only at the limit wall, so a
// saved reset on an unlimited credential is listed but not claimable.
func (t *SessionLimitTracker) Status(provider, key string, now time.Time) SessionLimitStatus {
	resetAt, excluded := t.ResetTime(provider, key, now)
	coolUntil, cooling := t.CooldownUntil(provider, key, now)
	backoffUntil, _ := t.BackoffUntil(provider, key, now)
	orgUUID, _ := t.OrgUUID(provider, key)
	credits := t.ListResetCredits(provider, key)
	st := SessionLimitStatus{
		Provider:     provider,
		Key:          key,
		Excluded:     excluded,
		BackoffUntil: backoffUntil,
		OrgUUID:      orgUUID,
		Credits:      credits,
	}
	if excluded {
		st.ResetAt = resetAt
	}
	if cooling {
		st.CooldownUntil = coolUntil
	}
	limited := excluded || cooling
	for _, c := range credits {
		if c.Available(now) {
			st.AvailableResets += c.ResetsLeft
			if limited && !st.Claimable {
				st.Claimable = true
			}
		}
	}
	return st
}

// triggerClaimAttempt starts one async claim attempt for a credential
// unless no fetcher is installed or an attempt is already in flight
// for it. The backoff gate lives inside AttemptSessionLimitReset.
func (t *SessionLimitTracker) triggerClaimAttempt(provider, key string) {
	t.mu.Lock()
	fetcher := t.fetcher
	_, inFlight := t.attempting[sessionLimitKey{provider: provider, key: key}]
	t.mu.Unlock()
	if fetcher == nil || inFlight {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), claimAttemptTimeout)
		defer cancel()
		_, _ = t.AttemptSessionLimitReset(ctx, provider, key)
	}()
}

// AttemptSessionLimitReset runs one reset-credit claim attempt: read
// the profile organization UUID and the reset-credit listing through
// the installed fetcher, memoise both, and report whether a credit is
// claimable for the limited credential. Concurrent attempts for one
// credential join the in-flight attempt instead of duplicating the
// upstream reads. An attempt that cannot complete records the
// backoff and returns the error; a credential inside its backoff
// window returns ErrSessionLimitClaimBackoff without reading
// upstream; a credential the claim half does not apply to returns
// ErrNoSessionLimitClaimCredential and records no backoff. With no
// fetcher installed it is the same not-applicable answer.
func (t *SessionLimitTracker) AttemptSessionLimitReset(ctx context.Context, provider, key string) (ClaimAttempt, error) {
	k := sessionLimitKey{provider: provider, key: key}
	for {
		t.mu.Lock()
		fetcher := t.fetcher
		if fetcher == nil {
			t.mu.Unlock()
			return ClaimAttempt{}, ErrNoSessionLimitClaimCredential
		}
		if done, inFlight := t.attempting[k]; inFlight {
			t.mu.Unlock()
			select {
			case <-done:
				// The in-flight attempt finished: report its
				// outcome from the memoised state.
				return t.attemptOutcome(provider, key)
			case <-ctx.Done():
				return ClaimAttempt{}, ctx.Err()
			}
		}
		if until, ok := t.backoff[k]; ok && time.Now().Before(until) {
			t.mu.Unlock()
			attempt, _ := t.attemptOutcome(provider, key)
			attempt.BackoffUntil = until
			return attempt, fmt.Errorf("%w until %s", ErrSessionLimitClaimBackoff, until.UTC().Format(time.RFC3339))
		}
		done := make(chan struct{})
		t.attempting[k] = done
		t.mu.Unlock()
		return t.runClaimAttempt(ctx, fetcher, provider, key, done)
	}
}

// runClaimAttempt is the shared attempt body. The caller has marked
// the credential attempting with done; this clears the mark and
// closes done so joined attempts can read the outcome.
func (t *SessionLimitTracker) runClaimAttempt(ctx context.Context, fetcher SessionLimitClaimFetcher, provider, key string, done chan struct{}) (ClaimAttempt, error) {
	k := sessionLimitKey{provider: provider, key: key}
	orgUUID, credits, err := fetcher(ctx, provider, key)
	if err == nil && orgUUID == "" {
		// A listing without the profile organization cannot be
		// addressed later; treat the attempt as not completed
		// rather than memoising half of it.
		err = errors.New("oauth: session-limit claim attempt read no organization UUID from the profile")
	}
	t.mu.Lock()
	if err != nil {
		t.lastErr[k] = err
		if !errors.Is(err, ErrNoSessionLimitClaimCredential) {
			t.backoff[k] = time.Now().Add(resetBackoff)
		}
	} else {
		t.lastErr[k] = nil
		delete(t.backoff, k)
		// Memoise before signalling completion: a joined attempt
		// reads its outcome from the memoised state the moment
		// done closes, so the listing must already be there.
		t.orgUUIDs[k] = orgUUID
		if len(credits) == 0 {
			delete(t.credits, k)
		} else {
			stored := make([]ResetCredit, len(credits))
			copy(stored, credits)
			t.credits[k] = stored
		}
	}
	delete(t.attempting, k)
	close(done)
	t.mu.Unlock()
	if err != nil {
		attempt, _ := t.attemptOutcome(provider, key)
		return attempt, err
	}
	return t.attemptOutcome(provider, key)
}

// attemptOutcome builds the ClaimAttempt from the memoised state and
// the last attempt's error.
func (t *SessionLimitTracker) attemptOutcome(provider, key string) (ClaimAttempt, error) {
	now := time.Now()
	st := t.Status(provider, key, now)
	attempt := ClaimAttempt{
		OrgUUID:      st.OrgUUID,
		Credits:      st.Credits,
		Claimable:    st.Claimable,
		BackoffUntil: st.BackoffUntil,
	}
	if st.Claimable {
		for _, c := range st.Credits {
			if c.Available(now) {
				attempt.Program = c.Program
				break
			}
		}
	}
	t.mu.Lock()
	err := t.lastErr[sessionLimitKey{provider: provider, key: key}]
	t.mu.Unlock()
	return attempt, err
}
