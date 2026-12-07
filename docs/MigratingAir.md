# Migrating from `air` to `godev` `hotLoop`

`godeep` replaced `air` (`cosmtrek/air`) and `.air*.toml` config files with a built-in pure-Go hot-reload loop (`hotLoop`) in [`cmd/godev/hot.go`](../cmd/godev/hot.go).

---

## How `hotLoop` Works

`hotLoop` polls source directories every `500 ms` (`snapshot`), hashing matching file paths, sizes, and modification times. When a change settles (`300 ms` debounce), it:
1. Runs the target's `build` function (e.g., `godev hosted`, `godev parallels`, or `dotnet build`).
2. Gracefully interrupts the running child process (`500 ms` grace, then `Kill`).
3. Starts the new binary with inherited stdio.

---

## Pros of Using `hotLoop` Instead of `air`

| Advantage | Why it matters for `godeep` |
|---|---|
| **Zero external dependencies** | `air` is not in `go.mod`; `hotLoop` uses only the Go standard library (`io/fs`, `os/exec`, `path/filepath`). |
| **Cross-platform & Windows-ready** | Works identically on Windows 11, macOS, and Linux without `.air*.toml` shell-script differences (`cmd` vs `sh`). |
| **Understands `godev` targets natively** | Can call `r.With().Do("parallels")` or `r.With().Do("winapp")` directly, including starting `clipd` or `godeep` subcommands. |
| **Multi-language friendly (`Go` + `C#`)** | Can watch `windows-app/src` (`.cs`, `.xaml`, `.csproj`) and restart only `GoDeepUI.exe` while `godeep.exe --tray` stays alive in the system tray. |
| **No `fsnotify` / `inotify` watcher limits** | Polling avoids OS file-watcher handle exhaustion and Windows directory-locking issues during `dotnet` / `go` builds. |

---

## Cons & Trade-offs of `hotLoop`

| Trade-off | Impact |
|---|---|
| **Polling latency (~500–800 ms)** | Slightly slower to detect saves than kernel-level `fsnotify` / `ReadDirectoryChangesW` events, though negligible compared to compile time. |
| **CPU/disk stat overhead on large trees** | Walking directories every `500 ms` requires maintaining an explicit `skip` list (`bin`, `.git`, `windows-app`, `goos-godeep-goarch-arm64`) so build artifacts aren't scanned. |
| **Process-restart only (no in-process state)** | Like `air`, `hotLoop` kills and restarts the child process; for `GoDeepUI.exe`, `dotnet watch` still has an edge if you want XAML Hot Reload without restarting the window. |
| **Host-only (`!godeep`)** | Uses `os/exec`, so it runs on the dev station (Windows/macOS/Linux) rather than inside bare-metal `GOOS=godeep`. |
