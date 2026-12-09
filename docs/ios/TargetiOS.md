# TargetiOS — godeep hosted on iPhone & iPad

On iOS and iPadOS, apps cannot spawn child processes (`posix_spawn` / `godeep --tray` is forbidden by the sandbox). Instead, **GoDeep.app** (`ios-app/`, Swift 6 + SwiftUI, iOS 17+) links the godeep kernel in-process as a static XCFramework (`GoDeepCore.xcframework`, compiled with `-buildmode=c-archive`) and talks `pkg/hostipc` to it over an in-process `AF_UNIX` `socketpair` (protobuf for requests, responses, resize and telemetry; raw bytes for tty, exec and dmesg).

```
GoDeep.app (ios-app/, SwiftUI + GoDeepKit)            GoDeepCore.xcframework (cmd/godeep-ios, Go c-archive)
  EmbeddedEngine.ensureStarted() ── GoDeepStart() ──▶  hosted.StartEmbedded(kernel.Boot)
  HostIPCClient.attach(fd)       ◀─ GoDeepConnect() ─  AF_UNIX socketpair ──▶ hostipc.Serve(ConnListener)
  (or HostIPCClient.connect(host:port) for remote)     GODEEPDATA: = Application Support/GoDeep/User Data
                                                       host:       = Documents (shared with Files app)
```

## Architecture

| Piece | Where | Notes |
|---|---|---|
| C ABI entrypoint | `cmd/godeep-ios/main.go` | `GoDeepStart`, `GoDeepConnect`, `GoDeepStop`, `GoDeepVersion`, `GoDeepFreeString` (`//go:build ios && cgo`) |
| Embedded kernel board | `board/hosted/embedded.go`, `embedded_unix.go` | `StartEmbedded`, `ConnListener` (`net.Listener`), `Dial()`, `ConnectFD()` (`AF_UNIX` socketpair + `SO_NOSIGPIPE`); `PowerOff` is a no-op so halting never calls `os.Exit` |
| `GODEEP_USER_DATA` override | `fs/hostdir/userdata.go` | Routes `GODEEPDATA:` to iOS `Application Support/GoDeep/User Data` |
| `GOOS=ios` board & focus guards | `board/hosted/daemon_ios.go`, `apps/focus/host_ios.go` | Excludes macOS-only `posix_spawn`, `LOCAL_PEERCRED`, `/etc/hosts`, `sudo`, and `pf` from `GOOS=ios` (which implies `darwin` in Go build tags) |
| Target config & SQLite views | `pkg/uitarget/uitarget.go`, `pkg/settings/settings.go` | `ios_arm64` column in `ui_targets`, `target_settings`, `focus_config` (migration 10) |
| Shared Swift client & DTOs | `mac-app/` (`GoDeepKit`) | `Package.swift` supports `.macOS(.v14)` and `.iOS(.v17)`; `HostIPCClient.attach(fd:)` and `HostIPCClient.connect(host:port:)` |
| iOS SwiftUI app | `ios-app/` | XcodeGen `project.yml`, `GoDeepiOS`: Overview, Shell, Processes, SQL, Files, Kernel Log, Settings |

## Sandbox Volumes

- **`GODEEPDATA:`** → `Application Support/GoDeep/User Data` (`godeep/godeep.db` lives here).
- **`host:`** → `Documents` (`UIFileSharingEnabled` and `LSSupportsOpeningDocumentsInPlace` are enabled in `ios-app/Resources/Info.plist`, so files inside `host:` appear in the iOS Files app).

## Build & Run (on macOS with Xcode)

Requirements on macOS:
- Xcode 16+ (with iOS 17+ SDK)
- Go 1.27.4+
- XcodeGen (`brew install xcodegen`)

```sh
make ios-xcframework   # builds bin/ios-arm64/GoDeepCore.xcframework (iphoneos + iphonesimulator arm64)
make ios               # builds GoDeepCore.xcframework, generates ios-app/GoDeep.xcodeproj, builds for iphonesimulator
IOS_SDK=iphoneos make ios   # build for a physical iPhone/iPad (configure signing team in Xcode)
make ios-test          # runs Go tests for board/hosted, pkg/hostipc, pkg/uitarget, pkg/settings, apps/focus
```

To open in Xcode on macOS:

```sh
make ios-xcframework
(cd ios-app && xcodegen generate && open GoDeep.xcodeproj)
```

## Status (2026-12-08)

### Verified on Windows host
- `go run ./cmd/godeep nofakes` passes (`nofakes: no fake hardware`).
- `go test ./board/hosted -run TestEmbeddedKernelIPC` passes against the real `kernel.Boot` via `StartEmbedded` + `Dial()` (`daemon.ping`, `catalog.get`, `proc.list`, `ui.target` for `ios_arm64`, `exec.run`).
- `go test` passes for `pkg/hostipc`, `pkg/settings` (including migration 10 compatibility checks), `pkg/uitarget` (`ios_arm64` column and `ui_targets` view), `apps/focus`, and `cmd/godev`.
- `GOOS=ios GOARCH=arm64 CGO_ENABLED=1 go list` resolves `board/hosted`, `fs/hostdir`, `apps/focus`, `pkg/uitarget`, `pkg/settings`, `cmd/godeep`, and `cmd/godeep-ios` with the expected iOS files (`daemon_ios.go`, `embedded.go`, `embedded_unix.go`, `host_ios.go`, `elevate_other.go`).
- `go vet` passes for host, `GOOS=darwin`, and `GOOS=linux` on `board/hosted` and `apps/focus`.

### Not yet built or tested (needs macOS + Xcode + iPhone/iPad)
- **Not compiled or run yet:** `bin/ios-arm64/GoDeepCore.xcframework` (`make ios-xcframework`), `GoDeepKit` under the iOS SDK, and the SwiftUI app (`ios-app/`). Needs macOS with Xcode and `xcodegen`.
- **Not tested on real hardware:** running `GoDeep.app` on an iPhone or iPad (arm64), `GoDeepStart` / `GoDeepConnect` (`AF_UNIX` socketpair) inside the iOS sandbox, `Documents` (`host:`) sharing in the Files app, or remote TCP `hostipc` attach over LAN.
