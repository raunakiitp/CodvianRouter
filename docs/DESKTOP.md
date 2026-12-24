# Desktop app and tray app (C-O-D-V-I-A-N Router)

The desktop app is **the same single Go binary** — no second app, no
webview, no extra runtime dependency. Two commands make it a desktop
experience:

- `codvian-router desktop` — starts the gateway as a **supervised
  child** (the same supervisor the `tray` command uses: restart-once on
  an unexpected exit, PID file at `<config-dir>/router.pid`,
  `stop`-command compatible), waits for `GET /healthz` to answer 200,
  then opens `http://127.0.0.1:20128/dashboard` (or your `--port`) in
  the **default browser**, and stays in the foreground until `Ctrl-C`.
  Available in every build.
- Builds compiled with `-tags tray` additionally draw a **system-tray
  icon** with a menu (Windows). The tray is not in the default build,
  so `go build ./...` never needs a GUI toolchain.

Neither surface ever shows, logs, or transmits a secret: the supervisor
holds no gateway keys, and every menu label is fixed vocabulary plus
the port.

## Install (from a built artifact)

From a release, take the desktop archive for your platform —
`codvian-router-desktop_<version>_<os>_<arch>.tar.gz` (`.zip` on
Windows) — and unpack it:

```bash
tar -xzf codvian-router-desktop_0.1.0_linux_amd64.tar.gz
./codvian-router-desktop --help
```

Or build it from source (Go toolchain only; the `-tags tray` variant
is the one with the tray menu on Windows):

```bash
go build -o codvian-router-desktop ./cmd/codvian-router          # desktop app, no tray menu
go build -tags tray -o codvian-router-desktop ./cmd/codvian-router  # desktop app + tray menu (Windows)
```

The desktop archive is produced by the same GoReleaser configuration
(`codvian-router-desktop` build + `desktop` archive) as the plain
server binaries; nothing in this lane publishes anything new.

## First run

```bash
./codvian-router-desktop init          # creates config + a gateway key (shown once — save it)
./codvian-router-desktop desktop       # supervised gateway + dashboard in your browser
```

What happens on `desktop`:

1. The gateway starts as a supervised child (restart-once on an
   unexpected exit).
2. `GET /healthz` is polled until it answers 200 (up to 30s). If the
   gateway never becomes healthy, the command reports the failure
   honestly, stops the child and exits non-zero — no browser is
   opened on a dead gateway.
3. The dashboard opens at `http://127.0.0.1:<port>/dashboard`.
4. The process stays in the foreground until you stop it (`Ctrl-C`,
   the tray's Quit, or `codvian-router stop` in another terminal).

A config file that already exists (`--config PATH`) is reused; a
custom port can be forced with `--port PORT`.

## Tray menu (`-tags tray` builds)

Clicking the tray icon opens the menu. The three top rows are status
displays (disabled — they show state, they are not actions); the
actions below re-use the supervisor's own operations:

| Row | What it shows / does |
| --- | --- |
| `Status: running / stopped / unknown` | The supervisor's lifecycle state for the gateway child. |
| `Auto-restart: ...` | The supervisor's restart policy: `idle`, `restarting gateway...` (an unexpected exit triggered the one automatic restart), `recovered`, or `exhausted (stopped)`. |
| `Health: ...` | A live `GET /healthz` probe, refreshed every 5s: `OK (200)`, `HTTP <n>`, `unreachable`, or `not checked yet`. |
| `Start` | Starts the supervised gateway (enabled only while stopped). |
| `Stop` | Stops the gateway gracefully (process group signal, then force-kill after the 2s grace). |
| `Open Dashboard` | Opens `http://127.0.0.1:<port>/dashboard` in the default browser. |
| `Quit` | Stops the child and leaves the tray. |

### Platform tray backends (`-tags tray` builds)

The tray icon is drawn by a platform backend; every backend is pure Go
(stdlib + `golang.org/x/sys`, already a module dependency — no cgo, no
GUI toolkit, no new dependency):

- **Windows** — `tray_gui_windows.go`: a hidden top-level window hosts a
  `Shell_NotifyIconW` icon via win32 (user32/shell32). Falls back to
  headless supervision when there is no desktop session.
- **Linux** — `tray_gui_linux.go`: an X11 client connects to `$DISPLAY`
  over a Unix domain socket and embeds an icon into the system-tray
  manager with the freedesktop.org `_NET_SYSTEM_TRAY` protocol
  (`XEMBED_EMBEDDED_NOTIFY`, `_NET_WM_ICON`). Falls back to headless
  supervision when there is no X display or no system-tray manager.
- **macOS** — `tray_gui_darwin.go`: a menu-bar icon needs AppKit/Cocoa
  via cgo, which is outside this dependency-free build, so
  `trayWindowFor` reports that honestly and `desktop` supervises
  headless. Re-implement with cgo + AppKit (`NSStatusItem`) to ship a
  real macOS menu-bar icon.
- **Other platforms** — `tray_gui_other.go`: no icon backend; supervises
  headless.

On any platform without a usable icon backend, the build says so
explicitly (`codvian-router: tray: no tray icon here ...`) and `desktop`
is the intended surface. This is a stated limitation, not a hidden
fallback.

## Troubleshooting

- **"gateway did not become healthy within 30s"** — the gateway did
  not come up. Run `codvian-router validate --config <path>`; check
  the child's output on the desktop process's terminal, and
  `<config-dir>/router.log` when the gateway was started by
  `restart`/`update`. The child never starts is reported before any
  browser is opened.
- **Port already in use** — start with `--port PORT` (the default is
  20128). `doctor` also checks ports.
- **The browser did not open** — the dashboard URL is printed by the
  command; open it by hand. The dashboard keeps serving either way.
- **No tray icon on Windows** — a session without a desktop (a
  service, SSH, a locked headless session) cannot host the icon; the
  build says `no tray icon here ... supervising headless` and keeps
  the gateway supervised. The `desktop` command works without any
  icon.
- **Stopping a desktop you started elsewhere** — `codvian-router stop
  --config <path>` finds the supervisor and gateway through the PID
  file and stops the child gracefully.
- **Restart the gateway without restarting the desktop** — the
  supervisor restarts the child once on its own; `codvian-router
  restart` (locally) stops and starts a fresh supervised gateway.
