package tray

// tray_menu.go is the build-tag-free half of the tray/desktop surface:
// the menu model the tray GUI renders (tray_gui.go, //go:build tray),
// the dashboard/health URL helpers, the health probe, the browser-open
// helper and RunDesktop — the desktop app runner. All of it compiles
// and runs in every build (no GUI, no build tag), so it is unit-tested
// by the plain `go test ./internal/tray/` run.
//
// Secrets rule (whole package): nothing here shows, logs, or transmits
// a secret. The supervisor holds none; the menu rows are fixed
// vocabulary plus the port; the desktop runner only ever prints the
// dashboard URL.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// DefaultGatewayPort is the port the gateway listens on when neither
// --port nor the config file says otherwise — the same default the
// `serve`, `tray` and lifecycle commands use.
const DefaultGatewayPort = 20128

// DashboardURL returns the dashboard URL of a gateway listening on
// port (loopback — the gateway binds 127.0.0.1). A non-positive port
// falls back to DefaultGatewayPort.
func DashboardURL(port int) string {
	if port <= 0 {
		port = DefaultGatewayPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d/dashboard", port)
}

// HealthURL returns the gateway's auth-exempt liveness probe URL for
// port (GET /healthz — no data, no auth). A non-positive port falls
// back to DefaultGatewayPort.
func HealthURL(port int) string {
	if port <= 0 {
		port = DefaultGatewayPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
}

// HealthState is the result of one health probe (or the "not probed
// yet" state the tray shows before its first refresh).
type HealthState struct {
	Probed bool   // false: no probe has run yet
	Code   int    // HTTP status code (err == nil only)
	Err    string // probe error text (connection refused, timeout, ...)
}

// Label renders the one-line health summary the tray menu shows. Fixed
// vocabulary only — never a secret, never raw error text.
func (h HealthState) Label() string {
	switch {
	case !h.Probed:
		return "Health: not checked yet"
	case h.Err != "":
		return "Health: unreachable"
	case h.Code == http.StatusOK:
		return "Health: OK (200)"
	default:
		return fmt.Sprintf("Health: HTTP %d", h.Code)
	}
}

// ProbeHealth performs one GET on url and returns the HTTP status
// code, or the probe error. The response body is discarded (bounded
// read): /healthz has no useful body and the tray never renders one.
func ProbeHealth(url string, timeout time.Duration) (int, error) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, nil
}

// WaitForHealth polls url until GET /healthz answers 200 or the total
// budget runs out. The desktop runner uses it before opening the
// browser, so the browser lands on a live dashboard, not a refused
// connection.
func WaitForHealth(url string, total, interval time.Duration) error {
	deadline := time.Now().Add(total)
	var lastErr error
	var lastCode int
	for {
		code, err := ProbeHealth(url, 2*time.Second)
		if err == nil && code == http.StatusOK {
			return nil
		}
		lastErr, lastCode = err, code
		if time.Now().After(deadline) {
			if lastErr != nil {
				return fmt.Errorf("tray: gateway did not become healthy within %s: %v", total, lastErr)
			}
			return fmt.Errorf("tray: gateway did not become healthy within %s: last status %d", total, lastCode)
		}
		time.Sleep(interval)
	}
}

// Tray menu row IDs — the same vocabulary the GUI renderer and the
// tests share. The three info rows are disabled (they display state,
// they are not actions).
const (
	menuStatus        = "status"
	menuAutoRestart   = "auto-restart"
	menuHealth        = "health"
	menuStart         = "start"
	menuStop          = "stop"
	menuOpenDashboard = "open-dashboard"
	menuQuit          = "quit"
)

// MenuItem is one row of the tray menu. Separator rows carry no id and
// no label; the renderer draws a divider.
type MenuItem struct {
	ID        string
	Label     string
	Disabled  bool
	Separator bool
}

// autoRestartLabel summarizes the supervisor's restart policy state:
// the supervisor restarts the child once on its own after an
// unexpected exit (see supervisor.go). Fixed vocabulary, no error text.
func autoRestartLabel(sup *Supervisor) string {
	switch {
	case sup.Status() == "unknown":
		return "Auto-restart: restarting gateway..."
	case sup.Status() == "running" && sup.AutoRestarts() > 0:
		return "Auto-restart: recovered"
	case sup.Status() == "stopped" && sup.LastError() != nil:
		return "Auto-restart: exhausted (stopped)"
	default:
		return "Auto-restart: idle"
	}
}

// BuildMenu returns the tray menu rows for the supervisor's current
// state: the three disabled info rows (status, auto-restart, health),
// then Start / Stop / Open Dashboard / Quit. Start is enabled only
// while the gateway is stopped; Stop while it is running or restarting;
// Open Dashboard only while the gateway is up. The labels carry no
// secret — the supervisor holds none.
func BuildMenu(sup *Supervisor, port int, health HealthState) []MenuItem {
	status := sup.Status()
	return []MenuItem{
		{ID: menuStatus, Label: "Status: " + status, Disabled: true},
		{ID: menuAutoRestart, Label: autoRestartLabel(sup), Disabled: true},
		{ID: menuHealth, Label: health.Label(), Disabled: true},
		{Separator: true},
		{ID: menuStart, Label: "Start", Disabled: status != "stopped"},
		{ID: menuStop, Label: "Stop", Disabled: status == "stopped"},
		{ID: menuOpenDashboard, Label: "Open Dashboard", Disabled: status == "stopped"},
		{Separator: true},
		{ID: menuQuit, Label: "Quit", Disabled: false},
	}
}

// openURLHook lets tests capture the OpenURL call instead of actually
// launching a browser. Production code never sets it.
var openURLHook func(url string) error

// OpenURL opens url in the OS default browser (rundll32 on Windows,
// open on macOS, xdg-open on Linux — all OS built-ins, so no runtime
// dependency is added). The browser process is detached: OpenURL
// returns as soon as the opener is launched and reaps it later.
func OpenURL(url string) error {
	if openURLHook != nil {
		return openURLHook(url)
	}
	cmd := openURLCmdFor(url)
	if cmd == nil {
		return fmt.Errorf("tray: no browser opener implemented for %s", runtime.GOOS)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("tray: cannot open %s: %w", url, err)
	}
	go func() { _ = cmd.Wait() }() // reap the opener; no zombie
	return nil
}

// openURLCmdFor builds the OS browser-open command for url (nil when
// the platform has no opener). Kept pure so tests can assert the exact
// argv for the running GOOS without launching anything.
func openURLCmdFor(url string) *exec.Cmd {
	switch runtime.GOOS {
	case "windows":
		// rundll32 needs no shell and no quoting dance: the URL is
		// passed as its own argument.
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		return exec.Command("open", url)
	case "linux":
		return exec.Command("xdg-open", url)
	default:
		return nil
	}
}

// desktopWaitHealthBudget is how long RunDesktop waits for the gateway
// to answer /healthz with 200 before giving up (the lifecycle commands
// use a comparable 15s window; the desktop's first boot may also
// create the data dir, so a little more headroom is kept).
const desktopWaitHealthBudget = 30 * time.Second

// RunDesktop is the desktop app runner: it starts the gateway through
// the existing supervisor (restart-once on an unexpected exit, PID
// file, `stop`-command compatible), waits for GET /healthz to return
// 200, opens the dashboard in the default browser and then blocks like
// the headless runner — until ctx ends (child stopped, ctx.Err()
// returned) or the child dies unexpectedly after its restart budget
// (error naming the exit; the health wait already failed honestly in
// that case before any browser was opened).
//
// RunDesktop is deliberately NOT behind the tray build tag: the desktop
// app is a thin wrapper around the single gateway binary and works in
// every build. It never shows, logs, or transmits a secret.
func RunDesktop(ctx context.Context, sup *Supervisor, port int) error {
	if port <= 0 {
		port = DefaultGatewayPort
	}
	if sup.Status() != "running" {
		if err := sup.Start(ctx); err != nil {
			return err
		}
	}
	if err := WaitForHealth(HealthURL(port), desktopWaitHealthBudget, 250*time.Millisecond); err != nil {
		_ = sup.Stop()
		return err
	}
	dash := DashboardURL(port)
	if err := OpenURL(dash); err != nil {
		// The dashboard is served regardless; the browser just has to
		// be opened by hand. Say so, honestly, and keep running.
		fmt.Fprintf(os.Stderr, "codvian-router: desktop: cannot open a browser at %s: %v — open the dashboard there yourself\n", dash, err)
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
