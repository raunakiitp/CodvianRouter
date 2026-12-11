package tray

// tray_menu_test.go — unit tests for the G59 tray additions that are
// build-tag-free: the menu model (BuildMenu), the URL helpers, the
// health probe, the browser-open command construction and the desktop
// runner (RunDesktop). They run in the plain `go test ./internal/tray/`
// suite on every platform — no GUI, no tray tag, no new dependency.
//
// The desktop end-to-end test reuses the supervisor's own test-child
// pattern (the test binary drives itself as a supervised child that
// serves /healthz), so RunDesktop is exercised against a REAL child
// process and a REAL HTTP probe, with only the browser launcher
// stubbed.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDashboardURLAndHealthURL(t *testing.T) {
	if got, want := DashboardURL(0), fmt.Sprintf("http://127.0.0.1:%d/dashboard", DefaultGatewayPort); got != want {
		t.Fatalf("DashboardURL(0) = %q, want %q (default port)", got, want)
	}
	if got, want := DashboardURL(12345), "http://127.0.0.1:12345/dashboard"; got != want {
		t.Fatalf("DashboardURL(12345) = %q, want %q", got, want)
	}
	if got, want := HealthURL(0), fmt.Sprintf("http://127.0.0.1:%d/healthz", DefaultGatewayPort); got != want {
		t.Fatalf("HealthURL(0) = %q, want %q (default port)", got, want)
	}
	if got, want := HealthURL(12345), "http://127.0.0.1:12345/healthz"; got != want {
		t.Fatalf("HealthURL(12345) = %q, want %q", got, want)
	}
	if DashboardURL(-7) != DashboardURL(0) || HealthURL(-7) != HealthURL(0) {
		t.Fatal("non-positive ports must fall back to the default port")
	}
}

func TestHealthStateLabel(t *testing.T) {
	cases := []struct {
		h    HealthState
		want string
	}{
		{HealthState{}, "Health: not checked yet"},
		{HealthState{Probed: true, Err: "probe failed"}, "Health: unreachable"},
		{HealthState{Probed: true, Code: http.StatusOK}, "Health: OK (200)"},
		{HealthState{Probed: true, Code: http.StatusServiceUnavailable}, "Health: HTTP 503"},
	}
	for _, c := range cases {
		if got := c.h.Label(); got != c.want {
			t.Fatalf("HealthState %+v Label = %q, want %q", c.h, got, c.want)
		}
	}
}

func TestProbeHealth(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	code, err := ProbeHealth(ok.URL+"/healthz", 2*time.Second)
	if err != nil || code != http.StatusOK {
		t.Fatalf("ProbeHealth = %d, %v; want 200, nil", code, err)
	}
	code, err = ProbeHealth(ok.URL+"/missing", 2*time.Second)
	if err != nil || code != http.StatusNotFound {
		t.Fatalf("ProbeHealth(missing) = %d, %v; want 404, nil", code, err)
	}
	// A refused connection is an error, not a status.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if _, err := ProbeHealth(fmt.Sprintf("http://127.0.0.1:%d/healthz", port), time.Second); err == nil {
		t.Fatal("ProbeHealth on a closed port must return an error")
	}
}

func TestWaitForHealth(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	if err := WaitForHealth(ok.URL+"/healthz", 5*time.Second, 50*time.Millisecond); err != nil {
		t.Fatalf("WaitForHealth on a healthy server: %v", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	err = WaitForHealth(fmt.Sprintf("http://127.0.0.1:%d/healthz", port), 400*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("WaitForHealth on a dead port must time out with an error")
	}
	if !strings.Contains(err.Error(), "did not become healthy") {
		t.Fatalf("timeout error should name the failure honestly, got: %v", err)
	}
}

// menuByID indexes a built menu by row id.
func menuByID(items []MenuItem) map[string]MenuItem {
	m := make(map[string]MenuItem, len(items))
	for _, it := range items {
		m[it.ID] = it
	}
	return m
}

func TestBuildMenuStopped(t *testing.T) {
	name, args := sleepCommand()
	sup := NewWithCommand(name, args...)
	items := BuildMenu(sup, DefaultGatewayPort, HealthState{})
	m := menuByID(items)
	if len(items) != 9 {
		t.Fatalf("menu rows = %d, want 9 (3 info + separator + 3 actions + separator + quit)", len(items))
	}
	if got := m[menuStatus].Label; got != "Status: stopped" || !m[menuStatus].Disabled {
		t.Fatalf("status row = %+v, want disabled \"Status: stopped\"", m[menuStatus])
	}
	if got := m[menuAutoRestart].Label; got != "Auto-restart: idle" || !m[menuAutoRestart].Disabled {
		t.Fatalf("auto-restart row = %+v, want disabled \"Auto-restart: idle\"", m[menuAutoRestart])
	}
	if got := m[menuHealth].Label; got != "Health: not checked yet" || !m[menuHealth].Disabled {
		t.Fatalf("health row = %+v, want disabled \"Health: not checked yet\"", m[menuHealth])
	}
	if m[menuStart].Disabled {
		t.Fatal("Start must be enabled while stopped")
	}
	if !m[menuStop].Disabled {
		t.Fatal("Stop must be disabled while stopped")
	}
	if !m[menuOpenDashboard].Disabled {
		t.Fatal("Open Dashboard must be disabled while stopped (no dashboard to open)")
	}
	if m[menuQuit].Disabled {
		t.Fatal("Quit must always be enabled")
	}
}

func TestBuildMenuRunning(t *testing.T) {
	ctx := context.Background()
	name, args := sleepCommand()
	sup := NewWithCommand(name, args...)
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = sup.Stop() }()
	waitFor(t, 2*time.Second, "status running", func() bool { return sup.Status() == "running" })
	items := BuildMenu(sup, DefaultGatewayPort, HealthState{Probed: true, Code: http.StatusOK})
	m := menuByID(items)
	if !m[menuStart].Disabled {
		t.Fatal("Start must be disabled while running")
	}
	if m[menuStop].Disabled {
		t.Fatal("Stop must be enabled while running")
	}
	if m[menuOpenDashboard].Disabled {
		t.Fatal("Open Dashboard must be enabled while running")
	}
	if got := m[menuHealth].Label; got != "Health: OK (200)" {
		t.Fatalf("health row = %q, want \"Health: OK (200)\"", got)
	}
}

func TestBuildMenuUnknownRestartPending(t *testing.T) {
	ctx := context.Background()
	name, args := failCommand()
	sup := NewWithCommand(name, args...)
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = sup.Stop() }()
	waitFor(t, 3*time.Second, "status unknown (restart pending)", func() bool { return sup.Status() == "unknown" })
	items := BuildMenu(sup, DefaultGatewayPort, HealthState{})
	m := menuByID(items)
	if got := m[menuAutoRestart].Label; got != "Auto-restart: restarting gateway..." {
		t.Fatalf("auto-restart row = %q, want \"Auto-restart: restarting gateway...\"", got)
	}
	if got := m[menuStatus].Label; got != "Status: unknown" {
		t.Fatalf("status row = %q, want \"Status: unknown\"", got)
	}
	if !m[menuStart].Disabled {
		t.Fatal("Start must stay disabled while an automatic restart is pending")
	}
	if m[menuStop].Disabled {
		t.Fatal("Stop must be enabled while an automatic restart is pending (it aborts the backoff)")
	}
}

func TestBuildMenuNeverCarriesSecrets(t *testing.T) {
	name, args := sleepCommand()
	sup := NewWithCommand(name, args...)
	health := HealthState{Probed: true, Code: http.StatusOK}
	for _, items := range [][]MenuItem{
		BuildMenu(sup, DefaultGatewayPort, health),
		BuildMenu(sup, 12345, HealthState{Probed: true, Err: "probe failed"}),
	} {
		for _, it := range items {
			// crk_ is the issued gateway-key format; the supervisor
			// holds no secret, so the menu must never echo one.
			if strings.Contains(it.Label, "crk_") || strings.Contains(it.Label, "Authorization") {
				t.Fatalf("menu row %q looks like it carries a credential", it.Label)
			}
		}
	}
}

func TestOpenURLCommandForCurrentOS(t *testing.T) {
	const url = "http://127.0.0.1:20128/dashboard"
	cmd := openURLCmdFor(url)
	if cmd == nil {
		t.Fatalf("openURLCmdFor(%s) = nil on %s: every supported GOOS needs an opener", url, runtime.GOOS)
	}
	switch runtime.GOOS {
	case "windows":
		if got := cmd.Path; !strings.HasSuffix(strings.ToLower(got), "rundll32.exe") && !strings.HasSuffix(strings.ToLower(got), "rundll32") {
			t.Fatalf("windows opener = %q, want rundll32", got)
		}
		if len(cmd.Args) != 3 || cmd.Args[1] != "url.dll,FileProtocolHandler" || cmd.Args[2] != url {
			t.Fatalf("windows argv = %v, want [rundll32 url.dll,FileProtocolHandler %s]", cmd.Args, url)
		}
	case "darwin":
		if len(cmd.Args) != 2 || cmd.Args[0] != "open" || cmd.Args[1] != url {
			t.Fatalf("darwin argv = %v, want [open %s]", cmd.Args, url)
		}
	case "linux":
		if len(cmd.Args) != 2 || cmd.Args[0] != "xdg-open" || cmd.Args[1] != url {
			t.Fatalf("linux argv = %v, want [xdg-open %s]", cmd.Args, url)
		}
	}
}

func TestSupervisorPortGetter(t *testing.T) {
	if got := NewWithConfig("cfg.json", 1234).Port(); got != 1234 {
		t.Fatalf("NewWithConfig port getter = %d, want 1234", got)
	}
	if got := New("/tmp/g59-port-test", 9999).Port(); got != 9999 {
		t.Fatalf("New port getter = %d, want 9999", got)
	}
	if got := NewWithConfig("cfg.json", 0).Port(); got != 0 {
		t.Fatalf("NewWithConfig(0) port getter = %d, want 0 (port from config file)", got)
	}
}

// g59DesktopHelperServe blocks until the process is killed: the child
// the desktop end-to-end test supervises. It serves /healthz with 200
// on the port named by G59_HELPER_PORT — the minimum the runner needs
// to consider the gateway live (the dashboard itself is served by the
// real gateway, not by a helper).
func TestG59DesktopHelperChild(t *testing.T) {
	if os.Getenv(SupervisedEnv) != "1" {
		t.Skip("desktop helper: only meaningful as a supervised child process")
	}
	portStr := os.Getenv("G59_HELPER_PORT")
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		t.Fatalf("G59_HELPER_PORT = %q, want a port number", portStr)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if err := http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), mux); err != nil {
		t.Fatalf("helper server: %v", err)
	}
	select {} // serve until the supervisor stops us
}

func TestRunDesktopOpensDashboardAndStopsChild(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	t.Setenv("G59_HELPER_PORT", strconv.Itoa(port))

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	sup := NewWithCommand(self, "-test.run=TestG59DesktopHelperChild$")

	opened := make(chan string, 1)
	oldHook := openURLHook
	openURLHook = func(url string) error {
		opened <- url
		return nil
	}
	defer func() { openURLHook = oldHook }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- RunDesktop(ctx, sup, port) }()

	// The browser must be opened exactly at the dashboard URL, after
	// the probe answered 200.
	select {
	case url := <-opened:
		if want := DashboardURL(port); url != want {
			t.Fatalf("opened %q, want the dashboard URL %q", url, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunDesktop never opened the dashboard within 30s")
	}

	// Cancelling the context must stop the child and return
	// context.Canceled (the headless contract).
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunDesktop = %v, want context.Canceled", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("RunDesktop did not return within 15s of the context ending")
	}
	if got := sup.Status(); got != "stopped" {
		t.Fatalf("supervisor status after RunDesktop = %q, want stopped", got)
	}
}

func TestRunDesktopStartFailureOpensNothing(t *testing.T) {
	// A child that cannot start must fail the runner before any
	// browser is opened — no dashboard URL is reachable, so opening
	// one would be dishonest.
	opened := false
	oldHook := openURLHook
	openURLHook = func(url string) error {
		opened = true
		return nil
	}
	defer func() { openURLHook = oldHook }()

	sup := NewWithCommand("g59-no-such-binary-g59")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := RunDesktop(ctx, sup, DefaultGatewayPort)
	if err == nil {
		t.Fatal("RunDesktop with an unstartable child must return an error")
	}
	if opened {
		t.Fatal("RunDesktop must not open a browser when the child never started")
	}
	if got := sup.Status(); got != "stopped" {
		t.Fatalf("supervisor status = %q, want stopped", got)
	}
}
