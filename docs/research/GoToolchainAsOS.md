# Using the Go toolchain, std library and runtime as the OS

Source: a Gemini conversation (2026-12-06), asked to offer at least five more ways to use the Go toolchain, standard library, and runtime for the ordinary work of an operating system, kernel, and boot loader. Gemini could not open the repository, so the suggestions are generic. Each one below keeps the suggestion and adds where godeep stands against the rules in `CLAUDE.md`.

**done** means godeep already does this. **fits** means it is worth doing inside those rules. **conflicts** means the suggestion as written breaks a rule. A few items are split: one use is already in place or worth doing, and another use is not.

The five **fits** items to try first are at the end.

## Index

| Status | OS job | Go piece |
|---|---|---|
| **done** | Firmware and dev keys in the image | `//go:embed` |
| **done** | Pin `.text` | `-ldflags=-T`, `-R` |
| **fits** | Std-only compiler directives | `-gcflags=-std` |
| **done** | Trap handlers and pre-MMU code | `//go:nosplit`, `//go:nowritebarrierrec` |
| **done** | Scheduler latencies | `runtime/metrics` via `fs/procfs` |
| **fits** | Crash trace ring | `runtime/trace.FlightRecorder` |
| **done** | A fault kills one Proc | `debug.SetPanicOnFault` is the wrong layer; `faultPanic` already does it |
| **conflicts** / **fits** | Load a program / parse an image | `debug/elf`, `debug/dwarf` |
| **done** | Symbolize a Proc panic | `runtime.CallersFrames` |
| **fits** | Parse hardware tables | `encoding/binary` |
| **done** | Process groups and kill | `context.Context` |
| **done** | Per-Proc accounting | `runtime/pprof` labels |
| **fits** | Inode and dentry caches | `weak.Pointer`, `runtime.AddCleanup` |
| **fits** | Local servers between Procs | `io.Pipe`, `net.Pipe` |
| **fits** / **conflicts** | Read a partition / a RAM disk | `io.ReaderAt`, `io.WriterAt` |
| **done** | Filesystem tests on the host | `testing/fstest.TestFS` |
| **fits** | Register maps | `go generate` |
| **fits** | Timer and watchdog policy | `testing/synctest` |
| **conflicts** | Simulated hardware on the host | build tags |
| **fits** | Signed `latest` slot | `crypto/ed25519` |
| **done** | Entropy before drivers | `crypto/rand`, fed by `kernel/entropy` |

## Boot image assembly

### Firmware and keys in the image — done

`//go:embed` of DTBs, stage-2 payloads, and default configs into `.rodata`. Done for firmware (`drivers/broadcom/brcmfmac/firmware.go`, `btbcm/firmware.go`) and dev keys. DTBs come from the boot loader (m1n1 / `tools/efiboot/mkdtb`), not from the image.

### Pin `.text` and the entry — done in part

`-ldflags="-T <addr> -E <entry>"` to pin `.text` and the entry symbol. `cmd/godev/build.go` links with `-T <board textStart> -R 0x1000`. The entry comes from the board's assembly, not from `-E`.

### Std-only directives — fits

`-gcflags=<pkg>=-std` unlocks directives the compiler otherwise reserves. Only for `board/*`. Core packages stay host-buildable and free of `unsafe`.

### Trap handlers — done

`//go:nosplit` and `//go:nowritebarrierrec` on trap handlers and pre-MMU code. In the runtime fork (`goos-godeep-goarch-arm64/src/runtime/*_godeep*`) and in `board/*` entry code.

## Telemetry and crash dumps

### Scheduler metrics — done in part

A synthetic `/proc` from `runtime/metrics`. `fs/procfs`, `smpstress`, and `board/applem1/smpwatch_godeep.go` read scheduler latencies from `runtime/metrics`. This is the real runtime, not a stand-in tree.

### Flight recorder — fits

`runtime/trace.FlightRecorder` as a ring buffer, flushed on panic or watchdog to a raw partition or UART. Natural home: `kernel/pstore` (survives warm reset) or a `GODEEPDATA` blob, readable with `go tool trace`. That covers hangs that are machine-wide today (`docs/os/UnderstandingGoRoutineFailure.md`). Anything kept between boots goes in SQLite, so store the dump there, or in pstore for the crash itself.

### Faults contained to one Proc — done differently

`debug.SetPanicOnFault(true)` plus `recover()` per supervised proc. godeep turns every synchronous CPU fault into a panic in the runtime (`faultPanic` → `runtime·godeepFault` → `sigpanic`), and `p.Go` contains it to the Proc.

## Loading and symbolization

### ELF and Mach-O loader — conflicts as a module loader, fits for parsing images

An in-kernel ELF or Mach-O loader for a stage-2 or for loadable modules. There is no dynamic loading: every program is compiled into the image. Parsing firmware and boot images fits (`tools/mkimage`, `tools/m1n1boot`).

### Symbolized panics — done

Self-symbolizing panics with `runtime.CallersFrames`. `kernel/proc/proc.go` symbolizes a Proc's panic stack. Embedded DWARF is unnecessary; the Go pclntab is already in the image.

### Parsing hardware tables — fits

`encoding/binary` (and `unsafe.Slice`) over MMIO or DMA buffers. Parsing is pure logic and host-testable. Register access stays single 32-bit atomics on `mmio.Regs`. `unsafe` stays in `board/*`, `kernel/dev`, `kernel/mmio`, and `kernel/dma`.

## Process groups, accounting, caches

### Process groups — done

A `context.Context` tree as the process-group hierarchy. That is the process model: `proc.Proc`, and kill is cancel.

### Accounting — done

Per-service attribution with `pprof.Labels`. `kernel/proc` labels every Proc's goroutines with `pid` and `proc`. `ps` reads those labels.

### Weak caches — fits

`weak.Pointer` and `runtime.AddCleanup` for inode, dentry, and handle caches. Candidates: `kernel/vfs`, `fs/ext4`, `fs/sqlfs`. Cleanup must not touch hardware from the cleanup goroutine. Send the work to the goroutine that owns the driver.

## IPC and block interfaces

### Local pipes — fits

`net.Pipe` and `io.Pipe` so `net/http`, RPC, and TLS servers talk locally. Fits beside `ipc.Port`: a cheap way to run standard-library servers between Procs without the netstack. A cross-core hand-off of a small write costs an SGI wake-up each time.

### Block devices as `ReaderAt` / `WriterAt` — fits; a RAM disk conflicts

`kernel/block` has its own `Writer`, `Flusher`, and `Discarder` interfaces. Adapters to `io.ReaderAt` and `io.WriterAt` would let standard-library code (`archive/zip`, `debug/elf`) read partitions directly. A RAM-disk driver conflicts: no RAM disks.

### `testing/fstest` — done

`testing/fstest.TestFS` on the host, for `fs/memfs`, `fs/synth`, `fs/procfs`, and `fs/ninep`. Only pure-logic filesystems. Disk filesystems are tested on real volumes.

## Testing

### Generated register maps — fits

`go generate` register maps from SVD, JSON, or device-tree bindings. Typed accessors over `mmio.Regs`. Apple's ADT (`kernel/adt`) and Linux bindings are possible sources.

### Virtual-clock tests — fits for pure logic

`testing/synctest` for timers, watchdogs, and IRQ-to-goroutine wakeups. Fits for timer wheels, retry and backoff, and watchdog policy. An IRQ inside a bubble is a stand-in for hardware, so it does not fit driver behaviour.

### A simulated hardware backend — conflicts

Build tags that swap in a simulated hardware backend on the host, then `-race` or `-fuzz`. That breaks the no-fakes rule (`tools/nofakes`). Fuzz and race-test the pure parsers (`apps/sshd` `FuzzPreAuth`). Hardware code is tested on Parallels or the Mac.

## Verified boot and entropy

### Signed images — fits

`crypto/ed25519` to verify kernel images or updates in a Go stage-2. Fits `make push`, GoOutside, and the `stable` / `latest` slots: sign on the dev station, verify before booting `latest`. The suggestion's hot-loaded Wasm modules are moot; the WASM runtime was removed 2026-11-28.

### Hardware entropy — done in spirit

Feed a hardware TRNG (ARM `RNDR`) into `crypto/rand` early in boot. `kernel/entropy` seeds the DRBG from `/chosen/rng-seed` and CPU jitter before any driver or sshd (`board/virt/rng.go`). `RNDR` is a possible third source where the CPU implements it. Check `ID_AA64ISAR0_EL1.RNDR` first. Not yet checked on the M1 Pro or on Parallels.

## Try these first

1. Flight recorder dumps on panic or watchdog, through `kernel/pstore`, then `go tool trace`.
2. A signed `latest` slot (`ed25519`) for `make push`.
3. `io.ReaderAt` / `io.WriterAt` adapters over `kernel/block`.
4. `weak`-pointer caches in `kernel/vfs` and the filesystems.
5. `go generate` register maps for new drivers.
