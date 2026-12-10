// `codvian gateway status|keep|stop` — the gateway lifecycle half of
// the launch subsystem (lane G34 item 5).
//
//   - status: reads the supervisor PID file the tray supervisor writes
//     (<config-dir>/router.pid) and probes GET /healthz; exit 0 when
//     the gateway is running, 1 when it is not.
//   - keep: runs the tray supervisor in the foreground — the same
//     supervisor `codvian tray` uses (restart-once on unexpected
//     child exit), without any GUI. Ctrl-C stops the child and exits.
//   - stop: signals the supervisor from the PID file (verifying it is
//     a codvian-router process first); without a PID file it falls
//     back to POST /admin/shutdown with the operator key, and refuses
//     honestly when neither is available.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/raunakiitp/codvian-router/internal/tray"
)

// RunGateway executes `codvian gateway <action>` for action in
// status|keep|stop.
func RunGateway(opts CLIOptions, args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintf(opts.outw(), `codvian gateway — gateway lifecycle for the launch subsystem

Usage:
  codvian gateway status   show whether the gateway is running (PID file + /healthz)
  codvian gateway keep     keep the gateway running in the foreground (supervisor)
  codvian gateway stop     stop the running gateway
`)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	action := args[0]
	rest, configPath := consumeGlobalFlags(args[1:])
	if configPath != "" {
		opts.ConfigPath = configPath
	}
	switch action {
	case "status":
		return gatewayStatus(opts)
	case "keep":
		return gatewayKeep(opts, rest)
	case "stop":
		return gatewayStop(opts)
	default:
		fmt.Fprintf(opts.errw(), "codvian gateway: unknown action %q — supported: status, keep, stop\n", action)
		return 2
	}
}

// gatewayStatus reports the gateway state; exit 0 when running.
func gatewayStatus(opts CLIOptions) int {
	cfg, path, err := LoadResolvedConfig(opts)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway status: cannot load config %s: %v\n", path, err)
		return 1
	}
	port, err := GatewayPort(cfg.Listen)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway status: %v\n", err)
		return 1
	}
	rec, recErr := readPIDRecord(tray.PIDFilePath(path))
	if recErr != nil {
		rec = nil
	}
	healthy := gatewayHealthy(port)
	switch {
	case healthy && rec != nil:
		fmt.Fprintf(opts.outw(), "gateway running on 127.0.0.1:%d (supervisor pid %d, gateway pid %d, /healthz 200)\n", port, rec.SupervisorPID, rec.GatewayPID)
		return 0
	case healthy:
		fmt.Fprintf(opts.outw(), "gateway running on 127.0.0.1:%d (/healthz 200; not supervised — no PID file)\n", port)
		return 0
	case rec != nil:
		fmt.Fprintf(opts.outw(), "gateway NOT running on 127.0.0.1:%d (/healthz unreachable; supervisor pid %d, gateway pid %d recorded in %s)\n", port, rec.SupervisorPID, rec.GatewayPID, tray.PIDFilePath(path))
		return 1
	default:
		fmt.Fprintf(opts.outw(), "gateway NOT running on 127.0.0.1:%d (/healthz unreachable, no PID file)\n", port)
		return 1
	}
}

// gatewayKeep runs the tray supervisor in the foreground until
// Ctrl-C. The supervisor restarts the gateway child once on an
// unexpected exit, exactly like `codvian tray` (minus the GUI).
func gatewayKeep(opts CLIOptions, _ []string) int {
	cfg, path, err := LoadResolvedConfig(opts)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway keep: cannot load config %s: %v\n", path, err)
		return 1
	}
	port, err := GatewayPort(cfg.Listen)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway keep: %v\n", err)
		return 1
	}
	if gatewayHealthy(port) {
		fmt.Fprintf(opts.errw(), "codvian gateway keep: a gateway is already running on 127.0.0.1:%d — stop it first (codvian stop) or use gateway status\n", port)
		return 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	sup := tray.NewWithConfig(path, port)
	if err := sup.Start(sigCtx); err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway keep: supervisor failed: %v\n", err)
		return 1
	}
	<-sigCtx.Done()
	if err := sup.Stop(); err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway keep: supervisor stop: %v\n", err)
		return 1
	}
	fmt.Fprintf(opts.outw(), "gateway keep: stopped cleanly\n")
	return 0
}

// gatewayStop stops the gateway: supervisor PID file first, then the
// authenticated shutdown route as a fallback.
func gatewayStop(opts CLIOptions) int {
	cfg, path, err := LoadResolvedConfig(opts)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway stop: cannot load config %s: %v\n", path, err)
		return 1
	}
	port, err := GatewayPort(cfg.Listen)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway stop: %v\n", err)
		return 1
	}
	pidPath := tray.PIDFilePath(path)
	rec, recErr := readPIDRecord(pidPath)
	if recErr == nil {
		self := os.Getpid()
		if rec.SupervisorPID != self && rec.SupervisorPID > 0 {
			if !processAliveByPID(rec.SupervisorPID) {
				fmt.Fprintf(opts.errw(), "codvian gateway stop: supervisor pid %d is not alive — stale PID file %s? remove it by hand if the gateway is gone\n", rec.SupervisorPID, pidPath)
				return 1
			}
			if err := signalProcessByPID(rec.SupervisorPID); err != nil {
				fmt.Fprintf(opts.errw(), "codvian gateway stop: cannot signal supervisor pid %d: %v\n", rec.SupervisorPID, err)
				return 1
			}
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && gatewayHealthy(port) {
			time.Sleep(100 * time.Millisecond)
		}
		if !gatewayHealthy(port) {
			_ = os.Remove(pidPath)
			fmt.Fprintf(opts.outw(), "gateway stopped (supervisor pid %d signalled, /healthz no longer answers)\n", rec.SupervisorPID)
			return 0
		}
	}
	// Fallback: the authenticated shutdown route.
	key := gatewayKeyFromEnv()
	if key == "" {
		fmt.Fprintf(opts.errw(), "codvian gateway stop: the gateway on 127.0.0.1:%d is not supervised (no PID file) and no key is set — set CODVIAN_ROUTER_GATEWAY_KEY to use the shutdown route, or stop the process that started it\n", port)
		return 1
	}
	base, err := GatewayBaseURL(cfg)
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway stop: %v\n", err)
		return 1
	}
	resp, err := NewGatewayClient(base, key).Do("POST", "/admin/shutdown", []byte("{}"))
	if err != nil {
		fmt.Fprintf(opts.errw(), "codvian gateway stop: shutdown call failed: %v\n", err)
		return 1
	}
	if resp.Status == 202 || resp.Status == 200 {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && gatewayHealthy(port) {
			time.Sleep(100 * time.Millisecond)
		}
		if gatewayHealthy(port) {
			fmt.Fprintln(opts.errw(), "codvian gateway stop: shutdown accepted but the gateway still answers /healthz")
			return 1
		}
		fmt.Fprintf(opts.outw(), "gateway stopped (POST /admin/shutdown accepted)\n")
		return 0
	}
	fmt.Fprintf(opts.errw(), "codvian gateway stop: shutdown refused: HTTP %d %s\n", resp.Status, string(resp.Body))
	return 1
}

// pidRecord mirrors the supervisor PID file JSON.
type pidRecord struct {
	SupervisorPID int `json:"supervisor_pid"`
	GatewayPID    int `json:"gateway_pid"`
	Port          int `json:"port"`
}

// readPIDRecord reads and parses a supervisor PID file.
func readPIDRecord(path string) (*pidRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec pidRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("corrupt PID file %s: %w", path, err)
	}
	if rec.GatewayPID <= 0 {
		return nil, fmt.Errorf("corrupt PID file %s: no gateway pid recorded", path)
	}
	return &rec, nil
}
