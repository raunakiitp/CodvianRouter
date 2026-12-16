//go:build windows

// Keyboard input for the interactive TUI on Windows. Console input
// stays line-buffered, so each keypress must be followed by Enter;
// digits and q still drive navigation. Arrow keys are not available
// in line-buffered console input (use h/j/k/l or digits instead).
package cli

import (
	"bufio"
	"io"
	"os"
	"strings"
	"time"
)

// enterRawMode is a no-op on Windows: console input remains line
// buffered and there is no timed-refresh tick on this path (readKey
// blocks until a line arrives). The returned restore function does
// nothing; interval is intentionally unused.
func enterRawMode(interval time.Duration) (func() error, error) {
	return enterRawModeFD(os.Stdin.Fd(), interval)
}

// enterRawModeFD is the Windows no-op: console input remains line
// buffered and there is no timed-refresh tick on this path. The fd is
// unused because there is no termios to set; interval is intentionally
// unused as well.
func enterRawModeFD(fd uintptr, interval time.Duration) (func() error, error) {
	_, _ = fd, interval
	return func() error { return nil }, nil
}

// readKey reads one line from in and returns its trimmed content as a
// single keypress. An empty line reports "Enter". The caller passes a
// single, long-lived *bufio.Reader (runTUIInteractive builds one for
// os.Stdin) — readKey no longer constructs a bufio.Reader per call.
// If in is not already a *bufio.Reader it is wrapped once per call
// (only non-TUI callers take that path).
func readKey(in io.Reader) (string, error) {
	var br *bufio.Reader
	if r, ok := in.(*bufio.Reader); ok {
		br = r
	} else {
		br = bufio.NewReader(in)
	}
	line, err := br.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "Enter", nil
	}
	return line, nil
}
