//go:build windows

package cli

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// stillActive is the exit code GetExitCodeProcess reports while a
// process is still running (STILL_ACTIVE, 259).
const stillActive = 259

// processAliveByPID reports whether a process with this pid exists
// (OpenProcess + GetExitCodeProcess — a pid that no longer exists
// fails to open).
func processAliveByPID(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// terminateProcess stops a process. Windows has no cross-process
// graceful signal a second process can deliver to a console process
// without also signalling its own console group, so this terminates
// the process (TerminateProcess) — the same trade-off the existing
// lifecycle code makes.
func terminateProcess(p *os.Process) error {
	return p.Kill()
}

// routerProcessImage reports the executable image name of pid, so a
// stale PID file naming a reused pid is caught before signalling.
func routerProcessImage(pid int) string {
	if pid <= 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_PATH]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:size])))
}
