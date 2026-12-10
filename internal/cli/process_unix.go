//go:build !windows

package cli

import (
	"os"
	"syscall"
)

// processAliveByPID reports whether a process with this pid exists
// (signal 0 — the permission-checking probe).
func processAliveByPID(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// terminateProcess asks a process to exit gracefully (SIGTERM); the
// supervisor's own signal handling stops the gateway child.
func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}
