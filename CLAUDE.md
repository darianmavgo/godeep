# godeep

godeep is a kernel and OS written in Go where **Go's concurrency model is the process model**. It has no separate address spaces and no OS context switches:

| Classic OS | godeep |
|---|---|
| Process | `proc.Proc`: PID, root `context.Context`, a supervised goroutine group, capability table, stdio channels, accounting |
| fork/exec | `proc.Spawn(ctx, prog, args, caps)` |
| kill / signals | context cancel + `Signals` channel (cooperative, see Constraints) |
| Scheduler | the Go runtime scheduler (GMP); the kernel only adds policy and accounting |
| Syscalls | ordinary method calls on capability interfaces (`cap.File`, `cap.Net`, …) |
| IPC / pipes | typed channels; `ipc.Port` for named request/reply services |
| File descriptors | capability handles (unforgeable Go values that are passed in) |
| Drivers | one goroutine owns each device; IRQs are delivered as channel sends |
| Programs | compiled into the image and registered via `init()` and shell builtins (`programs/sh`) |

Isolation comes from the language: everything runs in one address space, and Go's memory safety stands in for the MMU. The kernel runs bare-metal on **`GOOS=godeep GOARCH=arm64`** (custom Go 1.27.4 fork in `goos-godeep-goarch-arm64`, with SMP support), with two bare-metal board targets:
- **arm64 on Parallels Desktop (`board/virt`, default)** — 8 cores via PSCI, UEFI `tools/efiboot` + DTB
- **arm64 on Apple M1 Pro (`board/applem1`)**, booted directly via m1n1 (`make native` / `make native install`)

The same core also builds as a **hosted** binary (`!godeep`) for macOS/Linux, which is used for fast development and tests.

Full roadmap: `docs/architecture.md`.

## Toolchain setup (one time)

- Host Go: `brew install go`
- Bare-metal Go (`GOOS=godeep GOARCH=arm64`):
  `git clone https://github.com/darianmavgo/goos-godeep-goarch-arm64 goos-godeep-goarch-arm64 && make goos-godeep-goarch-arm64`
- UEFI bootloader tools (Parallels): `brew install lld`

## Build

```
make test              # go vet ./... && go test ./... on the host (core packages must stay host-buildable)
make hosted            # build ./bin/godeep-hosted and run the kernel as a normal process
make kernel            # build bin/godeep-$(BOARD).elf with GOOS=godeep GOARCH=arm64
make image             # arm64 Linux-style Image (bin/godeep-$(BOARD).img) for Parallels efiboot / m1n1
make parallels         # build image + efiboot and boot the Parallels GoDeep VM
make parallelsmax      # Parallels at its max: host cores - 2, largest display mode, Retina, SMP + network
make hot               # auto-rebuild and reboot Parallels VM on .go/.s changes (starts tools/clipd)
make clipd             # macOS clipboard bridge (pbcopy/pbpaste <-> godeep on :5641)
make ssh-parallels     # ssh into godeep running in Parallels
make check-parallels   # headless Parallels integration check
make look [BOOT=1]     # visual check: drive the Parallels desktop, screenshots + bug report in bin/parallels/look/latest/ (skill: look)
make native            # host tests + Mac image + install to Mac ESP (no prompts; DRY=1 to preview)
make native install    # same as make native (single install, no confirmations)
make install           # install existing bin/godeep-applem1.img to Mac ESP without re-running tests
make keys              # dev SSH keys in bin/ssh, copied into programs/sshd/keys/ (gitignored)
make ssh               # ssh into hosted godeep on localhost:$(SSH_PORT)
```

## Layout

Full package/driver/tool tour: **`docs/Layout.md`** (read it before working in an unfamiliar subsystem). Quick map:

- `cmd/godeep/` bare-metal entry, `cmd/godeep-hosted/` host entry
- `kernel/…` portable core, **no board imports** (`proc`, `tty`, `ipc`, `dev`, `irq`, `dma`, `vfs`, `cap`, `klog`, `pstore`, `wm`, `vt`, …)
- `drivers/<vendor>/<device>` portable drivers on `mmio.Regs`, host-tested (see `docs/DriverModel.md`)
- `fs/…` filesystems as `io/fs.FS`; `net/…` gVisor netstack + hosted net
- `programs/…` `initd`, `sh` (+ builtins), `sshd`, `wasm`, `coreutils`
- `board/*` the only platform code: `board/virt` (QEMU/Parallels, constraints in `board/virt/CLAUDE.md`), `board/applem1` (this Mac), `board/hosted`
- `tools/…` host tools (mkimage, efiboot, qemucheck, pdcheck, m1n1boot, fakem1n1, …); `third_party/tamago` vendored TamaGo (see its GODEEP_PATCHES.md)
- `docs/TargetMyMacProgress.log` (then `.2.log`, …): append-only progress log. Add entries only with `tools/progress-log.sh`; **never edit, rename or delete a part** (append a correction instead). The pre-commit hook (`git config core.hooksPath tools/githooks`) refuses commits that do; `tools/progress-log.sh --check` runs the same check

## Rules

- Every kernel API takes `context.Context` first and **must return promptly when it is cancelled**. This is what makes kill work.
- Never use a bare `go` statement in kernel or program code. Start goroutines with `p.Go(fn)` so they are accounted to a Proc and their panics are contained (a panic kills the proc, not the kernel). Exception we accept: libraries (gVisor, `x/crypto/ssh`) start their own goroutines. They inherit the caller's pprof labels (so `ps` attributes them), but their panics stop the kernel: call them from a Proc, and fuzz untrusted input (`programs/sshd` `FuzzPreAuth`).
- There are no global mutable namespaces. Authority comes only from capabilities passed to a Proc.
- Prefer channels and ownership (one goroutine owns the state) over shared memory with mutexes.
- Platform-specific code lives only in `board/*`, behind `//go:build tamago` / `!tamago`.
- New core code needs host unit tests, run repeatedly with the race detector (`go test -race -count=50`). Repetition found most of the bugs so far.
- Drivers: one goroutine owns the device; register with `dev.Register` from `init()`; implement `Run(ctx, d)`; call `d.Ready(svc)`; service interrupts with `<-line.C` then `line.Done()`.
- Device registers: single 32-bit `atomic.Load/StoreUint32` accesses (HVF can't decode paired MMIO). Never read-modify-write a write-1-to-set/clear register.

## Constraints to remember

Board-specific constraints: `board/virt/CLAUDE.md`.

- **TamaGo scheduling limits (matter more with SMP):** (1) no preemption at all (no sysmon, no async preemption): a goroutine that neither blocks nor allocates keeps its core, and the timers queued on that P, forever; on one core that hangs godeep (CPU-bound loops must `runtime.Gosched()`, as `burn` does). (2) Idle Ms never park: TamaGo's `beforeIdle` keeps every M looping with its P, so `wakep` finds no idle P and never calls `goos.Wake`; a core picks up work on another core's queue only when its own idle sleep ends (timer, or ~0.7 ms event stream on the Mac). Fine-grained cross-core hand-offs (pipes of small writes) are therefore much slower with several cores. `third_party/tamago-go/godeep-runtime.patch` (`make tamago-go`) fixes (2): wakep wakes an idle core, preemptall/preemptone wake idle cores (stop-the-world used to wait for them), idle sleeps are capped at 10 ms while another core runs: a 100k-line pipe on 4 cores 1-6 s → 38 ms. Together with board/virt now enabling SGI 0 on the boot core (its wake-ups were lost). Still open: (1), and some lost wake-ups under load (board/virt `maxIdle` 100 ms bounds them)

- **CPU faults are panics** (with bin/tamago-go): page 0 is unmapped (`pgtable.NilGuard`), and a synchronous fault in Go code goes vector → `faultPanic` (`third_party/tamago/arm64/fault_godeep.s`, tag `godeepruntime`, board sets `arm64.FaultPanics`) → `runtime·tamagoFault` → `runtime.sigpanic` (runtime patch), so it kills only its Proc, any number of times. SError, hangs, throws and memory corruption remain machine-wide: `docs/UnderstandingGoRoutineFailure.md`. `crash` (coreutils) faults on purpose
- **Kill is cooperative.** Go cannot preempt-kill a goroutine. A cancelled Proc dies at its next blocking kernel call.
- TamaGo has no cgo, no `plugin` and no `os/exec`. Dynamic programs run via the `wazero` WASI interpreter (`programs/wasm`).
- Single address space means trust: only memory-safe Go (no `unsafe` outside `board/*`, `kernel/dev`, `kernel/mmio` and `kernel/dma`'s word accessors).
