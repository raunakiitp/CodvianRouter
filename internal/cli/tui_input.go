//go:build !windows

// Shared keyboard input for the interactive TUI on Unix: decodes escape
// sequences into named keys. readKey itself is platform-neutral — it
// reads bytes the platform's raw mode delivers — so linux and darwin
// share it; only enterRawModeFD differs (see tui_input_linux.go and
// tui_input_darwin.go).
package cli

import (
	"io"
	"time"
)

// readKey reads one normalized keypress from in. Plain characters are
// returned as-is; CSI escape sequences (arrow keys, etc.) are decoded
// into names like "Up", "Down", "Left", "Right". It returns ("", nil)
// when the platform's read timeout expires with no keypress — a
// timed-refresh tick the loop uses to re-fetch live data — and returns
// any other read error (for example EIO when the terminal closes) so
// the caller can stop instead of spinning on it.
func readKey(in io.Reader, interval time.Duration) (string, error) {
	var first [1]byte
	start := time.Now()
	n, err := in.Read(first[:])
	if n > 0 {
		return readKeySequence(in, first[0], interval)
	}
	if err != nil && err != io.EOF {
		// A real read error (EIO on a closed PTY, say) must surface:
		// the loop exits, it does not treat a dead terminal as a tick.
		return "", err
	}
	if instantEOF(start, interval) {
		// The terminal hung up before (or during) this read: the
		// zero-byte EOF returned far sooner than the VTIME tick
		// could elapse. Reporting a tick here would spin the loop
		// at full speed on a dead terminal, so surface EOF and let
		// the loop shut down cleanly. A hangup that lands after
		// half the tick costs at most one extra tick: the next
		// read returns instantly and takes this path.
		return "", io.EOF
	}
	// n == 0 with nil or EOF after the VTIME interval: no key
	// arrived. That is the timed-refresh tick, not end-of-input.
	return "", nil
}

// instantEOF reports whether a zero-byte read returned too quickly to
// be the VTIME tick: under half the armed tick (VTIME is interval
// floored to deciseconds, minimum 100ms). Only a hangup returns that
// fast; a live terminal blocks for the full tick.
func instantEOF(start time.Time, interval time.Duration) bool {
	ticks := int(interval / (100 * time.Millisecond))
	if ticks < 1 {
		ticks = 1
	}
	if ticks > 255 {
		ticks = 255
	}
	tick := time.Duration(ticks) * 100 * time.Millisecond
	return time.Since(start) < tick/2
}

// readKeySequence consumes b and, when b is ESC, the rest of the escape
// sequence. A zero-byte read ends the sequence: a lone ESC is "Esc",
// never "Esc[".
func readKeySequence(in io.Reader, b byte, interval time.Duration) (string, error) {
	if b != 0x1b {
		return string(b), nil
	}
	c, ok, err := readKeyByte(in, interval)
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
		c, ok, err := readKeyByte(in, interval)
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
func readKeyByte(in io.Reader, interval time.Duration) (byte, bool, error) {
	var b [1]byte
	start := time.Now()
	n, err := in.Read(b[:])
	if n > 0 {
		return b[0], true, nil
	}
	if err != nil && err != io.EOF {
		return 0, false, err
	}
	if instantEOF(start, interval) {
		// Hangup mid-sequence, not a VTIME timeout: surface EOF
		// instead of inventing a lone Esc on a dead terminal.
		return 0, false, io.EOF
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
