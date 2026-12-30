//go:build tray && darwin

package tray

// tray_gui_darwin.go is the macOS tray backend for `-tags tray` builds.
//
// Honest platform contract: a macOS menu-bar icon (NSStatusItem) can only
// be created through AppKit/Cocoa, which requires cgo and the macOS SDK.
// This build deliberately stays dependency-free (standard library plus
// golang.org/x/sys only — see .goreleaser.yml and internal/tray/README.md),
// so trayWindowFor returns an error explaining that Cocoa/cgo is required.
// tray_gui.go's Run then logs that and falls back to headless supervision:
// the gateway keeps running, just without a menu-bar icon. No icon is
// ever pretended-to-be-drawn that isn't.
//
// To ship a real macOS menu-bar icon later, on a machine with the macOS
// SDK: re-implement trayWindowFor/loop/destroy here using cgo + AppKit
// (NSStatusItem, NSMenu), and the rest of the tray (BuildMenu, the
// Supervisor, OpenURL via `open`) is already shared and tag-free.
//
// Compile-checked with: GOOS=darwin GOARCH=amd64 go build -tags tray ./internal/tray/

import (
	"context"
	"fmt"
	"runtime"
)

// darwinTray is the macOS tray backend state. It never draws an icon:
// trayWindowFor reports that Cocoa/cgo is required.
type darwinTray struct {
	sup    *Supervisor
	port   int
	health HealthState
}

// trayWindowFor reports that macOS has no stdlib-only tray backend:
// drawing a menu-bar icon needs AppKit/Cocoa via cgo, which this
// dependency-free build does not use. Returning an error makes
// tray_gui.go's Run fall back to headless supervision.
func trayWindowFor(sup *Supervisor) (trayWindow, error) {
	return nil, fmt.Errorf(
		"tray: darwin: no menu-bar icon backend (NSStatusItem needs AppKit/cgo; " +
			"supervising headless — manage the gateway with the dashboard or `stop`)",
	)
}

// loop blocks until ctx ends; there is no icon event loop to run. The
// supervisor's child keeps running under headless supervision.
func (t *darwinTray) loop(ctx context.Context) error {
	<-ctx.Done()
	_ = t.sup.Stop()
	return ctx.Err()
}

// destroy is a no-op: there is no icon or display to release.
func (t *darwinTray) destroy() {}

// health probe helper shared with the menu/tooltip.
func (t *darwinTray) refreshHealth() {
	code, err := ProbeHealth(HealthURL(t.port), trayWindowHealth)
	t.health = HealthState{Probed: true, Code: code}
	if err != nil {
		t.health.Err = "probe failed"
	}
}

// compile-time checks.
var _ trayWindow = (*darwinTray)(nil)

var _ = runtime.GOOS // keep darwin explicit in the build-constraint set
