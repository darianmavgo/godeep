# TargetWindows — Windows 11 dev station

Windows 11 is a dev station for a Mac running godeep bare metal. From the PC you watch the Mac's screen, read `dmesg` and goroutine stacks, and run commands over QUIC. The same tools also build as ordinary Windows programs (`godeep-hosted`, Gomium).

The boot slots and the cable protocol are [`docs/mac/DevStation.md`](../mac/DevStation.md). The 2026-12-03 USB-C session log is [`USBNetworking.md`](USBNetworking.md).

[![Windows 11 Debug App](https://img.shields.io/badge/Windows_11_Debug_App-Download_Page-7aa2f7?style=for-the-badge&logo=windows11&logoColor=white)](https://darianmavgo.github.io/godeep/)
[![Latest Debug Binaries](https://img.shields.io/badge/Releases-debug--latest-9ece6a?style=for-the-badge&logo=github&logoColor=white)](https://github.com/darianmavgo/godeep/releases/tag/debug-latest)

---

## Debug apps (install in 10 seconds)

`logrecv.exe` receives live screen video (MJPEG), kernel logs, and goroutine stack dumps from a bare-metal Mac. `godeep-hosted.exe` is the same program as on Linux and macOS. GoOutside, the QUIC peer client, is `godeep-hosted gooutside`. Neither needs a Go toolchain or WSL.

### Option 1 — one-line PowerShell install

Open **PowerShell** on Windows 11 and paste:

```powershell
irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-windows-debug.ps1 | iex
```

The script:

1. Detects **x64** or **ARM64** and downloads `logrecv.exe` and `godeep-hosted.exe` into `%LOCALAPPDATA%\godeep\bin`, then adds that directory to the user `PATH`.
2. Creates a **GoDeep Debug Dashboard** shortcut on the Desktop.
3. Prints this PC's LAN IP, ready to pass to the Mac as `godeep.debughost=<WINDOWS_IP>:5642`.

GoOutside is that hosted program, not a second install: `godeep-hosted gooutside HOST:5640 exec "lsdev"`.

### Option 2 — direct `.exe` downloads

| App | What it does | Windows 11 (x64 / Intel & AMD) | Windows 11 (ARM64 / Snapdragon) |
|---|---|---|---|
| **`logrecv.exe`** | Live web dashboard (`http://localhost:5643`) and log/screenshot receiver (`:5642`) | [Download `logrecv-windows-amd64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/logrecv-windows-amd64.exe) | [Download `logrecv-windows-arm64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/logrecv-windows-arm64.exe) |
| **`godeep-hosted.exe`** | The hosted kernel. GoOutside is `godeep-hosted gooutside` (QUIC shell, logs, and screenshots on `:5640`) | [Download `godeep-hosted-windows-amd64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/godeep-hosted-windows-amd64.exe) | [Download `godeep-hosted-windows-arm64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/godeep-hosted-windows-arm64.exe) |

The download page is [`docs/index.html`](https://darianmavgo.github.io/godeep/) (published at `darianmavgo.github.io/godeep`). It also links the macOS and Linux builds of the same programs. Every asset is on the [`debug-latest` release](https://github.com/darianmavgo/godeep/releases/tag/debug-latest). `make debug-dist` builds them locally. `.github/workflows/release-debug-apps.yml` publishes `logrecv` and `godeep-hosted` for Windows, macOS, and Linux when those programs change on `main`. `gooutside-release.yml` publishes `godeep-hosted` on a `gooutside-v*` tag.

### Quick start

1. Double-click **GoDeep Debug Dashboard** on the Desktop (or run `logrecv` in PowerShell) and allow Windows Defender Firewall on **Private networks**.
2. Open [http://localhost:5643](http://localhost:5643).
3. Boot godeep on the Mac with `godeep.debughost=<WINDOWS_IP>:5642`. Add `godeep.ssdwrites` to also keep logs on the internal `GODEEPDATA:` volume. Live logs, screenshots, and goroutine dumps show up on their own.

---

## PowerShell scripts

| Script | Purpose |
|---|---|
| `tools/install-windows-debug.ps1` | Installs `logrecv.exe` and `godeep-hosted.exe`, the user `PATH` entry, and the Desktop shortcut |
| `tools/hot-windows.ps1` | Rebuilds and restarts the hosted kernel when a `.go` or `.s` file changes (`godev hot-hosted`) |
| `tools/usb-connect-windows.ps1` | Checks the Mac's CDC-NCM gadget (`VID_1209` `PID_0002`), waits for a `169.254` address, and probes GoOutside at `169.254.15.15:5640`. `-Shell` opens `godeep-hosted.exe` |
| `tools/lan-ssh-windows.ps1` | The Windows side of `tools/lan-ssh.sh`: makes an SSH key and a `Host godeep` entry so this PC can reach godeep in the Parallels VM through the Mac |

---

## USB-C to the Mac

godeep on the Mac can present itself as a USB Ethernet adapter (CDC-NCM, which Windows 11 binds with the inbox `UsbNcm.sys` driver). The PC then reaches the gooutside service at `169.254.15.15:5640`. There is no DHCP on the cable: the Mac uses `169.254.15.15`, and Windows picks its own `169.254` address.

```
Windows 11 dev station                 USB-C                      MacBook Pro (M1 Pro)
godeep-hosted.exe  (godeep$)           CDC-NCM                    godeep (latest or stable)
  host: = the build directory          169.254.x.y ⇄ .15.15         gooutside :5640
  target sh / logs / shot / push       QUIC                         dwc3 gadget
godeep-hosted gooutside (one shot, no shell)
```

From a hosted shell in the repo directory:

```
godeep$ target sh uptime
godeep$ target logs
godeep$ target push -reboot
```

`make everywhere64` produces `bin/windows-amd64/godeep-hosted.exe` and `bin/windows-arm64/godeep-hosted.exe`. Building the Mac kernel on Windows needs the godeep toolchain built there (`goos-godeep-goarch-arm64`). Until that exists on the PC, build the image on the Mac (Omarchy) and push it from the dev station.

What has been run:

| Piece | State |
|---|---|
| `logrecv` and `godeep-hosted` `.exe` builds | Published for `windows/amd64` and `windows/arm64` by `make debug-dist` and the release workflow. GoOutside is `godeep-hosted gooutside` |
| Hosted godeep (`godeep-hosted.exe`) | Builds for both Windows architectures. It has run on Windows under the host IPC checks below |
| USB-C CDC-NCM from this Mac to a Windows 11 PC | Tried on 2026-12-03. The adapter enumerated, then the link stayed down and no packet moved. Write-up: [`USBNetworking.md`](USBNetworking.md) |
| Host IPC (`pkg/hostipc`) over the named pipe | The Windows `GoDeep.Checks` suite built and ran on a Windows 11 PC: 80 passed, including `tty.open` |
| GoOutside and GoShare on the LAN | 2026-12-09: a natively booted Mac answered this Windows 11 dev station over QUIC on the LAN |
| Boot slots, `target push`, `host:` | The slot mechanics and the hosted-Linux run are in [`DevStation.md`](../mac/DevStation.md) |

---

## Native GoDeep on Windows 11 (System Tray Daemon + C# Native UI)

On Windows 11, GoDeep splits cleanly into **two binaries** communicating over a per-user Named Pipe (`\\.\pipe\godeep-<UserSID>`):

1. **`godeep.exe` (Go, `cmd/godeep` + `board/hosted`)**: Runs headless in the background (`godeep.exe --tray`), tucks itself into the Windows System Tray (`board/hosted/tray_windows.go` with `assets/logo/godeep.ico`), mounts `%LOCALAPPDATA%\GoDeep\User Data` as `GODEEPDATA:` and `C:\` read-only as `win:`, and serves multiplexed host IPC (`pkg/hostipc`, `kernel/hostipc.go`; protobuf for requests, responses, resize and event streams, raw bytes for tty, exec and dmesg).
2. **`GoDeepUI.exe` (C# / .NET 9 WPF, `windows-app/`)**: Native Windows 11 dark desktop client replacing the bare-metal `desktop` compositor on Windows. Auto-launches `godeep.exe --tray` if not already running, discovers every compiled-in GoDeep capability (`catalog.get`), and provides native views for the Capability Hub, multi-tab `sh` Shell, Processes & Goroutines, VFS Files & Editor, GoTable SQLite, Focus & Settings, and live `dmesg`.

### Build & Install for Windows Search

```powershell
# Build both bin/windows-<arch>/godeep.exe and bin/windows-<arch>/GoDeepUI.exe:
go run ./cmd/godeep godev win11
# (or: go generate ./cmd/godeep)

# Install to %LOCALAPPDATA%\Programs\GoDeep and add "GoDeep" to Windows Start Menu / Search:
go run ./cmd/godeep godev win11-install

# Hot-reload both godeep.exe --tray (Go) and GoDeepUI.exe (C# Debug build):
go run ./cmd/godeep godev win11-hot
```

Closing `GoDeepUI.exe` leaves `godeep.exe` running in the System Tray; left-clicking the tray icon (or launching **GoDeep** again from Windows Search) reopens or focuses the native UI, and right-clicking the tray icon → **Quit GoDeep** performs a clean kernel shutdown.

Gomium's host command (`cmd/gomium`) also builds for `windows/amd64` and `windows/arm64` with `CGO_ENABLED=0`.
