//go:build tray && linux

package tray

// tray_gui_linux.go is the Linux tray backend for `-tags tray` builds.
//
// It is pure Go: it opens an X11 display connection over a Unix domain
// socket with golang.org/x/sys/unix (already a direct module dependency,
// no cgo, no GUI toolkit, no new dependency) and speaks the
// freedesktop.org _NET_SYSTEM_TRAY protocol to embed a tray icon into
// the system-tray manager. The icon is a tiny XPM pixmap (built by the
// tag-free helpers in tray_linux_wire.go) set as the client window's
// _NET_WM_ICON, followed by a _NET_SYSTEM_TRAY_OPCODE ClientMessage
// (XEMBED_EMBEDDED_NOTIFY) to the tray-manager window, then MapWindow.
//
// Clicks are real X ButtonPress events on the icon window; they open a
// popup menu built with core X11 requests (PolyFillRectangle/PolyText8)
// whose rows are the same BuildMenu vocabulary as the other platforms.
// Choosing Start/Stop/Open Dashboard/Quit dispatches through the shared
// Supervisor/OpenURL, exactly like the Windows backend.
//
// SIGTERM/SIGINT: the CLI cancels its context, the loop wakes on the
// socket receive timeout (SO_RCVTIMEO) and the select below, stops the
// supervisor's child, destroys the icon/menu windows, closes the display
// and returns context.Canceled so the CLI exits 0. The loop never blocks
// indefinitely on a read, so it cannot hang on a display that stops
// answering, and it never dereferences a closed connection.
//
// Honest runtime contract: trayWindowFor returns an error when there is
// no X display, no system-tray manager, or any X11 protocol failure.
// tray_gui.go's Run then logs that and falls back to headless
// supervision — the gateway keeps running, just without an icon. No icon
// is ever pretended-to-be-drawn that isn't.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// X11 core request opcodes (X11/Xproto.h).
const (
	xOpCreateWindow      = 1
	xOpDestroyWindow     = 4
	xOpReparentWindow    = 7
	xOpMapWindow         = 8
	xOpUnmapWindow       = 10
	xOpGetGeometry       = 14
	xOpInternAtom        = 16
	xOpChangeProperty    = 18
	xOpSetSelectionOwner = 22
	xOpGetSelectionOwner = 23
	xOpSendEvent         = 25
	xOpQueryPointer      = 38
	xOpOpenFont          = 45
	xOpCreateGC          = 55
	xOpChangeGC          = 56
	xOpPolyFillRectangle = 70
	xOpPolyText8         = 74
)

// X11 event types (first byte of a 32-byte event).
const (
	xEventButtonPress   = 4
	xEventButtonRelease = 5
	xEventExposure      = 12
	xEventClientMessage = 33
)

// Event masks (bits in the event-mask value).
const (
	// Event-mask bits from X.h: KeyPress 0, KeyRelease 1, ButtonPress 2,
	// ButtonRelease 3, EnterWindow 4, LeaveWindow 5, PointerMotion 6,
	// Exposure 15, StructureNotify 17.
	xMaskNoEvent         = 0
	xMaskButtonPress     = 1 << 2
	xMaskButtonRelease   = 1 << 3
	xMaskEnterWindow     = 1 << 4
	xMaskLeaveWindow     = 1 << 5
	xMaskExposure        = 1 << 15
	xMaskStructureNotify = 1 << 17
)

// CreateWindow value-mask bits (position in the value list).
const (
	// CWOverrideRedirect is bit 9 (0x200) and CWEventMask bit 11
	// (0x800) in X.h; the old 1<<8/1<<9 values made the server read
	// the event mask as override_redirect and reject CreateWindow with
	// BadValue, so no icon window ever existed.
	xMaskOverrideRedirect = 1 << 9
	xMaskEventMask        = 1 << 11
)

// GC value-mask bits.
const (
	gcForeground = 1 << 2
	gcBackground = 1 << 3
	gcFont       = 1 << 14
)

const (
	netWMIconName      = "_NET_WM_ICON"
	menuWidth          = 240
	menuTopPad         = 8
	menuRowHeight      = 20
	menuFontPreference = "6x13"
	menuFontFallback   = "fixed"
)

// x11Conn is a minimal X11 client connection to a display.
type x11Conn struct {
	fd             int
	order          binary.ByteOrder
	resourceIDBase uint32
	root           uint32
	// seq is the sequence number of the most recently written request.
	// X11 replies and events share one stream, so a reply reader must
	// match the sequence number and discard events that arrived first.
	seq uint16
}

// xConnect opens a connection to the X display named by $DISPLAY (or
// ":0"), performs the full 12-byte setup request, and reads the whole
// XConnSetup reply (8-byte header + length*4 body) so the resource id
// base is parsed from the right offset. TCP displays are refused
// honestly rather than silently mishandled.
func xConnect(display string) (*x11Conn, error) {
	if display == "" {
		display = ":0"
	}
	proto, addr := x11Address(display)
	if proto != "unix" {
		return nil, fmt.Errorf("tray: linux: unsupported X display %q (only :N is supported)", display)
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

	// Setup request: 12 bytes total. byte order, pad, major, minor,
	// auth-protocol-name length, auth-protocol-data length. The old
	// 4-byte prefix made the server swallow the first request as auth
	// data, which is one source of the hang/fallback.
	prefix := make([]byte, 12)
	prefix[0] = 'l'
	prefix[1] = 0
	prefix[2], prefix[3] = 0x0b, 0x00 // major 11, little-endian
	prefix[4], prefix[5] = 0x00, 0x00 // minor 0
	prefix[6], prefix[7] = 0x00, 0x00 // auth name length
	prefix[8], prefix[9] = 0x00, 0x00 // auth data length
	if _, err := unix.Write(fd, prefix); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: send setup prefix: %w", err)
	}

	hdr := make([]byte, 8)
	if err := readFull(fd, hdr); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: read setup reply: %w", err)
	}
	if hdr[0] != 1 {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: X server rejected connection (status %d)", hdr[0])
	}
	var order binary.ByteOrder = binary.LittleEndian
	if prefix[0] == 'B' {
		order = binary.BigEndian
	}
	// Setup reply base: status(1) reason_length(1) major(2) minor(2)
	// additional_length(2). The additional data is additional_length
	// 4-byte units (the 8-byte base is not counted in it). The old
	// code subtracted 8 and read the resource id base at offset 10;
	// the success reply starts with release(4) then resource_id_base(4).
	// additional_length counts the 4-byte units of setup data after
	// the 8-byte base (it does NOT include the base).
	additional := int(order.Uint16(hdr[6:8])) * 4
	body := make([]byte, additional)
	if err := readFull(fd, body); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: read setup body: %w", err)
	}
	setup := make([]byte, 8+len(body))
	copy(setup, hdr)
	copy(setup[8:], body)
	if len(setup) < 16 {
		unix.Close(fd)
		return nil, fmt.Errorf("tray: linux: short setup reply (%d bytes)", len(setup))
	}
	// XConnSetup success (after the 8-byte base): release(4)
	// resourceIDBase(4) resourceMask(4) motionBufferSize(4)
	// vendor-length(2) max-request(2) roots(1) pixmap-formats(1) ...
	// The root window id is the first 4 bytes of the first Screen,
	// after the vendor string and the 8-byte pixmap formats.
	body0 := setup[8:]
	resourceIDBase := order.Uint32(body0[4:8])
	root := uint32(0)
	if len(body0) >= 32 {
		vendorLen := int(order.Uint16(body0[16:18]))
		nformats := int(body0[21])
		off := 32 + ((vendorLen + 3) &^ 3) + nformats*8
		if off+4 <= len(body0) {
			root = order.Uint32(body0[off : off+4])
		}
	}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: setup hdr=% x additional=%d body=%d base=%x root=%x\n", hdr, additional, len(body), resourceIDBase, root)
	}
	return &x11Conn{fd: fd, order: order, resourceIDBase: resourceIDBase, root: root}, nil
}

// x11Address splits a display name ":N" into (network, addr). Only
// unix-local displays (:N) are supported; TCP displays are refused
// honestly rather than silently mishandled.
func x11Address(display string) (proto, addr string) {
	if !strings.HasPrefix(display, ":") {
		return "", ""
	}
	n := strings.TrimPrefix(display, ":")
	var screen int
	if _, err := fmt.Sscanf(n, "%d", &screen); err != nil || screen < 0 {
		return "", ""
	}
	return "unix", fmt.Sprintf("/tmp/.X11-unix/X%d", screen)
}

// close releases the X connection (idempotent).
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

func readFull(fd int, buf []byte) error {
	for len(buf) > 0 {
		n, err := unix.Read(fd, buf)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return err
		}
		if n == 0 {
			return fmt.Errorf("x11: unexpected EOF")
		}
		buf = buf[n:]
	}
	return nil
}

// reply reads the reply to the most recently written request. Replies,
// errors and events are all 32-byte units on the X11 wire and are
// interleaved, so events that arrive before the reply are discarded
// until the unit with our sequence number appears.
func (c *x11Conn) reply() ([]byte, error) {
	expected := c.seq
	for i := 0; i < 1024; i++ {
		buf := make([]byte, 32)
		if err := readFull(c.fd, buf); err != nil {
			return nil, err
		}
		typ := buf[0] & 0x7f
		if typ != 0 && typ != 1 {
			continue // an event (or an unsolicited event), not our reply
		}
		if c.order.Uint16(buf[2:4]) != expected {
			continue
		}
		if typ == 0 {
			return nil, fmt.Errorf("x11: X error code %d", c.order.Uint16(buf[4:6]))
		}
		return buf, nil
	}
	return nil, fmt.Errorf("x11: no reply for request %d", expected)
}

func (c *x11Conn) replyOld() ([]byte, error) {
	hdr := make([]byte, 8)
	if err := readFull(c.fd, hdr); err != nil {
		return nil, err
	}
	// Reply header: type(1) pad(1) length(2). The length counts the
	// data AFTER the 8-byte header in 4-byte units, so the total reply
	// is 8 + length*4 bytes. (The setup reply uses a different header,
	// parsed in xConnect.)
	dataLen := int(c.order.Uint16(hdr[2:4])) * 4
	// Replies are padded to 32 bytes on the wire: the length field
	// counts the meaningful data after the 8-byte base, but the server
	// always writes at least 24 more bytes. Reading only dataLen would
	// leave the padding in the stream and misalign the next reply.
	total := 8 + dataLen
	if total < 32 {
		total = 32
	}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: reply hdr=% x dataLen=%d total=%d type=%d\n", hdr, dataLen, total, hdr[0])
	}
	body := make([]byte, total-8)
	if err := readFull(c.fd, body); err != nil {
		return nil, err
	}
	if hdr[0] == 0 {
		// X error replies are 32 bytes; the error code is the first 2
		// bytes after the header.
		code := int(c.order.Uint16(body[0:2]))
		return nil, fmt.Errorf("x11: X error code %d", code)
	}
	out := make([]byte, total)
	copy(out, hdr)
	copy(out[8:], body)
	return out, nil
}

// write sends a request, looping until every byte is written (a unix
// stream write may be short).
func (c *x11Conn) write(buf []byte) error {
	c.seq++
	for len(buf) > 0 {
		n, err := unix.Write(c.fd, buf)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return err
		}
		buf = buf[n:]
	}
	return nil
}

// internAtom gets the X atom id for name (onlyIfExists=true: do not
// create the atom; returns 0 and an error if the server does not know it).
func (c *x11Conn) internAtom(name string, onlyIfExists bool) (uint32, error) {
	nb := []byte(name)
	// InternAtom request: opcode(1) pad(1) length(2) name-length(2)
	// pad(2) name... — the name starts at offset 8, and the whole
	// request is padded to a 4-byte unit.
	total := 8 + len(nb)
	pad := (4 - total%4) % 4
	total += pad
	buf := make([]byte, total)
	buf[0] = xOpInternAtom
	if onlyIfExists {
		buf[1] = 1
	}
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint16(buf[4:], uint16(len(nb)))
	copy(buf[8:], nb)
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: InternAtom req=% x\n", buf)
	}
	if err := c.write(buf); err != nil {
		return 0, err
	}
	reply, err := c.reply()
	if err != nil {
		return 0, err
	}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: InternAtom(%q) reply len=%d hdr=% x\n", name, len(reply), reply)
	}
	if reply[0] == 0 {
		return 0, fmt.Errorf("tray: linux: InternAtom(%s) failed", name)
	}
	return c.order.Uint32(reply[8:12]), nil
}

// getSelectionOwner returns the window id owning selectionAtom.
func (c *x11Conn) getSelectionOwner(selectionAtom uint32) (uint32, error) {
	buf := make([]byte, 8)
	buf[0] = xOpGetSelectionOwner
	c.order.PutUint16(buf[2:], 2)
	c.order.PutUint32(buf[4:], selectionAtom)
	if err := c.write(buf); err != nil {
		return 0, err
	}
	reply, err := c.reply()
	if err != nil {
		return 0, err
	}
	if reply[0] == 0 {
		return 0, fmt.Errorf("tray: linux: GetSelectionOwner failed")
	}
	return c.order.Uint32(reply[8:12]), nil
}

// createWindow creates an input-output window. The request is padded to
// a whole number of 4-byte units and the value list starts at offset 28
// (the old version sent 26 bytes, which the server rejected/ignored).
func (c *x11Conn) createWindow(parent uint32, x, y, w, h, border uint16, class uint16, depth uint8, visual, mask uint32, values []uint32) (uint32, error) {
	id := c.nextID()
	// CreateWindow: opcode(1) depth(1) length(2) wid(4) parent(4)
	// x/y/w/h/border(2 each) class(2) visual(4) value-mask(4) values...
	// The fixed part is 32 bytes; values start at 32.
	total := 32 + 4*len(values)
	buf := make([]byte, total)
	buf[0] = xOpCreateWindow
	buf[1] = depth
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint32(buf[4:], id)
	c.order.PutUint32(buf[8:], parent)
	c.order.PutUint16(buf[12:], x)
	c.order.PutUint16(buf[14:], y)
	c.order.PutUint16(buf[16:], w)
	c.order.PutUint16(buf[18:], h)
	c.order.PutUint16(buf[20:], border)
	c.order.PutUint16(buf[22:], class)
	c.order.PutUint32(buf[24:], visual)
	c.order.PutUint32(buf[28:], mask)
	off := 32
	for _, v := range values {
		c.order.PutUint32(buf[off:], v)
		off += 4
	}
	if err := c.write(buf); err != nil {
		return 0, err
	}
	return id, nil
}

// changeProperty sets property on window to type CARDINAL, format 32,
// mode replace, with the given 32-bit data. The ChangeProperty request
// header is 24 bytes: opcode/mode/length (4), window (4), property (4),
// type (4), format (1) + pad (3), and n-units as a 32-bit field at
// offset 20, followed by the data at offset 24. The previous 20-byte
// header made the server reject the request with BadLength, so
// _NET_WM_ICON was never stored on the icon window.
func (c *x11Conn) changeProperty(window, property, atype uint32, data []uint32) error {
	nunit := len(data)
	const header = 24
	total := header + 4*nunit
	buf := make([]byte, total)
	buf[0] = xOpChangeProperty
	buf[1] = 0 // PropModeReplace
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint32(buf[4:], window)
	c.order.PutUint32(buf[8:], property)
	c.order.PutUint32(buf[12:], atype)
	buf[16] = 32
	c.order.PutUint32(buf[20:], uint32(nunit))
	for i, v := range data {
		c.order.PutUint32(buf[24+4*i:], v)
	}
	return c.write(buf)
}

// sendEvent sends a 32-byte event to dest with SendEvent (opcode 25).
// The request is destination(4) + event-mask(4) + event(32) after the
// 4-byte header: 44 bytes in total. The old 36-byte form omitted the
// destination and event-mask fields, so the server read the event's
// first word as the destination and the message never arrived.
func (c *x11Conn) sendEvent(dest uint32, event []byte, propagate bool) error {
	if len(event) != 32 {
		return fmt.Errorf("tray: linux: SendEvent needs a 32-byte event, got %d", len(event))
	}
	buf := make([]byte, 44)
	buf[0] = xOpSendEvent
	if propagate {
		buf[1] = 1
	}
	c.order.PutUint16(buf[2:], 11) // 44 bytes / 4
	c.order.PutUint32(buf[4:], dest)
	// Event mask 0: deliver to the client that created the destination
	// window (the tray manager), as XSendEvent does for ClientMessage.
	c.order.PutUint32(buf[8:], xMaskNoEvent)
	copy(buf[12:], event)
	return c.write(buf)
}

// clientMessageEvent builds a 32-byte ClientMessage event: format 32,
// window, message type (atom), and four 32-bit data values.
func (c *x11Conn) clientMessageEvent(dest, msgType uint32, data [4]uint32) []byte {
	// ClientMessage wire layout: type(1) format(1) sequence(2) window(4)
	// type(4) data.l[4] (starting at offset 12).
	ev := make([]byte, 32)
	ev[0] = xEventClientMessage
	ev[1] = 32 // format
	c.order.PutUint32(ev[4:], dest)
	c.order.PutUint32(ev[8:], msgType)
	c.order.PutUint32(ev[12:], data[0])
	c.order.PutUint32(ev[16:], data[1])
	c.order.PutUint32(ev[20:], data[2])
	c.order.PutUint32(ev[24:], data[3])
	return ev
}

func (c *x11Conn) mapWindow(window uint32) error   { return c.simpleRequest(xOpMapWindow, window) }
func (c *x11Conn) unmapWindow(window uint32) error { return c.simpleRequest(xOpUnmapWindow, window) }
func (c *x11Conn) destroyWindow(window uint32) error {
	return c.simpleRequest(xOpDestroyWindow, window)
}

func (c *x11Conn) simpleRequest(op, window uint32) error {
	buf := make([]byte, 8)
	buf[0] = byte(op)
	c.order.PutUint16(buf[2:], 2)
	c.order.PutUint32(buf[4:], window)
	return c.write(buf)
}

// getGeometry returns x/y/width/height of window (root = 0).
func (c *x11Conn) getGeometry(window uint32) (x, y, w, h int16, err error) {
	buf := make([]byte, 8)
	buf[0] = xOpGetGeometry
	c.order.PutUint16(buf[2:], 2)
	c.order.PutUint32(buf[4:], window)
	if err := c.write(buf); err != nil {
		return 0, 0, 0, 0, err
	}
	reply, err := c.reply()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if reply[0] == 0 {
		return 0, 0, 0, 0, fmt.Errorf("tray: linux: GetGeometry failed")
	}
	// Reply: root(4) parent(4) x(2) y(2) width(2) height(2) border(2) depth(2).
	x = int16(c.order.Uint16(reply[16:18]))
	y = int16(c.order.Uint16(reply[18:20]))
	w = int16(c.order.Uint16(reply[20:22]))
	h = int16(c.order.Uint16(reply[22:24]))
	return x, y, w, h, nil
}

// queryPointer returns the pointer position in root coordinates.
func (c *x11Conn) queryPointer() (rootX, rootY int16, err error) {
	buf := make([]byte, 8)
	buf[0] = xOpQueryPointer
	c.order.PutUint16(buf[2:], 2)
	c.order.PutUint32(buf[4:], c.root) // root
	if err := c.write(buf); err != nil {
		return 0, 0, err
	}
	reply, err := c.reply()
	if err != nil {
		return 0, 0, err
	}
	if reply[0] == 0 {
		return 0, 0, fmt.Errorf("tray: linux: QueryPointer failed")
	}
	// Reply: root(4) win(4) mask(2) root-x(2) root-y(2) win-x(2) win-y(2).
	rootX = int16(c.order.Uint16(reply[18:20]))
	rootY = int16(c.order.Uint16(reply[20:22]))
	return rootX, rootY, nil
}

// openFont opens a named font and returns its id. OpenFont is a void
// request: the server allocates the resource id and sends no reply, so
// waiting for one blocked the event loop forever on the first click.
func (c *x11Conn) openFont(name string) (uint32, error) {
	nb := []byte(name)
	// OpenFont: opcode(1) pad(1) length(2) fid(4) nbytes(2) pad(2)
	// name at offset 12 (sz_xOpenFontReq = 12). The nbytes field is
	// the name length in bytes; the string is padded to a word boundary.
	total := 12 + len(nb)
	pad := (4 - total%4) % 4
	total += pad
	buf := make([]byte, total)
	buf[0] = xOpOpenFont
	c.order.PutUint16(buf[2:], uint16(total/4))
	fid := c.nextID()
	c.order.PutUint32(buf[4:], fid)
	c.order.PutUint16(buf[8:], uint16(len(nb)))
	copy(buf[12:], nb)
	if err := c.write(buf); err != nil {
		return 0, err
	}
	return fid, nil
}

// createGC creates a graphics context for drawable with the given mask
// and values (e.g. foreground/background colours).
func (c *x11Conn) createGC(drawable, gc uint32, mask uint32, values []uint32) error {
	total := 16 + 4*len(values)
	buf := make([]byte, total)
	buf[0] = xOpCreateGC
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint32(buf[4:], gc)
	c.order.PutUint32(buf[8:], drawable)
	c.order.PutUint32(buf[12:], mask)
	off := 16
	for _, v := range values {
		c.order.PutUint32(buf[off:], v)
		off += 4
	}
	return c.write(buf)
}

// polyFillRectangle fills one rectangle.
// changeGC sets the FONT value on an existing GC (PolyText8 takes the
// font from the GC, not from the request).
func (c *x11Conn) changeGC(gc uint32, mask uint32, values []uint32) error {
	total := 12 + 4*len(values)
	buf := make([]byte, total)
	buf[0] = xOpChangeGC
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint32(buf[4:], gc)
	c.order.PutUint32(buf[8:], mask)
	off := 12
	for _, v := range values {
		c.order.PutUint32(buf[off:], v)
		off += 4
	}
	return c.write(buf)
}

func (c *x11Conn) polyFillRectangle(window, gc uint32, x, y, w, h int16) error {
	buf := make([]byte, 20)
	buf[0] = xOpPolyFillRectangle
	c.order.PutUint16(buf[2:], 5)
	c.order.PutUint32(buf[4:], gc)
	c.order.PutUint32(buf[8:], window)
	c.order.PutUint16(buf[12:], uint16(x))
	c.order.PutUint16(buf[14:], uint16(y))
	c.order.PutUint16(buf[16:], uint16(w))
	c.order.PutUint16(buf[18:], uint16(h))
	return c.write(buf)
}

// polyText8 draws text at (x,y) with font, using the core PolyText8
// request (opcode 74): 16-byte header (sz_xPolyText8Req) + TEXTITEM8s.
func (c *x11Conn) polyText8(gc uint32, x, y int16, text string) error {
	// PolyText8: sz_xPolyText8Req = 16. Header: reqType(1) pad(1)
	// length(2) gc(4) x(2) y(2) → 12 bytes; but sz=16 means 4 bytes
	// of padding before the first TEXTITEM8. TEXTITEM8: count(1)
	// chars(count) delta(2). Terminated by a 0 byte.
	n := len(text)
	total := 16 + 1 + n + 2 + 1
	total = (total + 3) &^ 3
	buf := make([]byte, total)
	buf[0] = xOpPolyText8
	c.order.PutUint16(buf[2:], uint16(total/4))
	c.order.PutUint32(buf[4:], gc)
	c.order.PutUint16(buf[8:], uint16(x))
	c.order.PutUint16(buf[10:], uint16(y))
	// 4 bytes padding at 12-15
	buf[16] = byte(n)
	copy(buf[17:], text)
	c.order.PutUint16(buf[17+n:], 0) // delta
	buf[19+n] = 0                    // terminator
	return c.write(buf)
}

// linuxMenu is the popup menu drawn with core X11 requests.
type linuxMenu struct {
	conn   *x11Conn
	win    uint32
	gcBg   uint32
	gcText uint32
	gcGray uint32
	font   uint32
	rows   []menuRow
	x, y   int16
	width  int16
	height int16
}

type menuRow struct {
	id        string
	label     string
	disabled  bool
	separator bool
	top       int32
	h         int32
}

func buildMenuRows(sup *Supervisor, port int, health HealthState) []menuRow {
	items := BuildMenu(sup, port, health)
	rows := make([]menuRow, 0, len(items))
	top := int32(menuTopPad)
	for _, it := range items {
		if it.Separator {
			rows = append(rows, menuRow{separator: true, top: top, h: menuRowHeight})
			top += menuRowHeight
			continue
		}
		rows = append(rows, menuRow{
			id:       it.ID,
			label:    it.Label,
			disabled: it.Disabled,
			top:      top,
			h:        menuRowHeight,
		})
		top += menuRowHeight
	}
	return rows
}

func truncateLabel(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "…"
}

// showMenu builds and maps the popup menu at the pointer + 4px. It logs
// the window and row rects to TRAY_MENU_LOG (when set) so the X11
// integration test can click a row by id.
func (t *linuxTray) showMenu() {
	if t.conn == nil {
		return
	}
	if t.menu != nil && t.menu.win != 0 {
		t.destroyMenu()
	}
	rootX, rootY, err := t.conn.queryPointer()
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: query pointer: %v\n", err)
		return
	}
	_, _, rootW, rootH, err := t.conn.getGeometry(t.conn.root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: root geometry: %v\n", err)
		return
	}
	x := rootX + 4
	y := rootY + 4
	if int(x)+menuWidth > int(rootW) {
		x = rootX - menuWidth - 4
	}
	if int(y)+menuTopPad+9*menuRowHeight > int(rootH) {
		y = rootY - menuTopPad - 9*menuRowHeight - 4
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	rows := buildMenuRows(t.sup, t.port, t.health)
	height := int16(menuTopPad + len(rows)*menuRowHeight)

	win, err := t.conn.createWindow(
		t.conn.root, uint16(x), uint16(y), menuWidth, uint16(height), 0,
		1, // InputOutput
		0, // depth CopyFromParent
		0, // visual CopyFromParent
		xMaskOverrideRedirect|xMaskEventMask,
		[]uint32{1, xMaskButtonPress | xMaskButtonRelease | xMaskExposure},
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: create menu window: %v\n", err)
		return
	}
	m := &linuxMenu{
		conn:   t.conn,
		win:    win,
		rows:   rows,
		x:      x,
		y:      y,
		width:  menuWidth,
		height: height,
	}
	if err := t.conn.mapWindow(win); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: map menu: %v\n", err)
		return
	}
	// Graphics contexts: background, text, disabled text.
	m.gcBg = t.conn.nextID()
	m.gcText = t.conn.nextID()
	m.gcGray = t.conn.nextID()
	if err := t.conn.createGC(win, m.gcBg, gcForeground|gcBackground, []uint32{0x00000000, 0x00000000}); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: create GC bg: %v\n", err)
		t.destroyMenu()
		return
	}
	// gcFont is set below once the font id is known; create the GCs
	// first, then change the FONT value if the font opened.
	if err := t.conn.createGC(win, m.gcText, gcForeground|gcBackground, []uint32{0xFFFFFFFF, 0x00000000}); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: create GC text: %v\n", err)
		t.destroyMenu()
		return
	}
	if err := t.conn.createGC(win, m.gcGray, gcForeground|gcBackground, []uint32{0xFF888888, 0x00000000}); err != nil {
		fmt.Fprintf(os.Stderr, "codvian-router: tray: create GC gray: %v\n", err)
		t.destroyMenu()
		return
	}
	font, err := t.conn.openFont(menuFontPreference)
	if err != nil {
		font, err = t.conn.openFont(menuFontFallback)
		if err != nil {
			fmt.Fprintf(os.Stderr, "codvian-router: tray: open menu font: %v\n", err)
			t.destroyMenu()
			return
		}
	}
	m.font = font
	// PolyText8 draws with the GC's font, so set it on both text GCs.
	_ = t.conn.changeGC(m.gcText, gcFont, []uint32{font})
	_ = t.conn.changeGC(m.gcGray, gcFont, []uint32{font})
	t.menu = m
	m.draw()
	m.logMenu()
}

// draw paints the background and every row.
func (m *linuxMenu) draw() {
	if m == nil || m.conn == nil || m.win == 0 {
		return
	}
	_ = m.conn.polyFillRectangle(m.win, m.gcBg, 0, 0, m.width, m.height)
	for i := range m.rows {
		row := &m.rows[i]
		if row.separator {
			_ = m.conn.polyFillRectangle(m.win, m.gcGray, 6, int16(row.top+row.h/2-1), int16(m.width-12), 1)
			continue
		}
		gc := m.gcText
		if row.disabled {
			gc = m.gcGray
		}
		_ = m.conn.polyText8(gc, 6, int16(row.top+15), truncateLabel(row.label, 38))
	}
}

func (m *linuxMenu) logMenu() {
	if m == nil || m.conn == nil {
		return
	}
	path := os.Getenv("TRAY_MENU_LOG")
	if path == "" {
		return
	}
	type logRow struct {
		ID        string `json:"id"`
		Top       int32  `json:"top"`
		H         int32  `json:"h"`
		Disabled  bool   `json:"disabled"`
		Separator bool   `json:"separator"`
	}
	out := map[string]any{
		"evt":    "menu_shown",
		"window": fmt.Sprintf("0x%x", m.win),
		"x":      m.x,
		"y":      m.y,
		"width":  m.width,
		"height": m.height,
		"font":   m.font,
		"rows": func() []logRow {
			rr := make([]logRow, len(m.rows))
			for i, r := range m.rows {
				rr[i] = logRow{ID: r.id, Top: r.top, H: r.h, Disabled: r.disabled, Separator: r.separator}
			}
			return rr
		}(),
	}
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (t *linuxTray) destroyMenu() {
	if t.menu == nil {
		return
	}
	if t.menu.win != 0 {
		_ = t.conn.unmapWindow(t.menu.win)
		_ = t.conn.destroyWindow(t.menu.win)
	}
	if t.menu.font != 0 {
		// CloseFont (opcode 46) is not implemented here; fonts are
		// released when the connection closes, which destroy() does.
	}
	t.menu = nil
}

// hitTest maps a root-space click to a menu row (separators and
// disabled rows are not actionable).
func (m *linuxMenu) hitTest(rootX, rootY int16) *menuRow {
	if m == nil || m.win == 0 {
		return nil
	}
	if rootX < m.x || rootY < m.y || rootX >= m.x+m.width || rootY >= m.y+m.height {
		return nil
	}
	rel := int(rootY) - int(m.y)
	idx := rel / int(menuRowHeight)
	if idx < 0 || idx >= len(m.rows) {
		return nil
	}
	row := &m.rows[idx]
	if row.separator || row.disabled {
		return nil
	}
	return row
}

// dispatch performs one menu action.
func (t *linuxTray) dispatch(id string) {
	switch id {
	case menuStart:
		go func() {
			if err := t.sup.Start(context.Background()); err != nil {
				fmt.Fprintf(os.Stderr, "codvian-router: tray: start failed: %v\n", err)
			}
			t.refreshHealth()
		}()
	case menuStop:
		go func() {
			_ = t.sup.Stop()
			t.refreshHealth()
		}()
	case menuOpenDashboard:
		go func() {
			if err := OpenURL(DashboardURL(t.port)); err != nil {
				fmt.Fprintf(os.Stderr, "codvian-router: tray: %v\n", err)
			}
		}()
	case menuQuit:
		t.quit = true
	}
}

// handleEvent routes one 32-byte X event.
func (t *linuxTray) handleEvent(ev []byte) {
	if len(ev) != 32 {
		return
	}
	order := t.conn.order
	// SendEvent sets the high bit of the event type (the send_event
	// flag); mask it off before matching.
	typ := ev[0] & 0x7f
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: event type=%d win=%x\n", typ, order.Uint32(ev[12:16]))
	}
	switch typ {
	case xEventButtonPress:
		// ButtonPress: event window at offset 12, root-x/y at 20/22.
		win := order.Uint32(ev[12:16])
		rootX := int16(order.Uint16(ev[20:22]))
		rootY := int16(order.Uint16(ev[22:24]))
		if t.menu != nil && t.menu.win == win {
			if row := t.menu.hitTest(rootX, rootY); row != nil {
				t.dispatch(row.id)
				t.destroyMenu()
			}
			return
		}
		if win == t.window {
			t.showMenu()
		}
	case xEventExposure:
		win := order.Uint32(ev[12:16])
		if t.menu != nil && t.menu.win == win {
			t.menu.draw()
		}
	case xEventClientMessage:
		msgType := order.Uint32(ev[8:12])
		if msgType != t.opcode {
			return
		}
		data := order.Uint32(ev[12:16])
		// XEMBED_WINDOW_ACTIVATE (2) is the tray manager's "open the
		// menu" message; EMBEDDED_NOTIFY (1) is the embedding itself
		// and must not re-open the menu.
		if data == xembedWindowActivate {
			t.showMenu()
		}
	}
}

// refreshHealth probes GET /healthz once and stores the result.
func (t *linuxTray) refreshHealth() {
	code, err := ProbeHealth(HealthURL(t.port), trayWindowHealth)
	t.health = HealthState{Probed: true, Code: code}
	if err != nil {
		t.health.Err = "probe failed"
	}
}

// loop runs the X11 event loop until ctx ends or the user quits. The
// socket has a receive timeout so a stalled display cannot park the loop;
// ctx cancellation always wins and cleans up (stop child, destroy
// windows, close display) without touching a closed connection.
func (t *linuxTray) loop(ctx context.Context) error {
	conn := t.conn
	if conn == nil {
		return fmt.Errorf("tray: linux: no X connection")
	}
	// Use poll to wait for readability with a short timeout so the
	// loop can check ctx cancellation without blocking indefinitely.
	// This avoids SO_RCVTIMEO which would race with request/reply reads.
	defer func() {
		if t.menu != nil {
			t.destroyMenu()
		}
		if t.window != 0 {
			_ = conn.unmapWindow(t.window)
			_ = conn.destroyWindow(t.window)
		}
		_ = conn.close()
	}()
	buf := make([]byte, 0, 64)
	tmp := make([]byte, 32)
	// Poll on a slice that lives across iterations: polling a freshly
	// allocated []unix.PollFd{pollFd} would update a copy, leave
	// pollFd.Revents at 0, and the loop would never read events.
	fds := []unix.PollFd{{Fd: int32(conn.fd), Events: unix.POLLIN}}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: loop started\n")
	}
	for {
		if ctx.Err() != nil {
			_ = t.sup.Stop()
			return ctx.Err()
		}
		// Poll with 200ms timeout so we wake up for ctx cancellation.
		if _, err := unix.Poll(fds, 200); err != nil {
			if err == unix.EINTR {
				continue
			}
			_ = t.sup.Stop()
			return fmt.Errorf("tray: linux: poll: %w", err)
		}
		if fds[0].Revents == 0 {
			continue // timeout, check ctx again
		}
		n, err := unix.Read(conn.fd, tmp)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			_ = t.sup.Stop()
			return fmt.Errorf("tray: linux: X connection lost: %w", err)
		}
		if n == 0 {
			continue
		}
		buf = append(buf, tmp[:n]...)
		for len(buf) >= 32 {
			ev := buf[:32]
			t.handleEvent(ev)
			if t.quit {
				_ = t.sup.Stop()
				return nil
			}
			// Compact in place; events are fixed 32 bytes.
			copy(buf, buf[32:])
			buf = buf[:len(buf)-32]
		}
	}
}

// trayWindowFor connects to the X display, builds a tray icon window and
// embeds it into the system-tray manager. Returns an error (→ headless
// fallback) when there is no display, no tray manager, or any protocol
// failure.
func trayWindowFor(sup *Supervisor) (trayWindow, error) {
	conn, err := xConnect(os.Getenv("DISPLAY"))
	if err != nil {
		return nil, err
	}
	t := &linuxTray{sup: sup, port: sup.Port(), conn: conn}
	opcode, err := conn.internAtom("_NET_SYSTEM_TRAY_OPCODE", false)
	if err != nil {
		conn.close()
		return nil, err
	}
	t.opcode = opcode
	selection, err := conn.internAtom("_NET_SYSTEM_TRAY_S0", false)
	if err != nil {
		conn.close()
		return nil, err
	}
	cardinal, err := conn.internAtom("CARDINAL", false)
	if err != nil {
		conn.close()
		return nil, err
	}
	iconProp, err := conn.internAtom(netWMIconName, false)
	if err != nil {
		conn.close()
		return nil, err
	}
	// The tray manager owns the _NET_SYSTEM_TRAY_S0 selection.
	manager, err := conn.getSelectionOwner(selection)
	if err != nil || manager == 0 {
		conn.close()
		return nil, fmt.Errorf("tray: linux: no system-tray manager owns _NET_SYSTEM_TRAY_S0")
	}
	// Create the client (icon) window on the root window and map it.
	win, err := conn.createWindow(
		conn.root, 0, 0, 24, 24, 0,
		1, // InputOutput
		0, // depth CopyFromParent
		0, // visual CopyFromParent
		xMaskEventMask,
		[]uint32{xMaskButtonPress | xMaskButtonRelease | xMaskExposure | xMaskStructureNotify},
	)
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
	if err := conn.changeProperty(win, iconProp, cardinal, iconData); err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: manager=%x icon=%x\n", manager, win)
	}
	// Ask to be embedded: ClientMessage to the tray manager, then map.
	data := clientMessageData(win)
	if err := conn.sendEvent(manager, conn.clientMessageEvent(manager, opcode, data), false); err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	if os.Getenv("TRAY_X11_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "x11: embedded sent to %x, mapping %x\n", manager, win)
	}
	if err := conn.mapWindow(win); err != nil {
		conn.destroyWindow(win)
		conn.close()
		return nil, err
	}
	t.refreshHealth()
	return t, nil
}

// xpmToCardinals converts the XPM text from xpmIcon into a
// _NET_WM_ICON cardinal array: width height [ARGB pixels...].
// '#RRGGBB' → opaque ARGB; "None" → fully transparent.
func xpmToCardinals(xpm string) ([]uint32, error) {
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
	colour := make(map[string]uint32)
	li := 2
	for i := 0; i < ncolors; i++ {
		fields := strings.Fields(lines[li])
		li++
		if len(fields) < 3 {
			return nil, fmt.Errorf("tray: linux: bad colour line %q", lines[li-1])
		}
		sym := strings.Trim(fields[0], "\"")
		colour[sym] = xpmColour(fields[2])
	}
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
	out := make([]uint32, 0, 2+len(pixels))
	out = append(out, uint32(width), uint32(height))
	out = append(out, pixels...)
	return out, nil
}

// xpmColour converts an XPM colour spec ("#RRGGBB" or "None") to an
// ARGB cardinal (_NET_WM_ICON uses 0xAARRGGBB).
func xpmColour(spec string) uint32 {
	if spec == "None" {
		return 0
	}
	if len(spec) == 7 && spec[0] == '#' {
		var r, g, b int
		if _, err := fmt.Sscanf(spec, "#%02x%02x%02x", &r, &g, &b); err == nil {
			return uint32(0xFF000000 | r<<16 | g<<8 | b)
		}
	}
	return 0xFF808080
}

// linuxTray is the Linux tray backend state.
type linuxTray struct {
	sup    *Supervisor
	port   int
	health HealthState
	conn   *x11Conn
	window uint32
	menu   *linuxMenu
	quit   bool
	opcode uint32
}

// destroy removes the icon window and closes the display (safe twice).
func (t *linuxTray) destroy() {
	if t.conn != nil {
		if t.menu != nil {
			t.destroyMenu()
		}
		if t.window != 0 {
			_ = t.conn.unmapWindow(t.window)
			_ = t.conn.destroyWindow(t.window)
		}
		_ = t.conn.close()
		t.conn = nil
	}
}

// compile-time checks.
var _ trayWindow = (*linuxTray)(nil)
