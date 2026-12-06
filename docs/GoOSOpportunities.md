# Where the Go ecosystem can still carry an OS fundamental

godeep already uses the Go ecosystem as the kernel in the places the design asked for. A process is a `proc.Proc`: a PID, a `context.Context`, and the goroutines started with `p.Go` (`kernel/proc/proc.go`). The scheduler is the GMP scheduler in the `GOOS=godeep` fork of Go 1.27.4. The network is gVisor's `pkg/tcpip` behind `cap.Net` (`net/netstack`). Files are `io/fs.FS` values in a per-Proc namespace (`kernel/vfs`). Durable state is one SQLite file (`pkg/settings`, `github.com/ncruces/go-sqlite3`). SSH is `golang.org/x/crypto/ssh`. The shell's POSIX path is `mvdan.cc/sh`. QUIC for the debug link is `quic-go`.

The runtime is that fork, booting on Parallels (`board/virt`, UEFI, HVF) and on this M1 Pro through m1n1 (`board/applem1`). Hosted mode is the same kernel as an ordinary process. QEMU was dropped on 2026-11-28. TamaGo and TinyGo are not this runtime: [`docs/research/TinyGoAssessment.md`](research/TinyGoAssessment.md) keeps the fork because TinyGo is single-core and cannot host gVisor, `pprof` labels, or a pure-Go toolchain. The Wasm loader (`apps/wasm`, wazero) was removed the same day QEMU was. Programs are functions compiled into the image (`kernel/prog`).

Native status below is [`docs/mac/NativeMac.md`](mac/NativeMac.md) as of 2026-12-05: 10 of 10 cores, Wi-Fi with DHCP, a Bluetooth HID mouse, the internal SSD mounted, `TestSQLite` passed. AIC2 still does not take IRQ or FIQ exceptions. `README.md` §11 is behind that log on SMP, the SSD, SMC, and Wi-Fi.

This note lists further places a Go library or the standard runtime can carry a fundamental the tree does not finish. Value is how much of an OS fundamental it would complete (5 is a hole in the process or security model). Effort is the size of the change in this tree (5 is a new subsystem or a change to the runtime's scheduler). The ratio is a guide. Two items stay in the list with a lower ratio because they are the ones the design documents already name as the way untrusted code and `go install` come back.

## Ranked

| # | Opportunity | Go mechanism | Value | Effort | Ratio |
|---|---|---|---|---|---|
| 1 | Export the runtime's own traces and metrics | `runtime/trace`, `runtime/metrics` | 3 | 1 | 3.0 |
| 2 | Reclaim a scratch volume when the Proc dies | `fs/memfs` plus the existing `Spec.Ends` close | 4 | 2 | 2.0 |
| 3 | Turn on IPv6 in the stack that is already linked | gVisor `pkg/tcpip/network/ipv6` | 3 | 2 | 1.5 |
| 4 | Count the memory the kernel can already see, and keep the global soft limit | `runtime/debug.SetMemoryLimit`, `proc.Limits`, `dma`, `memfs` | 4 | 3 | 1.3 |
| 5 | Point `os` file calls at the caller's volume namespace | `os`, `syscall` hooks, `vfs.NS` | 5 | 4 | 1.3 |
| 6 | A `File` capability, in the same style as `cap.Net` | a Go interface, `vfs.NS.View` | 4 | 3 | 1.3 |
| 7 | Put untrusted programs back in a pure-Go sandbox | wazero interpreter, `proc.Limits.Memory` | 5 | 4 | 1.3 |
| 8 | Make `os/exec` spawn an in-image tool | `os/exec`, `proc.Spawn`, `os.Exit` | 5 | 5 | 1.0 |

Items 5, 7, and 8 are the self-hosting and isolation path in [`docs/tooling/GoToolchain.md`](tooling/GoToolchain.md) and [`docs/os/architecture.md`](os/architecture.md). They are larger than the ratio suggests and they are the ones that change what a program is allowed to be.

## 1. Traces and metrics the standard library already collects

**Fundamental.** An operator can see why a machine is slow or stuck: not only a log line, but a time-ordered trace and a set of named counters.

**What exists.** `dmesg` reads a 64 KB ring (`kernel/klog`). `ps -g` attributes goroutines with `runtime/pprof` labels (`kernel/proc/goroutines.go`). The `pprof` builtin writes heap, allocs, goroutine, block, mutex, and threadcreate profiles, and a CPU profile at 100 Hz from the timer interrupt where that interrupt exists (`docs/os/Layout.md`). `debugd` and `qlink` already carry logs and stacks off the machine.

**Go mechanism.** `runtime/trace` and `runtime/metrics` ship in the same standard library. Nothing in the shell or in `kernel/debugd.go` starts a trace or serves the metric names.

**Fit.** A debug command that writes a trace to `ram:` or streams it over `qlink`, and a `metrics` dump next to `mem`. The CPU profile on the Mac stays limited until AIC delivers a timer interrupt; a trace does not invent that interrupt, and it does show scheduler and GC events the profile sample misses on Parallels today.

**Risk.** A trace of the whole machine is large, and collecting it perturbs the scheduler. Keep it off unless asked. The numbers are machine-wide. They will not say which Proc allocated the heap (see item 4).

## 2. A scratch filesystem that dies with the process

**Fundamental.** Temporary files belong to the program that created them and disappear when it does. The README asks whether collection can extend to files a goroutine just stopped using.

**What exists.** `Spec.Ends` closes a Proc's pipe ends when its context ends, so the other side sees EOF (`kernel/proc/proc.go`, `kernel/ipc/pipe.go`). `ram:` is one `fs/memfs` shared by everyone, capped at 512 MB, and a file there outlives the Proc that created it. There is no `O_TMPFILE`.

**Go mechanism.** `fs/memfs` is already a `vfs.Writable`. The Proc supervisor already runs cleanup when the context ends. No new runtime support is required.

**Fit.** Give a Proc a private memfs, or a directory under `ram:` that the supervisor removes in the same place it closes `Ends`. `restrict` can hand out only that volume. Programs that want a durable file keep using GODEEPDATA.

**Risk.** A private volume is still the shared heap. A Proc can fill it up to the memfs cap and pressure the collector. The cap has to stay, and the supervisor has to remove the volume even when the Proc is killed rather than when `Main` returns normally. Both paths already cancel the same context.

## 3. IPv6 on the gVisor stack that is already linked

**Fundamental.** A network stack that speaks the other half of IP.

**What exists.** `net/netstack.New` builds gVisor with IPv4, ARP, TCP, UDP, and ICMP echo, and it rejects a non-IPv4 address. DHCP, DNS, and SNTP work. The 2026-12-05 native boot got an IPv4 lease on Wi-Fi and listened with `sshd`. `cap.Net` is the only way programs dial, so the standard library did not grow its own stack.

**Go mechanism.** `gvisor.dev/gvisor/pkg/tcpip/network/ipv6` is the same module. The stack options in `net/netstack/netstack.go` are where it would be added. Router advertisements or static prefixes would sit next to `dhcp.go`.

**Fit.** `cap.Net.Dial` already takes a `network` string and an address. IPv6 is another protocol on the same NIC and the same capability. `net/tailscale` already knows Tailscale's IPv6 ULA (`TailscaleIPv6Prefix` in `net/tailscale/service.go`) and is a separate path from the LAN stack; the 2026-12-05 session was ordinary DHCP, not a tailnet.

**Risk.** One NIC, one address family today. IPv6 on a link that also does Wi-Fi firmware and DHCP renewal has to be tested on Parallels and on the Mac, not assumed from gVisor's own tests. Neighbor discovery is new code beside ARP. A firewall is a different job: the restriction that exists is `cap.Restricted` (which hosts and ports a Proc may use), and a packet filter on the NIC would be a second policy.

## 4. Memory the kernel can name, and the limit it already sets

**Fundamental.** One program must not be able to exhaust the machine, and the operator must be able to see which one is growing.

**What exists.** `proc.Limits.Memory` is a field. The comment in `kernel/proc/proc.go` says the runtime cannot attribute heap to goroutines, and that the field caps WASM linear memory. Nothing enforces it. `restrict -mem` still records the number, and `proc:/PID/status` prints it as `wasm memory`. The Wasm runtime that allocated inside that cap was removed on 2026-11-28.

The machine-wide knob is real. `cmd/godeep/main.go` calls `runtime/debug.SetMemoryLimit` with about 85% of the bare-metal RAM region so a large allocation (the comment names the Go compiler) hits the collector before a hard out-of-memory failure. `NOGC=1` disables collection. `ReadMemStats` and `mem` are whole-machine figures.

**Go mechanism.** `SetMemoryLimit` is the standard soft limit (`GOMEMLIMIT`). There is no standard per-goroutine heap account. Explicit buffers the kernel owns can be counted without one: `dma.Buffer`, the memfs cap, and the stdout byte counter that already kills a Proc at `Limits.Output`.

**Fit.** Keep the global soft limit, and surface it in `mem` so it is visible next to the heap stats. Count DMA and memfs bytes on the Proc that allocated them, and teach `Limits` to apply to those counts. Leave `Limits.Memory` documented as unused for the Go heap until a sandbox with its own memory exists (item 7). A custom allocator that splits the Go heap per Proc would fight the collector; the XNU port note says the same thing about per-task `vm_map`s.

**Risk.** A count of DMA and memfs is not a count of `make([]byte, n)`. A Proc can still grow the shared heap until the soft limit. Saying otherwise in `ps` would be a false account. The global limit also makes the collector more aggressive for everyone when any Proc allocates, which is the right machine-wide behavior and a poor substitute for a quota.

## 5. `os` files that are the caller's volumes

**Fundamental.** A program written against the Go standard library can open, read, and write files.

**What exists.** Shell builtins and filesystems talk to `vfs.NS` directly (`VOLUME:PATH`). On `GOOS=godeep`, `os` and `syscall` are mostly stubs. `apps/gocmd` is the exception: the `go` command is compiled into the image, unpacks an embedded subset of GOROOT (the comment says `testing` and its imports, not the rest), catches `os.Exit` so a tool cannot power the machine off, and uses `syscall.Mkdir` and `os.WriteFile` under `/goroot`. `README.md` still lists the in-kernel toolchain as not tested. [`docs/tooling/GoToolchain.md`](tooling/GoToolchain.md) lists the hooks: open, read, write, stat, readdir, mkdir, remove, rename, truncate, and a working directory, resolved against the Proc's namespace.

**Go mechanism.** The standard `os` package, with the linknamed hooks the fork already uses for stdio (`godeep.Stdio` in `apps/gocmd/gocmd_godeep.go`). `io/fs` is the shape of the namespace; the missing piece is the `os` façade pure-Go tools expect.

**Fit.** Resolve `/VOLUME/...` and a per-Proc working directory through the caller's `vfs.NS`. `gofmt` is the first tool in GoToolchain.md because it only needs that. `Chmod` and `Chown` can succeed as no-ops on FAT and memfs, which have no enforced mode bits. This is also what lets `mvdan.cc/sh` pipelines use `os.Pipe` rather than only the shell's own `ipc.Pipe`.

**Risk.** `os.Open` must use the Proc of the calling goroutine. A library goroutine started with a bare `go` still carries pprof labels, so the hook can find the PID, and a goroutine with no Proc must fail the open rather than fall through to a global namespace. Two Procs must not share a working directory variable. FAT rename is not a crash-atomic commit; SQLite on that volume already has its own rules in `pkg/sqlvfs`.

## 6. A file capability, beside the network capability

**Fundamental.** Authority to touch a file or a device is something a process holds, and a child can hold less of it.

**What exists.** `cap.Net`, `Resolver`, `Pinger`, `PacketNet`, `PendingNet`, and `Restricted` (`kernel/cap/net.go`). `restrict` can narrow volumes (`vfs.NS.View`, including read-only), the net (none, or dial without listen), port names (`ipc.Namespace.Only`), and device access (`-nodev`). SSH sessions get a dial-only net. There is no `cap.File`. The architecture table's `cap.File` and `cap.Spawner` were the sketch; files are the whole namespace value.

**Go mechanism.** Another small interface in `kernel/cap`, implemented by a narrowed `vfs.NS` or by a single open volume. The same pattern as `Restricted`: a concrete type that withholds methods and returns `cap.ErrPermission`.

**Fit.** A program receives a `File` (or a volume list) instead of reaching for a global. `dev.Get` of an arbitrary device becomes something `restrict -nodev` already starts to refuse; a device allow-list is the positive form. This is how the tree does syscalls. A Linux capability bit, a seccomp filter, or a pledge string would invent a second vocabulary for the same idea.

**Risk.** The device manager is a kernel-wide registry. Hiding it from a Proc is a check at `Get`, and a driver Proc still needs the real registry. Forgetting the check on one path (ioctl-shaped shell builtins, `enable`, `lsdev`) leaves the narrowing as documentation.

## 7. A sandbox for programs that were not linked in

**Fundamental.** Run a program the operator did not compile into the kernel, with a bound on its memory, without giving it the kernel's address space.

**What exists.** `kernel/prog` registers programs from `init`. `Limits.Memory` still describes WASM linear memory and nothing reads it for an allocation. [`docs/os/ProcessesvsGoRoutines.md`](os/ProcessesvsGoRoutines.md) states the consequence: Go's type safety is the wall, and `unsafe`, assembly, or a runtime bug can read or write any Proc's memory, because there is no page-table boundary and no EL0. The boot map is one identity map (`kernel/pgtable`). EL0 is not entered.

**Go mechanism.** wazero, the pure-Go WebAssembly runtime this tree already used. Interpreter mode does not need writable executable pages. The page tables today mark data execute-never (`pxn`/`uxn` in `kernel/pgtable/pgtable.go`); a JIT would need a window the map does not have. WASI calls map onto the capabilities the Proc was given, which is what the removed loader did. `yaegi` can interpret Go and is named in GoToolchain.md; interpreted Go is still this heap and this type system, so it is a script runner, not a sandbox.

**Fit.** A `.wasm` file on a volume becomes a Proc. `Limits.Memory` caps the module's linear memory, which is the only reading of that field that matches the comment in `proc.go`. The host side of WASI is `cap.Net`, the vfs view, and stdio. The module does not get `mmio` or `dma`.

**Risk.** Interpreter speed. A Wasm bug is a guest bug; a wazero bug is a kernel bug, in the same way an `x/crypto/ssh` panic on a library goroutine can stop the machine (`docs/os/UnderstandingGoRoutineFailure.md`). The module has to be decoded before it runs, and the linear memory has to live outside the accounting hole in item 4 or the cap is cosmetic. Bringing the runtime back is a product decision the removal on 2026-11-28 already made once; this item is the reason the field and the docs still describe it.

## 8. `os/exec` that starts a tool already in the image

**Fundamental.** A build tool runs other tools. `cmd/go` starts `compile`, `asm`, `link`, and `vet` and waits for their status.

**What exists.** `apps/gocmd` runs `cmd/go` in-process, one invocation at a time, because the command keeps flags in package globals. `os.ExitHook` turns an exit into a status. It does not spawn the compiler as its own Proc. GoToolchain.md is explicit: there is no `fork`/`exec`, a freshly linked ELF cannot be mapped into this address space, and `os.Exit` inside a tool must not halt the kernel. `kexec` on `board/virt` can jump to a new image on one core. The Mac has no `kexec`. `make native`'s path is still "build on the host, install, reboot."

**Go mechanism.** `os/exec.Cmd` on `GOOS=godeep`, redirected at `proc.Table.Spawn` of a registered `main`. The tools are already pure Go. `cmd/link` can avoid `mmap` the way `plan9` and `wasip1` do, which GoToolchain.md notes.

**Fit.** `go build` of a library, and then of `./cmd/godeep`, as Procs with the caller's files and pipes. A produced image is booted with `kexec` (Parallels) or copied into a boot slot (the Mac). Running that ELF as a Proc without a reboot is a loader, which is item 7 or a new mapper, and it is a separate project from making `cmd/go` able to link.

**Risk.** `cmd/compile` and `cmd/link` assume a fresh process and keep global state. `gocmd` already serializes the `go` command for that reason; the compiler needs the same treatment or a reset between Spawns. A compiler allocation is the workload `SetMemoryLimit` was set for, and it will push the whole machine's collector. An `os.Exit` that escapes the hook halts the machine. None of this creates a per-Proc address space.

## What these do not ask the ecosystem to replace

**A second scheduler.** There is no priority field in the runtime to wrap. `proc.Limits` already does admission: wall-clock lifetime, live goroutine count, stdout bytes. The fork's 10 ms timeslice and, on the Mac, `GOEXPERIMENT=preemptibleloops` plus `godeep.Retake` are how a tight loop yields. AIC2 is polled every 1 ms (`drivers/apple/aic`, NativeMac phase 3). Until that controller takes an interrupt, the Mac cannot idle with `WFI` or sample the CPU profile from a timer IRQ. That is a driver. The Go side of wake and preemption is already in the fork. Building a priority scheduler in front of GMP would schedule twice.

**Preemptive kill.** `SIGKILL` has no Go operation that aborts a goroutine at an arbitrary instruction. Kill cancels a context. The `leak` program exists to show a goroutine that ignores it. The constraint is documented in `CLAUDE.md` and is not a library import.

**gVisor's Sentry.** [`docs/research/ReUsingGVisor.md`](research/ReUsingGVisor.md) keeps `pkg/tcpip` and leaves the Sentry. The Sentry's task, vfs, and memory manager expect a Linux host (`mmap`, file descriptors, seccomp) and a Linux syscall ABI. They do not compile as the process model of this tree.

**go-fuse and bazil.org/fuse.** Those libraries speak FUSE to a Linux kernel through `/dev/fuse`. This GOOS has no such device. Host sharing is 9P (`fs/ninep`, `drivers/virtio/p9`, `tools/ninepd`). A FUSE server would belong on a Linux host that wants to re-export a volume, not in the guest.

**u-root.** Its commands are Linux userland: they expect the Linux syscall surface and a Linux `/proc`. `apps/coreutils` and the shell builtins are the local set, written against capabilities. Copying u-root in would reintroduce the syscall ABI the gVisor note says to skip.

**TamaGo and TinyGo.** TamaGo is a different `GOOS` for particular boards. TinyGo's scheduler is cooperative and single-core, and its standard library does not host this netstack, this SSH server, or a self-hosted compiler. The assessment already records that. SMP on this tree is the fork's GMP scheduler: all of the Parallels cores, and 10 of 10 on the Mac as of 2026-12-05.

**Per-process page tables.** `kernel/pgtable` builds one 4 KB, 48-bit identity map before the runtime exists. That is the MMU the kernel needs for the nil page, device memory, and DMA. A private map per Proc is the model [`docs/research/XNUPort.md`](research/XNUPort.md) declines, because the collector and the single heap cannot be one `vm_map` per task. Item 7 is the memory boundary that fits the design that was removed, not a return to EL0.

## Smaller gaps the same libraries already touch

These are real, and they are smaller than the eight above.

- **qlink without mTLS.** NativeMac's 2026-12-05 line is that `qlinkd` listened on UDP 5640 with no mTLS. `crypto/tls` is already how `curl` and `get` verify HTTPS. The debug channel is the place that still accepts a peer without a certificate.
- **ext4 that journals.** `fs/ext4/write.go` is journal-less, limited to a few in-inode extents, and tested with `e2fsck` on generated images. The durable volume on the Mac is FAT (`GODEEPDATA`), and `TestSQLite` passed on a file there. `fs/sqlfs` is the filesystem the SQLite-on-a-partition doc describes, and Layout.md still says it has not been tested on a real disk. Promoting sqlfs is a godeep filesystem, not a new library. The Go piece is the ncruces engine, which is already the one that builds for this GOOS.
- **Bluetooth audio.** The host stack speaks HID and stores bonds in `godeep.db`. A2DP and HFP are named as not done (`docs/os/Layout.md`). That is more protocol code than a missing Go fundamental.
- **`/dev`.** `sys:` lists devices. architecture.md's phase 3 still says `/dev` remains. Device nodes would duplicate `dev.Get`. Item 6 is the capability form of the same gap.
- **CPU shares.** A cgroup-style weight has no counterpart in the Go scheduler. Admission limits are the control that exists. Inventing shares would be the second scheduler this note declines.
