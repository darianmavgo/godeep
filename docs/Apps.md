# GoDeep Apps

Every GoDeep app is a pure-Go (`CGO_ENABLED=0`) program with the same name and behavior across **Windows 11**, **macOS**, **Linux**, **Parallels**, and **bare-metal Apple Silicon**. All persistent state lives in one SQLite database (`godeep.db`).

## Quick Start (Desktop)

Run the hosted GoDeep desktop or launch any app directly from the repo root:

```sh
# Hosted GoDeep desktop (shell + Gio windows)
go run ./cmd/godeep

# Standalone Gomium web browser
go run ./cmd/gomium

# Standalone Sqliter database browser
go run ./cmd/sqliter

# Native Windows 11 desktop host (GoDeepUI.exe + godeep --tray)
go run ./cmd/godeep godev win11-run
```

Inside the hosted GoDeep shell (`godeep$`), launch any app by name (`edit`, `pdfview`, `calc`, `clock`, `taskmgr`, `cliphist`, `gomium`, `sqliter`, `focus`, `doc`, `cron`, etc.).

---

## Desktop & Productivity Apps

| App | Package | What it does |
|---|---|---|
| **Gomium** | [`apps/gomium`](../apps/gomium) / [`cmd/gomium`](../cmd/gomium) | Pure-Go Chromium-parity web browser with multi-tier JS engine (`pkg/web/v8`), Blink-parity CSS/layout/paint, WebAuthn passkeys, WebRTC, and Chromium 162 DevTools Protocol (being extracted to [`darianmavgo/gomium`](https://github.com/darianmavgo/gomium)) |
| **Edit** | [`apps/edit`](../apps/edit) | Daily-driver Gio code & text editor with tabs, undo/redo, project-wide Search in Files (`Cmd+Shift+F`), Git branch indicator, Go syntax diagnostics (`Cmd+Shift+B`), Go code intelligence, and `gofmt` |
| **Sqliter** | [`apps/sqliter`](../apps/sqliter) / [`cmd/sqliter`](../cmd/sqliter) | SQLite table browser with Banquet URLs, filtering, sorting, and live editing |
| **PDF Viewer** | [`apps/pdfview`](../apps/pdfview) | Pure-Go PDF viewer (CLI + Gio window) |
| **Task Manager** | [`apps/taskmgr`](../apps/taskmgr) | Live process, goroutine, and memory monitor (CLI + Gio window) |
| **Calculator** | [`apps/calc`](../apps/calc) | Scientific/expression calculator (CLI + Gio window) |
| **Clock & Calendar** | [`apps/clock`](../apps/clock) | World clocks, timers, alarms, and calendar (CLI + Gio window) |
| **Clipboard & Emoji** | [`apps/cliphist`](../apps/cliphist) | Persistent clipboard history (`godeep.db`) and built-in emoji picker |
| **Doc** | [`apps/doc`](../apps/doc) | Table-backed Markdown & structured document editor |
| **Focus** | [`apps/focus`](../apps/focus) | Distraction/site blocker with timed schedules |

## System, Shell & Developer Tools

| App | Package | What it does |
|---|---|---|
| **Shell (`sh`)** | [`apps/sh`](../apps/sh) | POSIX/Bash shell (`mvdan.cc/sh/v3`) with built-in `git`, `ssh`, `curl`, `nc`, `ping`, `play`, `view`, `settings`, `secrets`, `slot`, and VFS navigation |
| **Coreutils** | [`apps/coreutils`](../apps/coreutils) | Pure-Go UNIX utilities: `ls`, `cp`, `mv`, `rm`, `cat`, `grep`, `sort`, `head`, `tail`, `wc`, `sed`, `awk`, `cut`, `tr`, `diff`, `touch`, `du`, `find`, `zip`, `tar` |
| **Less** | [`apps/less`](../apps/less) | Terminal pager with search and navigation |
| **Cron** | [`apps/cron`](../apps/cron) | Built-in recurring job scheduler backed by `godeep.db` |
| **Go Toolchain (`gocmd`)** | [`apps/gocmd`](../apps/gocmd) | In-process `go build`, `go test`, and `go run` (via WebAssembly) inside GoDeep |
| **SSH / SFTP Server** | [`apps/sshd`](../apps/sshd) | Pure-Go SSH server (`x/crypto/ssh`) + SFTP v3 |
| **WebAssembly Runner** | [`apps/wasm`](../apps/wasm) | Sandboxed Wasm execution via `wazero` with CPU fuel limits |
| **Desktop Mode & Keybinds** | [`apps/deskmode`](../apps/deskmode), [`apps/keybind`](../apps/keybind) | Switchable desktop modes (`macos`, `omarchy`) and customizable shortcuts |

---

## Native OS Shells

When running hosted on a desktop or mobile OS, `godeep --tray` runs headless as the engine and drives thin, stateless native UIs over [`hostui`](https://github.com/darianmavgo/hostui) (`hostipc` + contextual-escaping templates):

- **Windows 11** (`windows-app/` — C# / WPF `GoDeepUI.exe`): [`docs/windows/TargetWindows.md`](windows/TargetWindows.md)
- **macOS** (`mac-app/` — Swift / AppKit + SwiftUI `GoDeep.app`): [`docs/mac/TargetMacUI.md`](mac/TargetMacUI.md)
- **Linux / Omarchy** (`linux-app/` — C++ / Qt Quick `godeep-ui`): [`docs/linux/TargetOmarchy.md`](linux/TargetOmarchy.md)
- **iOS / iPadOS** (`ios-app/` — SwiftUI + `GoDeepCore.xcframework`): [`docs/ios/TargetiOS.md`](ios/TargetiOS.md)
