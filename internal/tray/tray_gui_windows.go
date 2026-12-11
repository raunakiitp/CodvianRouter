//go:build tray && windows

package tray

// tray_gui_windows.go is the Windows tray backend for `-tags tray`
// builds. It is pure win32 through golang.org/x/sys/windows (already a
// direct module dependency of this repository) — no cgo, no GUI
// toolkit, no new runtime dependency. A hidden top-level window hosts
// a Shell_NotifyIconW icon; clicking it opens the menu built by
// BuildMenu (tray_menu.go): Status / Auto-restart / Health info rows,
// then Start / Stop / Open Dashboard / Quit.
//
// The menu reuses the existing Supervisor for every action (Start →
// Supervisor.Start, Stop → Supervisor.Stop; the auto-restart policy is
// the supervisor's own) and never shows, logs, or transmits a secret:
// the tooltip and menu labels are fixed vocabulary plus the port.

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32DLL   = windows.NewLazySystemDLL("user32.dll")
	shell32DLL  = windows.NewLazySystemDLL("shell32.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW    = user32DLL.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32DLL.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32DLL.NewProc("DefWindowProcW")
	procGetMessageW         = user32DLL.NewProc("GetMessageW")
	procTranslateMessage    = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW    = user32DLL.NewProc("DispatchMessageW")
	procPostQuitMessage     = user32DLL.NewProc("PostQuitMessage")
	procPostMessageW        = user32DLL.NewProc("PostMessageW")
	procDestroyWindow       = user32DLL.NewProc("DestroyWindow")
	procCreatePopupMenu     = user32DLL.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32DLL.NewProc("AppendMenuW")
	procDestroyMenu         = user32DLL.NewProc("DestroyMenu")
	procTrackPopupMenu      = user32DLL.NewProc("TrackPopupMenu")
	procSetForegroundWindow = user32DLL.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32DLL.NewProc("GetCursorPos")
	procLoadIconW           = user32DLL.NewProc("LoadIconW")
	procSetTimer            = user32DLL.NewProc("SetTimer")
	procKillTimer           = user32DLL.NewProc("KillTimer")

	procShellNotifyIconW = shell32DLL.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW = kernel32DLL.NewProc("GetModuleHandleW")
)

// win32 constants used by the tray backend.
const (
	wmNull        = 0x0000
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmTimer       = 0x0113
	wmContextMenu = 0x007B
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmApp         = 0x8000

	// wmTrayCallback is the icon callback message (the shell posts
	// mouse messages for the icon with this id); wmTrayTimer is the
	// health-refresh timer message.
	wmTrayCallback = wmApp + 1
	wmTrayTimer    = wmApp + 2

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4

	mfString    = 0x0
	mfGrayed    = 0x1
	mfSeparator = 0x800

	tpmRightButton = 0x2
	tpmBottomAlign = 0x20
	tpmReturnCmd   = 0x100

	idiApplication = 32512 // MAKEINTRESOURCE(IDI_APPLICATION)

	trayTimerID      = 1
	trayTimerMs      = 5000 // health refresh cadence
	trayIconUID      = 1
	trayClassWindow  = "codvianRouterTrayWindow"
	trayWindowHealth = 2 * time.Second // per-probe HTTP timeout
)

// point is the win32 POINT struct.
type point struct {
	X, Y int32
}

// msg is the win32 MSG struct (the Go field order reproduces the C
// layout on amd64/arm64; GetMessageW fills it).
type msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

// wndClassExW is the win32 WNDCLASSEXW struct.
type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

// notifyIconDataW is the win32 NOTIFYICONDATAW struct (Shell_NotifyIconW
// payload). The field order reproduces the C layout on amd64/arm64;
// cbSize is computed from unsafe.Sizeof so it is correct per-arch.
type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.HWND
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

// winTray is the Windows tray backend state. Exactly one instance per
// process; the wndProc callback reaches it through currentWinTray.
type winTray struct {
	sup    *Supervisor
	port   int
	health HealthState

	hwnd        windows.HWND
	wndProcFunc uintptr // pinned so the callback is never collected
	hInstance   windows.Handle

	// currentWinTray hands the callback its instance (one tray per
	// process; atomic because the callback and the constructor run on
	// different goroutines).
}

var currentWinTray atomic.Pointer[winTray]

// trayWindowFor builds the Windows tray window + icon. It fails when
// there is no desktop session to host the icon (e.g. a service or an
// SSH session), which makes Run fall back to headless supervision.
func trayWindowFor(sup *Supervisor) (trayWindow, error) {
	t := &winTray{sup: sup, port: sup.Port()}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := user32DLL.Load(); err != nil {
		return nil, fmt.Errorf("tray: user32.dll: %w", err)
	}
	if err := shell32DLL.Load(); err != nil {
		return nil, fmt.Errorf("tray: shell32.dll: %w", err)
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	t.hInstance = windows.Handle(hInst)

	t.wndProcFunc = syscall.NewCallback(func(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
		return t.wndProc(hwnd, msg, wParam, lParam)
	})

	clsName, err := syscall.UTF16PtrFromString(trayClassWindow)
	if err != nil {
		return nil, fmt.Errorf("tray: class name: %w", err)
	}
	var wc wndClassExW
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	wc.lpfnWndProc = t.wndProcFunc
	wc.hInstance = t.hInstance
	wc.hIcon = t.appIcon()
	wc.lpszClassName = clsName
	// hIconSm needs a small icon too; reuse the same one.
	wc.hIconSm = wc.hIcon
	atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return nil, fmt.Errorf("tray: RegisterClassExW failed")
	}

	title, _ := syscall.UTF16PtrFromString("Codvian Router")
	// A never-shown top-level window: the tray icon's message sink.
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		0, // WS_OVERLAPPED — the window is never shown
		0, 0, 0, 0,
		0, // no parent, no menu, no instance, no params
		0, uintptr(hInst), 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("tray: CreateWindowExW failed")
	}
	t.hwnd = windows.HWND(hwnd)
	currentWinTray.Store(t)

	if err := t.addIcon(); err != nil {
		procDestroyWindow.Call(hwnd)
		return nil, err
	}
	procSetTimer.Call(hwnd, trayTimerID, trayTimerMs, 0)
	return t, nil
}

// appIcon loads the stock application icon (no icon asset is shipped —
// the tray needs no repository file).
func (t *winTray) appIcon() windows.Handle {
	h, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(h)
}

// tooltipText renders the icon tooltip: status plus health, fixed
// vocabulary, no secret.
func (t *winTray) tooltipText() string {
	return fmt.Sprintf("Codvian Router — %s, %s", t.sup.Status(), t.health.Label())
}

// addIcon registers the tray icon (NIM_ADD).
func (t *winTray) addIcon() error {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = trayIconUID
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = t.appIcon()
	copyTip(nid.szTip[:], t.tooltipText())
	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r == 0 {
		return fmt.Errorf("tray: Shell_NotifyIconW(NIM_ADD) failed (no desktop session?)")
	}
	return nil
}

// modifyTip refreshes the tooltip after a health probe (NIM_MODIFY).
func (t *winTray) modifyTip() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = trayIconUID
	nid.uFlags = nifTip
	copyTip(nid.szTip[:], t.tooltipText())
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// removeIcon deletes the tray icon (NIM_DELETE).
func (t *winTray) removeIcon() {
	if t.hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = trayIconUID
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// copyTip copies s into a fixed-size UTF-16 tooltip buffer, truncating
// and NUL-terminating (the shell reads at most 127 runes anyway).
func copyTip(buf []uint16, s string) {
	b := buf
	if len(b) > 0 {
		b = b[:len(b)-1] // room for the NUL
	}
	n := 0
	for _, r := range s {
		if n >= len(b) {
			break
		}
		if r > 0xFFFF {
			r = '?' // keep the fixed-size buffer honest
		}
		b[n] = uint16(r)
		n++
	}
	buf[n] = 0
}

// refreshHealth probes GET /healthz once and stores the result.
func (t *winTray) refreshHealth() {
	code, err := ProbeHealth(HealthURL(t.port), trayWindowHealth)
	t.health = HealthState{Probed: true, Code: code}
	if err != nil {
		t.health.Err = "probe failed"
	}
}

// loop runs the win32 message loop until the user quits or ctx ends.
// It always stops the supervisor's child before returning (the tray
// owns the child exactly like the headless runner does).
func (t *winTray) loop(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Signals (Ctrl-C, SIGTERM) cancel ctx: ask the window to close,
	// which runs WM_DESTROY (icon removed, WM_QUIT posted).
	go func() {
		<-ctx.Done()
		if t.hwnd != 0 {
			procPostMessageW.Call(uintptr(t.hwnd), uintptr(wmClose), 0, 0)
		}
	}()

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || r == ^uintptr(0) { // WM_QUIT (or GetMessage error): leave the loop
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	procKillTimer.Call(uintptr(t.hwnd), trayTimerID)
	err := ctx.Err()
	_ = t.sup.Stop()
	return err
}

// destroy removes the icon and the window (safe to call twice).
func (t *winTray) destroy() {
	if t == nil {
		return
	}
	t.removeIcon()
	if t.hwnd != 0 {
		procKillTimer.Call(uintptr(t.hwnd), trayTimerID)
		procDestroyWindow.Call(uintptr(t.hwnd))
		t.hwnd = 0
	}
	currentWinTray.CompareAndSwap(currentWinTray.Load(), nil)
}

// wndProc is the window procedure: tray clicks open the menu, the
// timer refreshes health, close/destroy tear the icon down.
func (t *winTray) wndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTrayCallback:
		switch lParam & 0xFFFF {
		case wmLButtonUp, wmRButtonUp, wmContextMenu:
			t.showMenu(hwnd)
		}
		return 0
	case wmTrayTimer:
		t.refreshHealth()
		t.modifyTip()
		return 0
	case wmClose:
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmDestroy:
		t.removeIcon()
		procPostQuitMessage.Call(0)
		return 0
	default:
		r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
		return r
	}
}

// showMenu refreshes health, rebuilds the menu from BuildMenu and runs
// it at the cursor; the selected row is dispatched back into the
// supervisor (Start / Stop), the browser (Open Dashboard) or quit.
func (t *winTray) showMenu(hwnd windows.HWND) {
	t.refreshHealth()
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	items := BuildMenu(t.sup, t.port, t.health)
	for i, it := range items {
		if it.Separator {
			procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if it.Disabled {
			flags |= uintptr(mfGrayed)
		}
		label, _ := syscall.UTF16PtrFromString(it.Label)
		procAppendMenuW.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(label)))
	}
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// SetForegroundWindow first: a menu shown from a tray callback
	// otherwise dismisses without selecting (classic tray-menu rule).
	procSetForegroundWindow.Call(uintptr(hwnd))
	sel, _, _ := procTrackPopupMenu.Call(
		menu,
		uintptr(tpmRightButton|tpmBottomAlign|tpmReturnCmd),
		uintptr(pt.X), uintptr(pt.Y),
		0, uintptr(hwnd), 0,
	)
	// WM_NULL so the next tray click reopens the menu (documented
	// TrackPopupMenu requirement for tray windows).
	procPostMessageW.Call(uintptr(hwnd), uintptr(wmNull), 0, 0)
	procDestroyMenu.Call(menu)
	if sel >= 1 && int(sel) <= len(items) {
		t.dispatch(items[sel-1].ID)
	}
}

// dispatch performs one menu action. Start and Open Dashboard run in
// goroutines (Start spawns a child; the browser launcher is external);
// Stop and Quit block briefly on purpose: Stop must finish (bounded by
// the supervisor's 2s grace) before the message loop keeps going.
func (t *winTray) dispatch(id string) {
	switch id {
	case menuStart:
		go func() {
			ctx := context.Background()
			if err := t.sup.Start(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "codvian-router: tray: start failed: %v\n", err)
			}
			t.refreshHealth()
			t.modifyTip()
		}()
	case menuStop:
		go func() {
			_ = t.sup.Stop()
			t.refreshHealth()
			t.modifyTip()
		}()
	case menuOpenDashboard:
		go func() {
			if err := OpenURL(DashboardURL(t.port)); err != nil {
				fmt.Fprintf(os.Stderr, "codvian-router: tray: %v\n", err)
			}
		}()
	case menuQuit:
		// Bounded stop (supervisor grace is 2s), then leave the loop.
		_ = t.sup.Stop()
		procPostQuitMessage.Call(0)
	}
}
