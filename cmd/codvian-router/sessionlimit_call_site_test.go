package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raunakiitp/codvian-router/internal/server"
)

// Task 1E call-site guard: the SHIPPED serve stack must install the
// subscription session-limit tracker itself. Unlike the helper-level
// wiring test, this exercises the real stack-construction path serve
// uses (openStack), so removing the production call site in main.go
// fails this test.
func TestServeStackInstallsSessionLimitTracker(t *testing.T) {
	dir := t.TempDir()
	st, err := openStack(options{configPath: filepath.Join(dir, "config.json")})
	if err != nil {
		t.Fatalf("openStack: %v", err)
	}
	t.Cleanup(func() { st.syncCachesOnShutdown(context.Background()) })
	if st.engine == nil {
		t.Fatal("the stack has no engine")
	}
	if !st.engine.SessionLimitsInstalled() {
		t.Fatal("the serve stack's engine does not carry the session-limit tracker: the production call site (installSessionLimits) is missing from the stack construction")
	}
}

// G11 claim-half call-site guard: the shipped serve stack must
// install the reset-credit claim fetcher on the tracker, or the
// claim attempt never triggers in the binary (the tracker alone
// only records and excludes). Two layers:
//
//   - behavioural: installSessionLimitClaimFetcher on a real stack +
//     Server leaves the tracker with a fetcher installed;
//   - source: runServe actually calls it — removing the production
//     call site in main.go fails the source assertion even though
//     the helper still works when called by hand.
func TestServeStackInstallsSessionLimitClaimFetcher(t *testing.T) {
	dir := t.TempDir()
	st, err := openStack(options{configPath: filepath.Join(dir, "config.json")})
	if err != nil {
		t.Fatalf("openStack: %v", err)
	}
	t.Cleanup(func() { st.syncCachesOnShutdown(context.Background()) })
	if st.sessionLimits == nil {
		t.Fatal("the serve stack carries no session-limit tracker for the claim fetcher")
	}
	if st.sessionLimits.ClaimFetcherInstalled() {
		t.Fatal("the tracker already reports a claim fetcher before installation; the probe cannot distinguish the wiring")
	}
	srv := server.New(st.serving, server.WithSessionLimitTracker(st.sessionLimits))
	t.Cleanup(func() { _ = srv.Close() })
	installSessionLimitClaimFetcher(st, srv)
	if !st.sessionLimits.ClaimFetcherInstalled() {
		t.Fatal("installSessionLimitClaimFetcher left the tracker without a claim fetcher: the claim half would never trigger")
	}

	raw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("reading main.go: %v", err)
	}
	if !strings.Contains(string(raw), "installSessionLimitClaimFetcher(st, srv)") {
		t.Fatal("runServe does not call installSessionLimitClaimFetcher(st, srv): the production claim-fetcher call site is missing")
	}
}
