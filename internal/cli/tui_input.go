//go:build !windows

// Shared keyboard input for the interactive TUI on Unix: decodes escape
// sequences into named keys. readKey itself is platform-neutral — it
// reads bytes the platform's raw mode delivers — so linux and darwin
// share it; only enterRawMode differs (see tui_input_linux.go and
// tui_input_darwin.go).
package cli

import (
	"io"
)

// readKey reads one normalized keypress from in. Plain characters are
// returned as-is; CSI escape sequences (arrow keys, etc.) are decoded
// into names like "Up", "Down", "Left", "Right". It returns ("", nil)
// when the platform's read deadline expires with no keypress — a
// timed-refresh tick the loop uses to re-fetch live data.
func readKey(in io.Reader) (string, error) {
	var first [1]byte
	n, err := io.ReadFull(in, first[:])
	if err == io.EOF {
		return "", io.EOF
	}
	if err != nil || n == 0 {
		// The read deadline expired with no key: timed-refresh tick,
		// not an error.
		return "", nil
	}
	b := first[0]
	if b != 0x1b {
		return string(b), nil
	}
	// CSI escape sequence: ESC [ <params...> <final byte 0x40-0x7e>
	var buf [16]byte
	buf[0] = '['
	m := 1
	if _, err := io.ReadFull(in, buf[:1]); err != nil || buf[0] != '[' {
		return "Esc", nil
	}
	for m < len(buf) {
		if _, err := io.ReadFull(in, buf[m:m+1]); err != nil {
			break
		}
		c := buf[m]
		m++
		if c >= 0x40 && c <= 0x7e {
			return interpretCSI(string(buf[:m])), nil
		}
	}
	return interpretCSI(string(buf[:m])), nil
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
