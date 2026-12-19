//go:build linux

package cli

import (
	"bytes"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// ptyPair is a master/slave PTY pair. The slave is the terminal the TUI
// sees; the master lets the test inject keys and detect a closed
// terminal (reads on the slave return EIO once the master is gone).
type ptyPair struct {
	master *os.File
	slave  *os.File
}

func openPTY(t *testing.T) *ptyPair {
	t.Helper()
	masterFd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open /dev/ptmx: %v", err)
	}
	master := os.NewFile(uintptr(masterFd), "pty-master")
	// Unlock the slave so it can be opened; the kernel locks it by
	// default when a new pty pair is allocated. TIOCSPTLCK takes a
	// pointer, hence IoctlSetPointerInt (IoctlSetInt would pass 0 as a
	// pointer and fail with EFAULT).
	var unlock int32
	if err := unix.IoctlSetPointerInt(masterFd, unix.TIOCSPTLCK, int(unlock)); err != nil {
		master.Close()
		t.Fatalf("TIOCSPTLCK: %v", err)
	}
	ptsNum, err := unix.IoctlGetInt(masterFd, unix.TIOCGPTN)
	if err != nil {
		master.Close()
		t.Fatalf("TIOCGPTN: %v", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptsNum), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		t.Fatalf("open /dev/pts/%d: %v", ptsNum, err)
	}
	t.Cleanup(func() {
		slave.Close()
		master.Close()
	})
	return &ptyPair{master: master, slave: slave}
}

// ptyExpectVTIME computes the kernel's VTIME (deciseconds) the way the
// specification says: interval/100ms, clamped to 1..255. Kept separate
// from vtimeTicks so a wrong formula cannot pass its own readback.
func ptyExpectVTIME(interval time.Duration) uint8 {
	ticks := int(interval / (100 * time.Millisecond))
	if ticks < 1 {
		ticks = 1
	}
	if ticks > 255 {
		ticks = 255
	}
	return uint8(ticks)
}

// TestPTYInputRawModeAndTimedTick is the regression test for the
// hand-rolled linuxTermios: the termios must be read back from the
// kernel with unix.Termios and show ICANON/ECHO cleared, VMIN=0 and
// VTIME=interval/100ms. With the old uint64-flag struct the ioctl
// writes and reads shifted fields, so this fails the readback.
func TestPTYInputRawModeAndTimedTick(t *testing.T) {
	p := openPTY(t)
	const interval = 250 * time.Millisecond

	restore, err := enterRawModeFD(p.slave.Fd(), interval)
	if err != nil {
		t.Fatalf("enterRawModeFD: %v", err)
	}
	t.Cleanup(func() { _ = restore() })

	termios, err := unix.IoctlGetTermios(int(p.slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatalf("TCGETS after enterRawModeFD: %v", err)
	}
	if termios.Lflag&unix.ICANON != 0 {
		t.Errorf("ICANON still set after raw mode: %#o", termios.Lflag)
	}
	if termios.Lflag&unix.ECHO != 0 {
		t.Errorf("ECHO still set after raw mode: %#o", termios.Lflag)
	}
	if termios.Cc[unix.VMIN] != 0 {
		t.Errorf("VMIN = %d, want 0 (with VMIN=0 the VTIME timeout is the tick, not a block)", termios.Cc[unix.VMIN])
	}
	if got, want := termios.Cc[unix.VTIME], ptyExpectVTIME(interval); got != want {
		t.Errorf("VTIME = %d deciseconds (%dms), want %d (%dms) for a %v interval",
			got, got*100, want, want*100, interval)
	}

	// With no input, readKey must return a tick inside ~2x interval.
	// Bounded: if VTIME regresses to a blocking read this fails in
	// seconds, not at the package test timeout.
	type tickResult struct {
		key string
		err error
	}
	tickCh := make(chan tickResult, 1)
	start := time.Now()
	go func() {
		k, e := readKey(p.slave, interval)
		tickCh <- tickResult{k, e}
	}()
	var key string
	select {
	case r := <-tickCh:
		key, err = r.key, r.err
	case <-time.After(3 * time.Second):
		t.Fatal("readKey with no input did not tick within 3s (VTIME not armed?)")
	}
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("readKey with no input after %v: %v", elapsed, err)
	}
	if key != "" {
		t.Fatalf("readKey with no input = %q, want a tick (\"\", nil)", key)
	}
	if elapsed > 2*interval {
		t.Errorf("tick took %v, want <= 2x interval (%v)", elapsed, 2*interval)
	}
	if elapsed < interval/2 {
		t.Errorf("tick returned after only %v; VTIME was not armed to the %v interval", elapsed, interval)
	}
}

// TestPTYInputVTIMEClamps checks the VTIME mapping at both ends of the
// kernel's 1..255 range without waiting for a tick.
func TestPTYInputVTIMEClamps(t *testing.T) {
	cases := []struct {
		name     string
		interval time.Duration
		want     uint8
	}{
		{"short floored to one tick", 50 * time.Millisecond, 1},
		{"exact tenths", 250 * time.Millisecond, 2},
		{"long capped at 255", 30 * time.Second, 255},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := openPTY(t)
			restore, err := enterRawModeFD(p.slave.Fd(), tc.interval)
			if err != nil {
				t.Fatalf("enterRawModeFD(%v): %v", tc.interval, err)
			}
			t.Cleanup(func() { _ = restore() })

			termios, err := unix.IoctlGetTermios(int(p.slave.Fd()), unix.TCGETS)
			if err != nil {
				t.Fatalf("TCGETS: %v", err)
			}
			if termios.Cc[unix.VMIN] != 0 {
				t.Errorf("VMIN = %d, want 0", termios.Cc[unix.VMIN])
			}
			if got := termios.Cc[unix.VTIME]; got != tc.want {
				t.Errorf("VTIME = %d, want %d for %v", got, tc.want, tc.interval)
			}
		})
	}
}

// TestPTYInputKeyWithoutEnter proves a single keypress is delivered as
// its own key with no Enter required.
func TestPTYInputKeyWithoutEnter(t *testing.T) {
	p := openPTY(t)
	restore, err := enterRawModeFD(p.slave.Fd(), 200*time.Millisecond)
	if err != nil {
		t.Fatalf("enterRawModeFD: %v", err)
	}
	t.Cleanup(func() { _ = restore() })

	if _, err := p.master.Write([]byte("x")); err != nil {
		t.Fatalf("write 'x' to master: %v", err)
	}
	key, err := readKey(p.slave, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("readKey after writing 'x' (no Enter): %v", err)
	}
	if key != "x" {
		t.Fatalf("readKey = %q, want %q without Enter", key, "x")
	}
}

// TestPTYInputCSIDecoding drives real escape sequences through the PTY:
// arrow keys decode to names, and a lone ESC (whose continuation times
// out) is "Esc", not "Esc[".
func TestPTYInputCSIDecoding(t *testing.T) {
	p := openPTY(t)
	restore, err := enterRawModeFD(p.slave.Fd(), 150*time.Millisecond)
	if err != nil {
		t.Fatalf("enterRawModeFD: %v", err)
	}
	t.Cleanup(func() { _ = restore() })

	cases := []struct {
		name   string
		input  string
		want   string
		waitMS int
	}{
		{"up", "\x1b[A", "Up", 0},
		{"down", "\x1b[B", "Down", 0},
		{"right", "\x1b[C", "Right", 0},
		{"left", "\x1b[D", "Left", 0},
		{"home", "\x1b[H", "Home", 0},
		{"end", "\x1b[F", "End", 0},
		{"lone ESC", "\x1b", "Esc", 150},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := p.master.WriteString(tc.input); err != nil {
				t.Fatalf("write %q: %v", tc.input, err)
			}
			start := time.Now()
			key, err := readKey(p.slave, 150*time.Millisecond)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("readKey(%q): %v", tc.input, err)
			}
			if key != tc.want {
				t.Errorf("readKey(%q) = %q, want %q", tc.input, key, tc.want)
			}
			if tc.waitMS > 0 && elapsed > time.Duration(tc.waitMS)*2*time.Millisecond {
				t.Errorf("lone ESC returned after %v, want the VTIME end-of-sequence path", elapsed)
			}
		})
	}
}

// TestPTYInputMasterCloseExitsLoop proves a closed terminal ends the
// loop promptly instead of spinning on it. The exit code is not the
// contract: after the master closes, the slave read races between EIO
// (read error, non-zero exit) and an instant zero-byte EOF (hangup,
// clean exit 0 via instantEOF) — both mean "terminal gone", and the
// loop's documented contract treats EOF as a clean shutdown. Spinning
// on either is the failure.
func TestPTYInputMasterCloseExitsLoop(t *testing.T) {
	p := openPTY(t)
	gc := NewGatewayClient("http://127.0.0.1:1/", "") // unreachable: fetch errors are transient
	var out bytes.Buffer

	done := make(chan int, 1)
	go func() { done <- runTUIInteractive(p.slave, &out, gc, 100*time.Millisecond) }()

	// Let the loop tick with the terminal open, then hang up.
	time.Sleep(350 * time.Millisecond)
	if err := p.master.Close(); err != nil {
		t.Fatalf("close master: %v", err)
	}
	p.master = nil
	closedAt := time.Now()

	select {
	case <-done:
		// Clean EOF shutdown (0) or read-error exit (non-zero) are
		// both correct; spinning is the failure.
	case <-time.After(3 * time.Second):
		t.Fatalf("runTUIInteractive kept running %v after the master closed (spin on a dead terminal?)", time.Since(closedAt))
	}
	// The loop must have been alive and rendering before the close,
	// so the exit above is the hangup ending a running loop, not a
	// loop that never started.
	if !bytes.Contains(out.Bytes(), []byte("\033[?25l")) {
		t.Errorf("no live-view output rendered before the master closed; loop may never have run")
	}
}

// TestPTYInputRestoreRestoresICANON proves the restore function puts the
// saved termios back and reports success as nil (not syscall.Errno(0)).
func TestPTYInputRestoreRestoresICANON(t *testing.T) {
	p := openPTY(t)
	before, err := unix.IoctlGetTermios(int(p.slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatalf("TCGETS before raw mode: %v", err)
	}
	restore, err := enterRawModeFD(p.slave.Fd(), 200*time.Millisecond)
	if err != nil {
		t.Fatalf("enterRawModeFD: %v", err)
	}
	raw, err := unix.IoctlGetTermios(int(p.slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatalf("TCGETS in raw mode: %v", err)
	}
	if raw.Lflag&(unix.ICANON|unix.ECHO) != 0 {
		t.Fatalf("test setup: expected raw mode to clear ICANON/ECHO, got %#o", raw.Lflag)
	}

	if err := restore(); err != nil {
		t.Fatalf("restore() = %v, want nil (errno 0 is success, not an error)", err)
	}
	after, err := unix.IoctlGetTermios(int(p.slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatalf("TCGETS after restore: %v", err)
	}
	if after.Lflag&unix.ICANON == 0 {
		t.Errorf("ICANON not restored: %#o", after.Lflag)
	}
	if after.Lflag&unix.ECHO == 0 {
		t.Errorf("ECHO not restored: %#o", after.Lflag)
	}
	if after.Iflag != before.Iflag || after.Oflag != before.Oflag ||
		after.Cflag != before.Cflag || after.Lflag != before.Lflag {
		t.Errorf("termios flags not restored:\n before iflag=%#o oflag=%#o cflag=%#o lflag=%#o\n after  iflag=%#o oflag=%#o cflag=%#o lflag=%#o",
			before.Iflag, before.Oflag, before.Cflag, before.Lflag,
			after.Iflag, after.Oflag, after.Cflag, after.Lflag)
	}
}

// TestPTYInputHangupBeforeReadExitsLoop is the pre-closed-master
// regression: the master hangs up before the loop ever reads, so the
// first slave read returns an instant zero-byte EOF instead of EIO.
// That must end the loop, not be reported as a timed-refresh tick
// forever (a full-speed spin on a dead terminal).
func TestPTYInputHangupBeforeReadExitsLoop(t *testing.T) {
	p := openPTY(t)
	if err := p.master.Close(); err != nil {
		t.Fatalf("close master before read: %v", err)
	}
	p.master = nil
	gc := NewGatewayClient("http://127.0.0.1:1/", "") // unreachable: fetch errors are transient
	var out bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- runTUIInteractive(p.slave, &out, gc, 100*time.Millisecond) }()
	select {
	case <-done:
		// Clean EOF shutdown (0) or read-error exit (non-zero) are
		// both correct; spinning is the failure.
	case <-time.After(3 * time.Second):
		t.Fatal("runTUIInteractive kept running after a hangup before the first read (instant-EOF tick spin?)")
	}
}
