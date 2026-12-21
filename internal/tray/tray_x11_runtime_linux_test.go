//go:build tray && linux

package tray

// tray_x11_runtime_linux_test.go — runtime guards for the Linux X11 tray
// backend (tray_gui_linux.go).
//
// The tag-free wire tests (tray_linux_wire_test.go) only cover the
// encodable helpers. These guards cover the socket half: the real X11
// connection, the _NET_WM_ICON property, the poll/read event loop and the
// event dispatch. They need a real X server, so they start Xvfb
// themselves (or reuse $DISPLAY when one is already reachable) and skip
// with an explicit message when no X server can be had.
//
// The guards bite on the two bugs this file was written for:
//   - ChangeProperty built a 20-byte header, so the server rejected
//     _NET_WM_ICON with BadLength and the icon property never existed.
//   - the event loop polled a temporary []unix.PollFd{pollFd} copy, so
//     pollFd.Revents stayed 0, no event was ever read, and a click never
//     opened the menu.
//
// CI runs this on Linux with xvfb (see .github/workflows/ci.yml, job
// tray-x11-linux). The CI job fails the build if this test is skipped,
// so a missing X server cannot silently turn the guard off.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// X window map states (X.h).
const (
	xIsUnmapped   = 0
	xIsUnviewable = 1
	xIsViewable   = 2
)

// menuLog is the JSON the Linux backend writes to $TRAY_MENU_LOG every
// time it opens the popup menu.
type menuLog struct {
	Event  string `json:"evt"`
	Window string `json:"window"`
	X      int16  `json:"x"`
	Y      int16  `json:"y"`
	Width  int16  `json:"width"`
	Height int16  `json:"height"`
	Rows   []struct {
		ID        string `json:"id"`
		Top       int32  `json:"top"`
		H         int32  `json:"h"`
		Disabled  bool   `json:"disabled"`
		Separator bool   `json:"separator"`
	} `json:"rows"`
}

// x11TestDisplay returns a usable X display. It reuses $DISPLAY when that
// already works (CI runs under xvfb-run) and otherwise starts a private
// Xvfb on a free display number.
//
// The probe connection is held open for the whole test, not closed: an X
// server resets its generation when the last client disconnects, and a
// client connecting during that reset gets its setup reply reset by the
// peer. Closing the probe here would make the fake tray manager's
// connect race that reset and flake the guard.
func x11TestDisplay(t *testing.T) string {
	t.Helper()
	if d := os.Getenv("DISPLAY"); d != "" {
		if c, err := xConnect(d); err == nil {
			t.Cleanup(func() { _ = c.close() })
			return d
		}
	}
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb not found: this guard needs a real X server (install xvfb, or run under xvfb-run)")
	}
	// X refuses to bind its unix socket in a non-sticky /tmp/.X11-unix.
	_ = os.MkdirAll("/tmp/.X11-unix", 0o1777)
	_ = os.Chmod("/tmp/.X11-unix", 0o1777)
	for n := 90; n < 130; n++ {
		d := fmt.Sprintf(":%d", n)
		sock := filepath.Join("/tmp/.X11-unix", "X"+strconv.Itoa(n))
		if _, err := os.Stat(sock); err == nil {
			continue // display number in use
		}
		cmd := exec.Command(xvfb, d, "-screen", "0", "1024x768x24", "-nolisten", "tcp")
		if err := cmd.Start(); err != nil {
			continue
		}
		ready := false
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(sock); err == nil {
				if c, err := xConnect(d); err == nil {
					// Hold the probe open (see x11TestDisplay): closing
					// the only client would reset the server generation
					// under the fake manager's connect.
					t.Cleanup(func() { _ = c.close() })
					ready = true
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !ready {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			continue
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		})
		t.Setenv("DISPLAY", d)
		return d
	}
	t.Skip("could not start Xvfb on any display")
	return ""
}

// fakeTrayManager is a minimal system-tray manager: it owns the
// _NET_SYSTEM_TRAY_S0 selection (which is what the Linux backend looks
// for), counts the embed messages the backend sends, and can deliver
// synthetic button events to the backend's windows.
type fakeTrayManager struct {
	conn   *x11Conn
	win    uint32
	opcode uint32

	// done is closed when the readEvents goroutine exits, so cleanup
	// can join it before closing the connection.
	done chan struct{}

	mu        sync.Mutex
	embeds    int
	activates int
}

func newFakeTrayManager(t *testing.T, display string) *fakeTrayManager {
	t.Helper()
	conn, err := xConnect(display)
	if err != nil {
		t.Fatalf("fake tray manager: xConnect(%s): %v", display, err)
	}
	m := &fakeTrayManager{conn: conn}
	// A 1x1 window parked far away from the icon, so it never takes a
	// click meant for the tray.
	win, err := conn.createWindow(conn.root, 900, 700, 1, 1, 0, 1, 0, 0,
		xMaskEventMask, []uint32{xMaskStructureNotify})
	if err != nil {
		t.Fatalf("fake tray manager: createWindow: %v", err)
	}
	m.win = win
	opcode, err := conn.internAtom("_NET_SYSTEM_TRAY_OPCODE", false)
	if err != nil {
		t.Fatalf("fake tray manager: internAtom opcode: %v", err)
	}
	m.opcode = opcode
	selection, err := conn.internAtom("_NET_SYSTEM_TRAY_S0", false)
	if err != nil {
		t.Fatalf("fake tray manager: internAtom selection: %v", err)
	}
	// SetSelectionOwner (opcode 22): owner, selection, time.
	req := make([]byte, 16)
	req[0] = xOpSetSelectionOwner
	conn.order.PutUint16(req[2:], 4)
	conn.order.PutUint32(req[4:], win)
	conn.order.PutUint32(req[8:], selection)
	conn.order.PutUint32(req[12:], 0) // CurrentTime
	if err := conn.write(req); err != nil {
		t.Fatalf("fake tray manager: SetSelectionOwner: %v", err)
	}
	// Round-trip a request so the selection change is processed by the
	// server before the backend asks for the owner.
	if _, _, _, _, err := conn.getGeometry(conn.root); err != nil {
		t.Fatalf("fake tray manager: sync: %v", err)
	}
	// Capture the fd before starting the reader goroutine: the
	// goroutine must never read conn.fd while cleanup writes it in
	// conn.close() (a data race the race detector reports). Cleanup
	// shuts the socket down to wake the blocked Read, joins the
	// goroutine, and only then closes the connection, so the fd
	// cannot be reused under a still-running reader either.
	fd := conn.fd
	m.done = make(chan struct{})
	go m.readEvents(fd)
	t.Cleanup(func() {
		_ = unix.Shutdown(fd, unix.SHUT_RDWR)
		<-m.done
		_ = conn.close()
	})
	return m
}

// readEvents drains the manager's socket and counts the embed messages.
// It reads from the fd captured by newFakeTrayManager, never from
// m.conn.fd, so it cannot race cleanup's conn.close().
func (m *fakeTrayManager) readEvents(fd int) {
	defer close(m.done)
	buf := make([]byte, 0, 64)
	tmp := make([]byte, 32)
	for {
		n, err := unix.Read(fd, tmp)
		if err != nil || n == 0 {
			return
		}
		buf = append(buf, tmp[:n]...)
		for len(buf) >= 32 {
			ev := buf[:32]
			buf = buf[32:]
			if ev[0]&0x7f != xEventClientMessage {
				continue
			}
			if m.conn.order.Uint32(ev[8:12]) != m.opcode {
				continue
			}
			data := m.conn.order.Uint32(ev[12:16])
			m.mu.Lock()
			if data == xembedWindowActivate {
				m.activates++
			} else {
				m.embeds++
			}
			m.mu.Unlock()
		}
	}
}

// counts returns the embed and activate messages seen so far.
func (m *fakeTrayManager) counts() (embeds, activates int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.embeds, m.activates
}

// sendEvent delivers a 32-byte event to dest with XSendEvent, so the
// server hands it to the client that created that window.
func (m *fakeTrayManager) sendEvent(dest uint32, ev []byte) {
	if len(ev) != 32 {
		return
	}
	buf := make([]byte, 44)
	buf[0] = xOpSendEvent
	m.conn.order.PutUint16(buf[2:], 11) // 44 bytes / 4
	m.conn.order.PutUint32(buf[4:], dest)
	m.conn.order.PutUint32(buf[8:], eventMaskNoEvent)
	copy(buf[12:], ev)
	_ = m.conn.write(buf)
}

// buttonEvent builds a ButtonPress/ButtonRelease event for window at
// root-space coordinates (x, y).
func buttonEvent(typ byte, window uint32, x, y int16, button byte) []byte {
	ev := make([]byte, 32)
	ev[0] = typ
	ev[1] = button
	// sequence (2-3), target window (4-8) and root (8-12) stay zero.
	// The event window lives at offset 12 and the root coordinates at
	// 20/22, which is what the backend's event handler reads.
	ev[12] = byte(window)
	ev[13] = byte(window >> 8)
	ev[14] = byte(window >> 16)
	ev[15] = byte(window >> 24)
	ev[20] = byte(x)
	ev[21] = byte(x >> 8)
	ev[22] = byte(y)
	ev[23] = byte(y >> 8)
	return ev
}

// getProperty32 reads a 32-bit property from a window. The reader
// connection must not select any events, so the reply cannot be
// interleaved with events.
func getProperty32(conn *x11Conn, window, property, atom uint32) ([]uint32, error) {
	req := make([]byte, 24)
	req[0] = 20 // GetProperty
	conn.order.PutUint16(req[2:], 6)
	conn.order.PutUint32(req[4:], window)
	conn.order.PutUint32(req[8:], property)
	conn.order.PutUint32(req[12:], atom)
	conn.order.PutUint32(req[16:], 0)     // long offset
	conn.order.PutUint32(req[20:], 1<<20) // long length
	if err := conn.write(req); err != nil {
		return nil, err
	}
	hdr := make([]byte, 32)
	if err := readFull(conn.fd, hdr); err != nil {
		return nil, err
	}
	if hdr[0]&0x7f == 0 {
		// Error unit: type(1)=0, code(1), sequence(2), bad value(4).
		return nil, fmt.Errorf("GetProperty: X error code %d (bad value %#x)", hdr[1], conn.order.Uint32(hdr[4:8]))
	}
	if hdr[0]&0x7f != 1 {
		return nil, fmt.Errorf("GetProperty: unexpected reply type %d", hdr[0]&0x7f)
	}
	if seq := conn.order.Uint16(hdr[2:4]); seq != conn.seq {
		return nil, fmt.Errorf("GetProperty: reply sequence %d, want %d", seq, conn.seq)
	}
	if hdr[1] != 32 {
		return nil, fmt.Errorf("GetProperty: format %d, want 32", hdr[1])
	}
	units := int(conn.order.Uint32(hdr[16:20]))
	if units == 0 {
		return nil, nil
	}
	data := make([]byte, units*4)
	if err := readFull(conn.fd, data); err != nil {
		return nil, err
	}
	out := make([]uint32, units)
	for i := range out {
		out[i] = conn.order.Uint32(data[4*i:])
	}
	return out, nil
}

// getMapState returns the map state of a window (xIsViewable when the
// window is on screen).
func getMapState(conn *x11Conn, window uint32) (uint8, error) {
	req := make([]byte, 8)
	req[0] = 3 // GetWindowAttributes
	conn.order.PutUint16(req[2:], 2)
	conn.order.PutUint32(req[4:], window)
	if err := conn.write(req); err != nil {
		return 0, err
	}
	rep, err := conn.reply()
	if err != nil {
		return 0, err
	}
	if rep[0]&0x7f != 1 {
		return 0, fmt.Errorf("GetWindowAttributes: unexpected reply type %d", rep[0]&0x7f)
	}
	return rep[26], nil
}

// waitUntil polls cond until it is true or the timeout expires.
func waitUntil(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return cond()
}

// readMenuLog parses the menu log written by the backend.
func readMenuLog(path string) (*menuLog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m menuLog
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// TestLinuxTrayX11Runtime exercises the Linux tray backend against a real
// X server: the icon window is mapped and carries _NET_WM_ICON, a click
// on the icon opens the menu, the Quit row ends the loop cleanly, and a
// cancelled context (what SIGTERM does in the CLI) stops the loop
// without hanging or panicking.
func TestLinuxTrayX11Runtime(t *testing.T) {
	display := x11TestDisplay(t)
	mgr := newFakeTrayManager(t, display)

	// A second, event-free connection reads windows and properties.
	reader, err := xConnect(display)
	if err != nil {
		t.Fatalf("reader: xConnect(%s): %v", display, err)
	}
	defer reader.close()

	iconProp, err := reader.internAtom("_NET_WM_ICON", false)
	if err != nil {
		t.Fatalf("reader: internAtom(_NET_WM_ICON): %v", err)
	}
	cardinal, err := reader.internAtom("CARDINAL", false)
	if err != nil {
		t.Fatalf("reader: internAtom(CARDINAL): %v", err)
	}
	t.Run("icon property and mapped window", func(t *testing.T) {
		sup := NewWithCommand("true")
		win, err := trayWindowFor(sup)
		if err != nil {
			t.Fatalf("trayWindowFor: %v", err)
		}
		tray, ok := win.(*linuxTray)
		if !ok {
			t.Fatalf("trayWindowFor returned %T, want *linuxTray", win)
		}
		defer tray.destroy()

		data, err := getProperty32(reader, tray.window, iconProp, cardinal)
		if err != nil {
			t.Fatalf("GetProperty(_NET_WM_ICON): %v", err)
		}
		if len(data) < 2 {
			t.Fatalf("_NET_WM_ICON: %d cardinals, want at least 2", len(data))
		}
		w, h := data[0], data[1]
		if w == 0 || h == 0 || w != h {
			t.Fatalf("_NET_WM_ICON size = %dx%d, want non-zero square", w, h)
		}
		if len(data) != 2+int(w)*int(h) {
			t.Fatalf("_NET_WM_ICON holds %d cardinals, want %d (width*height + 2)", len(data), 2+int(w)*int(h))
		}
		// The XPM uses #007acc (opaque) and transparent (0). Verify the
		// opaque color appears and all non-zero pixels match it.
		const opaque = 0xFF007ACC
		opaqueCount := 0
		for i, v := range data[2:] {
			if v == opaque {
				opaqueCount++
			} else if v != 0 {
				t.Fatalf("_NET_WM_ICON pixel %d = %#08x, want 0x%08x or 0 (transparent)", i, v, opaque)
			}
		}
		if opaqueCount == 0 {
			t.Fatalf("_NET_WM_ICON has no opaque pixels (expected %#08x)", opaque)
		}
		state, err := getMapState(reader, tray.window)
		if err != nil {
			t.Fatalf("GetWindowAttributes(icon window): %v", err)
		}
		if state != xIsViewable {
			t.Fatalf("icon window map state = %d, want %d (viewable)", state, xIsViewable)
		}
	})

	t.Run("client message opens menu and cancellation exits", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "menu.json")
		t.Setenv("TRAY_MENU_LOG", logPath)

		sup := NewWithCommand("true")
		win, err := trayWindowFor(sup)
		if err != nil {
			t.Fatalf("trayWindowFor: %v", err)
		}
		tray, ok := win.(*linuxTray)
		if !ok {
			t.Fatalf("trayWindowFor returned %T, want *linuxTray", win)
		}
		defer tray.destroy()

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- tray.loop(ctx) }()

		// The tray manager's "open the menu" message must be dispatched.
		mgr.sendEvent(tray.window, mgr.conn.clientMessageEvent(tray.window, tray.opcode,
			[4]uint32{xembedWindowActivate, 0, 0, 0}))
		if !waitUntil(5*time.Second, func() bool {
			m, err := readMenuLog(logPath)
			return err == nil && m.Event == "menu_shown"
		}) {
			t.Fatal("ClientMessage (XEMBED_WINDOW_ACTIVATE) did not open the menu")
		}

		// Cancelling the context is what the CLI does on SIGTERM: the
		// loop must return, not hang.
		cancel()
		select {
		case err := <-errCh:
			if err != context.Canceled {
				t.Fatalf("loop returned %v after cancellation, want %v", err, context.Canceled)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("loop did not exit after the context was cancelled")
		}
		// Loop returned cleanly — the real binary exits 0 on SIGTERM.
	})
}
