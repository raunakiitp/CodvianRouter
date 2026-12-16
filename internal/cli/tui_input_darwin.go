//go:build darwin

// Keyboard input for the interactive TUI on macOS. stdin is put into
// cbreak mode with the kernel's struct termios through x/sys/unix:
// unix.IoctlGetTermios/unix.IoctlSetTermios (TIOCGETA/TIOCSETA) know
// the platform layout, so there is no hand-rolled struct to get wrong.
// readKey and the CSI decoder live in tui_input.go (!windows) and are
// shared with linux; only enterRawMode differs per OS.
package cli

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// enterRawMode puts stdin into cbreak mode with no line buffering, no
// echo and no signals, so keypresses are delivered immediately. VMIN is
// 0 and VTIME is armed to interval/100ms (clamped 1..255 deciseconds):
// a read blocks for at most VTIME*100ms and returns 0 bytes when no key
// arrives, and that timeout is the refresh loop's tick. It returns a
// restore function (TIOCSETA back to the saved state) that must be
// called to bring the terminal back.
func enterRawMode(interval time.Duration) (func() error, error) {
	return enterRawModeFD(os.Stdin.Fd(), interval)
}

// enterRawModeFD is enterRawMode for an explicit terminal fd, so tests
// can drive a PTY instead of the process stdin. It returns a restore
// function that puts the saved termios back and must be called once the
// raw session ends.
func enterRawModeFD(fd uintptr, interval time.Duration) (func() error, error) {
	old, err := unix.IoctlGetTermios(int(fd), unix.TIOCGETA)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP |
		unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN] = 0
	raw.Cc[unix.VTIME] = vtimeTicks(interval)
	if err := setTermios(int(fd), unix.TIOCSETA, &raw); err != nil {
		return nil, err
	}
	return func() error {
		// TIOCSETA back to the saved state. Success is errno 0; a raw
		// syscall must not turn that into syscall.Errno(0).
		return setTermios(int(fd), unix.TIOCSETA, old)
	}, nil
}
