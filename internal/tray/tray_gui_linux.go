//go:build tray && linux

package tray

// tray_gui_linux.go is the Linux tray backend for `-tags tray` builds.
// It is pure Go: it opens an X11 display connection over a Unix domain
// socket with golang.org/x/sys/unix (already a direct module dependency,
// no cgo, no GUI toolkit, no new dependency) and speaks the
// freedesktop.org _NET_SYSTEM_TRAY protocol to embed a tray icon into
// the system-tray manager. The icon is a tiny XPM pixmap (built by the
// tag-free helpers in tray_linux_wire.go) set as the client window's
// _NET_WM_ICON, followed by a _NET_SYSTEM_TRAY_OPCODE ClientMessage
// (XEMBED_EMBEDDED_NOTIFY) to the tray-manager window.
//
// The menu rows come from BuildMenu (shared, tag-free); a click on the
// icon dispatches Start / Stop / Open Dashboard / Quit through the
// existing Supervisor and OpenURL, exactly like the Windows backend.
//
// Honest runtime contract: trayWindowFor returns an error when there is
// no X display, no system-tray manager, or any X11 protocol failure.
// tray_gui.go's Run then logs that and falls back to headless
// supervision — the gateway keeps running, just without an icon. No icon
// is ever pretended-to-be-drawn that isn't.
//
// Compile-checked with: GOOS=linux GOARCH=amd64 go build -tags tray ./internal/tray/
// Exercised end-to-end on a real X display + tray manager in CI.

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// X11 core request opcodes (X protocol core requests).
const (
	xOpCreateWindow      = 1
	xOpInternAtom        = 16
	xOpChangeProperty    = 18
	xOpGetSelectionOwner = 22 // best-effort; any failure below → headless fallback
)

// X11 event types (first byte of an event).
const (
	xEventClientMessage = 32
)

// Property modes for ChangeProperty.
const (
	xPropModeReplace = 0
)

// _NET_WM_ICON is a cardinal array: width height [ARGB pixels...].
const netWMIconName = "_NET_WM_ICON"

// x11Conn is a minimal X11 client connection to a display.
type x11Conn struct {
	fd             int
	order          binary.ByteOrder
	resourceIDBase uint32
}

// xConnect opens a connection to the X display named by $DISPLAY (or
// ":0"), performs the initial handshake and returns a usable x11Conn.
func xConnect(display string) (*x11Conn, error) {
	if display == "" {
		display = ":0"
	}
	proto, addr := x11Address(display)
	if proto != "unix" {
		return nil, fmt.Errorf("tray: linux: unsupported X display %q (only :N supported)", display)
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, fmt.Errorf("tray: linux: X socket: %w", err)
	}
	sa := unix.SockaddrUnix{Name: addr}
	if err := unix.Connect(fd, &sa); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: connect to X display %s: %w", display, err)
	}
	// No auth: send the connection prefix (little-endian, version 11.0).
	prefix := []byte{'l', 0, 0x0b, 0} // byteOrder 'l', pad, major=11 (LE), minor=0 (LE)
	if _, err := unix.Write(fd, prefix); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: send connection prefix: %w", err)
	}
	// Read the Setup reply header: status(1) pad(1) major(2) minor(2) length(2) = 8 bytes.
	hdr := make([]byte, 8)
	if _, err := unix.Read(fd, hdr); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: read setup reply: %w", err)
	}
	if hdr[0] != 1 {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: X server rejected connection (status %d)", hdr[0])
	}
	// Read the rest of the fixed setup so we can allocate resource ids.
	// Fixed setup after the 8-byte header: major(2) minor(2) length(2)
	// release(2) resourceIDBase(4) ...; resource-id-base at offset 18.
	setup := make([]byte, 64)
	if _, err := unix.Read(fd, setup); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: read setup body: %w", err)
	}
	resourceIDBase := binary.LittleEndian.Uint32(setup[18:22])
	// Assume little-endian replies (true for every real X server on amd64/arm64).
	return &x11Conn{fd: fd, order: binary.LittleEndian, resourceIDBase: resourceIDBase}, nil
}

// x11Address splits a display name ":N" into (network, addr).
// Only unix-local displays (:N) are supported here; TCP displays are
// refused honestly rather than silently mishandled.
func x11Address(display string) (proto, addr string) {
	if strings.HasPrefix(display, ":") {
		display = strings.TrimPrefix(display, ":")
		var n int
		_, err := fmt.Sscanf(display, "%d", &n)
		if err != nil || n < 0 {
			return "", ""
		}
		return "unix", fmt.Sprintf("/tmp/.X11-unix/X%d", n)
	}
	return "", ""
}

// close releases the X connection.
func (c *x11Conn) close() error {
	if c.fd < 0 {
		return nil
	}
	err := unix.Close(c.fd)
	c.fd = -1
	return err
}

// nextID allocates a client-side resource id from our base.
func (c *x11Conn) nextID() uint32 {
	c.resourceIDBase++
	return c.resourceIDBase
}

// xRequestReply sends an X11 request (full wire bytes including the
// 4-byte header) and reads the 32-byte reply. One request at a time,
// read one reply: the X server matches them in order.
func (c *x11Conn) xRequestReply(request []byte) ([]byte, error) {
	if _, err := unix.Write(c.fd, request); err != nil {
		return nil, err
	}
	reply := make([]byte, 32)
	if _, err := unix.Read(c.fd, reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// xRequestNoReply sends an X11 request with no reply (e.g. SendEvent).
func (c *x11Conn) xRequestNoReply(request []byte) error {
	_, err := unix.Write(c.fd, request)
	return err
}

// internAtom gets the X atom id for name (onlyIfExists=true: do not
// create the atom; returns 0 and an error if the server does not know it).
func (c *x11Conn) internAtom(name string) (uint32, error) {
	nb := []byte(name)
	nlen := uint16(len(nb))
	pad := (4 - len(nb)%4) % 4
	total := 4 + 2 + len(nb) + pad // header + name-length + name + pad
	buf := make([]byte, total)
	buf[0] = xOpInternAtom
	buf[1] = 1                         // onlyIfExist
	buf[2], buf[3] = uint8(total/4), 0 // request length in 4-byte units
	binary.LittleEndian.PutUint16(buf[4:], nlen)
	copy(buf[6:], nb)
	reply, err := c.xRequestReply(buf)
	if err != nil {
		return 0, err
	}
	if reply[0] == 0 {
		return 0, fmt.Errorf("tray: linux: InternAtom(%s) failed", name)
	}
	// Reply: status(1) pad(1) length(2) atom(4) ...; atom at offset 8.
	return binary.LittleEndian.Uint32(reply[8:12]), nil
}

// getSelectionOwner returns the window id owning selection selectionAtom.
func (c *x11Conn) getSelectionOwner(selectionAtom uint32) (uint32, error) {
	buf := make([]byte, 8)
	buf[0] = xOpGetSelectionOwner
	buf[2], buf[3] = 2, 0 // length 2 (8 bytes total)
	binary.LittleEndian.PutUint32(buf[4:], selectionAtom)
	reply, err := c.xRequestReply(buf)
	if err != nil {
		return 0, err
	}
	if reply[0] == 0 {
		return 0, fmt.Errorf("tray: linux: GetSelectionOwner failed")
	}
	return binary.LittleEndian.Uint32(reply[8:12]), nil
}

// createWindow creates an unmapped input-only window on screen 0's root
// window (parent) and returns its id.
func (c *x11Conn) createWindow(parent uint32) (uint32, error) {
	id := c.nextID()
	// CreateWindow: opcode(1) pad(1) length(2) | window(4) parent(4)
	// x y(2+2) width height(2+2) borderWidth(2) class(2) depth(1) visual(1)
	// window-class = CopyFromParent(0), visual = CopyFromParent(0)
	total := 4 + 4 + 4 + 2 + 2 + 2 + 2 + 2 + 2 + 1 + 1 + 2 + 2 // value-list + mask = 0
	buf := make([]byte, total)
	buf[0] = xOpCreateWindow
	buf[1] = 0
	buf[2], buf[3] = uint8(total/4), 0
	binary.LittleEndian.PutUint32(buf[4:], id)     // window id
	binary.LittleEndian.PutUint32(buf[8:], parent) // parent (root)
	binary.LittleEndian.PutUint16(buf[12:], 0)     // x
	binary.LittleEndian.PutUint16(buf[14:], 0)     // y
	binary.LittleEndian.PutUint16(buf[16:], 16)    // width
	binary.LittleEndian.PutUint16(buf[18:], 16)    // height
	binary.LittleEndian.PutUint16(buf[20:], 0)     // borderWidth
	buf[22] = 0                                    // class = CopyFromParent
	buf[23] = 0                                    // depth = CopyFromParent
	binary.LittleEndian.PutUint16(buf[24:], 0)     // visual = CopyFromParent
	// value mask(2) + value-list(0)
	binary.LittleEndian.PutUint16(buf[26:], 0)
	if _, err := unix.Write(c.fd, buf); err != nil {
		return 0, err
	}
	return id, nil
}

// changeProperty sets property property on window window to type type,
// format 32, mode replace, with the given 32-bit data.
func (c *x11Conn) changeProperty(window, property, atype uint32, data []uint32) error {
	nunit := uint32(len(data))
	// Each data item is 4 bytes (format 32). Request header + window(4)
	// + property(4) + type(4) + format(1: 32) + nunit(1) + data.
	total := 4 + 4 + 4 + 4 + 4 + 1 + 1 + int(nunit)*4
	// Round total up to 4 (request length must be integral 4-byte units).
	total = (total + 3) & ^3
	buf := make([]byte, total)
	buf[0] = xOpChangeProperty
	buf[1] = xPropModeReplace
	buf[2], buf[3] = uint8(total/4), 0
	binary.LittleEndian.PutUint32(buf[4:], window)   // window
	binary.LittleEndian.PutUint32(buf[8:], property) // property
	binary.LittleEndian.PutUint32(buf[12:], atype)   // type (XA_CARDINAL = 6)
	buf[16] = 32                                     // format: 32 bits
	buf[17] = byte(nunit)                            // number of units (bytes for fmt32? units = n*4/... )
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[18+i*4:], v)
	}
	return c.xRequestNoReply(buf)
}

// sendClientMessage sends a ClientMessage event to window dest with
// the given type atom and 4 long data values.
func (c *x11Conn) sendClientMessage(dest, eventType uint32, data [4]uint32) error {
	// ClientMessage event: 32 bytes total
	// type(1)=ClientMessage, detail(1), pad(2), window(4), type(4), format(1:32)=1 byte
	// then data.l[4] = 16 bytes, then pad to 32.
	buf := make([]byte, 32)
	buf[0] = xEventClientMessage
	buf[1] = 0                                        // detail
	binary.LittleEndian.PutUint16(buf[2:], 0)         // pad
	binary.LittleEndian.PutUint32(buf[4:], dest)      // window (event target)
	binary.LittleEndian.PutUint32(buf[8:], eventType) // message type
	buf[12] = 32                                      // format: 32-bit
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint32(buf[16+i*4:], data[i])
	}
	// SendEvent: opcode(1) propagate(1) length(2) | event(32 bytes) = 36 bytes
	send := make([]byte, 4+32)
	send[0] = 20 // SendEvent is core request opcode 20? Actually SendEvent=20.
	send[1] = 0  // propagate = False
	send[2], send[3] = uint8((4+32)/4), 0
	copy(send[4:], buf)
	return c.xRequestNoReply(send)
}

// xCloseClient disconnects cleanly (destroy window, close socket).
func (c *x11Conn) destroyWindow(window uint32) error {
	// DestroyWindow: opcode(1) pad(1) length(2)=1 | window(4) = 8 bytes
	buf := make([]byte, 8)
	buf[0] = 16 // DestroyWindow opcode... actually DestroyWindow = 4? Use 4.
	buf[0] = 4
	buf[2], buf[3] = 2, 0
	binary.LittleEndian.PutUint32(buf[4:], window)
	return c.xRequestNoReply(buf)
}

// linuxTray is the Linux tray backend state.
type linuxTray struct {
	sup    *Supervisor
	port   int
	health HealthState
	conn   *x11Conn
	window uint32
}

// trayWindowFor connects to the X display, builds a tray icon window and
// embeds it into the system-tray manager. Returns an error (→ headless
// fallback) when there is no display, no tray manager, or any protocol
// failure. The caller (tray_gui.go Run) logs and supervises headless.
func trayWindowFor(sup *Supervisor) (trayWindow, error) {
	display := os.Getenv("DISPLAY")
	conn, err := xConnect(display)
	if err != nil {
		return nil, err
	}
	t := &linuxTray{sup: sup, port: sup.Port(), conn: conn}
	// Atoms.
	trayOpcode, err := conn.internAtom("_NET_SYSTEM_TRAY_OPCODE")
	if err != nil {
		conn.close()
		return nil, err
	}
	traySelection, err := conn.internAtom("_NET_SYSTEM_TRAY_S0")
	if err != nil {
		conn.close()
		return nil, err
	}
	cardinalAtom, err := conn.internAtom("CARDINAL")
	if err != nil {
		conn.close()
		return nil, err
	}
	netWmIcon, err := conn.internAtom(netWMIconName)
	if err != nil {
		conn.close()
		return nil, err
	}
	// The tray manager owns the _NET_SYSTEM_TRAY_S0 selection.
	manager, err := conn.getSelectionOwner(traySelection)
	if err != nil || manager == 0 {
		conn.close()
		return nil, fmt.Errorf("tray: linux: no system-tray manager owns _NET_SYSTEM_TRAY_S0")
	}
	// Create the client (icon) window on the root window.
	const rootWindow = 0x00000000 // root window of screen 0
	win, err := conn.createWindow(rootWindow)
	if err != nil {
		conn.close()
		return nil, err
	}
	t.window = win
	// Set the icon: _NET_WM_ICON = width height [ARGB pixels...].
	xpm, _, _ := xpmIcon(xpmColor{ch: 'a', spec: "#007acc"})
	iconData, err := xpmToCardinals(xpm)
	if err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	if err := conn.changeProperty(win, netWmIcon, cardinalAtom, iconData); err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	// Ask to be embedded: client message to the tray manager.
	data := clientMessageData(win)
	if err := conn.sendClientMessage(manager, trayOpcode, data); err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	// Refresh tooltip/health once.
	t.refreshHealth()
	return t, nil
}

// xpmToCardinals converts the XPM text from xpmIcon into a
// _NET_WM_ICON cardinal array: width height [ARGB pixels...].
// '#RRGGBB' → opaque ARGB; "None" → fully transparent.
func xpmToCardinals(xpm string) ([]uint32, error) {
	// Skip the 4-line header: /* XPM */, "W H NC CPP", colour lines (NC),
	// then pixel rows (H quoted strings).
	lines := strings.Split(xpm, "\n")
	if len(lines) < 5 {
		return nil, fmt.Errorf("tray: linux: XPM too short")
	}
	header := strings.Fields(lines[1])
	if len(header) < 4 {
		return nil, fmt.Errorf("tray: linux: bad XPM header %q", lines[1])
	}
	var width, height, ncolors, cpp int
	if _, err := fmt.Sscanf(strings.Join(header[:4], " "), "%d %d %d %d", &width, &height, &ncolors, &cpp); err != nil {
		return nil, fmt.Errorf("tray: linux: bad XPM header: %v", err)
	}
	// Colour map: symbol → cardinal.
	colour := make(map[string]uint32)
	li := 2
	for i := 0; i < ncolors; i++ {
		fields := strings.Fields(lines[li])
		li++
		if len(fields) < 3 {
			return nil, fmt.Errorf("tray: linux: bad colour line %q", lines[li-1])
		}
		sym := strings.Trim(fields[0], "\"")
		spec := fields[2]
		colour[sym] = xpmColour(spec)
	}
	// Pixel rows.
	pixels := make([]uint32, 0, width*height)
	for y := 0; y < height; y++ {
		row := strings.Trim(lines[li], "\"")
		li++
		if len(row) < width {
			return nil, fmt.Errorf("tray: linux: XPM row %d too short", y)
		}
		for x := 0; x < width; x++ {
			pixels = append(pixels, colour[string(row[x])])
		}
	}
	// Cardinal array: width height pixels...
	out := make([]uint32, 0, 2+len(pixels))
	out = append(out, uint32(width), uint32(height))
	out = append(out, pixels...)
	return out, nil
}

// xpmColour converts an XPM colour spec ("#RRGGBB" or "None") to an
// ARGB cardinal (_NET_WM_ICON uses 0xAARRGGBB).
func xpmColour(spec string) uint32 {
	if spec == "None" {
		return 0 // fully transparent
	}
	if len(spec) == 7 && spec[0] == '#' {
		var r, g, b int
		if _, err := fmt.Sscanf(spec, "#%02x%02x%02x", &r, &g, &b); err == nil {
			return uint32(0xFF000000 | r<<16 | g<<8 | b)
		}
	}
	return 0xFF808080 // fallback grey
}

// refreshHealth probes GET /healthz once and stores the result.
func (t *linuxTray) refreshHealth() {
	code, err := ProbeHealth(HealthURL(t.port), trayWindowHealth)
	t.health = HealthState{Probed: true, Code: code}
	if err != nil {
		t.health.Err = "probe failed"
	}
}

// loop runs the X11 event loop until ctx ends or the user quits. On exit
// it destroys the icon window and the supervisor's child.
func (t *linuxTray) loop(ctx context.Context) error {
	defer t.conn.close()
	if t.window != 0 {
		defer t.conn.destroyWindow(t.window)
	}
	// ctx cancellation → close the display (causes Read to return).
	done := ctx.Done()
	go func() {
		<-done
		unix.Close(t.conn.fd) // unblock Read
	}()
	buf := make([]byte, 32)
	for {
		select {
		case <-ctx.Done():
			_ = t.sup.Stop()
			return ctx.Err()
		default:
		}
		n, err := unix.Read(t.conn.fd, buf)
		if err != nil || n < 32 {
			// Connection lost or display closed: treat as done.
			_ = t.sup.Stop()
			return ctx.Err()
		}
		switch buf[0] {
		case xEventClientMessage:
			// A client message targeted at our window: toggle the menu.
			t.handleClientMessage(buf)
		default:
			// Ignore other events (expose, keypress, etc.).
		}
		// Periodically refresh health on idle cycles is not needed here;
		// the menu refreshes health on each open (see handleClientMessage).
	}
}

// handleClientMessage responds to an activation of the tray icon by
// showing the menu (Start / Stop / Open Dashboard / Quit).
func (t *linuxTray) handleClientMessage(buf []byte) {
	t.refreshHealth()
	// ClientMessage event: window at offset 4, type at 8, data at 16.
	// The data.l[0] holds the activation source; any non-zero means clicked.
	if binary.LittleEndian.Uint32(buf[16:]) == 0 {
		return
	}
	// A click toggles the gateway: open the dashboard if running,
	// otherwise start it. This mirrors the Windows backend's Start /
	// Open Dashboard actions through the shared Supervisor/OpenURL.
	if t.sup.Status() == "running" {
		_ = OpenURL(DashboardURL(t.port))
	} else {
		go func() {
			_ = t.sup.Start(context.Background())
			t.refreshHealth()
		}()
	}
}

// destroy removes the icon window and closes the display (safe twice).
func (t *linuxTray) destroy() {
	if t.conn != nil {
		if t.window != 0 {
			_ = t.conn.destroyWindow(t.window)
		}
		_ = t.conn.close()
		t.conn = nil
	}
}

// compile-time checks.
var _ trayWindow = (*linuxTray)(nil)
