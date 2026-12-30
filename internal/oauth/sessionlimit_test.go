package oauth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestClaudeSessionReset(t *testing.T) {
	tr := NewSessionLimitTracker()
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)

	// A limit response naming a reset time excludes the credential until then.
	tr.RecordLimit("claude", "key-1", reset)
	got, ok := tr.ResetTime("claude", "key-1", time.Now().UTC())
	if !ok {
		t.Fatalf("RecordLimit: expected credential excluded until %s, got ok=false", reset)
	}
	if !got.Equal(reset) {
		t.Fatalf("RecordLimit: reset time = %s, want %s", got, reset)
	}
	// Dashboard sees the reset time while excluded.
	if _, ok := tr.ResetTime("claude", "key-2", time.Now().UTC()); ok {
		t.Fatalf("ResetTime: unexpected exclusion for another credential")
	}

	// Past the reset time the credential re-enables automatically:
	// no manual step, and the stored reset is cleared.
	if got, ok := tr.ResetTime("claude", "key-1", reset.Add(time.Second)); ok {
		t.Fatalf("ResetTime: expected auto re-enable after reset time, still excluded until %s", got)
	}
}

func TestClaudeSessionResetNoTime(t *testing.T) {
	tr := NewSessionLimitTracker()

	// A limit response without a reset time: transient cooldown only,
	// never an invented reset.
	tr.RecordLimit("claude", "key-1", time.Time{})
	if _, ok := tr.ResetTime("claude", "key-1", time.Now().UTC()); ok {
		t.Fatalf("ResetTime: expected no reset time recorded, got ok=true")
	}
	until, ok := tr.CooldownUntil("claude", "key-1", time.Now().UTC())
	if !ok {
		t.Fatalf("CooldownUntil: expected a transient cooldown, got none")
	}
	want := time.Now().UTC().Add(transientCooldown)
	if until.Before(want.Add(-time.Second)) || until.After(want.Add(time.Second)) {
		t.Fatalf("CooldownUntil: until = %s, want about %s", until, want)
	}
	// The cooldown ends on its own.
	if _, ok := tr.CooldownUntil("claude", "key-1", until.Add(time.Second)); ok {
		t.Fatalf("CooldownUntil: expected cooldown to have ended, still cooling")
	}

	// A later real reset replaces the transient cooldown.
	later := time.Now().UTC().Add(time.Hour)
	tr.RecordLimit("claude", "key-1", later)
	got, ok := tr.ResetTime("claude", "key-1", time.Now().UTC())
	if !ok || !got.Equal(later) {
		t.Fatalf("RecordLimit: reset time = %v (ok=%v), want %v", got, ok, later)
	}
}

// --- Claim half (G11): org-UUID memo, 15-minute backoff, listing ---

func claimFetcher(orgUUID string, credits []ResetCredit, err error) SessionLimitClaimFetcher {
	return func(ctx context.Context, provider, key string) (string, []ResetCredit, error) {
		return orgUUID, credits, err
	}
}

func availableCredit() ResetCredit {
	return ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, ResetsTotal: 2}
}

// The claim attempt memoises the profile organization UUID and the
// listing, and reports the credit claimable while the credential is
// limited. Once the limit passes the saved reset stays listed but is
// no longer claimable (upstream grants spend only at the limit wall).
func TestSessionLimitClaimAttemptMemoisesOrgUUIDAndCredits(t *testing.T) {
	tr := NewSessionLimitTracker()
	tr.SetClaimFetcher(claimFetcher("org-1", []ResetCredit{availableCredit()}, nil))
	tr.RecordLimit("claude", "key-1", time.Now().Add(time.Hour))

	attempt, err := tr.AttemptSessionLimitReset(context.Background(), "claude", "key-1")
	if err != nil {
		t.Fatalf("AttemptSessionLimitReset: %v", err)
	}
	if attempt.OrgUUID != "org-1" {
		t.Fatalf("attempt org UUID = %q, want org-1", attempt.OrgUUID)
	}
	if !attempt.Claimable || attempt.Program != "cedar_ember" {
		t.Fatalf("attempt = %+v, want claimable cedar_ember credit while limited", attempt)
	}
	if uuid, ok := tr.OrgUUID("claude", "key-1"); !ok || uuid != "org-1" {
		t.Fatalf("OrgUUID = %q, %v; want org-1 memoised", uuid, ok)
	}
	credits := tr.ListResetCredits("claude", "key-1")
	if len(credits) != 1 || credits[0].ResetsLeft != 1 {
		t.Fatalf("ListResetCredits = %+v, want the one reported grant", credits)
	}
	if _, backingOff := tr.BackoffUntil("claude", "key-1", time.Now()); backingOff {
		t.Fatal("a successful claim attempt recorded a backoff")
	}

	// Past the reset the credential is no longer limited: the credit
	// stays listed and available, but not claimable.
	st := tr.Status("claude", "key-1", time.Now().Add(2*time.Hour))
	if st.Claimable {
		t.Fatalf("status = %+v, want not claimable once the limit passed", st)
	}
	if st.AvailableResets != 1 {
		t.Fatalf("available resets = %d, want the saved reset still listed", st.AvailableResets)
	}
}

// An attempt that cannot complete records the 15-minute backoff, and
// the backoff gates the next attempt without another upstream read.
func TestSessionLimitClaimAttemptFailureBacksOff(t *testing.T) {
	tr := NewSessionLimitTracker()
	calls := 0
	tr.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []ResetCredit, error) {
		calls++
		return "", nil, errors.New("account endpoint returned HTTP 500")
	})

	if _, err := tr.AttemptSessionLimitReset(context.Background(), "claude", "key-1"); err == nil {
		t.Fatal("a failed claim attempt returned no error")
	}
	until, ok := tr.BackoffUntil("claude", "key-1", time.Now())
	if !ok {
		t.Fatal("a failed claim attempt recorded no backoff")
	}
	want := time.Now().Add(resetBackoff)
	if until.Before(want.Add(-time.Second)) || until.After(want.Add(time.Second)) {
		t.Fatalf("backoff until = %s, want about %s (15 minutes)", until, want)
	}

	// Inside the window the next attempt is refused before any
	// upstream read.
	if _, err := tr.AttemptSessionLimitReset(context.Background(), "claude", "key-1"); !errors.Is(err, ErrSessionLimitClaimBackoff) {
		t.Fatalf("second attempt error = %v, want ErrSessionLimitClaimBackoff", err)
	}
	if calls != 1 {
		t.Fatalf("fetcher called %d times, want 1 (backoff gates retries)", calls)
	}
	// The backoff expires on its own.
	if _, ok := tr.BackoffUntil("claude", "key-1", until.Add(time.Second)); ok {
		t.Fatal("backoff did not expire")
	}
}

// A credential the claim half does not apply to earns no backoff and
// no memoised state.
func TestSessionLimitClaimAttemptNotApplicable(t *testing.T) {
	tr := NewSessionLimitTracker()
	tr.SetClaimFetcher(claimFetcher("", nil, ErrNoSessionLimitClaimCredential))

	if _, err := tr.AttemptSessionLimitReset(context.Background(), "openai", "key-1"); !errors.Is(err, ErrNoSessionLimitClaimCredential) {
		t.Fatalf("error = %v, want ErrNoSessionLimitClaimCredential", err)
	}
	if _, ok := tr.BackoffUntil("openai", "key-1", time.Now()); ok {
		t.Fatal("a not-applicable credential earned a backoff")
	}

	// No fetcher installed: same not-applicable answer.
	bare := NewSessionLimitTracker()
	if _, err := bare.AttemptSessionLimitReset(context.Background(), "claude", "key-1"); !errors.Is(err, ErrNoSessionLimitClaimCredential) {
		t.Fatalf("no-fetcher error = %v, want ErrNoSessionLimitClaimCredential", err)
	}
	if bare.ClaimFetcherInstalled() {
		t.Fatal("a tracker with no fetcher reports one installed")
	}
}

// Recording a limit triggers the claim attempt without any explicit
// call: the org UUID and listing appear on their own. Removing the
// trigger from RecordLimit fails this test.
func TestSessionLimitRecordLimitTriggersClaimAttempt(t *testing.T) {
	tr := NewSessionLimitTracker()
	done := make(chan struct{}, 1)
	tr.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []ResetCredit, error) {
		done <- struct{}{}
		return "org-9", []ResetCredit{availableCredit()}, nil
	})

	tr.RecordLimit("claude", "key-1", time.Now().Add(time.Hour))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RecordLimit did not trigger a claim attempt")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if uuid, ok := tr.OrgUUID("claude", "key-1"); ok && uuid == "org-9" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("triggered claim attempt did not memoise the org UUID")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The listing is the upstream's current word: a fresh listing
// replaces the old one wholesale, an empty listing clears it, and
// ListResetCredits returns a sorted copy the caller cannot mutate
// into the tracker.
func TestSessionLimitResetCreditsListingReplaces(t *testing.T) {
	tr := NewSessionLimitTracker()
	later := ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, StartsAt: time.Now().Add(time.Hour)}
	earlier := ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 2, StartsAt: time.Now()}
	tr.RecordResetCredits("claude", "key-1", []ResetCredit{later, earlier})

	got := tr.ListResetCredits("claude", "key-1")
	if len(got) != 2 || !got[0].StartsAt.Equal(earlier.StartsAt) {
		t.Fatalf("ListResetCredits = %+v, want sorted by grant start", got)
	}
	got[0].ResetsLeft = 99
	if again := tr.ListResetCredits("claude", "key-1"); again[0].ResetsLeft == 99 {
		t.Fatal("mutating the returned listing disturbed the tracker")
	}

	tr.RecordResetCredits("claude", "key-1", nil)
	if got := tr.ListResetCredits("claude", "key-1"); len(got) != 0 {
		t.Fatalf("empty listing left stale grants behind: %+v", got)
	}
}

// Available is the spendability rule: eligible, unpaused, resets
// remaining, inside the validity window.
func TestResetCreditAvailable(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name   string
		credit ResetCredit
		want   bool
	}{
		{"available", availableCredit(), true},
		{"ineligible", ResetCredit{Program: "cedar_ember", ResetsLeft: 1}, false},
		{"paused", ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, Paused: true}, false},
		{"spent", ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 0}, false},
		{"not started", ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, StartsAt: now.Add(time.Hour)}, false},
		{"expired", ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, EndsAt: now.Add(-time.Hour)}, false},
		{"in window", ResetCredit{Program: "cedar_ember", Eligible: true, ResetsLeft: 1, StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour)}, true},
	}
	for _, tc := range cases {
		if got := tc.credit.Available(now); got != tc.want {
			t.Errorf("%s: Available = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Concurrent attempts for one credential join the in-flight attempt:
// exactly one upstream read runs, and every caller observes the
// memoised listing (the memoisation lands before the in-flight
// signal closes, so a joined caller never reads an empty outcome).
func TestSessionLimitConcurrentClaimAttemptsJoin(t *testing.T) {
	tr := NewSessionLimitTracker()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var mu sync.Mutex
	calls := 0
	tr.SetClaimFetcher(func(ctx context.Context, provider, key string) (string, []ResetCredit, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		entered <- struct{}{}
		<-release
		return "org-7", []ResetCredit{availableCredit()}, nil
	})
	tr.RecordLimit("claude", "key-1", time.Now().Add(time.Hour))

	// Wait for the RecordLimit-triggered attempt to be in flight,
	// then join it with an explicit attempt.
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("triggered claim attempt never entered the fetcher")
	}
	joined := make(chan ClaimAttempt, 1)
	go func() {
		attempt, err := tr.AttemptSessionLimitReset(context.Background(), "claude", "key-1")
		if err != nil {
			t.Errorf("joined AttemptSessionLimitReset: %v", err)
		}
		joined <- attempt
	}()
	// Give the joined attempt a moment to reach the in-flight wait,
	// then let the fetcher finish.
	time.Sleep(100 * time.Millisecond)
	close(release)

	select {
	case attempt := <-joined:
		if attempt.OrgUUID != "org-7" || len(attempt.Credits) != 1 {
			t.Fatalf("joined attempt = %+v, want org-7 with the memoised listing", attempt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("joined claim attempt did not return")
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("fetcher ran %d times, want exactly one upstream read", calls)
	}
}
