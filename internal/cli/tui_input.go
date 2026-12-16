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
// when the platform's read timeout expires with no keypress — a
// timed-refresh tick the loop uses to re-fetch live data — and returns
// any other read error (for example EIO when the terminal closes) so
// the caller can stop instead of spinning on it.
func readKey(in io.Reader) (string, error) {
	var first [1]byte
	n, err := in.Read(first[:])
	if n > 0 {
		return readKeySequence(in, first[0])
	}
	if err != nil && err != io.EOF {
		// A real read error (EIO on a closed PTY, say) must surface:
		// the loop exits, it does not treat a dead terminal as a tick.
		return "", err
	}
	// n == 0 with nil or EOF: VTIME elapsed with no key. That is the
	// timed-refresh tick, not an error and not end-of-input.
	return "", nil
}

// readKeySequence consumes b and, when b is ESC, the rest of the escape
// sequence. A zero-byte read ends the sequence: a lone ESC is "Esc",
// never "Esc[".
func readKeySequence(in io.Reader, b byte) (string, error) {
	if b != 0x1b {
		return string(b), nil
	}
	c, ok, err := readKeyByte(in)
	if err != nil {
		return "", err
	}
	if !ok || c != '[' {
		// Lone ESC, or ESC followed by a non-CSI byte.
		return "Esc", nil
	}
	seq := make([]byte, 0, 8)
	seq = append(seq, '[')
	for {
		c, ok, err := readKeyByte(in)
		if err != nil {
			return "", err
		}
		if !ok {
			// VTIME elapsed mid-sequence: treat it as a lone ESC
			// rather than inventing a key name.
			return "Esc", nil
		}
		seq = append(seq, c)
		if c >= 0x40 && c <= 0x7e {
			return interpretCSI(string(seq)), nil
		}
		if len(seq) > 64 {
			return "Esc" + string(seq), nil
		}
	}
}

// readKeyByte reads one byte. ok is false when the reader returned no
// bytes with nil or EOF — VTIME elapsed or the stream ended — which the
// caller treats as end-of-input, not as an error.
func readKeyByte(in io.Reader) (byte, bool, error) {
	var b [1]byte
	n, err := in.Read(b[:])
	if n > 0 {
		return b[0], true, nil
	}
	if err != nil && err != io.EOF {
		return 0, false, err
	}
	return 0, false, nil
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
