//go:build tray

package tray

// tray_gui.go is the tray-build half of the tray GUI: the blocking
// entry point `Run` and the platform-neutral contract. With `-tags
// tray` the menu rows come from BuildMenu (tray_menu.go, tag-free and
// unit-tested) and are rendered by the platform backend:
//
//   - tray_gui_windows.go — pure win32 (shell32/user32 via
//     golang.org/x/sys, which is already a direct module dependency —
//     no GUI toolkit, no cgo, no new dependency).
//   - tray_gui_other.go — every other platform: no icon backend exists
//     yet, so Run says so honestly and keeps supervising headless.
//
// The menu shows the supervisor's own state: Status, Auto-restart
// (the supervisor's restart-once policy) and Health (GET /healthz),
// plus Start / Stop / Open Dashboard / Quit. The GUI reuses the
// existing Supervisor — it never manages a child on its own — and
// never shows, logs, or transmits a secret.

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"
)

// trayWindowHealth is the per-probe HTTP timeout for the tray icon's
// health tooltip. Defined here (tag-free, //go:build tray) so every
// platform backend (windows, darwin, linux, other) shares one value.
const trayWindowHealth = 2 * time.Second

// trayWindow is the platform tray backend contract.
type trayWindow interface {
	// loop runs the platform event loop until the context ends or the
	// user quits; it stops the supervisor's child before returning.
	loop(ctx context.Context) error
	// destroy releases the icon/window. Safe to call after loop.
	destroy()
}

// Run is the tray build's blocking entry point: it draws the system
// tray icon (when the platform backend can) and runs the supervisor
// until the context ends or the user picks Quit. When no tray backend
// is available (unsupported platform, or a session without a desktop),
// it falls back honestly to the same blocking loop the headless build
// uses — the supervisor keeps running either way.
//
// Unlike the headless runner, the tray does NOT exit when the child
// dies after its restart budget: the menu keeps showing Status /
// Auto-restart / Health so the user can Start again.
func Run(ctx context.Context, sup *Supervisor) error {
	t, err := trayWindowFor(sup)
	if err == nil {
		defer t.destroy()
		return t.loop(ctx)
	}
	fmt.Fprintf(os.Stderr, "codvian-router: tray: no tray icon here (%v) — supervising headless; manage it with the dashboard or `stop`\n", err)
	return runTrayFallbackLoop(ctx, sup)
}

// RunHeadless keeps the headless runner's name available in tray
// builds, so callers (and the tag-free test files) written against it
// compile unchanged. On tray builds it behaves like Run: the tray GUI
// when a backend exists, the honest headless fallback otherwise.
func RunHeadless(ctx context.Context, sup *Supervisor) error {
	return Run(ctx, sup)
}

// runTrayFallbackLoop is the headless blocking loop for tray builds
// (the same contract headless.go implements for !tray builds).
func runTrayFallbackLoop(ctx context.Context, sup *Supervisor) error {
	if sup.Status() != "running" {
		if err := sup.Start(ctx); err != nil {
			return err
		}
	}
	doneCh := sup.doneChan()
	if doneCh == nil {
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

// trayBackendName is used by the fallback message and the tests.
var trayBackendName = fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH)
