package main

import (
	"context"
	"path/filepath"
	"testing"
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
