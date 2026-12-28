<p align="center">
  <img src="assets/logo/icon-512.png" alt="godeep logo" width="160" height="160">
</p>

# godeep

A kernel, desktop, and pure-Go app suite (`CGO_ENABLED=0`) where **Go's concurrency model is the process model**.

Runs right away on **Windows 11, macOS, and Linux** as a hosted desktop or standalone apps — and boots **bare metal** on Apple Silicon (`board/applem1`) and Parallels (`board/virt`).

## Try it in 30 seconds (Windows, macOS, Linux)

```sh
# Hosted GoDeep desktop & shell (type 'help' or launch any app by name)
go run ./cmd/godeep

# Standalone Gomium pure-Go web browser
go run ./cmd/gomium

# Standalone Sqliter database browser
go run ./cmd/sqliter

# Windows 11 native WPF shell (GoDeepUI.exe + godeep --tray)
go run ./cmd/godeep godev win11-run
```

Browse every app (code editor, PDF viewer, task manager, calculator, clock/calendar, clipboard & emoji, coreutils, cron, browser, SQLite): **[`docs/Apps.md`](docs/Apps.md)**.

## Ecosystem repositories

`godeep` is modularized into standalone Go repositories so its major subsystems can be understood, tested, and imported independently:

| Repository | What it provides |
|---|---|
| **[`darianmavgo/godeep`](https://github.com/darianmavgo/godeep)** | OS kernel, VFS, SQLite `godeep.db`, desktop apps, Apple Silicon & Parallels drivers, native OS shells |
| **[`darianmavgo/puremedia`](https://github.com/darianmavgo/puremedia)** | Pure-Go (`CGO_ENABLED=0`) video, audio, image, and font codecs (H.264, H.265, VP8/VP9, AV1, ProRes, AAC, FLAC, MP4, WebM, JXL, WebP, YUV, WOFF2) |
| **[`darianmavgo/gomium`](https://github.com/darianmavgo/gomium)** | Pure-Go (`CGO_ENABLED=0`) web engine: multi-tier V8 JS/Wasm VM, HTML5, DOM, CSS, Blink layout/paint/raster, TLS, WebRTC, WebSocket, IndexedDB, plus standalone `cmd/v8` and `cmd/gomium-render` CLIs |
| **[`darianmavgo/hostui`](https://github.com/darianmavgo/hostui)** | Stateless cross-platform native UI framework (`hostipc` Protobuf IPC, contextual-escaping XAML/SwiftUI/QML templates, `uitree` diffs) |
| **[`darianmavgo/goos-godeep-goarch-arm64`](https://github.com/darianmavgo/goos-godeep-goarch-arm64)** | Custom Go 1.27.4 bare-metal ARM64 compiler/runtime fork (attached as a git submodule, only needed for bare-metal builds) |

What each directory is for: [Project layout](#9-project-layout). Where godeep runs and how to set up each machine: [Target platforms](#target-platforms).

## Design goals

**Pure Go.** Get speed, responsiveness and stability by:

- **Removing redundant layers** of software built up from convention, familiarity and decades of hardware compatibility.
- **Writing the thinnest layer of Go** that reaches all the capability of Apple Silicon (the M1 Pro MacBook Pro this project started on).
- **Removing redundant security layers**, including multi-user support and the multi-user security layers that come with it.

## Questions godeep explores

What is Go worth as an OS kernel?

- Can goroutines replace POSIX processes and threads?
- How many layers of safety can Go's memory safety replace?
- How many can defer to the safety Apple's firmware already bakes into nearly every device in this MacBook Pro?
- How much performance comes back just from getting compatibility, security, VM and protocol layers out of Apple Silicon's way?
- Can Go's garbage collection extend beyond RAM: to the built-in SSD, the NPU's caches, a cache on the NIC?
- Can garbage collection clean up files used only by an app that was just uninstalled, or by a goroutine that just died?
- What else in the Go toolchain can become the OS/kernel toolchain? Can `go install` replace the App Store?

## How far pure Go has gone: GoDeep, GoWide, GoFar

godeep measures itself on three axes:

- **GoDeep:** how far down the stack pure Go reaches.
- **GoWide:** how many file types it can parse and render.
- **GoFar:** how many secure protocols it uses to reach other machines.

Status as of **2026-12-17**. Marks follow [`docs/mac/NativeMac.md`](docs/mac/NativeMac.md):

- **✅ Mac:** seen working on a native boot of the M1 Pro.
- **✅ PD:** seen working on Parallels.
- **✅ host:** works in hosted godeep.
- **◐:** built, but not yet seen working on real hardware.
- **✗ not Go:** this layer is not written in Go.

Dated evidence for each row is in [`docs/Progress.md`](docs/Progress.md).

### GoDeep: down the stack, with Apple Silicon as the hardware layer

Apple Silicon is the primary hardware godeep drives. Parallels (`board/virt`) is the everyday test machine. This list goes from the power button up:

| Layer | What runs there | Go? | Status |
|---|---|---|---|
| Boot ROM, iBoot, SEP | Apple's own firmware | ✗ not Go | — |
| Stage-2 loader | m1n1 on the Mac (`tools/m1n1boot` packs it). On Parallels, UEFI loads `tools/efiboot` (about 500 lines of C) | ✗ not Go | ✅ Mac, ✅ PD |
| Kernel entry | `rt0_godeep_arm64.s` and `arch/arm64` (Go assembler). EL2 to EL1, relocation, a 4-level MMU, page 0 unmapped (`kernel/pgtable`) | Go + Go asm | ✅ Mac 11-25 |
| Go runtime as kernel | `GOOS=godeep` fork (`goos-godeep-goarch-arm64`, about 140k lines of runtime). SMP, a 10 ms timeslice, and CPU faults that become panics and kill only their Proc | Go | ✅ Mac (10/10 cores) |
| Interrupts | AIC2 on the Mac (IRQ and FIQ exceptions on all 10 cores, WFI idle); GICv3 on Parallels | Go | ✅ Mac 12-15 |
| SoC plumbing | RTKit/ASC mailboxes, DART and SART IOMMUs, PMGR power domains, SPMI, I2C, GPIO, SPI, watchdog | Go | ✅ Mac |
| Storage | ANS2 NVMe (the Apple SSD), GPT, FAT16/32 read/write, ext4, and SQLite on the raw volume | Go | ✅ Mac |
| Display | DCP/IOMFB at 3456×2234 and 120 Hz, swapping desktop frames, paced by vsync, with a hardware pointer. Brightness keys work (user's report). The HDMI port drives a monitor at 60 Hz ✅ (nobody has looked at its picture yet); a desktop of its own on it ◐ | Go | ✅ Mac |
| Input | Internal keyboard (SPI-HID) ✅; trackpad ◐; Bluetooth HID mouse ✅ | Go | ✅ Mac |
| Radios | PCIe, Broadcom Wi-Fi (`brcmfmac`, WPA2 join, DHCP), Bluetooth BCM4387 | Go | ✅ Mac |
| Power and sensors | SMC (battery, charger, lid, temperatures, RTC), USB-C port controller, keyboard backlight | Go | ✅ Mac; power-off ◐ |
| Accelerators | AGX GPU: compute ✅, 3D rendering not started. FaceTime camera ✅. Media engines ✅: H.264, H.265 and VP9 decoding, H.264, ProRes and JPEG encoding, color conversion. ANE ◐ | Go | ✅ Mac; 3D and ANE open |
| Audio, USB, Thunderbolt | Speakers, microphones and headphone codec ✅; a USB headset and the USB-C network link to a PC ✅; other USB devices and ACIO/USB4 ◐ | Go | ✅ Mac; Thunderbolt ◐ |
| Kernel services | Procs, capabilities, IPC, VFS, window manager, fonts, klog, `godeep.db` settings | Go | ✅ Mac |
| Userland | Shell (`mvdan/sh`), coreutils, `sshd` and SFTP, the `edit` editor, Gomium, `git` (go-git), and `go build` running inside the kernel ✅ | Go | ✅ Mac |

Go's reach now ends at the loader. Every instruction godeep's kernel runs after m1n1 or efiboot hands over is Go or Go assembly: about 35k lines of drivers, 20k of kernel and 5k of `board/applem1`, plus the runtime fork. The remaining non-Go code is what Apple ships (ROM, iBoot, and the firmware running *inside* coprocessors such as DCP, SMC, ANS, AGX and the Wi-Fi and Bluetooth chips) and the two small loaders. Next on this axis:

- 3D rendering on the GPU
- the desktop extended onto an HDMI monitor, and sound through it
- keyboards, sticks and Ethernet on USB-C
- a Go replacement for efiboot and the m1n1 hand-off

### GoWide: file types and MIME types, parsed and rendered in Go

| Family | Formats | What godeep does with them |
|---|---|---|
| Images | PNG, JPEG, GIF (animated), BMP, TIFF, WebP | Decodes and draws them in Gomium, the `view` builtin and wallpapers. Encodes WebP to store pictures in `godeep.db` |
| Video (out) | MJPEG | Streams the desktop to a dev station (GoOutside, `debugd`) |
| Video | H.264, H.265 and VP9 in MP4 and MOV; ProRes | Plays them in a desktop window with the Mac's own decoder: H.264 at 1080p60 seen on the Mac. ProRes has a decoder and isn't in the player yet. Encodes H.264 |
| Audio | WAV, MP3, AAC-LC | Plays them through the Mac's speakers; shows a waveform in `view`. Encodes AAC-LC (host-tested) |
| Fonts | TrueType/OpenType (`sfnt`), JetBrains Mono Nerd Font, Go fonts, color emoji | Anti-aliased text with a glyph cache, used by the terminal, bar and apps |
| Web | HTML, CSS (Flex/Grid, `var()`, `:has()`, Shadow DOM, animations, Typed OM), multi-tier JS engine (`pkg/web/v8` + Ignition/Maglev/Turboshaft + Wasm), SVG, WebRTC, WebAuthn, Chromium 162 DevTools Protocol | Renders modern pages in Gomium (`darianmavgo/gomium`) |
| Documents | Markdown (including tables), plain text, PDF (`apps/pdfview`) | Renders Markdown, text, and PDF pages in pure Go |
| Data and config | SQLite (shown as grids), JSON, YAML, TOML, XML, INI, CSV, `.gss` style sheets | Parses them and imports them into `godeep.db` (`ImportDocument`) |
| Archives | zip, tar, gzip | Reads the embedded GOROOT, GoOutside pushes and disk images |
| System | Flattened device tree (DTB), Apple device tree (ADT), ELF, GPT (including APFS partition types), FAT, ext4, 9P, protobuf, Git objects and packfiles | Boots, mounts, builds and syncs |

MIME types handled by name include:

- `text/html`, `text/css`, `text/plain`, `text/javascript`, `text/event-stream` (streamed AI replies)
- `application/json`, `application/ld+json`, `application/javascript`, `application/x-www-form-urlencoded`, `application/octet-stream`, `application/x-git-upload-pack-advertisement`
- `image/png`, `image/jpeg`, `image/gif`, `image/webp`

Not drawn yet: MathML, HEIC, and Office files.

### GoFar: secure protocols to the world outside, from IPC outward

| Distance | Protocol | Implementation | Status |
|---|---|---|---|
| Inside one process | Typed channels, pipes, `ipc.Port[Req, Resp]` request/reply services | `kernel/ipc` | ✅ Mac |
| To native UIs on the same machine | `hostipc`: framed, multiplexed streams with cancel and close, protobuf payloads, over a Unix socket, a Windows named pipe or a socketpair | `pkg/hostipc` (`hostipc.proto`) | ✅ host (macOS, Linux, Windows) |
| Link layer | Wi-Fi WPA2-PSK. The 4-way handshake runs in the Broadcom firmware's supplicant | `drivers/broadcom/brcmfmac` | ✅ Mac |
| | Bluetooth: HCI, L2CAP, SDP, ATT/GATT, LE Secure Connections pairing with its crypto in Go, bonds, HID over GATT and HIDP | `net/bluetooth` | ✅ Mac (encrypted HID mouse) |
| | USB CDC-NCM gadget, a direct cable to a dev station | `drivers/apple/dwc3` | ◐ |
| IP | TCP/UDP over IPv4 (gVisor netstack; IPv6 not enabled yet), DHCP, DNS, SNTP/NTP, ICMP ping | `net/netstack` | ✅ Mac |
| Remote shell | SSH server with ed25519 keys, plus SFTP | `apps/sshd` (`x/crypto/ssh`) | ✅ PD, ✅ host; on the Mac the TCP connection arrives, login not yet seen |
| Web | HTTPS over TLS 1.3 with root CAs built into the image (`x509roots/fallback`); HTTP/1.1 and HTTP/2; Server-Sent Events | Gomium, `pkg/ai` (Claude, Grok, Gemini) | ✅ host |
| Source control | Git smart HTTP over HTTPS, with a token kept in `godeep.db` | `apps/sh` + go-git | ✅ host (Omarchy) |
| Mesh VPN | Tailscale (WireGuard + control plane) on godeep's own netstack | `net/tailscale` (`tsnet`) | ◐ (reached the control plane on the Mac; login not finished) |
| Custom: QUIC | **GoOutside / GoShare**: peer discovery beacons; log, screenshot and goroutine-stack streaming; remote desktop with input sent back; file push. Transports, in order of preference: `usb-quic`, `tailscale-quic`, `lan-quic`, then HTTPS fallback | `pkg/gooutside` (`quic-go`) | ✅ Mac (answered a dev station on the LAN, 12-09) |
| Custom: dev | `logrecv` network debugger, `clipd` clipboard bridge, 9P host file share | `tools/logrecv`, `tools/clipd`, `drivers/virtio/p9` | ✅ PD, ✅ host |

Next on this axis:

- SSH login on the Mac
- a finished Tailscale login
- the USB-C QUIC link
- HTTP/3 in Gomium (quic-go is already in the image)
- encrypted, authenticated GoShare peers outside a single LAN

## Tools built along the way

| # | Tool | Status | Notes |
|---|---|---|---|
| 1 | **Gomium** | early, has some merit | Pure Go web browser (`apps/gomium`, `docs/os/gomium.md`) |
| 2 | **Network debugger service** | ready (macOS, Linux, Windows 11) | Streams live logs, screenshots, and goroutine stacks from `godeep` to a dev station (`tools/logrecv`, and GoOutside in the hosted `godeep`). Per-platform installs: [Target platforms](#target-platforms) |
| 3 | **Go 1.27 toolchain inside godeep** | ✅ Mac 12-16 | `go build` runs compile, asm and link in the kernel as child Procs; on the Mac it builds a linux/arm64 program in 4 s from an empty cache (`TestGoBuild`). Programs for godeep itself don't link there yet (`docs/tooling/GoToolchain.md`) |
| 4 | **Native Apple Silicon drivers** | ongoing | Most of the code in the repo; status layer by layer is [GoDeep](#godeep-down-the-stack-with-apple-silicon-as-the-hardware-layer) above. Apple publishes little, so this is mostly Asahi Linux drivers plus occasional XNU research (`docs/mac/NativeMac.md`) |
| 5 | **Parallels drivers** | working | Parallels is the primary VM host and expects its own set of devices. QEMU was dropped on 2026-11-28 after Parallels quickly gave better results (`docs/parallels/Parallels.md`) |
| 6 | **Filesystem** | working | FAT16/32 read/write, ext4 read (write: limited), RAM, 9P; SQLite databases on any writable volume (`pkg/sqlvfs`, `selftest SQLite`) |

## How it differs from a classic OS

In a normal OS, a process is an address space plus threads. The kernel switches between processes using hardware: page tables, interrupts and context switches. godeep throws that out:

| Classic OS | godeep |
|---|---|
| process | a group of goroutines sharing a PID and a `context.Context` |
| scheduler | the Go runtime scheduler |
| `kill` | cancel the process's context |
| IPC / pipes | Go channels |
| memory protection (MMU) | Go's memory safety |
| system call | an ordinary Go function call |

It runs in two ways:
- **Bare metal (`GOOS=godeep GOARCH=arm64`):** via our custom Go 1.27.4 fork (`goos-godeep-goarch-arm64`) with SMP and no OS underneath:
  - **arm64 on Parallels Desktop (`board/virt`, default)** — the Mac's cores minus two via PSCI, UEFI bootloader (`tools/efiboot`), Omarchy tiling desktop, and macOS clipboard bridge (`make parallels` / `make parallels-hot`).
  - **arm64 on a real Apple Silicon MacBook Pro (`board/applem1`)**, booted directly via m1n1 (`make native` / `make native deploy`).
- **Hosted (`!godeep`):** as a normal program on your Mac or Linux machine, for fast development and unit testing (`make hosted-run`, `make test`).

This README is a tutorial. Work through it top to bottom.

---

## Contents

1. [Set up your machine](#1-set-up-your-machine)
2. [First boot](#2-first-boot)
3. [Tour the shell](#3-tour-the-shell)
4. [See processes as goroutines with `ps`](#4-see-processes-as-goroutines-with-ps)
5. [Background jobs, ^C and kill](#5-background-jobs-c-and-kill)
6. [The catch: kill is cooperative](#6-the-catch-kill-is-cooperative)
7. [Write your own program](#7-write-your-own-program)
8. [How it works inside](#8-how-it-works-inside)
9. [Project layout](#9-project-layout)
10. [Troubleshooting](#10-troubleshooting)
11. [Roadmap](#11-roadmap)

---

## 1. Set up your machine

Install Go and `lld` (for building the Parallels UEFI bootloader `tools/efiboot`):

```sh
brew install go lld
```

Build the bare-metal `GOOS=godeep GOARCH=arm64` Go toolchain, whose source is in this repository under `goos-godeep-goarch-arm64/` (takes about a minute):

```sh
make toolchain-godeep
```

Check the setup by running the tests, and install the repo hooks plus the sqldiff drivers for `docs/progress.db` (readable `git diff`, 3-way merge without binary conflicts; needs `sqldiff` and `sqlite3` on PATH — on macOS `brew install sqlite` and put `$(brew --prefix sqlite)/bin` on PATH):

```sh
cd ~/Documents/godeep
make hooks
make test
```

Every package should print `ok` or `[no test files]`.

---

## 2. First boot

### Option A: hosted (instant, good for learning)

```sh
make hosted-run
```

```
godeep 0.1.0 (darwin/arm64, go1.27.4, GOMAXPROCS=10)
type 'help' for commands
godeep$
```

That's the whole OS running as a Mac process (with `sshd` listening on `127.0.0.1:2222`). **Ctrl-D** shuts it down.

### Option B: bare metal in a VM (Parallels Desktop)

```sh
make parallels
```

This builds the arm64 kernel image (`bin/godeep-arm64/godeep-virt.img`), copies it with the UEFI loader (`tools/efiboot`) and a device tree onto the boot disk of the **GoDeep** Parallels VM, and boots it with your Mac's hardware virtualization. There is no Linux and no macOS underneath: Go's runtime *is* the kernel. The VM gets your Mac's cores minus two and the desktop starts; then `make parallels` takes screenshots and writes a visual bug report to `bin/parallels/look/latest/` (`LOOK=0` skips it). First time: `make parallels-setup` creates the VM (`docs/parallels/Parallels.md`).

From another terminal, log in over SSH (`make ssh`, or `make ssh CMD=ps`). The serial console is `bin/parallels/serial.sock` (`nc -U bin/parallels/serial.sock`).

Other ways to run it:

| Command | What it runs |
|---|---|
| `make parallels-hot` | `make parallels`, rebuilt and rebooted whenever a `.go`/`.s` file changes (alias: `make hot`) |
| `make parallels BOOTARGS=godeep.native` | boots like the Mac: one core until `enable smp`, the Mac's autorun, then the desktop |
| `make check-parallels` | boots the VM and runs every Parallels check (`tests/parallels`, ssh, the desktop scenario). `make check` lists the check-* targets |
| `make native` | the Mac image (`bin/godeep-arm64/godeep-applem1.img`) installed on the Mac's own godeep boot entry (`docs/mac/PartitioningMac.md`, `docs/mac/NativeMac.md`) |

To get out: type `halt` inside godeep (it stops every process and powers the VM off), or `prlctl stop GoDeep --kill` from a terminal.

> Everything below works the same in every mode. One difference to notice: hosted shows `GOMAXPROCS=10` (your Mac's cores), and the VM shows one per virtual CPU (`board/virt` starts the other cores through PSCI).

---

## 3. Tour the shell

Type `help`. It lists every builtin and program in the image, about a hundred of them:

- **Builtins** run inside the shell.
- **Programs** run as new processes.

A few to start with:

| Command | What it does |
|---|---|
| `ps`, `kill`, `jobs`, `top` | Processes and their goroutines (sections 4 and 5) |
| `lsdev`, `irqstat`, `dmesg` | Devices and their drivers, interrupt counts, the kernel log |
| `ls`, `cat`, `cp`, `df`, `lsblk` | Files as `VOLUME:PATH` (`ram:`, `GODEEPDATA:`, `host:`), volumes and disks |
| `ifconfig`, `wifi`, `bt`, `ping`, `get`, `ssh` | The network, Wi-Fi, Bluetooth and HTTPS |
| `git` | Pure-Go git (go-git) on godeep volumes and over HTTPS |
| `claude` | One Claude Messages API call. Credentials live in `godeep.db` (`claude auth`) |
| `tailscale` | A Tailscale node (`tsnet`) on godeep's own netstack. State on `GODEEPDATA:`, settings in `godeep.db` |
| `goshare` | File sharing over GoOutside, on the LAN and over Tailscale |
| `slot` | A/B boot slots on the `BOOTGODEEP1` volume (`slot status`, `slot install`, `slot switch`) |
| `dcp` | The Mac display coprocessor: modes, swaps, brightness |
| `doc` | Documents kept in `godeep.db` |
| `settings`, `setenv`, `secrets` | The SQLite database, environment variables and API keys saved in it |
| `desktop -g 1` | Opens the Gio demo (Cmd+D). The desktop starts empty: `-n N` opens N terminals, `-a 1` the workspace apps |
| `focus` | Site blocker. The lists and the timer are in `godeep.db` |
| `countdown`, `pingpong`, `workers`, `leak` | Small demo programs used in this tutorial |

Try a few:

```
godeep$ echo hello kernel
hello kernel
godeep$ pingpong 3
ping 0
  pong 0
ping 1
  pong 1
ping 2
  pong 2
godeep$ uptime
up 41.3s
```

`pingpong` is two goroutines in one process, handing a counter back and forth over channels. That's IPC in godeep: no pipes or sockets, just channels.

Now try `exit`:

```
godeep$ exit
init: sh (pid 2) exited; respawning
type 'help' for commands
godeep$
```

PID 1 (`init`) supervises the shell. When the shell dies, init starts a new one, just like `getty` respawning a login on Unix.

---

## 4. See processes as goroutines with `ps`

This is the heart of godeep. Start some background work, then look:

```
godeep$ workers 3 &
[3] workers
godeep$ ps
PID  PPID  NAME          STATE    UPTIME  GOROUTINES  GOROUTINE STATES
-    -     [go runtime]  -        15.7s   1           1 select
0    -     [kernel]      running  15.7s   2           1 chan receive, 1 sleep
1    0     init          running  15.7s   1           1 select
2    1     sh            running  15.7s   1           1 running
3    2     workers       running  2s      4           4 select
```

How to read it:
- **workers (PID 3)** is one process made of **4 goroutines**: a main goroutine plus 3 workers. All 4 are blocked in `select`, waiting on a timer or channel. They use no CPU while blocked; the Go scheduler simply doesn't run them.
- **sh (PID 2)** is `running`, because it's the goroutine executing `ps` right now.
- **[kernel] (PID 0)** holds the kernel's own goroutines, which are device drivers.
- **[go runtime]** counts goroutines that belong to no process, such as Go's own housekeeping.

Now zoom into individual goroutines with `-g`:

```
godeep$ ps -g
GID  PID  PROC          STATE         WAITING  FUNCTION
1    -    [go runtime]  select        -        proc.(*Proc).Wait
6    0    uart0         sleep         -        virt.NewConsole.func1
7    0    tty           chan receive  -        tty.(*TTY).discipline
8    1    init          select        -        proc.(*Proc).Wait
9    2    sh            running       -        proc.Snapshot
10   3    workers       select        -        coreutils.workers
11   3    workers       select        -        coreutils.workers.func1
12   3    workers       select        -        coreutils.workers.func1
13   3    workers       select        -        coreutils.workers.func1
```

| Column | Meaning |
|---|---|
| `GID` | the goroutine's ID in the Go runtime |
| `PID` / `PROC` | which godeep process owns it |
| `STATE` | what the goroutine is doing: `running`, `runnable` (waiting for a CPU), `select`, `chan receive`, `sleep`, … |
| `WAITING` | how long it has been blocked (Go only reports this after about a minute) |
| `FUNCTION` | where it is in your code (runtime-internal frames are skipped) |

Look at PID 0:
- **`uart0`** is the serial-port driver. It's one goroutine that owns the hardware and turns incoming keystrokes into channel sends.
- **`tty`** reads that channel and assembles lines for the shell.

Drivers in godeep are just goroutines.

Device drivers go one step further: each one is a **process**. `devmgr` starts one `drv/<name>` per device once its dependencies are ready, and restarts it if it crashes. `lsdev` lists every device with its driver's state, PID, restart count, interrupt line and registers, and `irqlat 200` measures how long a timer interrupt takes to reach the driver's goroutine.

`irqstat` shows interrupt counts, and `dmastat` shows the DMA memory region. The design is in `docs/os/DriverModel.md`.

`ps -g 3` shows only PID 3's goroutines.

> **Where does this data come from?** No special library. Go's `runtime.Stack(buf, true)` dumps every goroutine, and since Go 1.27 the dump includes each goroutine's *pprof labels*. godeep labels every process's first goroutine with `pid` and `proc`. Go copies labels to child goroutines automatically, so every goroutine a process starts is attributed to it. `kernel/proc/goroutines.go` parses the dump.

---

## 5. Background jobs, ^C and kill

There are three ways to stop a process.

**^C on a foreground program:**

```
godeep$ sleep 30
^C
godeep$
```

**`kill` on a background one:**

```
godeep$ workers 3 &
[3] workers
godeep$ kill 3
godeep$ ps
```

`workers` is gone, along with all 4 of its goroutines.

**The program finishes:** when a program's main function returns, its process ends, like `main()` in Go.

What `kill` actually does is **cancel the process's `context.Context`**:
- Every goroutine in the process is watching `ctx.Done()`, so each one sees the cancellation and returns.
- Once the last one has returned, the process is removed from the table.

There are no signals and no hardware interrupt, just Go's normal cancellation pattern.

You can keep typing while a foreground program runs. Your input is queued, because the `tty` goroutine collects it separately from whoever is reading.

---

## 6. The catch: kill is cooperative

Go has **no way to forcibly stop a goroutine from outside**. godeep can only *ask*, by cancelling the context. A goroutine that never checks its context can't be killed.

The `leak` program demonstrates this on purpose:

```
godeep$ leak
pid 6 exits now; its goroutine keeps running (see ps)
godeep$ ps
PID  PPID  NAME      STATE     UPTIME  GOROUTINES  GOROUTINE STATES
...
6    ?     leak      orphaned  -       1           1 sleep
```

The `leak` process has exited, but a goroutine it started with a bare `go` and that ignores its context is still alive. It still carries the `pid=6` label, so `ps` can show you the orphan.

This is why godeep has two rules:
1. Every blocking operation must also watch `ctx.Done()`.
2. Start goroutines with `p.Go(...)`, never a bare `go`.

The tradeoff: in exchange for this rule, there's no context-switch cost and no kernel/user boundary.

---

## 7. Write your own program

Programs are compiled into the kernel image. Let's read the one that ships as an example: `apps/hello/hello.go`.

```go
package hello

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

// 1. Register the program at startup. The shell finds it by name.
func init() {
	prog.Register(prog.Program{
		Name:  "countdown",
		Usage: "countdown [N]: count down from N using two goroutines",
		Main:  countdown,
	})
}

// 2. The entry point. ctx is the process's lifetime: when it's cancelled
//    (kill, ^C), return. p is your process: PID, Args, Stdout, Go().
func countdown(ctx context.Context, p *proc.Proc) error {
	n := 5
	if len(p.Args) > 0 {
		if v, err := strconv.Atoi(p.Args[0]); err == nil {
			n = v
		}
	}

	ticks := make(chan int)

	// 3. Start a second goroutine *in this process* with p.Go.
	p.Go(func(ctx context.Context) {
		defer close(ticks)
		for i := n; i > 0; i-- {
			select {
			case ticks <- i:
			case <-ctx.Done(): // 4. killed? stop promptly.
				return
			}
			time.Sleep(time.Second)
		}
	})

	// 5. Main goroutine: receive over the channel and print.
	for i := range ticks {
		fmt.Fprintf(p.Stdout, "%d...\n", i)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fmt.Fprintln(p.Stdout, "liftoff!")
	return nil
}
```

The program is linked in with one line in `kernel/kernel.go`:

```go
_ "godeep/apps/hello"
```

Run it:

```
godeep$ countdown 3
3...
2...
1...
liftoff!
godeep$ countdown 30 &
[4] countdown
godeep$ ps -g 4
GID  PID  PROC       STATE         WAITING  FUNCTION
6    4    countdown  chan receive  -        hello.countdown
33   4    countdown  sleep         -        hello.countdown.func1
godeep$ kill 4
```

You can see both of your goroutines: `main` blocked receiving from the channel, and the producer sleeping.

### Your turn

Make a new program in four steps:

1. Create `apps/<yourname>/<yourname>.go` with an `init()` that calls `prog.Register`.
2. Add `_ "godeep/apps/<yourname>"` to the imports in `kernel/kernel.go`.
3. Run `make hosted-run` and try it.
4. Run `make parallels` to try it on bare metal.

Ideas to practice with:
- **`primes N`:** a pipeline of goroutines, one filter per prime (the classic Go prime sieve). Watch `ps -g` while it runs.
- **`stress N`:** start N goroutines, and see what `mem` and `ps` show.
- **`crash`:** call `panic("oops")` inside a `p.Go` goroutine. Only your process dies; the shell and kernel survive. That's panic containment.

Rules for program code:
- Take `ctx` seriously: every blocking `select` needs a `case <-ctx.Done()`.
- Use `p.Go`, not `go`.
- Write output to `p.Stdout`.
- Don't busy-loop without blocking. A loop that never blocks is preempted only at the end of its 10 ms timeslice, so it still delays timers on its core, and it keeps one of your Mac's cores at 100%.

---

## 8. How it works inside

### Boot sequence (bare metal, arm64)

```
Parallels UEFI → tools/efiboot loads bin/godeep-arm64/godeep-virt.img, jumps to it with the DTB in x0
  → board/virt entry_arm64.s: self-relocation, optional EL2→EL1 drop, DTB copy, early identity map
  → board/virt Hwinit0 (kernel/pgtable): 4-level 48-bit page tables
  → godeep runtime start (arch/arm64) → board/virt Hwinit1: caches, generic timer, PL011 UART,
                                 GICv3 + timer-based idle, DMA region, PSCI power-off
  → cmd/godeep/main.go: main()
      → virt.Board()           builds dev.Nodes from FDT, starts console goroutine
      → kernel.Boot()
          → devmgr             starts supervised drv/<name> processes (PCIe/NVMe, xHCI, virtio-net/rng/9p, …)
          → netd / inputd      DHCP + gVisor TCP/IP stack; input event fan-out to framebuffer console
          → tty.New()          starts kernel goroutine "tty" (line discipline, editing, history)
          → spawn PID 1 init
              → spawn sshd     (when board has a network)
              → spawn sh
```

### The arm64 board (`board/virt`)

`arch/arm64` has the generic arm64 CPU support (boot, MMU, exceptions, timers, interrupt controller); each machine then needs a board. A godeep board is a small package that fills in hooks the Go runtime links against with `//go:linkname`:

| Runtime hook | What `board/virt` provides |
|---|---|
| `RamStart`, `RamSize` | Go heap at `0x40000000`: 3.25 GB by default, grown from the device tree's `/memory` when the VM has more RAM. The executable pool, the DMA region and the console record sit above the heap |
| `Hwinit0` | 4-level 48-bit page tables (`kernel/pgtable`) |
| `Hwinit1` | enables caches, the generic timer, the PL011 UART, the GIC and the idle hook |
| `Nanotime` | reads the arm64 generic timer |
| `Printk` | sends runtime output (`println`, panics) to the UART |
| `InitRNG`, `GetRandomData` | AES-CTR DRBG; seeded from the boot counter, then mixed with `/chosen/rng-seed` and CPU jitter before any driver starts |
| `Exit` | PSCI `SYSTEM_OFF`, which is why `halt` closes Parallels |

Two details are worth knowing:

- **Idle sleeps instead of spinning.** When every goroutine is blocked, the Go runtime calls the board's idle hook with the next timer deadline. godeep arms the CPU's virtual timer for that deadline and executes `WFI` (wait for interrupt). Under HVF, Parallels puts the virtual CPU to sleep until the timer fires. An idle godeep VM uses about 1.5–2% of one Mac core; without this it used 100%.
- **Entropy at boot.** Only the runtime's earliest randomness (map seeds) comes from the boot-time counter alone. Before any driver or `sshd` starts, the board mixes in the device tree's `/chosen/rng-seed` (on Parallels, 64 bytes `tools/efiboot/mkdtb` takes from the Mac's `crypto/rand`; on the Mac, the seeds m1n1 passes on from iBoot) and CPU jitter (`kernel/entropy`). A virtio-rng device adds more where a VM has one; Parallels has none.

### A keystroke's journey

```
you press 'p'
  → Parallels puts the byte in the virtual PL011 serial port (bin/parallels/serial.sock)
  → uart0 goroutine (polls every 5 ms) reads it → sends on a channel
  → tty goroutine receives it, echoes 'p', adds it to the current line
  → Enter: tty sends the finished line on another channel
  → sh goroutine receives "ps", runs it
```

Every arrow after the hardware is a Go channel. That's the "concurrency layer": the parts of the OS talk by passing messages between goroutines that each own one thing.

### Key code

| File | What it does |
|---|---|
| `kernel/proc/proc.go` | `Proc`, `Table`, `Spawn`, `Kill`, `p.Go`, panic containment, process reaping |
| `kernel/proc/goroutines.go` | `Snapshot()`: parses the runtime's goroutine dump for `ps` |
| `kernel/tty/tty.go` | line discipline: echo, backspace, ^C, typeahead |
| `apps/sh/` | the shell and its builtins (`ps.go` is the `ps` command) |
| `apps/initd/` | PID 1 |
| `board/virt/` | arm64 board: RAM layout, PL011 serial driver, timer, idle, RNG, power-off |
| `board/hosted/console.go` | the same interface on top of the host's stdin/stdout |

---

## 9. Project layout

Each directory has one job. This is that map, one level down. The package-by-package tour is [`docs/os/Layout.md`](docs/os/Layout.md). Device folders under `drivers/apple/` are inventoried in [`docs/mac/TargetMyMac.md`](docs/mac/TargetMyMac.md).

The repo root also holds `go.mod`, the `Makefile` (it only forwards to `cmd/godev`), and the agent rule files `CLAUDE.md`, `GEMINI.md`, and `GROK.md`.

| Directory | Purpose |
|---|---|
| [`apps/`](#apps) | Programs compiled into the image and registered with the shell |
| [`arch/`](#arch) | Bare-metal CPU support shared by both arm64 boards |
| [`assets/`](#assets) | Logo, icons, and the desktop key-bindings database |
| `bin/` | Gitignored build output: hosted binaries, kernel images, VM logs |
| [`board/`](#board) | The only platform-specific code, selected with build tags |
| [`cmd/`](#cmd) | `main` packages: the kernel (bare metal and hosted), the iOS core, the build tool, and two host GUIs |
| [`docs/`](#docs) | Design, status, and bring-up notes. Index: [`docs/README.md`](docs/README.md) |
| [`drivers/`](#drivers) | Portable device drivers. A board registers the ones its machine has |
| [`fs/`](#fs) | Filesystems as `io/fs.FS` |
| `goos-godeep-goarch-arm64/` | The `GOOS=godeep` toolchain (Go 1.27.4 fork, merged in with its history; its `bin/` and `pkg/` are gitignored). `make toolchain-godeep` builds it (alias: `make goos-godeep-goarch-arm64`) |
| [`kernel/`](#kernel) | Portable OS core. Board code stays in `board/` |
| [`net/`](#net) | TCP/IP, Bluetooth, Tailscale, and the hosted network |
| [`pkg/`](#pkg) | Libraries shared by the kernel, the programs, and the host tools |
| [`testdata/`](#testdata) | Linux driver traces imported from Omarchy, for comparison |
| [`tests/`](#tests) | Real-machine checks. One directory and build tag per target |
| [`third_party/`](#third_party) | Vendored libraries changed for godeep (Gio) |
| [`tools/`](#tools) | Host programs and scripts the Makefile and `godev` call |
| `mac-app/`, `windows-app/`, `linux-app/`, `ios-app/` | Native UIs that only render what godeep publishes (skill `one-app`). Per platform: [Target platforms](#target-platforms) |
| [`.github/`](#repo-metadata) | GitHub Actions that publish `logrecv` and the hosted `godeep` (GoOutside) |
| [`.agents/`, `.claude/`](#repo-metadata) | Skills for agents working in this repo (`no-fakes`, `look`) |

### `apps/`

Programs linked into the kernel. Each registers itself from `init()`; `kernel/kernel.go` blank-imports the ones that ship.

| Directory | Purpose |
|---|---|
| `coreutils/` | Demo programs and text filters (`crash`, `burn`, `grep`, `wc`, `head`, `tail`, `sort`, `yes`) |
| `edit/` | Nano-like full-screen editor. The shell feeds it keys and draws `Screen()` |
| `gocmd/` | The `go` command inside godeep, over a packed GOROOT (`docs/tooling/GoToolchain.md`) |
| `doc/` | Table-backed document editor in a Gio window |
| `focus/` | Site blocker; lists and timer in `godeep.db` |
| `gomium/` | Pure-Go web browser: a desktop window with tabs and the Banquet bar, the `engine/` HTML/CSS layout, goja JavaScript, and an HTTP cache in `godeep.db` (`docs/os/gomium.md`) |
| `hello/` | The `countdown` example in [section 7](#7-write-your-own-program) |
| `initd/` | PID 1. Starts `sshd` when the board has a network, and respawns the shell |
| `less/` | Terminal pager. The shell feeds it bytes and draws `Screen()` |
| `sh/` | The shell, its builtins, and the desktop |
| `sqliter/` | Sqliter: the tables of SQLite files, in a window or as text (`gotable` opens it too) |
| `sshd/` | SSH server and SFTP v3 (`docs/os/SSHServer.md`) |

### `arch/`

| Directory | Purpose |
|---|---|
| `arm64/` | Exception vectors, synchronous fault to a Go panic, per-core IRQ stacks, cache maintenance, and the generic timer |
| `arm64/gic/` | GICv3 |

### `assets/`

| Directory | Purpose |
|---|---|
| `logo/` | Icons generated by `make logo` from `godeep_logo.png`: macOS `.icns`, favicons, PNGs, and the m1n1 boot logo |
| `keybindings.sqlite` | Desktop key bindings (`tools/mkkeybindings`) |

### `board/`

| Directory | Purpose |
|---|---|
| `virt/` | Parallels Desktop arm64 VM. The default board (`godeep && arm64 && !applem1`) |
| `applem1/` | This M1 Pro MacBook Pro, booted by m1n1 (`godeep && arm64 && applem1`) |
| `hosted/` | The same kernel as an ordinary process on macOS, Linux, or Windows (`!godeep`) |

### `cmd/`

| Directory | Purpose |
|---|---|
| `godeep/` | The one entry point. `main.go` is bare metal (`GOOS=godeep GOARCH=arm64`, picks `board/virt` or `board/applem1`); `main_hosted.go` is the hosted build, `bin/<os>-<arch>/godeep` |
| `godeep-ios/` | godeep as a C archive for the iOS app (`GoDeepCore.xcframework`) |
| `godev/` | Every build and dev command. `make X` runs `go run ./cmd/godev X` |
| `gomium/` | Host launcher for the browser window |
| `sqliter/` | Host launcher for Sqliter, the window for SQLite files |

### `docs/`

| Directory | Purpose |
|---|---|
| `mac/` | This Mac: status, hardware, boot, Wi-Fi, GPU, the dev-station slots, and GoDeep.app in the menu bar ([`TargetMacUI.md`](docs/mac/TargetMacUI.md), `mac-app/`) |
| `os/` | The portable OS: layout, drivers, shell, desktop, settings, SSH |
| `parallels/` | The GoDeep VM: hardware coverage and the day-to-day runbook |
| `windows/` | Windows 11 ([`TargetWindows.md`](docs/windows/TargetWindows.md)) |
| `ios/` | The iOS app ([`TargetiOS.md`](docs/ios/TargetiOS.md)) |
| `linux/` | godeep in the background on Omarchy with a native window ([`TargetOmarchy.md`](docs/linux/TargetOmarchy.md), `linux-app/`) |
| `research/` | Background assessments (gVisor, TinyGo, XNU, firmware) |
| `tooling/` | `bin/` layout, the in-kernel Go toolchain, and debuggers |
| `todo/` | Scratch notes that are not status docs |

`Testing.md` says which packages run on the host, in Parallels, on Omarchy, and on the Mac. `progress.db` is the progress table, one row per driver and capability (`godev progress set`; view: `Progress.md`); `TargetMyMacProgress.log` is the old log, frozen 2026-12-09. `index.html` is the download page.

### `drivers/`

Portable drivers on `mmio.Regs`. One goroutine owns each device. Tested on Parallels or the Mac (`docs/Testing.md`).

| Directory | Purpose |
|---|---|
| `apple/` | M1 Pro blocks, one folder each: SMC, ANS, PCIe, DART, GPIO, SPI keyboard and trackpad, DCP, AGX, DWC3, audio, and the other coprocessors |
| `arm/` | PL011 UART, PL031 RTC, PL061 GPIO, SMMUv3 |
| `bluetooth/hci/` | Runs a `net/bluetooth` host on any Bluetooth transport |
| `broadcom/brcmfmac/` | BCM4387 Wi-Fi |
| `broadcom/btbcm/` | BCM4387 Bluetooth |
| `hda/` | Intel HD Audio controller probe (Parallels) |
| `nvme/` | NVMe over PCIe, read and write |
| `pci/` | ECAM scan, BAR assignment, and publishing each function as a device |
| `sdhci/` | SD host controller |
| `simplefb/` | Text console and `gpu.Display` on a firmware framebuffer. On the Mac the boot screen is a logo and a progress bar (`godeep.verbose` keeps the text) |
| `usb/` | Descriptors and HID. `usb/xhci/` is the host: hubs, mass storage, UAS, CDC-ECM, CDC-NCM |
| `usb4/` | USB4/Thunderbolt protocol used by `drivers/apple/acio` |
| `virtio/` | virtio-mmio and virtio-pci, plus net, rng, 9p, and 2D gpu |
| `xnufb/` | Publishes the boot framebuffer's width, height, and stride. The console writes the pixels |

### `fs/`

| Directory | Purpose |
|---|---|
| `ext4/` | ext2/3/4 read, and a limited writer |
| `fat/` | FAT12/16/32 read, FAT16/32 write |
| `hostdir/` | A directory on the host computer as a volume, and the host path of `godeep.db` |
| `memfs/` | The `ram:` volume |
| `ninep/` | 9P2000.L client, and the server `tools/ninepd` uses |
| `procfs/` | The synthetic `proc:` and `sys:` volumes |
| `rofs/` | Shared read-only file nodes under FAT and ext4 |
| `sqlfs/` | A filesystem stored in SQLite on a raw partition (`pkg/sqlraw`) |
| `synth/` | Builder for generated read-only filesystems |
| `testdata/` | `mkfs` images the filesystem tests read (`tools/mktestfs.sh`) |

### `kernel/`

Boot and the long-running services live in this package itself: autorun, configuration, `netd`, `inputd`, the log writer, `debugd`, `gooutside`, the clipboard, and the clock. The subpackages are the OS pieces.

| Directory | Purpose |
|---|---|
| `adt/` | Parser for Apple's binary Device Tree |
| `block/` | Block devices, GPT/MBR partitions, cached reads and writes |
| `cap/` | Capability interfaces a process is handed (`cap.Net` and the rest) |
| `dev/` | Device manager. Each driver is a supervised `drv/<name>` process |
| `dma/` | DMA memory outside the Go heap, and the IOMMU interface |
| `entropy/` | Boot-time entropy that seeds a board's random generator |
| `fdt/` | Flattened device-tree parser |
| `font/` | Anti-aliased TrueType text for the desktop |
| `gpu/` | `Display` and `Surface`, plus CPU 2D drawing |
| `input/` | Key, pointer, touch, and wheel events, and the keyboard layouts |
| `ipc/` | Byte pipes and typed request/reply ports |
| `irq/` | Interrupt lines as channels. The driver calls `line.Done()` when it has handled one |
| `klog/` | The kernel log ring (`dmesg`), and a 32 MB console tape saved as `godeep/console.txt` |
| `mmio/` | 32-bit device-register access |
| `netdev/` | The NIC interface drivers publish and the stack consumes |
| `pgtable/` | 4-level 48-bit arm64 page tables, built before the Go runtime starts |
| `proc/` | Processes: spawn, kill, `p.Go`, panic containment, and `ps` |
| `prog/` | Registry of programs compiled into the image |
| `pstore/` | Console text kept in RAM across reset |
| `rtkit/` | Apple RTKit coprocessor protocol |
| `style/` | `.gss` style sheets for the desktop |
| `tty/` | Line discipline: echo, editing, history, typeahead, ^C |
| `vfs/` | The volume namespace a process is given (`VOLUME:PATH`) |
| `vt/` | Terminal emulator core (an xterm subset) |
| `wm/` | Window compositor, built-in style sheets, and the menu logo |

### `net/`

| Directory | Purpose |
|---|---|
| `netstack/` | gVisor TCP/IP, DHCP, and DNS |
| `hostnet/` | `cap.Net` on the host machine's own stack |
| `bluetooth/` | Bluetooth host: HCI, LE and classic pairing, HID, and bonds in `godeep.db` |
| `tailscale/` | A Tailscale node, with state on a volume and a router for tailnet addresses |

### `pkg/`

| Directory | Purpose |
|---|---|
| `ca/` | Retained layer tree for the UI (model, presentation, and render trees) |
| `compositor/` | Plans hardware planes from a `ca` render tree and presents them on a display |
| `ai/` | HTTP clients for Claude, Grok, and Antigravity/Gemini (streaming and tool calls). Credentials stay in `godeep.db`. The shell command that calls one today is `claude` |
| `bootslot/` | The Mac's A/B boot-slot ring (`slot-a` / `slot-b`, plus `latest` and `stable`) |
| `gdl/` | Desktop chrome as documents in `godeep.db` (the bar, tray, menus), rasterized on the CPU |
| `gioapp/` | A Gio UI inside a desktop window, drawn on the CPU (`third_party/gioui` `cpurender`) |
| `gooutside/` | GoOutside, the QUIC peer protocol: remote shell, logs, screen frames, and file push. The kernel serves it; the hosted `godeep gooutside` is the client. GoShare is the file-sharing side (`docs/os/GoOutside.md`) |
| `hostipc/` | Protobuf control plane for the native UI apps (macOS, Windows, Linux, iOS) |
| `settings/` | The one SQLite database kept across boots (`GODEEPDATA:godeep/godeep.db`) |
| `sqlraw/` | SQLite laid out on a raw partition |
| `sqlvfs/` | SQLite VFS over any writable volume |

### `testdata/`

| Directory | Purpose |
|---|---|
| `linuxref/` | Sanitized Linux traces, device trees, and driver dumps from Omarchy. `make omarchy-ref` imports them and writes `docs/mac/LinuxCoverage.md` (alias: `make linuxref`) |

### `tests/`

| Directory | Purpose |
|---|---|
| `parallels/` | Boots the GoDeep VM and checks it (`make check-parallels`) |
| `omarchy/` | Checks run on Asahi Linux on this Mac (`make check-omarchy`) |
| `native/` | Checks against a native boot's log (`make check-native`) |
| `target/` | The guest `selftest` program and the helpers the three suites share |

### `third_party/`

| Directory | Purpose |
|---|---|
| `gioui/` | Gio v0.10.3 plus `cpurender`, CPU drawing of a Gio frame. Notes: `third_party/gioui/README.godeep.md` |

### `tools/`

Host-side programs and scripts. Platform-specific scripts are listed in each platform's doc ([Target platforms](#target-platforms)).

| Directory | Purpose |
|---|---|
| `agxlayout/` | Turns Asahi's AGX firmware structs into Go tables for `drivers/apple/agx` |
| `btbond/` | Copies a BlueZ Bluetooth bond into `godeep.db` |
| `capability3d/` | Data for the 3D capability view |
| `clipd/` | macOS clipboard bridge for the Parallels VM (`pbcopy` / `pbpaste` on `:5641`) |
| `efiboot/` | UEFI loader that boots the arm64 Image in Parallels, plus the device tree it loads |
| `fsckpart/` | Runs the host's `e2fsck` or `fsck_msdos` on one partition of a disk image |
| `githooks/` | `make hooks`: pre-commit (no fakes, frozen progress log, Progress.md ↔ progress.db), post-merge (regenerate md), and sqldiff diff/merge drivers for `*.db` |
| `gorootzip/` | Packs a GOROOT zip for `apps/gocmd` |
| `linuxref/` | Imports Omarchy captures into `testdata/linuxref` and diffs RTKit traces |
| `logrecv/` | Receives logs, goroutine stacks, and MJPEG frames, and serves the debug dashboard |
| `m1n1boot/` | Builds the `m1n1/boot.bin` that boots godeep, including the stable and latest slots |
| `macapp/` | Pieces of the `GoDeep.app` bundle `make hosted-run` assembles |
| `mkdisk/` | Builds GPT disk images for filesystem tests, and a Mac-layout image with `-mac` |
| `mkimage/` | Converts the kernel ELF into an arm64 Linux Image |
| `mkkeybindings/` | Writes `assets/keybindings.sqlite` |
| `mklogo/` | Regenerates every icon from `godeep_logo.png` |
| `ninepd/` | Host-side 9P2000.L server |
| `nofakes/` | Fails the build when a test stands in for hardware. Runs first in `make test` |
| `omarchy/` | Scripts that run on Asahi Linux on this Mac: install, traces, firmware, slots |
| `omarchystyle/` | Captures an Omarchy theme as a `.gss` style sheet |
| `parallels/` | The GoDeep VM configuration Parallels imports |
| `pdlook/` | Screenshots the VM desktop and writes a visual bug report |
| `pngpix/` | Prints pixel colors from a PNG, for screenshot checks |
| `uictl/` | Drives the native UIs from the command line |
| `wifinet/` | Saves a NetworkManager Wi-Fi network into `godeep.db` |

Scripts beside those directories: `godeep-partition.sh` and `godeep-esp.sh` (this Mac's partitions and ESP), `mktestfs.sh`, `wififw.sh`, and `lan-ssh.sh`.

### Repo metadata

| Directory | Purpose |
|---|---|
| `.github/workflows/` | `release-debug-apps.yml` publishes `logrecv` and the hosted kernel for macOS, Linux and Windows. `gooutside-release.yml` publishes the hosted kernel on a `gooutside-v*` tag |
| `.agents/skills/`, `.claude/skills/` | Agent skills. `no-fakes` is the ban on fake hardware. `look` is how to read the Parallels desktop. `one-app` is the one-app, one-name, one-database rule |

### Make targets

| Command | What it does |
|---|---|
| `make test` | `go vet -stdmethods=false ./...` + `go test ./...` on the host |
| `make hosted-run` | build and run godeep as a Mac/Linux process (with `sshd` on `:2222`); also builds `bin/darwin-arm64/GoDeep.app` with the godeep icon (alias: `make macapp`) |
| `make logo` | regenerate every logo/icon from `godeep_logo.png` (`tools/mklogo` → `assets/logo/`, the desktop bar, the website, `logrecv`) |
| `make everywhere64` | build the hosted `godeep` for every 64-bit GOOS/GOARCH Go supports (`bin/<os>-<arch>/`), plus both bare-metal images (`docs/tooling/BinBuilds.md`) |
| `make kernel` | build `bin/godeep-arm64/godeep-$(BOARD).elf` with the `GOOS=godeep` toolchain |
| `make image` | build arm64 Linux-style Image (`bin/godeep-arm64/godeep-virt.img`; `BOARD=applem1` for the Mac) |
| `make godeep-native` | print and run the exact `go build` for GoDeep on Apple Silicon (`board/applem1` → `godeep-applem1.img`; not GoBoot) |
| `make deploy` | send that Image to a boot slot: `ADDR=host:5650` net push / mounted `BOOTGODEEP*` local copy / else ESP pack (`CONFIRM=1` to write slot modes) |
| `make parallels` | build, then boot the GoDeep VM in Parallels and take a visual check (`LOOK=0` skips it; `BOOTARGS=...` for kernel arguments) |
| `make parallels-hot` | `make parallels` with automatic rebuild and clean reboot on `.go`/`.s` changes (alias: `make hot`) |
| `make check-parallels` | boot the GoDeep VM and run every Parallels functionality test (`tests/parallels`, ssh, then the desktop visual scenario; `LOOK=0` skips the scenario). `make check` lists every check-* target |
| `make native` | host tests + Mac image + install to the Mac's godeep ESP (`SAFE=1` safe mode, `DRY=1` to preview) |
| `make keys` | dev SSH keys, kept in `godeep.db` (`dev.ssh`) and written out to `bin/ssh/` and `apps/sshd/keys/` (gitignored) |
| `make ssh` | SSH into godeep: the macapp build if it's running, else the Parallels VM (supports `CMD='...'`) |
| `make clean` | delete `bin/` |

Development loop: write code, run `make test` (plus `go test -race -count=50 ./<pkg>`), try it with `make hosted-run`, then confirm on Parallels with `make check-parallels`.

---

## 10. Troubleshooting

| Symptom | Fix |
|---|---|
| `make kernel`: `go: no such file` / wrong toolchain | The godeep toolchain isn't at `goos-godeep-goarch-arm64/bin/go`. Build it with `make toolchain-godeep` (alias: `make goos-godeep-goarch-arm64`) or pass `GODEEP_GO=...`. |
| `make parallels` boots an old kernel | The VM was suspended: `prlctl start` resumes it. `make parallels` resumes then kills a suspended VM first; if you started it by hand, `prlctl stop GoDeep --kill`. |
| A process won't die after `kill` | One of its goroutines ignores `ctx` (see section 6). `ps -g PID` shows where it's stuck. |
| Debugging a crash during boot | The serial console (`nc -U bin/parallels/serial.sock`) and `bin/parallels/look/latest/report.md` from `make parallels`. On the Mac: `docs/mac/PartitioningMac.md` §6.8 (boot stages, fault screen) and `docs/mac/NativeMac.md`. |

---

## 11. Roadmap

Status as of **2026-12-17**. Per-driver dates are in [`docs/Progress.md`](docs/Progress.md). What a native boot has actually shown is in [`docs/mac/NativeMac.md`](docs/mac/NativeMac.md). Layer-by-layer status is in [GoDeep, GoWide, GoFar](#how-far-pure-go-has-gone-godeep-gowide-gofar).

- **Parallels (`board/virt`):** the daily environment. Boots on all of the VM's cores; virtio-gpu desktop that follows the window size, network, ssh/SFTP, USB (keyboard, pointer, hubs, mass storage), 9P host share. Open: HDA audio streams (the controller probes, no PCM yet) and an AHCI disk driver.
- **This Mac (`board/applem1`):** a normal boot reaches the shell and the desktop. Seen on the hardware: all 10 cores, the internal keyboard, the SSD (`GODEEPDATA`, SQLite, the kernel log and console tape), SMC battery, lid and temperatures, the RTC and NTP, Wi-Fi with DHCP, Bluetooth and an encrypted mouse, the desktop drawn through DCP with its style, wallpaper and Nerd Font from `godeep.db`, Gio apps in desktop windows, and GoOutside/GoShare answering a dev station on the LAN. Since then: the macos and omarchy desktop modes, Settings, Files, search, notifications, screenshots and the window overview ([`docs/os/Desktop.md`](docs/os/Desktop.md)); speakers, microphones, the camera and 1080p60 video; GPU compute; an HDMI monitor. Still open: `halt` powering the machine off, the trackpad pointer, a camera recording checked from end to end (`TestRecord` fails), the desktop and sound on an HDMI monitor, 3D on the GPU, an SSH login, and a finished Tailscale login (it reaches the control plane; `tailscale auto` is now run by hand after boot).
- **The OS:** built and host-tested, not yet seen on a target: `.gss` style sheets, Gomium's tabbed window and JavaScript, and the startup-services table in `godeep.db`.
- **Still open in the OS:** per-process quotas and narrower capability scoping. The original design is [`docs/os/architecture.md`](docs/os/architecture.md).

---

## 12. Documentation

Full index: [`docs/README.md`](docs/README.md) · Package tour: [`docs/os/Layout.md`](docs/os/Layout.md) · Rules & constraints: [`CLAUDE.md`](CLAUDE.md) / [`GEMINI.md`](GEMINI.md) / [`GROK.md`](GROK.md)

### Target platforms

| Target | Start here |
|---|---|
| This Mac, bare metal (`board/applem1`) | [`docs/mac/NativeMac.md`](docs/mac/NativeMac.md), hardware in [`docs/mac/TargetMyMac.md`](docs/mac/TargetMyMac.md) |
| Parallels Desktop VM (`board/virt`) | [`docs/parallels/TargetParallels.md`](docs/parallels/TargetParallels.md) |
| macOS, hosted, with the menu bar app | [`docs/mac/TargetMacUI.md`](docs/mac/TargetMacUI.md) |
| Linux (Omarchy), hosted, with a native window | [`docs/linux/TargetOmarchy.md`](docs/linux/TargetOmarchy.md) |
| Windows 11: dev station, tray app and native UI | [`docs/windows/TargetWindows.md`](docs/windows/TargetWindows.md) |
| iOS | [`docs/ios/TargetiOS.md`](docs/ios/TargetiOS.md) |

Which tests run on which target: [`docs/Testing.md`](docs/Testing.md).

### The Mac (native) — `docs/mac/`
- [`docs/mac/NativeMac.md`](docs/mac/NativeMac.md) — **Start here.** Every native boot so far, subsystem status with evidence, what "complete" means, and the phased plan
- [`docs/mac/DevStation.md`](docs/mac/DevStation.md) — Dev station workflow (USB-C CDC-NCM GoOutside) and `stable`/`latest` boot slots
- [`docs/mac/DriverDevLoop.md`](docs/mac/DriverDevLoop.md) — Driver dev loop notes (`gosmc`, `rtkitdiff`, trace blind spots)
- [`docs/mac/UseOmarchy.md`](docs/mac/UseOmarchy.md) — Omarchy (Asahi Linux on this Mac) as reference: capturing traces, diffing RTKit, and swapping Linux drivers for Go userspace drivers
- [`docs/mac/LinuxCoverage.md`](docs/mac/LinuxCoverage.md) — Generated comparison of Linux vs. godeep drivers on this Mac (`make omarchy-ref`)
- [`docs/mac/TargetMyMac.md`](docs/mac/TargetMyMac.md) — M1 Pro hardware inventory, Go driver coverage, driver foundation, and boot path
- [`docs/mac/PartitioningMac.md`](docs/mac/PartitioningMac.md) — Runbook: godeep boot entry and `GODEEPDATA` partition next to macOS and Omarchy, `make native`, boot stages, fault screen
- [`docs/Progress.md`](docs/Progress.md) — Progress by driver and capability: started, on Parallels, confirmed native (generated from `docs/progress.db`; `godev progress set`)
- [`docs/TargetMyMacProgress.log`](docs/TargetMyMacProgress.log) — The dated log of native work until 2026-12-09 (frozen)
- [`docs/mac/AGX.md`](docs/mac/AGX.md) — Apple AGX GPU driver: how it works, stages, status
- [`docs/mac/WiFi.md`](docs/mac/WiFi.md) — BCM4387 Wi-Fi bring-up (W0–W5)
- [`docs/mac/SMPComparison.md`](docs/mac/SMPComparison.md) — How m1n1, Asahi Linux, and XNU start cores, send IPIs, and idle
- [`docs/mac/SQLiteFileSystemForAppleSilicon.md`](docs/mac/SQLiteFileSystemForAppleSilicon.md) — Raw SQLite filesystem design for Apple Silicon (`pkg/sqlraw`, `fs/sqlfs`)
- [`docs/mac/m1-pro-reference.html`](docs/mac/m1-pro-reference.html) — Visual reference and acronym glossary for the Mac's hardware

### Parallels Desktop (VM) — `docs/parallels/`
- [`docs/parallels/TargetParallels.md`](docs/parallels/TargetParallels.md) — **Start here.** Parallels Desktop 27 ARM64 VM (`board/virt`) hardware inventory, Go driver coverage, status, and remaining gaps
- [`docs/parallels/Parallels.md`](docs/parallels/Parallels.md) — GoDeep VM runbook: `tools/efiboot`, `make parallels`, `make parallels-hot`, `godeep.native`, virtio-gpu, clipboard bridge, and gotchas
- [`board/virt/CLAUDE.md`](board/virt/CLAUDE.md) — `board/virt` HVF, IRQ, SMP, WFI, and entry assembly constraints

### Building & tools — `docs/tooling/`
- [`docs/tooling/BinBuilds.md`](docs/tooling/BinBuilds.md) — `bin/` layout and every host binary
- [`docs/tooling/DevTools.md`](docs/tooling/DevTools.md) — Assessment: Delve, `go test`, and the `go` command for godeep
- [`docs/tooling/GoToolchain.md`](docs/tooling/GoToolchain.md) — What it takes to run the Go toolchain inside godeep

### The OS — `docs/os/`
- [`docs/Testing.md`](docs/Testing.md) — **No fake hardware**: where each package is tested for real (Parallels, the Mac, pure logic on host)
- [`docs/os/Layout.md`](docs/os/Layout.md) — Repository and package tour
- [`docs/os/DriverModel.md`](docs/os/DriverModel.md) — Driver rules, `kernel/dma`, `kernel/irq`, `kernel/dev`, `kernel/rtkit`, portable `drivers/*`, hardware bugs met
- [`docs/os/UnderstandingGoRoutineFailure.md`](docs/os/UnderstandingGoRoutineFailure.md) — Which goroutine failures kill one process vs. stop the machine
- [`docs/os/ProcessesvsGoRoutines.md`](docs/os/ProcessesvsGoRoutines.md) — Processes and threads in Linux/macOS vs. goroutines
- [`docs/os/SSHServer.md`](docs/os/SSHServer.md) — `apps/sshd` (SSH + SFTP v3), `ssh` client, networking, and 9P
- [`docs/os/ShellUpgrades.md`](docs/os/ShellUpgrades.md) — The shell runs POSIX lines through `mvdan.cc/sh/v3`; `git` is a builtin
- [`docs/os/GoOutside.md`](docs/os/GoOutside.md) — GoOutside and GoShare: LAN, USB-C and Tailscale
- [`docs/os/Settings.md`](docs/os/Settings.md) — The one SQLite database (`godeep.db`)
- [`docs/os/GUI.md`](docs/os/GUI.md) — Plan for an Omarchy-caliber desktop
- [`docs/os/GUIProgress.md`](docs/os/GUIProgress.md) — Graphics layer by layer, with timestamps on Parallels and the Mac
- [`docs/os/StyleSheets.md`](docs/os/StyleSheets.md) — Desktop `.gss` style sheets (`kernel/style`, `kernel/wm/styles/`)
- [`docs/os/gomium.md`](docs/os/gomium.md) — Gomium, the pure-Go web browser
- [`docs/os/architecture.md`](docs/os/architecture.md) — Original Phase-0 design, with a status note

### Assessments & research — `docs/research/`
- [`docs/research/ReUsingGVisor.md`](docs/research/ReUsingGVisor.md) — What godeep reuses from gVisor (netstack) and which "syscalls" are worth building
- [`docs/research/GoDeepQandA.md`](docs/research/GoDeepQandA.md) — Q&A: Apple Silicon firmware and RTKit, scheduling, self-hosting Go
- [`docs/research/TinyGoAssessment.md`](docs/research/TinyGoAssessment.md) — The godeep Go fork vs. TinyGo
- [`docs/research/XNUPort.md`](docs/research/XNUPort.md) — What would differ had godeep started as an XNU-to-Go port
- [`docs/research/storage-safety-layers.html`](docs/research/storage-safety-layers.html) — Storage safety layers across OS and runtime stacks
