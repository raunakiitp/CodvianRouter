//go:build tray && !windows && !darwin && !linux

package tray

// tray_gui_other.go: no tray icon backend exists yet for the non-
// Windows platforms under the tray tag (drawing an icon there needs
// the platform GUI toolchain — Cocoa on darwin, GTK/appindicator on
// linux — which is not part of this dependency-free build). trayWindowFor
// reports that honestly and Run falls back to headless supervision;
// see docs/DESKTOP.md.

import (
	"fmt"
	"runtime"
)

// trayWindowFor returns an error on every non-Windows platform: the
// tray build still supervises the gateway (the menu logic and the
// desktop app are tag-free), but no icon is drawn.
func trayWindowFor(_ *Supervisor) (trayWindow, error) {
	return nil, fmt.Errorf("no tray backend for %s (see docs/DESKTOP.md)", runtime.GOOS)
}
