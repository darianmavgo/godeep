# Dev tools for godeep: Delve, `go test`, and the `go` command

What it takes to use Go's own developer tools on godeep: the Delve debugger, `go test`, and every other `go` command and help topic. Each is assessed in up to four places: the hosted build, godeep on Parallels driven from the Mac, native godeep on this M1 Pro, and ported to run inside godeep.

Status: assessment, 2026-11-30. Part 1's Parallels findings come from a **live probe** (§1.2), not from reading docs. Source references are to Delve `29f0728` (2026-11-21).

## TL;DR

| Rung | What you get | Cost | Status |
|---|---|---|---|
| **0. Delve on hosted godeep** | full Delve (`dlv debug ./cmd/godeep-hosted`, `dlv test ./kernel/proc`) on everything that's host-buildable | none | works today |
| **1. Delve over Parallels' GDB stub** | live, whole-VM debugging of the bare-metal kernel from the Mac: all goroutines with their godeep `pid`/`proc` labels, source lines, breakpoints | a debug ELF (drop `-s -w`) + a ~40-line Delve patch | **proven 2026-11-30**: patched Delve listed all 87 goroutines with labels and source lines (§1.2) |
| **2. `dlv core` post-mortem** | inspect a crashed or hung godeep (Parallels or native) on the Mac afterwards | godeep writes a Delve-format ELF core to GODEEPDATA / over GoOutside (M) | Delve's core reader already accepts it with no changes (§1.4) |
| **3. Live native debugging** | breakpoints on the Mac itself | in-kernel GDB stub or a goroutine-level Delve backend (XL), or m1n1's hypervisor + a second computer | design only |
| **`go test` on Parallels** | real `GOOS=godeep` test runs on 8 cores | `go test -exec` wrapper (M) | design (§2.2) |
| **`GOOS=godeep go vet`** | vet the bare-metal build, not just the hosted one | a Makefile line (XS) | **already finds problems** (§3.1) |

The most important constraint: **this Mac can't debug itself.** While godeep runs natively, macOS isn't running, so there is no "from the dev Mac" on native. Native debugging is either post-mortem (rung 2), inside godeep (rung 3), or from a second machine through m1n1 (out of scope: `mac-only-scope`).

---

## 1. Delve × godeep

### 1.1 How Delve works, and where godeep breaks its assumptions

Delve has three ways in:

- **Native backends** (ptrace on Linux, debugserver on macOS), which launch or attach to an OS process.
- **`gdbserial`** (`pkg/proc/gdbserial`), which speaks the GDB remote protocol to debugserver, lldb-server or rr.
- **Core files** (`pkg/proc/core`).

Above all three, Delve reads goroutines straight from Go runtime memory (`runtime.allgs`) using the binary's DWARF (`proc.GoroutinesInfo`, `pkg/proc/variables.go`). On arm64 it finds the current goroutine in **R28**, which doesn't depend on the OS.

godeep conflicts with this in five places:

| Delve assumption | godeep reality | Consequence |
|---|---|---|
| a process with OS threads | one address space, one "thread" per CPU core | maps cleanly: Delve's threads are vCPUs (Ms), and goroutines come from `allgs` as usual |
| DWARF in the binary | `GODEEP_LDFLAGS ?= -s -w ...` (Makefile) strips DWARF and symbols; `-trimpath` | build a **debug ELF** (drop `-s -w`). The boot Image is byte-identical either way (16,269,312 bytes both ways on 2026-11-30: DWARF isn't in a loadable segment), so debug builds cost nothing at runtime. Use Delve's `substitute-path` for `-trimpath` |
| `bi.GOOS` is `linux`/`darwin`/`windows`/`freebsd` | `GOOS=godeep` | `loadBinaryInfo` (`pkg/proc/bininfo.go`) only knows those four. Tell Delve it's `linux`/`arm64` (ELF, R28 for `g`), or add `godeep` to the ELF case (1 line) |
| `gdbserial` binary info uses the *host's* GOOS | host is darwin, target is an ELF | `newProcess` (`gdbserver.go`) calls `NewBinaryInfo(runtime.GOOS, ...)`, which on the Mac means a Mach-O loader. It must be overridden |
| the debugged program is paused while stopped | stopping a core stops the kernel on it | fine under a hypervisor (it stops every vCPU); fatal from inside godeep (§1.5) |

### 1.2 Parallels: live probe (2026-11-30)

**Parallels has a GDB stub.** `prlctl guest-debugger GoDeep --port 9099` makes `prl_vm_app` listen on `127.0.0.1:9099`. It's Parallels' `CGdbServer`/`CVmDebugServer`, with an `org.gnu.gdb.aarch64` target description. It records `<DebugServer><Port>9099</Port>` in `config.pvs` and goes away when the VM stops. `prlctl debug-dump` also exists: it writes a whole-VM ELF memory dump (untested here; it would be as large as the VM's RAM).

What the stub supports, from the lldb packet log against the running kernel:

| Packet | Stub reply | Delve's use |
|---|---|---|
| `qSupported` | `PacketSize=3ff;qXfer:features:read+` | packet size, `target.xml` |
| `qXfer:features:read:target.xml` | core.xml + fpu.xml (x0–x30, sp, pc, cpsr, v0–v31) | register names ✅ |
| `QThreadSuffixSupported` | empty (unsupported) | falls back to `Hg<tid>` ✅ |
| `QListThreadsInStopReply` | empty | tolerated (`handshake` accepts an empty reply) ✅ |
| `x` (binary memory read) | empty | falls back to `m` ✅ |
| `qHostInfo` / `qProcessInfo` | `ostype:darwin;vendor:apple;pid:1` | harmless |
| `vCont?` | `vCont;c;C;s;S` | continue/step ✅ |
| `qfThreadInfo` | 8 threads = the VM's 8 vCPUs | ✅ |
| `m`, `p`, `Z0`, `Z1` | memory, single registers, software and **hardware** breakpoints all work | ✅ |
| `qXfer:auxv:read` | **no reply**: the connection stalls | ✗, must not be sent (bare metal has no auxv) |
| `g` (all registers) | answers, but Delve decodes it as PC = 0 | use `p` instead |

**Results with lldb** (`/usr/bin/lldb`, `gdb-remote 127.0.0.1:9099`, unstripped `bin/godeep-arm64/godeep-virt.elf`):

- Connecting halts the VM. All 8 vCPUs sit at `0x405ed208` = `board/virt.wfi` (`idle_arm64.s:29`).
- A software breakpoint on `godeep/apps/sh.uptime` (`0x4052cff0`) was hit when `make ssh-parallels CMD=uptime` ran, with a full 6-frame backtrace. The ssh command then completed normally ("up 1m4s").
- Memory reads at kernel addresses are correct: `runtime.allglen` = `0x6a` (106 goroutines). Beware: lldb's own `memory read` of BSS symbols shows zeros, because it reads the ELF file, not the VM. Raw `m` packets are right.
- Raw single-steps (`vCont;s:N`) advance. One lldb `thread step-inst` from a breakpoint site didn't (PC stayed on the breakpoint). Not investigated.

**Results with Delve.** A patch in a scratch clone added `gdbserial.GdbRemoteConnect(addr, elf, "linux", "arm64")`, about 40 lines all told:

1. a connect entry point that reuses `newProcess(nil, true)` + `Dial`, with `NewBinaryInfo("linux","arm64")` instead of the host's darwin;
2. `regnames.BP = "x29"` and `LR()` falling back to `x30` (Delve hard-codes debugserver's `fp`/`lr`; the stub uses standard GDB names);
3. a `bareMetal` flag that skips `readAuxv` in `EntryPoint` (static ELF, entry 0);
4. send `?` before `initialize`. The stub leaves the VM running until asked. lldb sends it, Delve's attach doesn't, so without it every read returns `E0`;
5. `gcmdok = false`, so registers are read one at a time with `p`.

With all five, Delve attached, saw 8 threads (each at `godeep/board/virt.wfi`, running g0, so no user goroutine, which is correct for idle cores), and listed **87 goroutines with godeep's labels and source lines**:

```
g8    pid=0   proc=irq              godeep/board/virt/board.go:98   board/virt.serviceInterrupts
g17   pid=0   proc=uart0            godeep/board/virt/console.go:75 board/virt.NewConsole.func2
g18   pid=1   proc=devmgr           godeep/kernel/dev/dev.go:260    kernel/dev.(*Manager).Start.func1
g37   pid=6   proc=drv/fbcon        godeep/drivers/simplefb/driver.go:25
g39   pid=18  proc=sshd             gvisor.dev/.../gonet/gonet.go:291
g51   pid=5   proc=drv/pcie@2300000 godeep/drivers/pci/pci.go:547
```

The VM resumed on detach (`uptime` over ssh answered afterwards). Not yet tried through Delve: breakpoints, stepping, `print` of variables, and the `dlv` terminal/DAP front ends. All of them run on the same `proc.Target` that worked here.

**What to build** (rung 1, size S):

- **godeep:** a `make debug-elf` (or `DEBUG=1`) that keeps `bin/godeep-arm64/godeep-$(BOARD).debug.elf` unstripped alongside the stripped kernel, plus a `make dlv-parallels` that runs `prlctl guest-debugger` and connects.
- **Delve:** the 5 changes above, behind a `dlv connect --gdbremote HOST:PORT --exec ELF --os linux` style flag, maintained as a small patch or proposed upstream ("attach to a bare-metal GDB stub"). The `goroutines -with label pid=N` filter already exists (`pkg/terminal/command.go`), so `ps`-style views come free.
- **Whole-VM stop is safe:** the guest clock pauses with the vCPUs. Expect the network peers (ssh, GoOutside) to time out during long stops.

### 1.3 Native, from this Mac: not possible

When godeep runs on the M1 Pro, there is no macOS to run Delve. The options:

| Option | How | Verdict |
|---|---|---|
| m1n1 hypervisor + second computer | m1n1 runs godeep as a guest. Its Python proxy (`hv`) has a GDB server. The dev machine runs Delve over USB-C (a two-computer workflow, dropped 2026-11-26) | works in principle, using the same patched `gdbserial` as Parallels. **Needs a second computer**, out of scope |
| post-mortem | rung 2 (§1.4) | **recommended** |
| inside godeep | rung 3 (§1.5) | XL |

### 1.4 Post-mortem: `dlv core` (Parallels and native)

Delve already reads a **platform-independent core**: an ELF whose notes carry a `"Delve Header"` (`DelveHeaderNoteType = 0x444C5645`, text `goos/goarch`, pid, entry point) and one `DelveThreadNodeType` note per thread (registers by name). Loaders: `pkg/proc/core/delve_core.go` and `readLinuxOrPlatformIndependentCore` in `linux_core.go`; the writer is `pkg/proc/dump.go`. Because the header names the OS, godeep can write `linux/arm64` and get **zero Delve changes**.

What godeep would do (size M):

- **On a fault screen, a throw, a watchdog bite, or a shell `coredump` command:** stop the other cores (an IPI, SGI 0 as SMP already uses), save each core's registers, and write `PT_LOAD` segments for the Go heap, BSS/data and the goroutine stacks. Heap spans are enough; the DMA region and MMIO stay out.
- **Where:**
  - Parallels: over GoOutside (a new stream type next to `StreamLog`/`StreamFrame`), or to `ram:` then fetched.
  - Native: to `GODEEPDATA:/godeep/core` (FAT32, readable from macOS after reboot), using the same path as `kernel/logd.go`'s `log.txt`.
- **On the Mac:** `dlv core bin/godeep-arm64/godeep-applem1.debug.elf core`.

Caveats:

- The writer must not allocate after a fault and must cope with a heap the fault may have corrupted. It's best written as a dumb memory walker, the way `lateFault` is.
- `prlctl debug-dump` may give Parallels a ready-made whole-VM dump; it would need converting (adding the Delve notes).

### 1.5 Delve ported into godeep (live native)

Running Delve's `pkg/proc` + terminal inside godeep, as a shell program that debugs other Procs:

| Need | godeep answer | Size |
|---|---|---|
| read target memory | same address space: plain loads. Needs `unsafe` in a new kernel package (`kernel/debug`), an exception to the rule that `unsafe` stays in `board`/`dev`/`mmio`/`dma` | S |
| DWARF | load the debug ELF from GODEEPDATA (tens of MB; `debug/dwarf` is pure Go) | S |
| goroutine list, stacks, variables | Delve's own code, reading `allgs` in place | M (port `proc.Target` to an in-process memory backend) |
| breakpoints | patch `BRK #imm` into text (text pages must be writable + I-cache maintenance); the BRK exception arrives through `godeepFault` (`runtime/sigpanic_godeep.go`) | L |
| stop **only** the goroutine that hit it | a Go-fork runtime hook: from the trap frame, save the context and park that `g` (not its core), then resume it later by re-executing or emulating the displaced instruction | XL |
| the debugger keeps running | it runs on other cores. **Needs SMP**. On the Mac every core starts at boot as of 12-04 (not yet booted that way; `godeep.nosmp` stays on one) | — |

**Can't be debugged this way:** the runtime, the scheduler, interrupt paths, and anything holding a lock the debugger needs. Goroutine-level stops are a better fit for godeep ("a Proc is a group of goroutines") than whole-machine stops, but they're a research project.

The cheaper middle step is an **in-kernel GDB stub**, `kernel/gdbstub`, serving the protocol of §1.2 over TCP or GoOutside:

- **Whole-machine stop:** the trapped core holds the others in an IPI loop while one core serves packets by polling the NIC. Size L.
- **It gives native the same Delve experience as Parallels**, but only from a second machine, so on this setup it mostly helps Parallels runs without a hypervisor stub.

### 1.6 Delve summary

| Where | Changes: Delve | Changes: Go fork | Changes: godeep | Effort | Value |
|---|---|---|---|---|---|
| hosted | none | none | none | — | High (most code is host-buildable) |
| Parallels, live (stub) | gdbremote connect mode (5 changes, §1.2) | none | debug-ELF target, `make dlv-parallels` | S | **High**: the only live view of the real bare-metal kernel |
| Parallels, post-mortem | none | none | core writer (§1.4) | M | Med |
| native, from this Mac | — | — | — | impossible | — |
| native, post-mortem | none | none | core writer to GODEEPDATA | M | **High**: the native failure mode today is "photograph the screen" |
| native, m1n1 HV + 2nd machine | same as Parallels | none | none | S + hardware | High, out of scope |
| native, in-kernel GDB stub | same as Parallels | maybe (IPI stop hook) | `kernel/gdbstub` | L | Med (needs a 2nd machine) |
| native, Delve inside godeep | port `proc` to an in-process backend | trap-park hook | `kernel/debug`, writable text | XL | Med–High, research |

---

## 2. `go test` × godeep

Today `make test` runs `go vet` + `go test` on the **host** (darwin/arm64). Only pure-logic packages are tested on the host; there are no device fakes (`docs/Testing.md`). The board code and anything tagged `godeep` never run under test.

### 2.1 The obstacle

`GOOS=godeep go test -c ./pkg` builds a test binary. It can't boot, for two reasons:

- **Nothing links a board** (RAM layout, `Hwinit`, console). Boards are imported by `cmd/godeep`, not by test mains.
- **The output has to get out.** `os.Stdout` on bare metal is `Printk` to the console; there's no host filesystem or exit status.

### 2.2 Paths

| Path | How | Per run | Effort | Value |
|---|---|---|---|---|
| **host** (today) | `make test` | seconds | — | High, but blind to board and bare-metal behaviour |
| **Parallels, `go test -exec`** | `GOOS=godeep go test -overlay=$(tools/godeeptest overlay) -exec tools/godeeptest ./kernel/...`. The overlay adds a `zz_godeeptest_test.go` with `import _ "godeep/board/virt"`, so the test binary *is* a kernel. The exec wrapper: `mkimage` → `godeep.img` on the boot disk (as `make parallels` does), boot, read the serial socket until a `godeeptest: exit N` marker printed by an `os.Exit` hook before PSCI off, and exit N. Output streams back, so `-v`, `-run`, `-json` and `go test`'s caching all work | one VM boot per package (~5–10 s) | M | **High**: real `GOOS=godeep`, real cores (SMP races), real MMIO on Parallels' devices |
| **Parallels, no reboot: `kexec`** | the same test Image, pushed over SFTP/GoOutside to `ram:` and started with the shell's `kexec` (board/virt has it: `kexec ram:/t.img`). The test kernel prints its marker, then kexecs back into the stored dev kernel, or the wrapper reboots | ~2–3 s | +S on the above | High (faster loop) |
| **native, `-exec`** | the same wrapper with `board/applem1`: deploy via `make native deploy`, reboot through m1n1, results to `GODEEPDATA:/godeep/test/<pkg>.out`, read back on macOS after the next reboot | **two reboots** per batch | M | Med: batch-only; worth it for driver tests that need real Apple hardware |
| **inside godeep, as WebAssembly** (2026-12-23) | `go test ./pkg` in godeep's shell. Two Go runtimes can't share the address space, so `test` and `run` default to `GOOS=wasip1 GOARCH=wasm` there and each built program runs in wazero as a Proc of its own (`apps/gocmd/program_godeep.go`): `ps` shows it, `kill` and `-timeout` end it, its memory is capped at 1 GiB. The guest self test is `TestGoTest`. wazero interprets by default; `GODEEP_WASM=compiler` uses its compiler, with code pages from the board. Packages on `modernc.org/libc` (SQLite) don't compile for wasip1, and board code can't run this way. `docs/tooling/Toolchain.md` has the status | seconds to minutes | done, not yet run on a machine | High for pure logic |

### 2.3 Flags that change meaning on godeep

| Flag / feature | On godeep |
|---|---|
| `-race` | not available: the race detector needs cgo/TSan and a supported GOOS. Keep running `-race -count=50` on the host (CLAUDE.md rule) |
| `-cover` | coverage counters live in the binary. Without file I/O, `GOCOVERDIR` won't work; call `runtime/coverage.WriteMeta`/`WriteCounters` to an `io.Writer` (serial or GoOutside) and rebuild the files on the host for `go tool covdata` (S) |
| `-fuzz` | the fuzzing coordinator starts worker *processes* (`os/exec`): not on godeep. Fuzz on the host (as `apps/sshd` `FuzzPreAuth` does) |
| `-bench` | works through `-exec` and is the main reason to bother: real timings without macOS in the way (`burn`, pipes, IRQ latency) |
| `-timeout` | the wrapper must kill the VM: a hung kernel can't time itself out (no preemption, CLAUDE.md) |
| `-parallel`, `-cpu` | meaningful: set `GOMAXPROCS` to the VM's cores (8 on Parallels) |

---

## 3. The `go` command, used for godeep

Columns:

- **From the dev Mac:** cross-targeting (`GOOS=godeep`) or remote-driving godeep.
- **Ported:** running inside godeep.
- **Effort:** of the godeep-specific work, XS–XL.

### 3.1 Commands (19)

| Command | From the dev Mac | Ported into godeep | Value (Mac / ported) | Effort (Mac / ported) |
|---|---|---|---|---|
| `bug` | files an issue against Go itself; nothing godeep-specific | pointless (no browser hand-off; prints `go env`, which `go env` does) | Low / None | — / — |
| `build` | **what `make kernel` already is** (`GOOS=godeep go build ./cmd/godeep`) | compiling inside godeep: compile + link + file I/O (`GoToolchain.md` §1–2); running the result needs kexec | High (today) / High as the self-hosting goal | — / XL |
| `clean` | `go clean -cache`, as for any target | only once GOCACHE exists inside godeep | Low / Low | — / S |
| `doc` | works on godeep sources with `GOOS=godeep` | offline docs on the Mac with nothing else booted: read-only file I/O over `GODEEPDATA:/goroot` | Med / **Med (easy port)** | — / S |
| `env` | `GOOS=godeep go env` shows the fork's settings | diagnostics only | Low / Low | — / S |
| `fix` | static rewrites of godeep sources | needs the `go/analysis` driver + file I/O | Low / Low | — / M |
| `fmt` | as usual | gofmt is one process with file I/O: the **easiest port**, and `apps/edit` could format on save | Low / **Med** | — / S |
| `generate` | runs host tools (`tools/agxlayout` generates `agx/fw`): keep on the Mac | runs arbitrary commands (`os/exec`): no | Med / Low | — / L |
| `get` | as usual | needs HTTPS (have: netstack + TLS) + GOPROXY zips (no git needed) + writable GOMODCACHE | Low / Med (self-hosting) | — / M |
| `install` | **`go install` of godeep programs can't install into a running godeep**: programs are linked into the image. `go install` → image → kexec is the closest | "`go install` replaces the App Store" (README design question) needs a loader or a per-app kexec; WASM (`GOOS=wasip1`) is the honest version today | Med / High (vision) | M / XL |
| `list` | `GOOS=godeep go list -deps ./cmd/godeep` shows exactly what's in the kernel (size audits, finding stray `unsafe` or a bare `go`) | — | **High** / Low | XS / M |
| `mod` | as usual (`go mod tidy` must see the godeep-tagged files: `GOOS=godeep go mod tidy`, or `-e`) | module-graph work needs network + file I/O | Med / Low | XS / M |
| `run` | `go run -exec tools/godeeptest ./cmd/...` boots a one-off program on Parallels (same wrapper as §2.2) | needs build + exec of the result | **High** / Med | M (shared with test) / XL |
| `telemetry` | host matter | none: no reporting from godeep | None / None | — / — |
| `test` | **§2**: `-exec` on Parallels, batch on native | §2.2 last row | **High** / Med | M / XL |
| `tool` | **`go tool addr2line`/`objdump`/`nm` on the debug ELF** turn fault-screen PCs and `ps -g` addresses into source lines (tried: `0x405ed208` → `board/virt/idle_arm64.s:29`). **`go tool pprof`** on profiles from the `pprof` builtin (protobuf; expose `/debug/pprof` over GoOutside for `go tool pprof http://…`). **`go tool trace`** once `runtime/trace` output is streamed. `covdata` for §2.3 | `pprof` text modes are pure Go (`GoToolchain.md`); `addr2line` inside godeep could symbolize fault screens on the spot (with the debug ELF on GODEEPDATA) | **High** / Med | XS–S / S |
| `version` | `go version -m bin/godeep-arm64/*.elf` shows build settings and module versions in the kernel (works on the stripped ELF too: checked on `bin/godeep-arm64/godeep-applem1.elf`) | `runtime/debug.ReadBuildInfo` can do it in-kernel already | Med / Low | XS / XS |
| `vet` | **`GOOS=godeep go vet` checks the bare-metal build**, which `make test` never does (it vets the host build). Tried 2026-11-30 (`./kernel/... ./drivers/... ./board/virt/... ./apps/...`): 8 s, and it reports `possible misuse of unsafe.Pointer` ×15 in `board/virt` (MMIO, expected: add `-unsafeptr=false` for `board/*`), `github.com/pkg/sftp` failing to type-check for `GOOS=godeep` in test builds, and `apps/sh/fscmds_test.go`: `undefined: ninep.Serve` | needs the analysis driver + file I/O | **High** / Low | XS / M |
| `work` | as usual (`go.work` to develop the Go fork and godeep together) | — | Low / None | — / — |

### 3.2 Help topics (19)

| Topic | What it means for godeep | Value |
|---|---|---|
| `buildconstraint` | `godeep` is a known GOOS (`internal/syslist`), so `//go:build godeep` / `!godeep` select bare metal vs hosted (CLAUDE.md); `applem1` selects the Mac board | High (already central) |
| `buildjson` | `go build -json` / `go test -json` let the `-exec` wrapper parse results instead of scraping text | Med |
| `buildmode` | only `exe`. No `plugin`, `c-shared`, `pie`, `shared`; that's why programs are linked in | High (explains a constraint) |
| `c` | no cgo on godeep (`GOOS=godeep` has none); every C port is a Go rewrite (`port-from-best-source`) | High (explains a constraint) |
| `cache` | the host build cache works as usual. Inside godeep, GOCACHE needs writable file I/O (GODEEPDATA) | Low / Med (ported) |
| `environment` | `GOOS=godeep GOARCH=arm64 GOEXPERIMENT=simd` (Makefile `GODEEP_ENV`), `GOFLAGS` for `-trimpath`, `GOMAXPROCS` (the boot core count) | Med |
| `filetype` | `.s` files are how boards and the runtime fork add assembly (`entry_arm64.s`, `idle_arm64.s`); `.syso` could embed firmware blobs (an alternative to `//go:embed` for Wi-Fi firmware) | Low |
| `goauth` | private-module auth; only matters if `go get` runs inside godeep | Low |
| `go.mod` | one module (`godeep`); the fork is a separate toolchain, not a dependency | Low |
| `gopath` | legacy | None |
| `goproxy` | the proxy protocol is plain HTTPS GETs of `.mod`/`.zip` files, so a ported `go get` **doesn't need git** (netstack + TLS + `fs/fat` suffice) | Med (ported) |
| `importpath` | `godeep/...` paths are local; vanity paths irrelevant | Low |
| `modules` | as usual; `GOOS=godeep go mod tidy` keeps godeep-only deps | Low |
| `module-auth` | `go.sum` verification works identically when ported (pure Go, sumdb over HTTPS) | Low |
| `packages` | patterns such as `./kernel/...` drive `vet`/`test`/`list` for both targets | Med |
| `private` | GOPRIVATE for the fork if it is ever fetched as a module | Low |
| `testflag` | `-exec`, `-c`, `-json`, `-timeout`, `-cpu`, `-run` are the levers for §2 | **High** |
| `testfunc` | `Test`/`Benchmark`/`Example` run on godeep through `-exec`; `Fuzz` only on the host (§2.3) | Med |
| `vcs` | `-buildvcs` stamps the commit into the kernel (`go version -m`); `GOVCS` irrelevant to a ported toolchain using GOPROXY | Low |

---

## 4. Recommended next steps (smallest first)

1. **Debug ELF** (XS): keep `bin/godeep-arm64/godeep-$(BOARD).debug.elf` unstripped next to every kernel build. That unlocks `go tool addr2line`, `objdump` and Delve. Same Image, no runtime cost (§1.1).
2. **`make vet-godeep`** (XS): `GOOS=godeep go vet -unsafeptr=false` (or per-package) next to `make test`, and fix what it reports today (§3.1 `vet`).
3. **Delve over Parallels** (S): carry the 5-change `gdbserial` patch (§1.2) as `tools/dlv` or a fork branch; `make dlv-parallels` = `prlctl guest-debugger` + connect. Then confirm breakpoints, stepping and `print` through Delve.
4. **pprof over GoOutside** (S): `go tool pprof` straight against godeep.
5. **`go test -exec` for Parallels** (M): `tools/godeeptest` with the board overlay; then the `kexec` fast path. Also gives `go run -exec`.
6. **Core dumps** (M): the Delve-format core writer (§1.4) to GoOutside and GODEEPDATA. That's the native debugging story on a single Mac.
7. **Later:** coverage over GoOutside, an in-kernel GDB stub, and the goroutine-level in-kernel debugger (§1.5).

## Appendix: reproducing the probe

```sh
make parallels GODEEP_LDFLAGS="-T 0x40010000 -R 0x1000" LOOK=0   # unstripped ELF, same Image
prlctl guest-debugger GoDeep --port 9099                          # stub on 127.0.0.1:9099
lldb bin/godeep-arm64/godeep-virt.elf -o 'gdb-remote 127.0.0.1:9099' -o 'thread list'
#   (lldb) process plugin packet send m<addr>,8   # raw reads; lldb's own BSS reads come from the file
go tool nm bin/godeep-arm64/godeep-virt.elf | grep ' runtime\.allglen$'
echo 0x405ed208 | go tool addr2line bin/godeep-arm64/godeep-virt.elf
```

The Delve patch (`GdbRemoteConnect` + the 5 changes) was a scratch experiment and isn't in this repo; §1.2 lists every change it made.
