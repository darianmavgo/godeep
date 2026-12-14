# GoDeep and GoBoot in Traditional OS Terms

This guide maps **GoBoot** and **GoDeep** onto standard operating-system vocabulary — bootloaders (ROM, SPL, stage 1/2 chainloading), hardware privilege rings (ARM64 exception levels), kernel architectures (monolithic, microkernel, single-address-space OS), kernel space vs. user space, syscalls, and drivers — and points to the exact source files for each piece.

---

## 1. The Boot Chain: Why Apple Silicon Has So Many Bootloader Stages

In traditional OS engineering, booting a computer is split into **stages** because the earliest code is tiny, immutable, or locked down by hardware security, while later stages need filesystem drivers, configuration, and easy updates.

### Standard OS Bootloader Terminology

| Standard OS Term | PC / UEFI Equivalent | ARM / Embedded (TF-A / U-Boot) | Apple Silicon + GoBoot |
|---|---|---|---|
| **Stage 0 / Boot ROM / Primary Program Loader (PPL)** | Motherboard flash SEC/reset vector | **BootROM / BL1** (in silicon) | **SecureROM** (burned into the M1 die; immutable root of trust) |
| **Low-Level Bootloader / Secondary Program Loader (SPL)** | UEFI PEI (RAM init) | **SPL / BL2** | **iBoot1 (LLB)** in NOR flash (initializes DRAM, clocks, power, verifies next stage) |
| **Firmware Boot Manager** | UEFI DXE + Boot Manager / Boot Menu | **BL33** / firmware menu | **iBoot2** in each OS's APFS stub container (Startup Picker, Apple Boot Policy, loads kernelcache + ADT) |
| **Stage 1 Bootloader (Chainloader / Stub Loader)** | MBR / UEFI shim / GRUB Stage 1 | Minimal chainloader | **GoBoot stage 1** (`goboot-stage1.bin`, registered in the `godeep` APFS stub via `kmutil` in 1TR) |
| **Stage 2 Bootloader (OS Loader / HAL Adapter)** | GRUB Stage 2 / `systemd-boot` / Limine (`tools/efiboot` on Parallels) | U-Boot / `m1n1` stage 2 | **GoBoot stage 2** (`BOOTGODEEP1:/m1n1/boot.bin`, updated freely by `make install`) |
| **OS Kernel** | `vmlinuz` / `ntoskrnl.exe` / XNU `mach_kernel` | Linux `Image` | **GoDeep** (`GODEEPDATA:/godeep/latest/Image.gz`, standard ARM64 `Image` header) |

### Why GoBoot Itself Has Two Stages (Chainloading)

On Apple Silicon, **iBoot2** only launches a single **custom boot object** registered inside the OS's APFS stub container (the `godeep` entry you pick in the Startup Picker). Replacing that object requires rebooting into **1TR** (*One True Recovery*, that stub's paired recoveryOS) and authenticating with the Mac owner's password via `kmutil configure-boot`.

Updating a bootloader or kernel through 1TR on every build would be painful. Traditional OSes solve this exact problem with **chainloading** (one small, rarely changed bootloader loading a larger, easily updated bootloader from a normal disk partition):

```mermaid
flowchart TD
    ROM["SecureROM (Stage 0 / BootROM in silicon)"]
    IB1["iBoot1 / LLB (SPL in NOR flash: DRAM & power)"]
    IB2["iBoot2 (APFS stub firmware: Startup Picker, ADT, boot_args)"]
    S1["GoBoot Stage 1 (Chainloader in APFS stub, changed only in 1TR)"]
    S2["GoBoot Stage 2 (OS Loader on FAT32 BOOTGODEEP1:/m1n1/boot.bin)"]
    K["GoDeep Kernel (GODEEPDATA:/godeep/latest/Image.gz + board.dtb)"]

    ROM --> IB1 --> IB2 --> S1
    S1 -- "reads SSD via ANS2 + FAT32\n(chainload=)" --> S2
    S2 -- "reads Image.gz + board.dtb (boot=)\nADT->FDT fixups, SMP spin tables, EL2 jump" --> K
```

1. **GoBoot Stage 1** (`cmd/goboot` + `chainload=` config line, built by `make goboot-stage1` in `cmd/godev/goboot_stage1.go`):
   - Lives in the APFS stub (trusted by Apple's Permissive Security boot policy).
   - Starts the internal SSD (`cmd/goboot/storage.go` → `drivers/apple/ans`), reads `m1n1/boot.bin` from the writable FAT32 EFI System Partition (`BOOTGODEEP1`), shuts the SSD down cleanly, copies the next stage + SEPFW + updated `boot_args` into RAM (`pkg/goboot/chainload/chainload.go`), and jumps to it (`board/goboot/handoff_arm64.s`).
2. **GoBoot Stage 2** (the same `cmd/goboot` binary, wrapped with `goboot.logo`, 139 DTBs, and a `boot=` line, installed to `BOOTGODEEP1:/m1n1/boot.bin` by `make install`):
   - Lives on a normal FAT32 partition, so `make native` / `make install` updates it without ever visiting 1TR.
   - Performs **platform bring-up** (`cmd/goboot/platform.go`: CPU errata "chicken bits", MCC TrustZone carveouts, PMGR power domains, watchdog disable, cpufreq, secondary core spin tables).
   - Acts as an **ADT-to-FDT firmware bridge** (`cmd/goboot/kboot.go`, `cmd/goboot/kboot_hw.go`, `pkg/goboot/kboot/*`): Apple's iBoot passes Apple's proprietary **ADT** (*Apple Device Tree*), whereas Linux and GoDeep expect a standard **FDT** (*Flattened Device Tree* / `.dtb`). GoBoot reads live hardware state (DCP/DART mappings, GPU UAT regions and power fuses, SIO/ISP firmware regions, USB4/ACIO/ATC PHY tunables) and patches them into `board.dtb`.
   - Loads `GODEEPDATA:/godeep/latest/Image.gz` and `board.dtb`, decompresses the kernel, turns off the MMU and caches, and enters GoDeep using the **ARM64 Linux Boot Protocol** (`x0 = physical address of DTB`, MMU off, EL2).

### Boot Slots (A/B Updates & Fallback)

GoDeep uses a standard embedded/ChromeOS-style **A/B & fallback slot** layout (`pkg/bootslot/bootslot.go`, `docs/mac/DevStation.md`):
- **`latest` / `slot-a` / `slot-b`** (*dev / A-B ring slots*): Stage 2 (`m1n1/boot.bin`) carries a `boot=` pointer to `Image.gz` and `board.dtb` on `GODEEPDATA`, so new kernels can be written over the network (`gooutside push`) or from inside GoDeep itself without rebuilding the bootloader.
- **`stable`** (*fallback / golden slot*): `BOOTGODEEP1:/godeep/stable.bin` carries an embedded kernel inside `boot.bin` itself, so it can boot even if `GODEEPDATA` is broken.

### Contrast: Booting on Parallels (VM) vs. Hosted Mode

- **Parallels ARM64 VM (`board/virt`)**: Uses standard PC/ARM server firmware: **UEFI firmware → `tools/efiboot` (`BOOTAA64.EFI`, UEFI OS Loader) → GoDeep** (`docs/parallels/Parallels.md`). Only one OS-loader stage is needed because UEFI exposes a writable ESP directly with no APFS stub / 1TR split.
- **Hosted (`board/hosted`)**: No bootloader at all — the host OS (macOS, Linux/Omarchy, Windows, iOS) loads `godeep-hosted` as an ordinary executable.

---

## 2. Kernel Architecture: Monolithic, Microkernel, or Something Else?

Operating systems are usually classified into four buckets:

1. **Monolithic kernel** (Linux, FreeBSD): Scheduler, memory manager, VFS, filesystems, network stack, and all device drivers live in one privileged kernel address space. Fast function calls, no IPC overhead, but a memory bug in one C driver corrupts the whole OS.
2. **Microkernel** (seL4, Minix, QNX): Only minimal IPC, scheduling, and address-space protection live in kernel mode. Drivers, filesystems, and networking run as separate **user-space** processes talking over IPC. Better fault isolation, higher context-switch cost.
3. **Hybrid kernel** (macOS XNU, Windows NT): Microkernel-style abstractions (Mach ports, object manager) with most subsystems kept in kernel space for speed.
4. **Single-Address-Space OS (SASOS) / Language-Based OS** (Microsoft Singularity, Midori, Oberon, Theseus): Memory safety comes from a **type-safe language runtime** instead of hardware MMU page-table isolation per process. Everything shares one address space, with zero hardware context switches.

### Where GoDeep Fits

**GoDeep is a Language-Based Single-Address-Space OS (SASOS) with a microkernel-inspired software architecture and monolithic execution speed.**

- **Monolithic / Unikernel deployment:** GoDeep compiles into a single statically linked binary (`cmd/godeep` + `kernel/*` + `drivers/*` + `fs/*` + `net/*` + `apps/*`). There is no dynamic ELF loader (`execve` from disk) and no per-process page table.
- **Microkernel / Object-Capability structure:** Internally, GoDeep is organized like a microkernel:
  - Every device driver is a supervised process (`drv/<name>`) managed by `kernel/dev` (`devmgr`), with explicit dependencies (`Needs`) and automatic restart-on-crash.
  - Every service (`netd`, `sshd`, `logd`, `inputd`, `uilinkd`) and program (`sh`, `desktop`, `gofar`, `doc`, `edit`) is a `proc.Proc` (`kernel/proc`) that communicates via Go channels or typed `kernel/ipc` ports.
  - Authority is passed explicitly via **capabilities** (`kernel/cap`, `*vfs.NS`, `*ipc.Namespace`) rather than ambient global tables — a classic object-capability design (like seL4 or Capsicum).
  - Panics (and caught CPU null-pointer faults when `arm64.FaultPanics` is enabled) are recovered per `Proc`: a crashing app or driver kills only that process, not the whole machine (see [`UnderstandingGoRoutineFailure.md`](UnderstandingGoRoutineFailure.md)).
- **SASOS / Go-runtime isolation:** Instead of hardware MMU boundaries between processes, GoDeep relies on Go's memory safety and bans `unsafe` everywhere except the tiny hardware-boundary packages (`board/*`, `kernel/mmio`, `kernel/dma`, `kernel/dev`).

---

## 3. Hardware Privilege Rings: Kernel Space vs. User Space

Traditional CPUs enforce a hardware wall between **kernel space** and **user space** using privilege levels (x86 **Rings 0–3**, ARM64 **Exception Levels EL0–EL3**):

| ARM64 Level | x86 Equivalent | Traditional Role | In GoBoot / GoDeep on Apple Silicon |
|---|---|---|---|
| **EL3** | SMM / TrustZone monitor | Secure Monitor | Not used (Apple Silicon hands off below EL3; Secure Enclave / SEP handles hardware security). |
| **EL2** | Ring -1 (VMX root / Hypervisor) | Hypervisor | **GoBoot** runs here with VHE (`HCR_EL2.E2H=1`), matching `m1n1`, leaving EL1 free for an optional hypervisor guest (`pkg/goboot/hv`). |
| **EL1** | Ring 0 (Kernel mode) | OS Kernel | **GoDeep** drops from EL2 to EL1 (`board/applem1/entry_arm64.s`) and runs **everything** here — runtime, kernel, drivers, shell, desktop, and apps. |
| **EL0** | Ring 3 (User mode) | User Space | **Unused in bare-metal GoDeep.** There is no hardware EL0/EL1 split and no `SVC` syscall trap. |

### So What Are "Kernel Space" and "User Space" in GoDeep?

Because bare-metal GoDeep does not use EL0, "kernel space" and "user space" are **architectural and capability boundaries**, not CPU ring boundaries:

- **"Kernel space"** (`board/*`, `kernel/*`, `drivers/*`, `fs/*`, `net/*`):
  - Owns hardware MMIO (`kernel/mmio`), DMA/IOMMU (`kernel/dma`), page tables (`kernel/pgtable`), CPU exceptions (`arch/arm64`), process supervision (`kernel/proc`), and capability minting (`kernel/cap`).
  - Only `board/*`, `kernel/mmio`, `kernel/dma`, and `kernel/dev` may import `unsafe`.
- **"User space"** (`apps/*`):
  - Programs (`apps/initd`, `apps/sh`, `apps/sshd`, `apps/doc`, `apps/gofar`, `apps/edit`, `apps/coreutils`) registered in `kernel/prog` and launched via `proc.Spawn`.
  - They cannot touch hardware registers or global tables; they can only call methods on the capability interfaces (`cap.Net`, `*vfs.NS`, `ipc.Namespace`, `gpu.Display`) handed to them by their parent. `restrict` narrows a child's capabilities the way `seccomp`/`pledge`/namespaces do on Linux.
- **Hosted mode (`board/hosted`) + Native UIs (`mac-app`, `linux-app`, `windows-app`, `ios-app`)**:
  - When hosted on macOS, Omarchy, Windows, or iOS, the entire GoDeep kernel + apps runs inside a normal host **user-space (EL0 / Ring 3)** process.
  - The native UI apps act like a thin **display server / client terminal** (similar to X11/Wayland rendering what the engine publishes over `pkg/uilink` / `pkg/hostipc` without holding state of their own).

---

## 4. Traditional OS Concept → GoDeep & GoBoot Mapping

| Traditional OS Concept | GoDeep / GoBoot Equivalent | Where It Lives |
|---|---|---|
| **Bootloader (Stage 1 & 2)** | GoBoot (`chainload=` stage 1, `boot=` + `kboot` stage 2) | `cmd/goboot/`, `board/goboot/`, `pkg/goboot/*` |
| **UEFI OS Loader (VM)** | `BOOTAA64.EFI` + DTB generator | `tools/efiboot/` |
| **BSP / HAL** (*Board Support Package / Hardware Abstraction Layer*) | Board packages behind `//go:build` tags (entry assembly, MMU, SMP, timers, device wiring) | `board/applem1/`, `board/virt/`, `board/hosted/`, `board/goboot/` |
| **Kernel Core** | Portable OS core (never imports `board/*`) | `kernel/` |
| **Process** | `proc.Proc`: PID, root `context.Context`, supervised goroutine group, capabilities, stdio, accounting | `kernel/proc/` (see [`ProcessesvsGoRoutines.md`](ProcessesvsGoRoutines.md)) |
| **`fork` / `exec`** | `proc.Spawn(ctx, parentPID, spec)` running a registered program's `Main` in a goroutine group | `kernel/proc/`, `kernel/prog/` |
| **Signals / `SIGKILL`** | Cooperative `context.Context` cancellation (every blocking API takes `ctx` first) | `kernel/proc/` |
| **OS Scheduler** | Go runtime GMP scheduler (SMP across all 10 M1 cores) + pprof labels (`pid`/`proc`) for accounting | `goos-godeep-goarch-arm64/src/runtime/`, `kernel/proc/` |
| **Syscall** (`SVC` / `syscall` trap) | Ordinary Go method call on a capability interface (no ring transition) | `kernel/cap/`, `kernel/vfs/`, `kernel/ipc/` |
| **File Descriptors / Mount Namespace** | Per-`Proc` volume namespace (`VOLUME:PATH` / `/VOLUME/PATH`) and capability values | `kernel/vfs/` |
| **IPC / Pipes / Domain Sockets** | Go channels, `io.Pipe`, named typed `ipc.Port[Req, Resp]` | `kernel/ipc/` |
| **Device Drivers & `udevd`** | Portable drivers taking `mmio.Regs`, supervised as `drv/<name>` procs by `devmgr` | `kernel/dev/`, `drivers/*` (see [`DriverModel.md`](DriverModel.md)) |
| **IOMMU & DMA** | Non-heap DMA allocator + `dma.IOMMU` (Apple DART on M1) | `kernel/dma/`, `drivers/apple/dart/` |
| **Interrupt Controller** | Oneshot IRQ bridge (`irq.Controller`, GICv3 on Parallels, AIC2 on M1) | `kernel/irq/`, `drivers/apple/aic/` |
| **Firmware / Coprocessors** | Apple Silicon runs proprietary mini-OSes on dedicated ARM cores (SSD ANS2, Display DCP, SMC, GPU AGX, SIO, ISP) over mailboxes | `kernel/rtkit/`, `drivers/apple/asc/`, `drivers/apple/*` |
| **Filesystems** | Pure-Go `io/fs.FS` + `vfs.Writable` implementations (`memfs`, `fat`, `ext4`, `ninep`, `procfs`, `sqlfs`) + single SQLite state DB (`godeep.db`) | `fs/*`, `pkg/sqlvfs/`, `pkg/settings/` |
| **Network Stack** | gVisor pure-Go TCP/IP (`netstack`, DHCP, DNS) + Tailscale (`tsnet`) + GoOutside/GoShare | `net/netstack/`, `net/tailscale/`, `kernel/net.go` |
| **PID 1 / `init` / `systemd`** | `initd` — runs boot autorun, starts `sshd`/services, launches `desktop` or falls back to `sh` | `apps/initd/` |
| **TTY / Line Discipline** | Echo, cursor editing, history, `^C` interrupt delivery | `kernel/tty/` |
| **Display Server / Compositor / WM** | Core Animation retained layer tree (`pkg/ca`) + plane planner (`pkg/compositor`) + tiling WM (`kernel/wm`) | `pkg/ca/`, `pkg/compositor/`, `kernel/gpu/`, `kernel/wm/` |
| **Shell & Userland Tools** | POSIX/Bash shell (`mvdan.cc/sh/v3`) + built-in programs (`ls`, `ps`, `curl`, `ssh`, `git`, `edit`, `doc`, `gofar`) | `apps/sh/`, `apps/sshd/`, `apps/*` |
| **Kernel Log & Crash Dump (`dmesg` / `pstore`)** | 64 KB ring buffer (`klog`), 32 MB console tape, persistent RAM boot/crash log across warm resets | `kernel/klog/`, `kernel/pstore/`, `kernel/logd.go` |
| **`kexec`** | Reset devices, clean caches, disable MMU, jump straight to a new kernel image in RAM | `board/virt/kexec.go` |

---

## 5. One Apple-Silicon Twist: Coprocessors Are Mini-OSes of Their Own

On a classic PC, the CPU talks directly to simple register-level hardware. On an Apple M1 Pro, many "devices" — the SSD controller (**ANS2**), display engine (**DCP**), system management controller (**SMC**), GPU (**AGX**), smart I/O (**SIO**), and camera (**ISP**) — are actually **separate embedded ARM cores running Apple's own RTKit firmware**.

In traditional OS terms, GoDeep's Apple drivers (`drivers/apple/{ans,dcp,smc,agx,sio,isp}`) are not just register pokers — they are **IPC clients** (`kernel/rtkit` + `drivers/apple/asc` mailboxes) talking across shared DMA buffers (mapped through Apple's **DART** IOMMU) to firmware running on those coprocessors, using memory regions and handoff tables that **GoBoot** preserved from iBoot.

---

## Related Docs

- [`cmd/goboot/README.md`](../../cmd/goboot/README.md) — GoBoot design, image layout, stage 1 & stage 2 install steps
- [`ProcessesvsGoRoutines.md`](ProcessesvsGoRoutines.md) — deep dive on OS processes/threads vs. Go goroutines
- [`UnderstandingGoRoutineFailure.md`](UnderstandingGoRoutineFailure.md) — fault isolation in GoDeep's single address space
- [`DriverModel.md`](DriverModel.md) — driver supervision, DMA, IRQ bridge, and RTKit rules
- [`Layout.md`](Layout.md) — package-by-package tour of the repository
- [`../mac/NativeMac.md`](../mac/NativeMac.md) — current hardware status on this M1 Pro MacBook Pro
