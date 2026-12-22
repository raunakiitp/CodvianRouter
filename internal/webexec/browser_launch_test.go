package webexec

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
)

// stubBrowserSession is a BrowserSession that never touches a browser; it
// stands in for a successful launch in the retry-policy tests below.
type stubBrowserSession struct{}

func (stubBrowserSession) ImportStorageState(context.Context, string) (*SessionState, error) {
	return &SessionState{}, nil
}

func (stubBrowserSession) Close() error { return nil }

// swapLaunchAttempt replaces the launch seam for one test and restores it
// afterwards.
func swapLaunchAttempt(t *testing.T, fake func(context.Context, []chromedp.ExecAllocatorOption) (BrowserSession, error)) {
	t.Helper()
	orig := launchChromedpAttempt
	launchChromedpAttempt = fake
	t.Cleanup(func() { launchChromedpAttempt = orig })
}

func startTimeoutErr() error {
	return fmt.Errorf("webexec: launch headless chrome: %w (the limit is 30s)", chromedp.ErrStartTimeout)
}

// A Chrome start that times out is a transient environment failure (the
// process started but never answered on the DevTools pipe — seen on a
// contended CI runner while the same code passed on the twin run): the
// launch must be retried with a fresh attempt until it answers.
func TestBrowserLaunchRetriesStartTimeout(t *testing.T) {
	calls := 0
	swapLaunchAttempt(t, func(context.Context, []chromedp.ExecAllocatorOption) (BrowserSession, error) {
		calls++
		if calls < 3 {
			return nil, startTimeoutErr()
		}
		return stubBrowserSession{}, nil
	})

	session, err := newChromedpSession(context.Background())
	if err != nil {
		t.Fatalf("launch after start timeouts: %v", err)
	}
	if session == nil {
		t.Fatal("launch returned a nil session")
	}
	if calls != 3 {
		t.Fatalf("launch attempts = %d, want 3 (two timeouts, then success)", calls)
	}
}

// Only a start timeout is retried: any other launch failure (missing
// binary, bad flags) must surface at once, not after repeated attempts.
func TestBrowserLaunchDoesNotRetryOtherErrors(t *testing.T) {
	calls := 0
	swapLaunchAttempt(t, func(context.Context, []chromedp.ExecAllocatorOption) (BrowserSession, error) {
		calls++
		return nil, errors.New("webexec: launch headless chrome: chrome failed to start")
	})

	if _, err := newChromedpSession(context.Background()); err == nil {
		t.Fatal("launch with a non-timeout failure returned no error")
	}
	if calls != 1 {
		t.Fatalf("launch attempts = %d, want 1 for a non-timeout failure", calls)
	}
}

// Retries are bounded: a browser that never answers fails the launch
// after browserLaunchAttempts tries, with the start-timeout error intact
// for the caller to classify.
func TestBrowserLaunchGivesUpAfterAttempts(t *testing.T) {
	calls := 0
	swapLaunchAttempt(t, func(context.Context, []chromedp.ExecAllocatorOption) (BrowserSession, error) {
		calls++
		return nil, startTimeoutErr()
	})

	_, err := newChromedpSession(context.Background())
	if !errors.Is(err, chromedp.ErrStartTimeout) {
		t.Fatalf("launch error = %v, want it to wrap chromedp.ErrStartTimeout", err)
	}
	if calls != browserLaunchAttempts {
		t.Fatalf("launch attempts = %d, want %d", calls, browserLaunchAttempts)
	}
}

// A cancelled caller stops the retry loop: no further Chrome processes
// are started for a launch nobody is waiting for.
func TestBrowserLaunchStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	swapLaunchAttempt(t, func(context.Context, []chromedp.ExecAllocatorOption) (BrowserSession, error) {
		calls++
		cancel()
		return nil, startTimeoutErr()
	})

	if _, err := newChromedpSession(ctx); err == nil {
		t.Fatal("launch with a cancelled context returned no error")
	}
	if calls != 1 {
		t.Fatalf("launch attempts = %d, want 1 after cancellation", calls)
	}
}
