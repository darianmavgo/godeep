# TargetOmarchy — godeep in the background on Omarchy

On Omarchy (and other Linux desktops with a tray), hosted godeep runs the way it
does on Windows 11: `godeep --tray` is a background daemon with an icon in the
bar's tray, and `godeep-ui` (`linux-app/`, Qt Quick) is its native window. They
talk `pkg/hostipc`, the protocol `GoDeepUI.exe` speaks to `godeep.exe --tray`.
Requests, responses, resize and the ui.listen, telemetry and goshare events
are protobuf. tty, exec and dmesg data frames stay raw bytes.

```
godeep-ui (Qt Quick, linux-app/)                 godeep --tray (Go)
 DaemonLauncher: connect, else start ─────────▶  RunTray (board/hosted/daemon_linux.go)
 HostIpcClient (QLocalSocket)                     ListenControlSocket (control_linux.go)
   $XDG_RUNTIME_DIR/godeep/control.sock ◀──────▶   kernel hostipc service (kernel/hostipc.go)
   ui.listen ◀──── open_page / activate ────────   UIHub ◀── tray menu (tray_linux.go, SNI + dbusmenu)
                                                  └─ no window listening → starts godeep-ui --page P
```

## Pieces

| Piece | Where |
|---|---|
| Control socket: per-user dir (0700), `daemon.lock` (flock, one daemon per user), socket 0600, peers checked with `SO_PEERCRED` | `board/hosted/control_linux.go` |
| `Run` (terminal godeep also serves the socket if no daemon has it) and `RunTray` | `board/hosted/daemon_linux.go` |
| Board, shutdown, and "open or start the UI", shared with Windows | `board/hosted/daemon_common.go` |
| Tray icon: `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` on the session bus; re-registers when the bar restarts | `board/hosted/tray_linux.go` |
| Protocol and kernel side (unchanged from Windows) | `pkg/hostipc`, `kernel/hostipc.go` |
| The window: Hub, Shell, Files (`ui.view` files), Processes (and the selected process's goroutines), Devices (`ui.view` devices), Kernel Log, Focus. A vitals strip shows uptime, processes, goroutines, heap and Focus | `linux-app/` |

| Windows | Omarchy |
|---|---|
| `\\.\pipe\godeep-<SID>`, DACL to the user's SID | `$XDG_RUNTIME_DIR/godeep/control.sock`, 0700 dir + 0600 socket + peer uid |
| `Local\GoDeepDaemon` mutex | `flock` on `$XDG_RUNTIME_DIR/godeep/daemon.lock` |
| `Shell_NotifyIconW` + popup menu | StatusNotifierItem + dbusmenu (Omarchy's bar is the watcher) |
| `GoDeepUI.exe` beside `godeep.exe` | `godeep-ui` beside `godeep`, else `$PATH` |

## Use it

```sh
godev linuxapp-install     # or: linux-app/bin/install
```

Then open **GoDeep** from the launcher. The window starts the daemon the first
time; after that the daemon stays in the tray until **Quit GoDeep** in its
menu. Nothing starts at login. To run just the daemon: `godeep --tray` (a
second one exits at once). Its stderr, when the window starts it, goes to
`$XDG_RUNTIME_DIR/godeep/daemon.log`.

## Status (2026-12-06)

Checked on this Mac (Omarchy, arm64):

- `go test -race -count=50 ./board/hosted`: single instance, stale socket replaced, the real kernel serving hostipc over the socket (ping, streamed `exec.run`), peer uid, icon and menu D-Bus signatures.
- `godeep --tray`: registered with Omarchy's bar (`RegisteredStatusNotifierItems`), menu layout read back over D-Bus, a second `--tray` exits 0, `daemon.ping`/`catalog.get`/streamed `exec.run` over the socket, shutdown removes the socket and the icon.
- `linux-app/bin/test`: 17 Qt tests. The client and backend run against the real `build/godeep --tray` in a private runtime/config dir with no session bus (so no icon appears): ping, streamed `exec.run`, an unknown method, a shell from `tty.open`, the catalog, the kernel log, the vitals strip, a process's goroutines, and the Files and Devices views (a volume click changes the listing). Plus the frame codec, escape stripping, history, theme and translator.
- A foreground `godeep` in a real terminal is raw on input and still cooks newlines, names the window `godeep`, and follows SIGWINCH (`board/hosted/term_linux.go`, pty test). `godeep --tray` has stdin `/dev/null`, so it leaves the terminal alone.
- The real QML, offscreen against a real daemon the window started itself: every page renders; shell commands run; `ui.activate` reaches an open window and reports `handled: false` without one.

Not yet tried by hand: clicking the tray icon and menu in the bar (the D-Bus
side was checked, the click wasn't), raising the window from the tray on
Hyprland (`hyprctl dispatch focuswindow`), and `bin/install`.
