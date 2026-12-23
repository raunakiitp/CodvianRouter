// Package tray — linux X11 wire-format helpers (tag-free, so the
// encodable parts of the Linux tray backend are unit-tested on every
// platform by ./internal/tray/ without a display or an X server).
//
// These implement the freedesktop.org _NET_SYSTEM_TRAY system-tray
// protocol (systemtray-spec-0.1): the client window is embedded into
// the system-tray manager by sending a _NET_SYSTEM_TRAY_OPCODE
// ClientMessage carrying XEMBED_EMBEDDED_NOTIFY. The socket/loop code
// that actually talks to an X display lives in tray_gui_linux.go
// (//go:build tray && linux) and calls the helpers below.
//
// Nothing here touches a display, so it compiles and tests cleanly on
// any GOOS — no GUI toolkit, no cgo, no new dependency.
package tray

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// X11 wire-format constants for the _NET_SYSTEM_TRAY protocol.
//
// Atoms are interned by name against the X server at runtime; the
// names here are the spec strings. XEMBED codes are fixed protocol
// values.
const (
	// _NET_SYSTEM_TRAY_S{n} is the selection the tray manager owns
	// for screen n (the client asks the owner for embedding).
	traySelectionNameFmt = "_NET_SYSTEM_TRAY_S%d"

	// _NET_SYSTEM_TRAY_OPCODE is the atom whose ClientMessage the
	// client sends to the tray-manager window to request embedding.
	trayOpcodeName = "_NET_SYSTEM_TRAY_OPCODE"

	// XEMBED message types (data.l[0] of the client message).
	xembedEmbeddedNotify        = 1
	xembedWindowActivate        = 2
	xembedWindowDeactivate      = 3
	xembedRequestFocus          = 4
	xembedFocusIn               = 5
	xembedFocusOut              = 6
	xembedHover                 = 7
	xembedHoverEnd              = 8
	xembedModalityOn            = 9
	xembedModalityOff           = 10
	xembedRegisterAccelerator   = 11
	xembedUnregisterAccelerator = 12

	// XEMBED flags mapped into data.l[2] for EMBEDDED_NOTIFY.
	xembedMapped = 1

	// X11 event mask / send-event values.
	eventMaskNoEvent = 0
)

// traySelectionAtom returns the _NET_SYSTEM_TRAY_S{n} atom name for
// the given screen (screen 0 is the usual single-head case).
func traySelectionAtom(screen int) string {
	return fmt.Sprintf(traySelectionNameFmt, screen)
}

// clientMessageData builds the 4-long data payload of a
// _NET_SYSTEM_TRAY_OPCODE ClientMessage asking to be embedded:
//
//	data.l[0] = XEMBED_EMBEDDED_NOTIFY
//	data.l[1] = X window id of the client window
//	data.l[2] = XEMBED_MAPPED (client is visible)
//	data.l[3] = 0 (unused)
func clientMessageData(clientWindow uint32) [4]uint32 {
	return [4]uint32{xembedEmbeddedNotify, clientWindow, xembedMapped, 0}
}

// serializeClientMessage encodes a 32-bit ClientMessage's data.l as
// four native-endian uint32s (the X server converts byte order when
// delivering; clients send in their own byte order per the spec).
func serializeClientMessage(data [4]uint32) []byte {
	buf := make([]byte, 4*4)
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[i*4:], v)
	}
	return buf
}

// xpmColor is one pixel's color in the tray icon XPM.
type xpmColor struct {
	ch   rune   // the single-char symbol used in the XPM pixel grid
	spec string // XPM color spec ("#RRGGBB", "None", or a named color)
}

// xpmIcon builds a minimal valid XPM text describing a small icon.
// The icon is a fixed 16x16 pattern: a solid square border with a
// dot in the centre, coloured c. c is a "#RRGGBB" spec; pass "None"
// for a transparent pixel symbol. Returns the XPM text and the icon
// dimensions. The output is a real XPM that an X11 client can turn
// into a pixmap with XCreatePixmapFromBitmapData / XpmCreatePixmapFromData.
func xpmIcon(c xpmColor) (text string, width, height int) {
	const size = 16
	sym := string(c.ch)
	if sym == "" {
		sym = "a"
	}
	// Header: width height ncolors chars-per-pixel
	var b strings.Builder
	fmt.Fprintf(&b, "/* XPM */\n")
	fmt.Fprintf(&b, "%d %d 2 1\n", size, size)
	fmt.Fprintf(&b, "%s c %s\n", sym, c.spec)
	fmt.Fprintf(&b, ". c None\n")
	// Pixel grid: solid border of c, transparent inside, centre dot of c.
	grid := make([][]rune, size)
	for y := 0; y < size; y++ {
		grid[y] = make([]rune, size)
		for x := 0; x < size; x++ {
			if x == 0 || x == size-1 || y == 0 || y == size-1 {
				grid[y][x] = rune(c.ch)
			} else if x == size/2 && y == size/2 {
				grid[y][x] = rune(c.ch)
			} else {
				grid[y][x] = '.'
			}
		}
	}
	for y := 0; y < size; y++ {
		fmt.Fprintf(&b, "\"")
		for x := 0; x < size; x++ {
			b.WriteRune(grid[y][x])
		}
		b.WriteString("\"\n")
	}
	return b.String(), size, size
}

// ensureBinary asserts the XPM binary shape for tests.
func xpmHeaderOK(text string) (width, height, ncolors, cpp int, ok bool) {
	if !strings.HasPrefix(text, "/* XPM */\n") {
		return 0, 0, 0, 0, false
	}
	line := strings.SplitN(text, "\n", 2)[1]
	if _, err := fmt.Sscanf(line, "%d %d %d %d", &width, &height, &ncolors, &cpp); err != nil {
		return 0, 0, 0, 0, false
	}
	return width, height, ncolors, cpp, true
}
