package main

// A10.1 item 4 - tray, through the real CLI entry where it can
// terminate, and at the supervisor seams it wires:
//
//   - `tray` (run(["tray"])) starts `serve` as a child supervisor; a
//     child that keeps dying is reported honestly (one restart, then
//     an unexpected-exit error) and the command exits 1. Run through a
//     helper SUBPROCESS so the blocking runner is exercised and then
//     ends with the process, not the test process.
//   - the supervisor starts and stops a short-lived child process.
//   - an unexpected child death is restarted exactly once, then the
//     supervisor reports stopped + the child's error.
//   - RunHeadless (the function runTray calls, driven there by
//     signal.NotifyContext(os.Interrupt, SIGTERM)) blocks until its
//     context ends, then stops the child.
//
// The GUI tray icon stays NOT built (internal/tray/README.md): this
// file adds no icon.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raunakiitp/codvian-router/internal/config"
	"github.com/raunakiitp/codvian-router/internal/tray"
)

// The supervisor runs children with CODVIAN_ROUTER_SUPERVISED=1
// (tray.SupervisedEnv); the helper tests below only do their work
// when that is set, so a normal `go test` run never sleeps or exits.
func a10AsSupervisedChild(t *testing.T) {
	t.Helper()
	if os.Getenv(tray.SupervisedEnv) != "1" {
		t.Skip("tray helper: only meaningful as a supervised child process")
	}
}

func TestA10TrayLingerChild(t *testing.T) {
	a10AsSupervisedChild(t)
	time.Sleep(1500 * time.Millisecond)
}

func TestA10TrayCrashChild(t *testing.T) {
	a10AsSupervisedChild(t)
	os.Exit(3)
}

func a10Self(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return self
}

// TestTraySupervisorStartStopShortLivedChild: the supervisor starts a
// short-lived child process and Stop() ends it cleanly.
func TestTraySupervisorStartStopShortLivedChild(t *testing.T) {
	sup := tray.NewWithCommand(a10Self(t), "-test.run=TestA10TrayLingerChild$")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if sup.Status() != "running" || sup.PID() == 0 {
		t.Fatalf("after Start: status = %q, pid = %d; want running with a live pid", sup.Status(), sup.PID())
	}
	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if sup.Status() != "stopped" {
		t.Fatalf("after Stop: status = %q, want stopped", sup.Status())
	}
}

// TestTraySupervisorRestartsOnceOnUnexpectedDeath: a child that dies
// unexpectedly is restarted exactly once; when the second child dies
// too the supervisor reports stopped with the child's error.
func TestTraySupervisorRestartsOnceOnUnexpectedDeath(t *testing.T) {
	sup := tray.NewWithCommand(a10Self(t), "-test.run=TestA10TrayCrashChild$")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status() == "stopped" && sup.LastError() != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := sup.AutoRestarts(); got != 1 {
		t.Errorf("AutoRestarts = %d, want exactly 1 automatic restart", got)
	}
	if sup.Status() != "stopped" {
		t.Errorf("status = %q, want stopped after both children died", sup.Status())
	}
	if sup.LastError() == nil {
		t.Error("LastError is nil after an unexpected child death")
	}
	_ = sup.Stop()
}

// TestTrayRunHeadlessBlocksUntilContextEnds: RunHeadless — what runTray
// calls with a SIGINT/SIGTERM-driven context — blocks while the child
// lives and stops the child when the context ends, returning the
// context error.
func TestTrayRunHeadlessBlocksUntilContextEnds(t *testing.T) {
	sup := tray.NewWithCommand(a10Self(t), "-test.run=TestA10TrayLingerChild$")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- tray.RunHeadless(ctx, sup) }()

	select {
	case err := <-errCh:
		t.Fatalf("RunHeadless returned early: %v (it must block until the context ends)", err)
	case <-time.After(400 * time.Millisecond):
		// Still blocked with a live child: the SIGINT/SIGTERM wait.
	}
	if sup.Status() != "running" {
		t.Fatalf("while blocked: status = %q, want running", sup.Status())
	}
	cancel() // what a SIGINT/SIGTERM ends up doing
	select {
	case err := <-errCh:
		if err != context.Canceled {
			t.Errorf("RunHeadless error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunHeadless did not return within 10s of the context ending")
	}
	if sup.Status() != "stopped" {
		t.Errorf("after RunHeadless returned: status = %q, want stopped", sup.Status())
	}
}

// The tray dispatch through run(), in a helper subprocess: the
// supervisor's child here is the test binary itself invoked as
// `<self> --port N --config PATH serve`, which cannot run and exits
// immediately, so the supervisor restarts it once and then RunHeadless
// returns the honest unexpected-exit error — runTray reports it and
// exits 1.
const (
	a10EnvTrayConfig = "CODVIAN_ROUTER_A10_TRAY_CONFIG"
	a10EnvTrayResult = "CODVIAN_ROUTER_A10_TRAY_RESULT"
)

func TestA10TrayHelperProcess(t *testing.T) {
	cfgPath := os.Getenv(a10EnvTrayConfig)
	if cfgPath == "" {
		t.Skip("tray CLI helper: only run as a subprocess")
	}
	var code int
	var out, errOut string
	out, errOut = a10CaptureOutput(t, func() {
		code = run([]string{"--config", cfgPath, "tray"})
	})
	res := a10EvalResult{Code: code, Stdout: out + "\n---stderr---\n" + errOut}
	data, _ := json.Marshal(res)
	if err := os.WriteFile(os.Getenv(a10EnvTrayResult), data, 0o600); err != nil {
		t.Fatalf("WriteFile result: %v", err)
	}
}

func TestRunTrayReportsUnexpectedChildDeath(t *testing.T) {
	self := a10Self(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig(filepath.Join(dir, "data"))
	if err := cfg.SetListenPort(20199); err != nil {
		t.Fatalf("SetListenPort: %v", err)
	}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	resultPath := filepath.Join(t.TempDir(), "tray-result.json")
	cmd := exec.Command(self, "-test.run=TestA10TrayHelperProcess$", "-test.timeout=120s")
	cmd.Env = append(os.Environ(),
		a10EnvTrayConfig+"="+cfgPath,
		a10EnvTrayResult+"="+resultPath,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tray helper subprocess failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("tray helper wrote no result: %v\n%s", err, output)
	}
	var res a10EvalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("bad tray result %q: %v", data, err)
	}
	if res.Code != 1 {
		t.Fatalf("tray with a child that cannot serve exit = %d, want 1 (output %q)", res.Code, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "tray:") || !strings.Contains(res.Stdout, "exited unexpectedly") {
		t.Errorf("tray output %q does not report the unexpected child death", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "tray supervisor: config ") {
		t.Errorf("tray output %q does not show the supervisor start line", res.Stdout)
	}
}
