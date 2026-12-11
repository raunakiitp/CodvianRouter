//go:build !tray

package tray

import (
	"context"
	"fmt"
)

// Run is the build-tag-neutral blocking entry the CLI uses: on headless
// builds (no tray tag) it is RunHeadless; on tray builds
// (tray_gui.go) it draws the tray icon when the platform backend can
// and falls back to this loop otherwise. The signature is identical in
// both builds, so callers never need build-tag-aware code.
func Run(ctx context.Context, sup *Supervisor) error {
	return RunHeadless(ctx, sup)
}

// RunHeadless starts the supervisor if it is not already running and then
// blocks until ctx ends or the child dies unexpectedly.
//
//   - ctx ends: the child is stopped and ctx.Err() is returned.
//   - child dies unexpectedly (retries exhausted): an error naming the
//     exit is returned.
//   - the supervisor is stopped cleanly from elsewhere: nil is returned.
//
// RunHeadless never shows, logs, or transmits any secret; it only reports
// the gateway's lifecycle state.
func RunHeadless(ctx context.Context, sup *Supervisor) error {
	if sup.Status() != "running" {
		if err := sup.Start(ctx); err != nil {
			return err
		}
	}
	doneCh := sup.doneChan()
	if doneCh == nil {
		// Never started (should not happen after a successful Start).
		return nil
	}
	select {
	case <-ctx.Done():
		_ = sup.Stop()
		return ctx.Err()
	case <-doneCh:
		if err := sup.LastError(); err != nil {
			return fmt.Errorf("tray: gateway exited unexpectedly: %w", err)
		}
		return nil
	}
}
