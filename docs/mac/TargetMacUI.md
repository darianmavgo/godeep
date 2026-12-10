# TargetMacUI — godeep in the macOS menu bar

On macOS, hosted godeep runs the way it does on Windows 11 and Omarchy:
`godeep --tray` is a background daemon, and a native window drives it over
`pkg/hostipc` (protobuf for requests, responses, resize, ui.listen and telemetry;
raw bytes for tty, exec and dmesg). The window is **GoDeep.app** (`mac-app/`, Swift 6 + AppKit/SwiftUI,
zero dependencies), started from **sqlswift**: its design tokens, its smart
cell formatting and its grid chrome (count pills, timing badge, status bar).

```
GoDeep.app (mac-app/)                               godeep --tray (Go, Contents/Helpers/godeep)
 NSStatusItem: the menu bar icon + live vitals        RunTray (board/hosted/daemon_darwin.go)
 DaemonLauncher: connect, else posix_spawn --tray ─▶  ListenControlSocket (control_unix.go)
 HostIPCClient (AF_UNIX, GoDeepKit)                     peer uid via LOCAL_PEERCRED (peercred_darwin.go)
   $TMPDIR/godeep/control.sock ◀──────────────────▶   kernel hostipc service (kernel/hostipc.go)
   ui.listen ◀──── open_page / activate ───────────   UIHub
```

## Why the icon belongs to the app here

On Windows and Omarchy the Go daemon draws the tray icon (`Shell_NotifyIconW`,
StatusNotifierItem over D-Bus). An `NSStatusItem` needs AppKit on the main
thread, which the cgo-free hosted build can't reach, and a Mac user expects the
app to own its menu bar icon. So GoDeep.app is a menu bar app (`LSUIElement`;
a Dock icon only while the window is open), and `godeep --tray` on macOS is
headless. Everything else matches the other two hosts:

| | Windows | Omarchy | macOS |
|---|---|---|---|
| Channel | `\\.\pipe\godeep-<SID>` | `$XDG_RUNTIME_DIR/godeep/control.sock` | `$TMPDIR/godeep/control.sock` (per-user, 0700 dir, 0600 socket) |
| One daemon per user | `Local\GoDeepDaemon` mutex | `flock daemon.lock` | `flock daemon.lock` (same code: `control_unix.go`) |
| One window app per user | single-instance check | `ui.activate` hand-off | `flock ui.lock`; a second launch (even the binary run directly, which skips Launch Services) sends `ui.activate` to the first and exits |
| Peer check | pipe DACL | `SO_PEERCRED` | `LOCAL_PEERCRED` |
| Icon | daemon | daemon | **app** |
| Window | `GoDeepUI.exe` | `godeep-ui` | `GoDeep.app` |
| Quit GoDeep | tray menu | tray menu | menu bar menu → `daemon.shutdown`, then the app quits |
| Per-target fields | not read yet | not read yet | `ui.target` → its `darwin_arm64` column of godeep.db's `ui_targets` (menu bar items from `tray_menu`); page **Native UI Targets** shows and edits the whole table (`pkg/uitarget`, [NativeUIDuplication](../os/NativeUIDuplication.md)) |
| System hosts file (focus) | godeep, as an Administrator (UAC) | godeep via pkexec (polkit prompt) or `sudo -n` | godeep, through macOS's authorization dialog (`osascript ... with administrator privileges`: Touch ID or password). The app only asks (`focus.action apply`) and shows the line godeep returns. godeep runs itself elevated as `godeep focus-root apply PLAN`, which re-checks the plan as root (`apps/focus` `CheckRootPlan`: only godeep's section changes, only sinkhole lines) |
| Firewall half of a block (focus) | godeep: Windows Defender Firewall rules (group `GoDeep Focus`) and a SYSTEM scheduled task that runs `godeep focus-root end` | godeep: nftables table `inet godeep_focus` (firewalld and ufw untouched), `reject` on output TCP/UDP, open sockets cut with `ss -K`, and `godeep focus-root end` left running as root to undo the table and /etc/hosts | copied from SelfControl, all in godeep (`apps/focus` `root_darwin.go`): names resolved straight from DNS (`PlanFirewall`), each address checked public (`CheckAddrs`), pf rules in `com.apple/250.godeep.focus` (pf.conf untouched), pf enabled with a reference token, open connections cut, and `godeep focus-root end -at T` left running as root to undo pf and /etc/hosts when the block ends. The record of what was applied is in godeep.db (`focus.session` key `applied`), not the app. Google-hosted sites (YouTube) are kept out |
| Remote godeep (native, Parallels) | — | — | `GODEEP_CONTROL_SOCKET=PATH` with `ssh -N -L PATH:localhost:5643 root@HOST`: godeep's sshd hands that forward (and only that one) to the IPC service in-process (`apps/sshd` `forwardIPC`, `kernel/hostipc.go` `startHostIPC`); the app starts no daemon, and `daemon.shutdown` is refused over ssh. Checked 2026-12-07 against godeep in Parallels (every page rendered, VM left running). WPF: `GODEEP_CONTROL=tcp://127.0.0.1:5643` (not built yet). Not over Tailscale: sshd listens on the plain network only |
| Banquet Bar | — | — | the address bar across the top, from sqlswift ([Banquet](https://github.com/darianmavgo/banquet) parser and serializer ported unchanged into `GoDeepKit/Banquet`): `kernel.db/<page>/cols,-sort?where=…` for live tables, `godeep.db/<table>` or `VOLUME/path/x.db/<table>` for SQLite (SQL page; a where with no grid-filter form or a `[a:b]` slice runs as SQL), `VOLUME/path/` for folders. Reflects the page's grid, applies on Return, ⌘L focuses, ⌥⌘S toggles the sidebar; `GoDeep --go ADDRESS` opens one (`GoDeepAddress`) |

Closing the window leaves GoDeep in the menu bar. "Hide Menu Bar Icon" quits
only the app; the daemon keeps running and the next launch reattaches. A
terminal `godeep` also takes the socket when no daemon has it, so the app can
attach to that too.

## The tables

Every page is a table, and every table has the same kit
(`mac-app/Sources/GoDeepApp/Grid/`, engine in `GoDeepKit/Table.swift`,
`TableFilter.swift`, `Aggregate.swift`):

- an NSTableView grid with cell reuse; sort by header click, multi-key with ⇧-click (numeric-aware, natural order for text); reorder and resize columns; row numbers
- a filter language: `word`, `-word`, `col:val`, `col=val`, `col!=val`, `col>5`, `col<=5`, `col~regex`, `col:` (empty), `a | b`, column-name prefixes
- **Rows / Group / Pivot / Stats**: GROUP BY one or more columns with count and sum/avg/min/max/distinct of every numeric column; a cross-tab with totals (rare column values fold into “(other)”); one row of statistics per column (nulls, distinct, min, max, sum, avg, top values)
- data bars or a heat map on numeric columns; sqlswift's smart formatting (bytes, epochs, `_ms` durations, mode bits, JSON)
- a record inspector (one row as field/value; several rows as column stats); a spreadsheet-style selection summary (sum, avg, min, max)
- copy as TSV (⌘C), Markdown or JSON; save as CSV/TSV/Markdown/JSON; right-click to filter to, exclude, group or pivot by a cell
- live refresh (0.5–5 s) that keeps filter, sort, mode and selection

Pages: Overview (vitals, sparklines, busiest processes), Telemetry (1 s samples
with deltas), Kernel Log (klog as seq/time/subsystem/message), Processes (live;
⌫ kills, ⏎ opens its goroutines), Goroutines (quick group/pivot views),
**Command → Table** (any godeep command, with its output parsed as JSON, TSV,
CSV, key: value or aligned columns: `GoDeepKit/TextTable.swift`), Shell
(`tty.open`, Tab completion, history), Commands, SQL (godeep.db through the
kernel's SQLite: browse paged by 5000, query console, schema), Settings
(namespaces of godeep.db; ⏎ edits, ⌫ deletes), Files (`vfs.*`, CSV/JSON files
open as tables), Devices, IPC Ports, Volumes, Features, Focus.

## Build, test, run

```sh
make macui          # mac-app/build/GoDeep.app (release), godeep inside it
make macui-run      # build and open it
make macui-test     # go test -race board/hosted + pkg/hostipc, then GoDeepKit's checks
make macui-shots    # every page rendered from the live app into mac-app/build/shots/
```

Inside `mac-app/`: `bin/build`, `bin/run [--page sql]`, `bin/test` (`UNIT=1`,
`REPEAT=50`), `bin/shots`. The app finds the daemon at `$GODEEP_BIN`, then
`Contents/Helpers/godeep` (not `MacOS/`: on a case-insensitive disk
`MacOS/godeep` *is* `MacOS/GoDeep`), then the checkout's `bin/darwin-<arch>/godeep`,
then `$PATH`. The daemon's stderr goes to `$TMPDIR/godeep/daemon.log`.

## Status (2026-12-07)

Checked on this Mac (M1 Pro, macOS, hosted):

- `go test -race -count=50 ./board/hosted` on darwin: single instance, stale socket replaced, the real kernel serving hostipc over the socket, peer uid via `LOCAL_PEERCRED`, private control dir. `go vet` for darwin, linux and windows.
- `mac-app/bin/test`: 64 pure-logic checks ×50 (frame codec, requests, sort, filter, group, pivot, stats, export, TextTable, CellFormat, klog rows), then 20 against the real `godeep --tray` in a private TMPDIR over the real socket: ping, two clients at once, catalog, proc.list, proc.goroutines, streamed `exec.run` (and `ps` parsed into a table), sql.tables/sql.query, an unknown method, telemetry streaming and cancel, `ui.activate` with and without a `ui.listen` listener, a second `--tray` exiting 0, and `daemon.shutdown` removing the socket.
- `bin/shots`: every page rendered from the real app talking to a real daemon.

Not yet tried by hand: clicking the menu bar icon and its menu, Launch at
Login, and installing to /Applications (the bundle is ad-hoc signed, not
notarized). Note that a daemon in a private TMPDIR still opens the real
`godeep.db` (`fs/hostdir.UserData()`), so screenshots of the SQL and Settings
pages show your own settings.
