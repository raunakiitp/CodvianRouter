//go:build linux

// Keyboard input for the interactive TUI on Linux. stdin is put into
// cbreak mode with the TCGETS/TCSETS ioctls: x/sys v0.50.0 only exposes
// unix.Tcgetattr/unix.Tcsetattr/unix.TCSANOW on z/OS, so the Linux path
// speaks the kernel's struct termios through ioctl directly. readKey and
// the CSI decoder live in tui_input.go (!windows) and are shared with
// darwin; only enterRawMode differs per OS.
package cli

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// linuxTermios mirrors the kernel's struct termios exactly: four
// unsigned-long flag fields, c_line, the c_cc control-character array
// (indexed by VMIN/VTIME) and the input/output speeds. Field offsets
// match <asm/termios.h> so TCGETS/TCSETS read back what we write.
type linuxTermios struct {
	Iflag  uint64
	Oflag  uint64
	Cflag  uint64
	Lflag  uint64
	Line   uint8
	Cc     [19]uint8
	Ispeed uint32
	Ospeed uint32
}

// enterRawMode puts stdin into cbreak mode (no line buffering, no echo,
// no signals) so keypresses are delivered immediately. VTIME is armed
// to interval in tenths of a second: with VMIN=1, read returns either
// when a key arrives or after interval with no data — that deadline is
// the refresh loop's tick. It returns a restore function (TCSETS back
// to the saved state) that must be called to bring the terminal back.
func enterRawMode(interval time.Duration) (func() error, error) {
	fd := int(os.Stdin.Fd())
	var old linuxTermios
	if _, _, err := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TCGETS), uintptr(unsafe.Pointer(&old))); err != 0 {
		return nil, err
	}
	raw := old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP |
		unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN] = 1
	ticks := int(interval / (10 * time.Millisecond))
	if ticks < 1 {
		ticks = 1
	}
	if ticks > 255 {
		ticks = 255
	}
	raw.Cc[unix.VTIME] = uint8(ticks)
	if _, _, err := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TCSETS), uintptr(unsafe.Pointer(&raw))); err != 0 {
		return nil, err
	}
	return func() error {
		_, _, err := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TCSETS), uintptr(unsafe.Pointer(&old)))
		return err
	}, nil
}
