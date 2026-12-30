package tray

// tray_linux_wire_test.go — tests for the tag-free _NET_SYSTEM_TRAY
// X11 wire-format helpers in tray_linux_wire.go. These need no X
// server, no display, no cgo and no GUI toolkit: they run in the
// plain `go test ./internal/tray/` suite on every platform, so the
// encodable half of the Linux tray backend is exercised in CI on
// ubuntu (unit-shard-8) just like the Windows tray menu logic is.
//
// The socket/loop half (tray_gui_linux.go, //go:build tray && linux)
// is compile-checked on linux via `GOOS=linux go build -tags tray
// ./internal/tray/` and exercised end-to-end on a real display in CI
// once a linux runner with an X server is available.

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestTraySelectionAtomName(t *testing.T) {
	for _, screen := range []int{0, 1, 2} {
		got := traySelectionAtom(screen)
		want := fmt.Sprintf("_NET_SYSTEM_TRAY_S%d", screen)
		if got != want {
			t.Fatalf("traySelectionAtom(%d) = %q, want %q", screen, got, want)
		}
		if !strings.HasPrefix(got, "_NET_SYSTEM_TRAY_S") {
			t.Fatalf("traySelectionAtom(%d) = %q, not a _NET_SYSTEM_TRAY selection name", screen, got)
		}
	}

	// The protocol constants the Linux backend sends must carry the
	// spec values: the opcode atom name from the system-tray spec and
	// X.h's NoEventMask (0) for SendEvent delivery to the window's
	// creator.
	if trayOpcodeName != "_NET_SYSTEM_TRAY_OPCODE" {
		t.Fatalf("trayOpcodeName = %q, want _NET_SYSTEM_TRAY_OPCODE", trayOpcodeName)
	}
	if eventMaskNoEvent != 0 {
		t.Fatalf("eventMaskNoEvent = %d, want 0 (X.h NoEventMask)", eventMaskNoEvent)
	}

	// Call-site guard: the tag-free helpers above are only honest if
	// the Linux backend (tray_gui_linux.go, //go:build tray && linux)
	// actually calls them. Without this pin the backend can drift
	// back to inlined literals / a duplicate mask constant and the
	// wire helpers become dead code again (the U1000 findings this
	// guard exists to prevent). The source file is present in the
	// package directory on every platform, so this runs tag-free.
	src, err := os.ReadFile("tray_gui_linux.go")
	if err != nil {
		t.Fatalf("read tray_gui_linux.go: %v", err)
	}
	backend := string(src)
	for _, want := range []string{
		"internAtom(trayOpcodeName",
		"internAtom(traySelectionAtom(0)",
		"PutUint32(buf[8:], eventMaskNoEvent)",
	} {
		if !strings.Contains(backend, want) {
			t.Fatalf("tray_gui_linux.go missing call site %q: wire helpers must stay wired into the Linux backend", want)
		}
	}
	for _, banned := range []string{
		`internAtom("_NET_SYSTEM_TRAY_OPCODE"`,
		`internAtom("_NET_SYSTEM_TRAY_S0"`,
		"xMaskNoEvent",
	} {
		if strings.Contains(backend, banned) {
			t.Fatalf("tray_gui_linux.go contains %q: use the tag-free wire helpers instead of inlined duplicates", banned)
		}
	}
}

func TestClientMessageData(t *testing.T) {
	const win = 0x02a00005
	got := clientMessageData(win)
	if got[0] != xembedEmbeddedNotify {
		t.Fatalf("data.l[0] = %d, want XEMBED_EMBEDDED_NOTIFY (%d)", got[0], xembedEmbeddedNotify)
	}
	if got[1] != win {
		t.Fatalf("data.l[1] = %d, want client window %d", got[1], win)
	}
	if got[2] != xembedMapped {
		t.Fatalf("data.l[2] = %d, want XEMBED_MAPPED (%d)", got[2], xembedMapped)
	}
	if got[3] != 0 {
		t.Fatalf("data.l[3] = %d, want 0", got[3])
	}
}

func TestSerializeClientMessageRoundTrip(t *testing.T) {
	const win = 0x02a00007
	data := clientMessageData(win)
	buf := serializeClientMessage(data)
	if len(buf) != 16 {
		t.Fatalf("serializeClientMessage len = %d, want 16 (4 x uint32)", len(buf))
	}
	// Read back little-endian uint32s and confirm they match data.l.
	for i := 0; i < 4; i++ {
		v := readUint32LE(buf[i*4:])
		if v != data[i] {
			t.Fatalf("byte[%d] = %d, want data.l[%d] = %d", i, v, i, data[i])
		}
	}
}

func readUint32LE(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func TestXpmIconShape(t *testing.T) {
	text, w, h := xpmIcon(xpmColor{ch: 'a', spec: "#ff0000"})
	if w != 16 || h != 16 {
		t.Fatalf("xpmIcon size = %dx%d, want 16x16", w, h)
	}
	width, height, ncolors, cpp, ok := xpmHeaderOK(text)
	if !ok || width != 16 || height != 16 || ncolors != 2 || cpp != 1 {
		t.Fatalf("xpm header = %dx%d %d %d ok=%v, want 16 16 2 1 true", width, height, ncolors, cpp, ok)
	}
	// Two colour symbols: 'a' = red, '.' = None (transparent).
	lines := strings.Split(text, "\n")
	var colourLine, dotLine string
	for _, l := range lines {
		if strings.Contains(l, "a c #ff0000") {
			colourLine = l
		}
		if strings.Contains(l, ". c None") {
			dotLine = l
		}
	}
	if colourLine == "" || dotLine == "" {
		t.Fatalf("XPM missing colour definitions:\n%s", text)
	}
	// Pixel rows must be quoted strings of exactly 16 symbols.
	rowCount := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "\"") && strings.HasSuffix(l, "\"") {
			inner := l[1 : len(l)-1]
			if len(inner) != 16 {
				t.Fatalf("pixel row length = %d, want 16: %q", len(inner), inner)
			}
			for _, ch := range inner {
				if ch != 'a' && ch != '.' {
					t.Fatalf("pixel row uses unknown symbol %q: %q", ch, inner)
				}
			}
			rowCount++
		}
	}
	if rowCount != 16 {
		t.Fatalf("XPM pixel rows = %d, want 16", rowCount)
	}
}

func TestXpmIconNeverLeaksSecrets(t *testing.T) {
	text, _, _ := xpmIcon(xpmColor{ch: 'Z', spec: "#00ff00"})
	for _, bad := range []string{"crk_", "Authorization", "secret", "token", "key"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(bad)) {
			t.Fatalf("XPM icon text contains %q: tray icons must never embed secrets", bad)
		}
	}
}
