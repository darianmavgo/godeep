# godeep: a Go-native kernel and OS

## Status (2026-12-09)

This document was the initial Phase-0 design proposal; the repository has grown well past it. Where things stand today:
- **Phase 1 ✅:** boots on Parallels Desktop (`board/virt`, arm64), hosted macOS/Linux/Windows, and **natively on the MacBook Pro** (`board/applem1`, via m1n1).
- **Phase 2 ◐:** `proc` (PIDs, supervision, panic containment, pprof-label accounting), `cap` (`cap.Net`, `cap.Resolver`, `cap.PendingNet`), `klog` (`dmesg [-f]`, plus a 32 MB console tape), and `vfs` are built; `ipc` (named ports) and narrower per-process capability scoping remain.
- **Phase 3 ◐:** per-Proc volume namespace (`kernel/vfs`: `ram:` via writable `fs/memfs`, `host:` via `drivers/virtio/p9` + `fs/ninep`, disks/partitions via writable `fs/fat` and read-only `fs/ext4`, `Documents:` as `GODEEPDATA:/Documents`), TTY cursor editing + 100-line history, keyboard layouts (`kbd`), and the shell (POSIX lines through `mvdan.cc/sh`, plus builtins including `git`) are built, as are `proc:` and `sys:` (`fs/procfs`) and a desktop. `/dev` remains.
- **Phase 4 ✅ (Parallels) / ◐ (Mac):** interrupt bridge, device manager, DMA allocator, device tree (`kernel/fdt`), modern virtio-mmio/pci (`net`, `rng`, `p9`, `gpu`), PCIe + NVMe (read & write), xHCI USB, gVisor TCP/IP + DHCP + DNS + HTTPS, `sshd` + SFTP v3, and `simplefb` all pass in `make check-parallels` on Parallels. On the Mac, 2026-12-05 through 2026-12-09: 10 cores, the SSD, SMC reads, Wi-Fi, Bluetooth, DCP desktop swaps, AGX firmware init, and GoOutside/GoShare on the LAN. Interrupts are still polled. The evidence is [`NativeMac.md`](../mac/NativeMac.md).
- **Phase 5 ◐ (back 2026-12-15):** WASI programs run on wazero again (`apps/wasm`). `hello` and the `orbit` raytracer are compiled with `GOOS=wasip1` and stored in `godeep.db` (`wasm_app` / `wasm_apps`). The shell runs `hello`. The Stage page draws `orbit` (seen in the Windows app). The host uses wazero's compiler; `GOOS=godeep` uses the interpreter, which is too slow for that scene. Not yet booted on Parallels or the Mac.
- **Phase 6 ◐:** panic containment, CPU faults as panics and preemption are done; SMP runs on Parallels and on the Mac (10 of 10, on by default since 2026-12-05); per-process resource quotas remain.

For up-to-date day-to-day references, see [`README.md`](../README.md), [`GEMINI.md`](../../GEMINI.md) / [`CLAUDE.md`](../../CLAUDE.md), [`DriverModel.md`](DriverModel.md), and [`NativeMac.md`](../mac/NativeMac.md).

---

## Historical Design Proposal (Phase 0)

> The sections below preserve the original bootstrap plan written when the repository was created.

### Context
The goal is an OS where Go's concurrency model *is* the process model: there are no separate address spaces and no OS context switches. A "process" is a supervised group of goroutines, IPC goes over channels, the Go runtime scheduler is the OS scheduler, and memory safety comes from the language, not the MMU.

Decisions made:
- **Isolation:** Go only, single address space (Singularity-style language isolation).
- **Foundation:** Custom bare-metal Go runtime (`GOOS=godeep GOARCH=arm64`), targeting Parallels Desktop (`board/virt`) and Apple M1 Pro (`board/applem1`).

## Core architecture (the "concurrency layer")
| Classic OS concept | godeep equivalent |
|---|---|
| Process | `proc.Proc`: a PID, a root `context.Context`, a goroutine group (errgroup-style), a capability table, stdio channels and accounting |
| fork/exec | `proc.Spawn(ctx, prog, args, caps)` runs `go prog.Main(p)` |
| kill / signals | cancel the context, plus a `Signals <-chan Signal`. Kills are cooperative: Go cannot preempt-kill a goroutine. Every kernel API blocks on `ctx`, so a cancelled process unwinds at its next kernel call. |
| Scheduler | Go runtime (GMP). The kernel adds policy: priorities through admission limits and semaphores, plus per-process goroutine and CPU-time accounting. |
| Syscalls | Plain Go method calls on capability interfaces (`cap.File`, `cap.Net`, `cap.Spawner`…). There is no trap. |
| IPC / pipes | Typed channels. `ipc.Port` adds named services with request/reply. A shell pipe is a `chan []byte`. |
| File descriptors | Capability handles: unforgeable Go values that are passed in and never looked up globally |
| Drivers | One goroutine owns each device. IRQs become channel sends, and clients talk to the driver over channels. |
| Loadable programs | Phase 1: programs are compiled into the image and registered via `init()`. Phase 5: WebAssembly through **wazero** (pure Go), which gives dynamic loading with sandboxing that is still goroutine-backed. |

There are two build targets from the same core packages:
- **godeep:** the real bare-metal kernel on Parallels / Apple M1.
- **hosted:** the same kernel running as an ordinary Linux/macOS process. Board drivers are swapped for host shims. This target is used for fast `go test` and development.

The two are separated by build tags (`//go:build godeep` vs `!godeep`).

## Repo layout (to create)
```
CLAUDE.md
go.mod                      module github.com/<user>/godeep
Makefile                    build / parallels / native / hosted / test targets
cmd/godeep/                 kernel main (GOOS=godeep)
cmd/godeep-hosted/          same kernel as a host process
kernel/proc/                Proc, Spawn, supervisor tree, PID table
kernel/cap/                 capability interfaces + handle table
kernel/ipc/                 Port, request/reply, pipes
kernel/vfs/                 VFS interface, memfs, devfs, procfs
kernel/dev/                 driver model: Device, IRQ→chan bridge
kernel/klog/                kernel log ring buffer
board/virt/, board/applem1/ board glue: console, timer, interrupts, SMP
board/hosted/               host shims (stdin/stdout, os files)
apps/{init,sh,ps,cat,echo,ls,top}/
docs/os/architecture.md
```

## Phases
1. **Boot and skeleton.** Build and boot a "hello" kernel over a serial console. Add the hosted target too. Write CLAUDE.md.
2. **The concurrency layer:** `proc`, `cap`, `ipc` and `klog`. PID 1 `init` supervises children and restarts them according to policy. Unit tests run on the host, including leak checks via `go.uber.org/goleak`.
3. **Userland:** `memfs` + `devfs` + `procfs` (`/proc/<pid>` shows goroutine count, state and CPU time). A shell with channel pipelines (`ls | cat`), `ps`, `kill` and `top`.
4. **Devices:** virtio-mmio console and block devices, and IRQ delivery as channel sends (polling is the fallback where an IRQ path is limited). Networking uses **gVisor netstack** (pure Go, embeddable) over virtio-net, exposed as a `cap.Net`.
5. **Dynamic programs:** a wazero-based loader where each WASM module runs as a Proc and gets WASI calls mapped onto its capabilities. Memory limits come from the wasm memory cap.
6. **Hardening:** per-proc resource quotas, panic containment (each proc's goroutines get `recover` wrappers so a panic kills the proc, not the kernel), and a SMP/GOMAXPROCS check.

## CLAUDE.md contents
- Project vision and the concept-mapping table above (kept brief)
- Build commands: `make test` (host `go test ./...`), `make macapp`, `make kernel`, `make parallels`
- Rules:
  - Kernel APIs take `context.Context` first and must return on cancel.
  - No global mutable namespaces: authority comes only from capabilities.
  - Every goroutine is started through `proc.Go`, never a bare `go`, so it is accounted and its panics are contained.
  - Board-specific code lives only in `board/*` behind build tags.
  - Core packages must build on the host.
- Known constraints: cooperative kill, no `plugin`/cgo on GOOS=godeep, single address space trust model

## Verification
- `go test ./...` on the host: proc spawn/kill/supervision, IPC, goroutine-leak tests.
- `make macapp` (builds and runs `bin/darwin-arm64/godeep-hosted`) boots to the `godeep$` shell.
- `make parallels` boots the bare-metal kernel to the same shell over serial. There, `ps`, `echo hi | cat`, `kill <pid>` (the target proc's goroutines disappear from `/proc`) and `cat /proc/1/status` should all work.
- Phase 4: `curl`/ping through netstack with VM networking.
