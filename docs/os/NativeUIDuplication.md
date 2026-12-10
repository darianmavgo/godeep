# Duplicated code in the native UI apps (Windows, Omarchy, macOS)

Assessment, 2026-12-07. The rule it serves is skill `one-app` (`.claude/skills/one-app`): native UIs keep no logic and no state. 2026-12-09: the UIs' own remembered state (UserDefaults, `@AppStorage`, Windows `shell_history.txt`) was removed; the rest below still stands.

godeep has three native windows. Each drives `godeep --tray` over `pkg/hostipc`:

| App | Language | Size | Doc |
|---|---|---|---|
| `windows-app/` (`GoDeepUI.exe`) | C# / WPF | 3,643 lines (`.cs` + `.xaml`) | [`windows/TargetWindows.md`](../windows/TargetWindows.md) |
| `linux-app/` (`godeep-ui`) | C++ / Qt Quick | 2,129 lines (`src/`) | [`linux/TargetOmarchy.md`](../linux/TargetOmarchy.md) |
| `mac-app/` (`GoDeep.app`) | Swift / AppKit + SwiftUI | ~3,400 lines | [`mac/TargetMacUI.md`](../mac/TargetMacUI.md) |

The server side is already shared: one protocol (`pkg/hostipc/protocol.go`), one service (`kernel/hostipc.go`) and one control-socket implementation for Linux and macOS (`board/hosted/control_unix.go`). The duplication is in the apps. Each re-implements the same non-UI logic in its own language, and the copies have already drifted apart.

## 1. What is duplicated

| Area | Go (canonical) | Windows (C#) | Omarchy (C++) | macOS (Swift) |
|---|---|---|---|---|
| Frame codec + multiplexed client | `pkg/hostipc` (`WriteFrame`, `ReadFrame`, `Client`) | `Ipc/GoDeepPipeClient.cs` 346 | `hostipcclient.{h,cpp}` 305 | `GoDeepKit/Frame.swift` + `HostIPCClient.swift` 409 |
| Protocol types (DTOs) | `protocol.go` 319 | `Ipc/Contracts.cs` 541, hand-copied | none: string keys in `backend.cpp`, `shellsession.cpp` | `GoDeepKit/DTOs.swift` 245, hand-copied |
| Method names | the `switch` at `kernel/hostipc.go:68` | string literals (25 methods used) | string literals (8) | string literals (~24) |
| Daemon launcher | — | `Bootstrap/DaemonLauncher.cs` 107 | `daemonlauncher.{h,cpp}` 143 | `GoDeepKit/Daemon.swift` `DaemonLauncher` (lines 21–135) |
| Single-instance window | — | `App.xaml.cs` mutex `Local\GoDeepNativeUIWindow` | `backend.cpp:97` `ui.activate` hand-off | `UIInstanceLock` (`Daemon.swift:141`) + `ui.activate` (`main.swift:49`) |
| Shell session (`tty.open`, history) | — | `Models/ShellSession.cs` 133 | `shellsession.{h,cpp}` 207 | `RunPages.swift:190` `ShellSession` |
| Cleaning escape sequences out of output | — | `ShellSession.cs:59-82` (backspace only) | `shellsession.cpp:113-145` (CSI, OSC, BS, CR, BEL) | regex in `TextTable.stripANSI` (CSI, OSC; no BS) |
| Tab completion | `tty.complete` | `MainWindow.xaml.cs:783-811` | `shellsession.cpp:83-100` | `RunPages.swift:170-188` |
| Kernel log | `dmesg.subscribe` (raw bytes) | raw text (`MainWindow.xaml.cs:235-246`) | raw text (`backend.cpp:174-181`) | rows (`GoDeepKit/KernelLog.swift` 28) |
| Page list (`UIEvent.page`) | a comment in `protocol.go` | `MainWindow.xaml:101-107` + `SwitchToPage` `MainWindow.xaml.cs:263-286` (7 pages) | `Main.qml:22-25, 44-47, 124` (4 pages) | `AppModel.swift:8-73` `Page` (16 pages) |
| Tray / menu bar items | `tray_linux.go:49-56` `trayMenu`; `tray_windows.go:342-378` | (drawn by the daemon) | (drawn by the daemon) | `main.swift:99-137` |
| Snippets, presets, help text | — | focus presets `MainWindow.xaml:623-627`, SQL `MainWindow.xaml.cs:1095` | — | "Try" `RunPages.swift:37-45`, SQL snippets `DataPages.swift:105-110`, `FilterHelp` `TableBrowser.swift:344-373` |
| i18n strings | — | — | `i18n/da.json` 54, `en.json` 3, `translator.cpp` | — |
| Tests against a real daemon | `control_unix_test.go`, `pipe_windows_test.go` | — | `tests/godeep_ui_tests.cpp` | `GoDeepChecks/main.swift` |

Go also duplicates itself: `Run` in `board/hosted/daemon_linux.go` and `daemon_darwin.go` is the same function. The three `RunTray`s (Windows, Linux, macOS) differ only in their single-instance lock and their tray.

## 2. Drift: where the copies already disagree

- **Tray menus offer pages that don't exist.**
  - Windows' tray opens hub, shell, sql, files and focus (`tray_windows.go:346-350`).
  - Linux's tray opens hub, shell, procs and logs (`tray_linux.go:49-56`). `godeep-ui` has only those four pages, so an `open_page` for `sql` from another tool falls back silently (to the Hub or nothing).
  - Nothing defines what an app does with a page it lacks.
- **Escape cleaning differs.**
  - Windows applies backspaces but keeps CSI/OSC sequences, so colour codes reach its shell transcript.
  - Linux is complete.
  - The Mac drops escapes with a regex and doesn't apply backspaces.
- **Completion differs.**
  - Windows inserts the single match, or lists up to 16 candidates.
  - Linux inserts the single match, or prints the candidates into the transcript.
  - The Mac also inserts the longest common prefix.
- **The launchers follow different rules.**

  | | Windows | Linux | macOS |
  |---|---|---|---|
  | start timeout / poll | 10 s / 80 ms | 10 s / 200 ms | 15 s / 150 ms |
  | `GODEEP_BIN` override | no | yes | yes |
  | daemon stderr | discarded | `daemon.log` | `daemon.log` |
  | daemon working dir / `host:` | the exe's directory | inherited | `GODEEP_HOST_DIR=$HOME` |
  | search order | beside, `bin/windows-*` | `GODEEP_BIN`, beside, `$PATH` | `GODEEP_BIN`, `Contents/Helpers`, `bin/darwin-*`, `$PATH` |
- **Nothing catches DTO drift.** `Contracts.cs` and `DTOs.swift` are hand copies of `protocol.go`, and Qt uses string keys. A renamed or added field compiles everywhere and fails at run time.
- **Only the Mac structures the kernel log.** The others show one text blob.
- **A stale comment.** `kernel/hostipc.go` (`buildCatalog`) says the desktop is "replaced natively by GoDeepUI.exe"; it is now replaced by all three apps.

## 3. What is rightly per-platform

Not duplication, and staying as it is:

- the UI toolkit code (XAML, QML, SwiftUI/AppKit)
- the tray mechanism (Win32 `Shell_NotifyIconW`, SNI/D-Bus, `NSStatusItem`)
- the channel (named pipe, Unix socket)
- themes (Windows 11 Fluent, the Omarchy theme, sqlswift's tokens)

One socket client per language is also unavoidable without a shared native library. Instead it should be checked against shared test vectors (§4).

## 4. How much can be removed, and what is left to reuse

Each duplicated block gets one of three verdicts:

- **Remove**: the logic moves into Go (one implementation, host-tested), and the app's copy is deleted.
- **Data**: the code becomes rows in the SQLite config (§5). The app keeps a small loader.
- **Keep**: genuinely per-platform, or one-per-language.

Line counts come from the ranges cited in §1.

| Block | Win | Linux | Mac | Verdict | What replaces it |
|---|---:|---:|---:|---|---|
| Hand-copied DTOs | 541 | ~15 (string keys) | 245 | Remove | DTOs generated from `protocol.go` (`godev ipcgen`) |
| Escape cleaning | 24 | 33 | ~8 | Remove | `tty.open {"plain": true}`: the kernel strips escapes and applies backspaces |
| Completion merging | 29 | 18 | 19 | Remove | `tty.complete` also returns `common` (the longest common prefix) and `line` (the completed line) |
| Kernel log handling | 12 | 8 | 28 | Remove | `dmesg.subscribe {"rows": true}`: JSON rows `{seq, time_s, subsystem, message}` |
| Command output → table | — | — | 183 | Remove (the Mac's copy moves to Go) | an `exec.run {"table": true}` result, or a `table.parse` method; Windows and Linux gain Command → Table |
| Page list, titles, icons, shortcuts | 28 | 9 | 66 | Data | `ui_pages` |
| Tray / menu bar items | (Go 23) | (Go 8) | 39 | Data | `ui_tray` (the Go trays read it too) |
| Launcher constants and search rules | ~46 | ~12 | ~30 | Data | `ui_launcher`; ~40–60 lines of spawn and poll stay per app |
| Snippets, presets, help text | 6 | — | 45 | Data | `ui_snippets` |
| i18n strings | — | 57 | — | Data | `ui_strings` |
| Frame codec + client | 346 | 305 | 409 | Keep | shared test vectors in `pkg/hostipc/testdata/` |
| Single-instance window | ~40 | ~15 | ~45 | Keep | one written contract (`ui.activate` hand-off) |
| Spawn and poll | ~60 | ~130 | ~100 | Keep | the launcher contract in `ui_launcher` |
| Tables: sort, filter, group, pivot (Mac only) | — | — | 569 | Keep for now | not duplicated yet; if Windows and Linux want it, move it into Go (§6) |
| Toolkit UI, themes | rest | rest | rest | Keep | — |

Totals for the duplicated blocks above:

| | Win | Linux | Mac | All three |
|---|---:|---:|---:|---:|
| **Remove** | ~606 | ~74 | ~483 | **~1,160** |
| **Data** (moves to rows) | ~80 | ~78 | ~180 | **~340** (+31 Go tray lines) |
| **Keep**, the reusable remainder | ~446 | ~450 | ~554 (+569 Mac-only tables) | ~1,450 |

About half of the duplicated non-UI code, ~1,500 of ~2,950 lines, can go. Roughly 1,160 lines move into Go or generated code, and ~340 become configuration rows. What remains is one socket client and one spawn/poll loop per language, each checked against a shared contract.

## 5. The remainder as SQLite config each app reads

Two existing patterns apply:

- **The repo rule:** everything kept goes in **godeep.db** (`pkg/settings`; `ns`/`key`/JSON `value` rows plus a readable view per namespace).
- **sqlswift's pattern:** checked-in `config/*.sql` → a database → generated code (ConfigGen).

### Where it lives

- **Defaults** are checked in as `config/ui.sql` (or a Go table beside `pkg/hostipc`). They are applied with `INSERT OR IGNORE` each time the daemon opens godeep.db, so a value someone edited survives and new defaults arrive with a new godeep.
- **Namespaces and views**, in a new append-only migration in `pkg/settings/settings.go` (as migrations 2 and 3 added views):

| Namespace (key → JSON value) | View | Replaces |
|---|---|---|
| `ui.pages` (page id → `{title, icon:{mac,win,linux}, shortcut, order, section}`) | `ui_pages` | `Page` enum, `MainWindow.xaml` nav, `Main.qml` pages |
| `ui.tray` (order → `{label, page \| action}`) | `ui_tray` | `trayMenu`, `showContextMenu`, `menuNeedsUpdate` |
| `ui.methods` (method → `{params, result, stream: "unary" \| "response-then-data" \| "data-then-response"}`) | `ui_methods` | string literals; the stream ordering each client hard-codes |
| `ui.launcher` (key → value: `start_timeout_ms`, `poll_ms`, `bin_env`, `search` per OS, `log`, `host_dir`) | `ui_launcher` | the three launchers' constants |
| `ui.snippets` (`page/label` → text) | `ui_snippets` | SQL snippets, "Try" commands, focus presets, filter help |
| `ui.keys` (action → `{mac, win, linux}`) | `ui_keys` | shortcut tables in XAML, QML and `buildMainMenu` |
| `ui.strings` (`lang/key` → text) | `ui_strings` | `linux-app/src/i18n/*.json` |

### How the apps read it

- **After connecting:** one new hostipc method, `ui.config`, returns every `ui.*` namespace in one response. No app needs its own SQLite library for this, and the Go trays read the same rows to build their menus.
- **Before a daemon exists:** the launcher's bootstrap values. Each app has compiled-in defaults, overridden by a read-only open of godeep.db when it exists:
  - Windows: Microsoft.Data.Sqlite
  - Qt: QtSql's SQLite driver
  - Swift: the system `libsqlite3`, as sqlswift does
  - The file is `<UserData>/godeep/godeep.db`. `fs/hostdir.UserData()` gives `%LOCALAPPDATA%\GoDeep\User Data` on Windows, `~/Library/Application Support/GoDeep/User Data` on macOS and `~/.config/GoDeep/User Data` on Linux.

### Drift checks this enables

A `godev uiconfig check` target, run in `make test`, would verify that:

- every `ui.pages` id is handled by each app (grep its page switch)
- `ui.methods` matches the `switch` in `kernel/hostipc.go`
- the generated DTOs match `protocol.go`

### Open questions

- **Versioning:** an older app meets newer rows (unknown pages, new methods). Proposal: each row carries `min_app` and an app ignores what it can't show.
- **Icons:** names differ per platform (SF Symbols, Segoe Fluent, freedesktop). Hence the per-platform `icon` object.
- **Caching:** should an app cache `ui.config` for an offline first paint? Probably not: the window has nothing to show until the daemon is up anyway.
- **Ownership:** may a user edit `ui.*` with `settings set`? If so, the defaults must never overwrite, which `INSERT OR IGNORE` gives.

### Built so far: `ui_targets` (2026-12-07)

The first table of §5 exists. Its shape is one column per target and one row per field:

```
sqlite> SELECT field, windows_amd64, linux_arm64, darwin_arm64 FROM ui_targets;
field             windows_amd64                 linux_arm64              darwin_arm64
daemon_dev_path   bin/windows-amd64/godeep.exe  bin/linux-arm64/godeep   bin/darwin-arm64/godeep
start_timeout_ms  15000                         15000                    15000
tray_menu         Open GoDeep=hub,Shell=shell,… (same)                   (same)
ui_app            GoDeepUI.exe                  godeep-ui                GoDeep.app
…                 (22 fields)
```

- **Storage:** namespace `ui.target`. The key is the field; the value is `{"windows_amd64": "…", …, "darwin_arm64": "…"}`. View `ui_targets` comes from `pkg/settings` migration 6.
- **Defaults and API:** `pkg/uitarget` holds the default rows, `Seed` (INSERT OR IGNORE: an edited field keeps its value) and `Column(target)`. Host tests pass with `-race -count=50`.
- **IPC:** `ui.target {target}` → `{target, fields}`. It seeds first, then returns that column. An empty target means the daemon's own.
- **macOS app, the only reader so far:**
  - It calls `ui.target` for its own column after connecting, and builds its menu bar items from `tray_menu`.
  - Its new **Native UI Targets** page (Data section, `--page targets`) shows the whole table. Double-clicking a row edits it.
  - Verified against a real daemon (`mac-app/bin/test`: 98 passed) and on the real godeep.db (user_version 6, 22 rows).
- **Not done:**
  - Windows and Omarchy don't read it yet: no .NET or Qt toolchain on this Mac, so nothing was built or run for them.
  - The launchers still use their compiled-in constants. The fields describe the intended contract, a 15 s timeout and 150 ms poll on every target, which Windows and Linux don't match yet (§2).
  - The Go trays still have their own menus.

### Built so far: adding sites to block or allow (2026-12-07)

The same easy path in every app, served by Go:

- **`focus.action` takes a pasted list.** Sites can be separated by commas, spaces, semicolons or newlines, and URLs work (`focus.SplitSites`, then `focus.Canonical`).
  - A bad site no longer fails the rest. The result names the sites it changed and the ones it refused, with the reason (`changed`, `rejected`).
  - `https://www.cnn.com/us` stores `www.cnn.com`; `cnn.com` covers all of cnn.com.
- **`focus_presets` row in `ui_targets`:** cnn.com, foxnews.com, x.com, reddit.com, youtube.com, news.ycombinator.com, instagram.com, facebook.com and tiktok.com. Each app shows them as "+ site" quick-block buttons, hiding ones already blocked.
  - Edit the row to change the list everywhere.
  - Windows' five hard-coded XAML buttons are gone.
- **Tray item "Block or Allow a Site…":**
  - **Windows:** the Go tray item opens the Focus page with the box focused.
  - **Linux:** a new `trayMenu` entry opens the new Focus page.
  - **macOS:** a menu bar item (⌘B) opens a small dialog. It is prefilled from the clipboard when that holds a URL, and blocks or allows without opening the window.
  - `ui_targets.tray_menu` gained the item. `uitarget.Seed` now upgrades a row that still holds a superseded default, and never one someone edited.
- **Focus page in each app:** Return blocks (Shift+Return allows on Windows and Omarchy). The box clears only on success, and the result line says what was blocked or refused.
  - **Omarchy:** `godeep-ui` had no Focus page; it now has one (`FocusPage.qml`, Ctrl+5).

**Tested:**

- **Go:** `go test -race -count=50` passes for `apps/focus` (`TestSplitSites`) and `pkg/uitarget`, including the superseded-default upgrade. `go vet` passes for darwin, linux and windows.
- **macOS:** `mac-app/bin/test` (107 passed) runs against a real daemon. It blocks a pasted list of throwaway `.example` sites plus `localhost`, checks `changed` and `rejected`, then unblocks them.
- **On this Mac:** your real godeep.db upgraded `tray_menu` and gained `focus_presets`. The Focus page renders the quick-block buttons.

**Not tested:**

- **Windows:** the WPF changes have not been built: no .NET SDK on this Mac. Needs `godev winapp` on Windows.
- **Omarchy:** the Qt changes have not been built: no Qt here. Needs a `qmake6 && make` build and `tests/godeep_ui_tests` (new: `focusBlocksAPastedList`, `focusIsAPage`) on Omarchy.

## 6. Options, ranked by payoff and cost

| # | Change | Removes | Cost and risk | Verify |
|---|---|---|---|---|
| 1 | `godev ipcgen`: `Contracts.g.cs` and `DTOs.g.swift` (Qt: a header of key constants) from `protocol.go` | ~800 hand-written lines; DTO drift | Low; build-time only | the generated files compile; the apps' real-daemon tests pass |
| 2 | Shared wire vectors in `pkg/hostipc/testdata/` (frames, responses, stream orderings), read by the Go, C#, Qt and Swift tests | protocol drift between the clients | Low | every client's test reads the same files |
| 3 | `ui.*` namespaces + `ui.config`, page and tray rows (§5) | ~340 lines; the tray/page mismatch | Medium: a migration, a new method, three loaders | `uiconfig check`; open each tray item on each OS |
| 4 | Opt-in server helpers: `tty.open plain`, `tty.complete common/line`, `dmesg.subscribe rows`, table parsing in Go | ~360 lines, and three behaviours made consistent | Medium; new params only, no protocol break | Go host tests (`-race -count=50`); each app against a real daemon |
| 5 | One launcher contract in `ui.launcher`; align the three launchers | the inconsistent timeouts and logs | Low | start each app with no daemon running, on each OS |
| 6 | Go cleanup: `Run` into `daemon_unix.go`; fix the stale comment | ~25 lines | Trivial | `go vet` for darwin, linux and windows |
