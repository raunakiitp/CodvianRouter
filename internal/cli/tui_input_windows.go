//go:build windows

// Keyboard input for the interactive TUI on Windows. Console input
// stays line-buffered, so each keypress must be followed by Enter;
// digits and q still drive navigation. Arrow keys are not available
// in line-buffered console input (use h/j/k/l or digits instead).
package cli

import (
	"bufio"
	"io"
	"strings"
)

// enterRawMode is a no-op on Windows: console input remains line
// buffered. The returned restore function does nothing.
func enterRawMode() (func() error, error) {
	return func() error { return nil }, nil
}

// readKey reads one line from in and returns its trimmed content as a
// single keypress. An empty line reports "Enter".
func readKey(in io.Reader) (string, error) {
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "Enter", nil
	}
	return line, nil
}
