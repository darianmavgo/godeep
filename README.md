<p align="center">
  <img src="assets/logo/icon-512.png" alt="godeep logo" width="160" height="160">
</p>

# godeep

A kernel and operating system written in pure Go, where **Go's concurrency model is the process model**.

[![Windows 11 Debug App](https://img.shields.io/badge/Windows_11_Debug_App-Download_Page-7aa2f7?style=for-the-badge&logo=windows11&logoColor=white)](https://darianmavgo.github.io/godeep/)
[![Latest Debug Binaries](https://img.shields.io/badge/Releases-debug--latest-9ece6a?style=for-the-badge&logo=github&logoColor=white)](https://github.com/darianmavgo/godeep/releases/tag/debug-latest)

---

## Windows 11 Debug App (Install in 10 Seconds)

Receive live screen video (MJPEG), kernel `dmesg` logs, and goroutine stack dumps from a bare-metal Mac running `godeep` — plus run remote commands over QUIC (`qlink`). No Go toolchain or WSL required.

### Option 1 — One-Line PowerShell Install (Recommended)

Open **PowerShell** on Windows 11 and paste:

```powershell
irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-windows-debug.ps1 | iex
```

This automatically:
1. Detects **x64** or **ARM64** and downloads `logrecv.exe` and `qlink.exe` into `%LOCALAPPDATA%\godeep\bin` (and adds it to your User `PATH`).
2. Creates a **GoDeep Debug Dashboard** shortcut on your Desktop.
3. Prints your Windows PC's LAN IP ready to pass to the Mac (`godeep.debughost=<WINDOWS_IP>:5642`).

### Option 2 — Direct `.exe` Downloads

| App | What it does | Windows 11 (x64 / Intel & AMD) | Windows 11 (ARM64 / Snapdragon) |
|---|---|---|---|
| **`logrecv.exe`** | Live web dashboard (`http://localhost:5643`) + log/screenshot receiver (`:5642`) | [Download `logrecv-windows-amd64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/logrecv-windows-amd64.exe) | [Download `logrecv-windows-arm64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/logrecv-windows-arm64.exe) |
| **`qlink.exe`** | Remote QUIC shell, logs & screenshot client (`:5640`) | [Download `qlink-windows-amd64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/qlink-windows-amd64.exe) | [Download `qlink-windows-arm64.exe`](https://github.com/darianmavgo/godeep/releases/download/debug-latest/qlink-windows-arm64.exe) |

> Prefer a visual download page or macOS/Linux binaries? Visit the **[GoDeep Download Page](https://darianmavgo.github.io/godeep/)** or **[All Release Assets (`debug-latest`)](https://github.com/darianmavgo/godeep/releases/tag/debug-latest)** (or build locally with `make debug-dist`).

### Quick Start on Windows 11

1. Double-click **GoDeep Debug Dashboard** on your Desktop (or run `logrecv` in PowerShell) and allow Windows Defender Firewall on **Private networks**.
2. Open **[http://localhost:5643](http://localhost:5643)** in your browser.
3. Boot `godeep` on your Mac with `godeep.debughost=<WINDOWS_IP>:5642` (and optionally `godeep.ssdwrites` to also persist logs to internal `GODEEPDATA:`). Live logs, screenshots, and goroutine dumps appear automatically.

---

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

## Tools built along the way

| # | Tool | Status | Notes |
|---|---|---|---|
| 1 | **GoFar** | early, has some merit | Pure Go web browser (`programs/gofar`, `docs/gofar.md`) |
| 2 | **Network debugger service** | ready (Windows 11 / macOS / Linux) | Streams live logs, screenshots, and goroutine stacks from `godeep` to a dev station (`tools/logrecv`, `tools/qlink` — see [Windows 11 Debug App](#windows-11-debug-app-install-in-10-seconds)) |
| 3 | **Go 1.27 toolchain inside godeep** | not tested | Compiles Go code on godeep itself (`docs/GoToolchain.md`) |
| 4 | **Native Apple Silicon drivers** | ongoing | Most of the code in the repo, and most of the tokens spent. Apple publishes little about its hardware, so this is mostly porting Asahi Linux drivers, and occasionally XNU research (`docs/TargetMyMac.md`) |
| 5 | **Parallels drivers** | working | Parallels is the primary VM host and expects its own set of devices. Parallels was dropped after Parallels quickly gave better results (`docs/Parallels.md`) |
| 6 | **Filesystem** | maybe | FAT32 and ext4 come first; SQLite as a filesystem is an option |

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
  - **arm64 on Parallels Desktop (`board/virt`, default)** — 8 cores via PSCI, UEFI bootloader (`tools/efiboot`), Omarchy tiling desktop, and macOS clipboard bridge (`make parallels` / `make hot`).
  - **arm64 on a real Apple Silicon MacBook Pro (`board/applem1`)**, booted directly via m1n1 (`make native` / `make native install`).
- **Hosted (`!godeep`):** as a normal program on your Mac or Linux machine, for fast development and unit testing (`make macapp`, `make test`).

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

Clone and build the bare-metal `GOOS=godeep GOARCH=arm64` Go toolchain (takes about a minute):

```sh
git clone https://github.com/darianmavgo/goos-godeep-goarch-arm64 goos-godeep-goarch-arm64
make goos-godeep-goarch-arm64
```

Check the setup by running the tests, and enable the repo's pre-commit hook (which protects the append-only native progress log):

```sh
cd ~/Documents/godeep
git config core.hooksPath tools/githooks
make test
```

Every package should print `ok` or `[no test files]`.

---

## 2. First boot

### Option A: hosted (instant, good for learning)

```sh
make macapp
```

```
godeep 0.1.0 (darwin/arm64, go1.27.4, GOMAXPROCS=10)
type 'help' for commands
godeep$
```

That's the whole OS running as a Mac process (with `sshd` listening on `127.0.0.1:2222`). **Ctrl-D** shuts it down.

### Option B: bare metal in a VM

```sh
make parallels
```

```
booting godeep arm64... (quit Parallels: Ctrl-A then X, or type halt)
godeep 0.1.0 (godeep/arm64, go1.27.4-X:simd, GOMAXPROCS=8)
board: virt; entered at EL1; linux,dummy-virt, device tree from boot loader (...)
type 'help' for commands
godeep$
```

This is a real arm64 Linux-style kernel image (`bin/godeep-arm64/godeep-virt.img`, built from `bin/godeep-arm64/godeep-virt.elf`). Parallels boots it on its `virt` machine with a device tree in `x0` using your Mac's hardware virtualization (`-accel hvf -cpu host`), with no Linux and no macOS underneath; Go's runtime *is* the kernel. It boots in about a second and uses almost no CPU while idle.

From another terminal, you can also log in over SSH (`make ssh`, or `make ssh CMD=ps`) or push WebAssembly programs (`make push`, then run `ram:/hello.wasm` in the shell).

Other ways to run it:

| Command | What it runs |
|---|---|
| `make hot` | `make parallels` with automatic rebuild & clean reboot whenever `.go`/`.s` files change (`Ctrl-A x` quits, `Ctrl-A r` reboots now) |
| `make parallels` | shows the `ramfb` framebuffer console in a macOS window (with USB mouse pointer, scrollback, select/paste) |
| `make parallels` | the Mac image (`bin/godeep-arm64/godeep-applem1.img`) on Parallels `sbsa-ref` via `tools/fakem1n1` (TCG) |
| `make parallels` | the x86-64 kernel on Parallels `microvm`. Slower to boot: Parallels emulates an Intel CPU on Apple Silicon |
| `make parallels` | the arm64 kernel without hardware acceleration (for Linux or Intel hosts) |

To get out of the VM:

| From | Do | What happens |
|---|---|---|
| inside godeep | type `halt` | powers off immediately |
| the Parallels window | press **Ctrl-A**, then **X** | Parallels quits immediately |
| **another terminal** | `make stop` | presses the VM's **power button**: godeep kills every process, reports any that won't exit, and powers off. If the guest doesn't respond within 5 s, it falls back to killing Parallels |
| another terminal | `make kill` | kills Parallels immediately (SIGKILL) |

`make stop` finds the VM through `bin/parallels-arm64.pid` and the control socket `bin/qmp-arm64.sock`, which `make parallels` creates. It also finds VMs started some other way, by matching Parallels' command line. The hosted build shuts down the same clean way on `SIGTERM` (e.g. `kill <pid>`).

> Everything below works the same in every mode. One difference to notice: hosted shows `GOMAXPROCS=10` (your Mac's cores), and the VM shows one per virtual CPU (`board/virt` starts the other cores through PSCI).

---

## 3. Tour the shell

Type `help`:

```
godeep$ help
BUILTIN   DESCRIPTION
cat       cat VOLUME:PATH...: print files (e.g. cat nvme0p2:/hello.txt)
cp        cp VOLUME:FROM VOLUME:TO: copy a file (to a writable volume)
date      wall-clock time
df        volumes: ram, disks and partitions with a filesystem
dmastat   DMA memory usage
dmesg     dmesg [-f]: the kernel log (-f: follow it until ^C)
evtest    evtest [SECONDS]: input devices and their events (^C stops)
exit      exit this shell (init starts a new one)
get       get http[s]://HOST/PATH: fetch a URL, print the body
halt      power off
help      list commands
host      host NAME: look a name up (DNS)
ifconfig  network interface: address, MAC, traffic
irqlat    irqlat [N]: measure interrupt-to-goroutine latency
irqstat   interrupt lines and counts
kbd       kbd [LAYOUT]: keyboard layout for every keyboard (us, uk, dvorak, colemak)
kill      kill PID...: cancel processes
ls        ls VOLUME:PATH: list a directory (e.g. ls nvme0p1:/, ls ram:/)
lsblk     disks, partitions and their filesystems
lsdev     lsdev [NAME...]: devices (or those whose name starts with NAME), drivers, state
mem       memory and scheduler stats
mkdir     mkdir VOLUME:PATH...: make directories (on a writable volume)
mount9p   mount9p HOST:PORT NAME: mount a 9P2000.L TCP share (e.g. tools/ninepd)
mv        mv VOLUME:FROM VOLUME:TO: rename in a writable volume
pprof     pprof NAME [1|2]: runtime profile (goroutine, heap, allocs, ...)
ps        ps [-g] [PID]: processes, or goroutines with -g
reboot    reset the machine (needs a reboot device, e.g. a watchdog)
rm        rm VOLUME:PATH...: remove files or empty directories (on a writable volume)
umount    umount NAME: unmount a mounted volume
uptime    time since boot
write     write VOLUME:PATH TEXT...: write a line to a file (on a writable volume)

PROGRAM   USAGE
countdown countdown [N]: count down from N using two goroutines
echo      echo ARGS...
leak      leak: start a goroutine that ignores kill (cooperative-kill demo)
pingpong  pingpong [N]: two goroutines pass a ball over a channel
sleep     sleep SECONDS
workers   workers [N]: N goroutines doing periodic work until killed
```

You can also run WASI preview 1 WebAssembly binaries directly by volume path (for example `host:/bin/wasm/hello.wasm` or `ram:/hello.wasm`).

- **Builtins** run inside the shell.
- **Programs** run as new processes.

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
godeep$ mem
heap in use        552.0 KiB
heap objects       506
total from system  4.9 MiB
GC cycles          0
goroutines         9
GOMAXPROCS         1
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

Device drivers go one step further: each one is a **process**. `devmgr` starts one `drv/<name>` per device once its dependencies are ready, and restarts it if it crashes. Try:

```
godeep$ lsdev
DEVICE  COMPATIBLE              STATE  PID  RESTARTS  IRQ  REG        INFO
gpio0   arm,pl061               ready  4    0         39   0x9030000
ptimer  arm,armv8-ptimer-probe  ready  7    0         30   -
rtc     arm,pl031               ready  5    0         34   0x9010000  2026-11-25T21:12:41Z
virtio  virtio,mmio-bus         ready  -    0         -    0xa000000  no devices attached
godeep$ irqlat 200
timer deadline -> driver goroutine, 200 samples:
  min 96.291µs  median 319.708µs  avg 333.972µs  p99 933.791µs  max 1.233208ms
```

`irqstat` shows interrupt counts, and `dmastat` shows the DMA memory region. The design is in `docs/DriverModel.md`.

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

Programs are compiled into the kernel image. Let's read the one that ships as an example: `programs/hello/hello.go`.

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
_ "godeep/programs/hello"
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

1. Create `programs/<yourname>/<yourname>.go` with an `init()` that calls `prog.Register`.
2. Add `_ "godeep/programs/<yourname>"` to the imports in `kernel/kernel.go`.
3. Run `make macapp` and try it.
4. Run `make parallels` to try it on bare metal.

Ideas to practice with:
- **`primes N`:** a pipeline of goroutines, one filter per prime (the classic Go prime sieve). Watch `ps -g` while it runs.
- **`stress N`:** start N goroutines, and see what `mem` and `ps` show.
- **`crash`:** call `panic("oops")` inside a `p.Go` goroutine. Only your process dies; the shell and kernel survive. That's panic containment.

Rules for program code:
- Take `ctx` seriously: every blocking `select` needs a `case <-ctx.Done()`.
- Use `p.Go`, not `go`.
- Write output to `p.Stdout`.
- Don't busy-loop without blocking. The VM has one CPU, so a goroutine that never blocks or calls into the runtime can starve the others, and it keeps your Mac's core at 100%.

---

## 8. How it works inside

### Boot sequence (bare metal, arm64)

```
Parallels (`board/virt`) (HVF) → loads bin/godeep-arm64/godeep-virt.img with DTB in x0, jumps to entry_arm64.s
  → board/virt entry_arm64.s: self-relocation, optional EL2→EL1 drop, DTB copy, early identity map
  → board/virt Hwinit0 (kernel/pgtable): 4-level 48-bit page tables
  → godeep runtime start (arch/arm64) → board/virt Hwinit1: caches, generic timer, PL011 UART,
                                 GICv3 + timer-based idle, DMA region, ramfb, PSCI power-off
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
| `RamStart`, `RamSize` | Go heap at `0x40000000`, 3.5 GB (top 512 MB of `-m 4G` at `0x1_2000_0000` is the DMA region) |
| `Hwinit0` | 4-level 48-bit page tables (`kernel/pgtable`) |
| `Hwinit1` | enables caches, the generic timer, the PL011 UART, the GIC and the idle hook |
| `Nanotime` | reads the arm64 generic timer |
| `Printk` | sends runtime output (`println`, panics) to the UART (and `ramfb` when present) |
| `InitRNG`, `GetRandomData` | AES-CTR DRBG; seeded from boot counter early, then mixed with 64 bytes of host entropy once `drivers/virtio/rng` starts (`lsdev rng0`) |
| `Exit` | PSCI `SYSTEM_OFF`, which is why `halt` closes Parallels |

Two details are worth knowing:

- **Idle sleeps instead of spinning.** When every goroutine is blocked, the Go runtime calls the board's idle hook with the next timer deadline. godeep arms the CPU's virtual timer for that deadline and executes `WFI` (wait for interrupt). Under HVF, Parallels puts the virtual CPU to sleep until the timer fires. An idle godeep VM uses about 1.5–2% of one Mac core; without this it used 100%.
- **Entropy at boot.** Before `drivers/virtio/rng` initializes, the DRBG is seeded only from the boot-time counter. On Parallels `virt`, `virtio-rng-device` mixes real host entropy shortly after boot (`lsdev rng0` reports `seeded crypto/rand`). On `board/applem1`, hardware entropy isn't wired yet.

### A keystroke's journey

```
you press 'p'
  → Parallels puts the byte in the virtual PL011 serial port (COM1 on amd64)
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
| `programs/sh/` | the shell and its builtins (`ps.go` is the `ps` command) |
| `programs/initd/` | PID 1 |
| `board/virt/` | arm64 board: RAM layout, PL011 serial driver, timer, idle, RNG, power-off |
| `board/hosted/console.go` | the same interface on top of macOS stdin/stdout |

---

## 9. Project layout

```
cmd/godeep/          bare-metal entry point (built with GOOS=godeep GOARCH=arm64)
cmd/godeep-hosted/   host entry point (normal Go)
kernel/              portable core: never imports board/*
  proc/              processes, goroutine inspection
  tty/               console line discipline, cursor editing, history
  prog/              registry of built-in programs
  dev/               supervised device manager (devmgr)
  irq/               oneshot interrupt bridge
  dma/               DMA allocator outside Go heap + IOMMU interface
  mmio/              Regs interface (Window on hardware, Fake for host tests)
  fdt/               device-tree parser (ranges, phandles, early scan)
  pgtable/           allocation-free 4-level 48-bit ARM64 page tables
  block/             block devices, GPT/MBR partitions, cached Reader/Writer
  vfs/               per-Proc volume namespace (VOLUME:PATH)
  cap/, netdev/      capability interfaces (cap.Net) and NIC abstraction
  input/, klog/      HID/pointer events, keymaps, 64 KB kernel log ring
  rtkit/             Apple RTKit coprocessor protocol engine
drivers/             portable host-tested drivers (apple, broadcom, arm, virtio, pci, nvme, sdhci, hda, usb/xhci, simplefb, parallels/fwcfg)
fs/                  memfs, fat (FAT16/32 read/write), ext4 (read-only), ninep (read/write), rofs
net/                 netstack (gVisor TCP/IP + DHCP + DNS), hostnet (hosted cap.Net)
programs/            initd, sh, sshd (SSH + SFTP v3), wasm (wazero WASI), coreutils, hello
examples/wasm/       sample WASI preview 1 Go programs
board/virt/          Parallels (`board/virt`) arm64 board  (//go:build godeep && arm64 && !applem1), the default
board/applem1/       Apple M1 Pro MacBook Pro board (//go:build godeep && arm64 && applem1)
board/hosted/        host-OS shims          (//go:build !godeep)
tools/               mkimage, mkdisk, pdcheck, hot, fakem1n1, m1n1boot, ninepd, scripts
assets/logo/         the godeep logo in every size: .icns (Mac), .ico (Windows, favicon), PNGs (make logo)
goos-godeep-goarch-arm64/  the GOOS=godeep GOARCH=arm64 Go fork (runtime, net, os, syscall)
docs/                design, driver, SSH, two-computer, and Mac bring-up docs (see docs/README.md)
CLAUDE.md, GEMINI.md rules and notes for AI-assisted development
```

### Make targets

| Command | What it does |
|---|---|
| `make test` | `go vet -stdmethods=false ./...` + `go test ./...` on the host |
| `make macapp` | build and run godeep as a Mac/Linux process (with `sshd` on `:2222`); also builds `bin/darwin-arm64/GoDeep.app` with the godeep icon |
| `make logo` | regenerate every logo/icon from `godeep_logo.png` (`tools/mklogo` → `assets/logo/`, the desktop bar, the website, `logrecv`) |
| `make everywhere64` | build `godeep-hosted` for every 64-bit GOOS/GOARCH Go supports (`bin/<os>-<arch>/`), plus both bare-metal images (`docs/BinBuilds.md`) |
| `make kernel` | build `bin/godeep-arm64/godeep-$(BOARD).elf` with the `GOOS=godeep` toolchain |
| `make image` | build arm64 Linux-style Image (`bin/godeep-arm64/godeep-virt.img`; `BOARD=applem1` for the Mac) |
| `make parallels` | build, then boot in Parallels (arm64 Image + DTB on HVF by default; `EL2=1`, `BOOT=elf`, `ACCEL=tcg`, ``) |
| `make hot` | `make parallels` with automatic rebuild and clean reboot on `.go`/`.s` changes |
| `make check` | boot the GoDeep VM and run every Parallels functionality test (`tools/pdcheck/parallels.steps`, ssh, then the desktop visual scenario; `LOOK=0` skips the scenario). `make check-parallels` is the same command |
| `make parallels` | boot `bin/godeep-arm64/godeep-applem1.img` on Parallels `sbsa-ref` via `tools/fakem1n1` (TCG) |
| `make check-applem1` | headless Mac image boot + fault-screen tests (stages 1 & 3) |
| `make native` | host tests + Mac image + `check-applem1` + install to the Mac's godeep ESP (`DRY=1` to preview) |
| `make keys` | generate/copy dev SSH keys into `programs/sshd/keys/` (gitignored) |
| `make ssh` | SSH into godeep on `127.0.0.1:$(SSH_PORT)` (supports `CMD='...'`) |
| `make wasm` | build `examples/wasm/*` for WASI preview 1 → `bin/wasm/*.wasm` |
| `make push` | `scp` `bin/wasm/$(WASM).wasm` into godeep `ram:/` |
| `make stop` | from another terminal: power godeep off cleanly, falling back to killing Parallels |
| `make kill` | from another terminal: kill Parallels immediately |
| `make clean` | delete `bin/` |

Development loop: write code, run `make test` (plus `go test -race -count=50 ./<pkg>`), try it with `make macapp`, then confirm on Parallels with `make check`.

---

## 10. Troubleshooting

| Symptom | Fix |
|---|---|
| `make kernel`: `go: no such file` / wrong toolchain | The godeep toolchain isn't at `goos-godeep-goarch-arm64/bin/go`. Build it with `make goos-godeep-goarch-arm64` or pass `GODEEP_GO=...`. |
| `-accel hvf` error (e.g. `HV_UNSUPPORTED`, `HV_DENIED`) | HVF needs an Apple Silicon Mac and a Parallels with the hypervisor entitlement (Homebrew's has it). Elsewhere, use `make parallels`. |
| `make parallels` is slow to boot | Expected: your Mac emulates the x86 CPU. Use the default arm64 target for daily work. |
| The VM uses a full CPU core while idle | Under HVF this is a Parallels 11.1.x bug that fires after a device interrupt; godeep avoids it by polling the UART there (see `docs/DriverModel.md`). Otherwise, check that `board/virt` sets `godeep.Idle = idle` and that Parallels uses `gic-version=3`. |
| ^C quit Parallels instead of stopping my program | You ran Parallels by hand without `signal=off`. Use `make parallels`. |
| Can't exit Parallels | **Ctrl-A**, then **X**, or type `halt`. From another terminal: `make stop` (or `make kill`). |
| `make stop` says "no response from the guest" | Expected on `ARCH=amd64`: godeep doesn't handle the x86 (ACPI) power button yet, so it falls back to SIGTERM. On arm64 it means godeep is hung; the fallback still stops Parallels. |
| A process won't die after `kill` | One of its goroutines ignores `ctx` (see section 6). `ps -g PID` shows where it's stuck. |
| Debugging a crash during boot | Check the serial console output and `bin/parallels/look/latest/report.md` from `make parallels`. |

---

## 11. Roadmap

See [`docs/architecture.md`](docs/architecture.md) for the original plan and current status:
- **Phase 1 ✅:** boots on Parallels `virt` (arm64, HVF), Parallels `microvm` (amd64), hosted macOS/Linux, and natively on Apple M1 Pro (`board/applem1`, with framebuffer console, keyboard, trackpad, WFE idle, and watchdog).
- **Phase 2 ◐:** `proc`, `cap.Net`, `vfs`, and `klog` are built; `ipc` (named ports) and narrower per-process capability scoping remain.
- **Phase 3 ◐:** per-Proc volume namespace (`ram:`, `host:`, block disks/partitions), writable `memfs`/`fat`/`ninep`, read-only `ext4`, and rich shell builtins are built; `/proc` and shell pipes (`ls | cat`) remain.
- **Phase 4 ✅ (Parallels) / ◐ (Mac):** DMA, IRQ bridge, `devmgr`, PCIe/NVMe (read/write), xHCI USB (keyboard, mouse, hubs, mass storage, CDC-ECM Ethernet), virtio-net/rng/9p, gVisor TCP/IP + DHCP/DNS/TLS, `sshd` + SFTP, and `ramfb`/`simplefb` work on Parallels; Apple Silicon native drivers are written for nearly every block (UART, AIC2, DART, ASC/RTKit, SMC, ANS2, DWC3, PCIe, DCP, AGX, Wi-Fi/Bluetooth, audio, camera, Neural Engine, Thunderbolt, …) but mostly not yet booted natively; status in [`docs/TargetMyMac.md`](docs/TargetMyMac.md) §2 and §3.6.
- **Phase 5 ✅:** dynamic WASI preview 1 WebAssembly programs run as ordinary Procs via `wazero` (`programs/wasm`), pushed via SFTP or run straight from `host:`.
- **Phase 6 ◐:** panic containment is built; per-process resource quotas and arm64 SMP bring-up (`-smp > 1`) remain.

Documentation (full index in [`docs/README.md`](docs/README.md)):
- [`docs/DriverModel.md`](docs/DriverModel.md): driver rules, DMA, interrupt bridge, device manager, RTKit
- [`docs/TargetMyMac.md`](docs/TargetMyMac.md): Apple M1 Pro hardware inventory, Go driver coverage, native boot status, and milestones
- [`docs/PartitioningMac.md`](docs/PartitioningMac.md): carving out a godeep boot entry + `GODEEPDATA` partition next to macOS and Omarchy
- [`docs/Using2Computers.md`](docs/Using2Computers.md): tethered two-machine dev workflow (Windows/WSL2 host + Mac target via m1n1)
- [`docs/SSHServer.md`](docs/SSHServer.md): `sshd`, networking, SFTP, WASM loading, and serial-SSH bridge
- [`docs/ReUsingGVisor.md`](docs/ReUsingGVisor.md): networking, filesystems and which "syscalls" are worth building
- [`docs/GoGpuSupport.md`](docs/GoGpuSupport.md): options for display and GPU compute
