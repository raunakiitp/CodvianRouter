//go:build unix

// Keyboard input for the interactive TUI on Unix (including git-bash
// on Windows): puts stdin into cbreak mode so keypresses arrive
// immediately, and decodes escape sequences into named keys.
package cli

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// enterRawMode puts stdin into cbreak mode (no line buffering, no
// echo, no signals) so keypresses are delivered immediately. It
// returns a restore function that must be called to bring the
// terminal back to its previous state.
func enterRawMode() (func() error, error) {
	fd := int(os.Stdin.Fd())
	old, err := unix.Tcgetattr(fd)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP |
		unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.Tcsetattr(fd, unix.TCSANOW, &raw); err != nil {
		return nil, err
	}
	return func() error { return unix.Tcsetattr(fd, unix.TCSANOW, old) }, nil
}

// readKey reads one normalized keypress from in. Plain characters are
// returned as-is; CSI escape sequences (arrow keys, etc.) are decoded
// into names like "Up", "Down", "Left", "Right".
func readKey(in io.Reader) (string, error) {
	var first [1]byte
	if _, err := io.ReadFull(in, first[:]); err != nil {
		return "", err
	}
	b := first[0]
	if b != 0x1b {
		return string(b), nil
	}
	// CSI escape sequence: ESC [ <params...> <final byte 0x40-0x7e>
	var buf [16]byte
	buf[0] = '['
	n := 1
	if _, err := io.ReadFull(in, buf[:1]); err != nil || buf[0] != '[' {
		return "Esc", nil
	}
	for n < len(buf) {
		if _, err := io.ReadFull(in, buf[n:n+1]); err != nil {
			break
		}
		c := buf[n]
		n++
		if c >= 0x40 && c <= 0x7e {
			return interpretCSI(string(buf[:n])), nil
		}
	}
	return interpretCSI(string(buf[:n])), nil
}

func interpretCSI(s string) string {
	switch s {
	case "[A":
		return "Up"
	case "[B":
		return "Down"
	case "[C":
		return "Right"
	case "[D":
		return "Left"
	case "[H":
		return "Home"
	case "[F":
		return "End"
	}
	if len(s) >= 2 {
		switch s[len(s)-1] {
		case 'A':
			return "Up"
		case 'B':
			return "Down"
		case 'C':
			return "Right"
		case 'D':
			return "Left"
		}
	}
	return "Esc" + s
}
