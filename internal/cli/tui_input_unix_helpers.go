//go:build unix

// Platform-neutral pieces of the TUI raw-mode setup shared by the
// linux and darwin backends. The kernel's VTIME counts deciseconds, so
// the refresh interval must be converted to that unit (and clamped to
// the kernel's 1..255 range); and a raw ioctl can report success as
// syscall.Errno(0), which must be normalized to a nil error.
package cli

import (
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// vtimeTicks maps interval to the kernel's VTIME units (deciseconds),
// clamped to the kernel's 1..255 range. VTIME=0 would mean "no timeout"
// and VTIME=1 is the smallest real timeout (100ms), so an interval
// shorter than 100ms is floored at one tick rather than disabling the
// deadline.
func vtimeTicks(interval time.Duration) uint8 {
	ticks := int(interval / (100 * time.Millisecond))
	if ticks < 1 {
		ticks = 1
	}
	if ticks > 255 {
		ticks = 255
	}
	return uint8(ticks)
}

// setTermios applies termios and normalizes success: a raw ioctl can
// surface syscall.Errno(0) as a non-nil error, which must not be
// reported as a failed restore.
func setTermios(fd int, req uint, t *unix.Termios) error {
	if err := unix.IoctlSetTermios(fd, req, t); err != nil {
		if errno, ok := err.(syscall.Errno); ok && errno == 0 {
			return nil
		}
		return err
	}
	return nil
}
