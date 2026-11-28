# GoDeep Architecture & Apple Silicon Q&A

A structured Q&A covering Apple Silicon firmware and RTKit coprocessors, Go-native process and scheduling design, hardware vs. software boundaries, self-hosting the Go compiler, and Parallels development targets.

> **Repo status note:** Several questions below were explored while evaluating `GOOS=tamago` and designing Parallels milestones. Inline **Status in godeep** notes reflect what is currently implemented in this repository.

---

## Table of Contents

1. [Apple Silicon Firmware & RTKit Coprocessors](#1-apple-silicon-firmware--rtkit-coprocessors)
   - [1.1 What else besides the NIC has firmware on Apple Silicon?](#11-what-else-besides-the-nic-has-firmware-on-apple-silicon)
   - [1.2 Do we interface with Apple's RTKit or replace it?](#12-do-we-interface-with-apples-rtkit-or-replace-it)
   - [1.3 What firmware on a Mac is readable vs. encrypted?](#13-what-firmware-on-a-mac-is-readable-vs-encrypted)
2. [Hardware Architecture & Boot Conventions](#2-hardware-architecture--boot-conventions)
   - [2.1 What is baked into silicon (ISA/hardware) vs. software convention?](#21-what-is-baked-into-silicon-isahardware-vs-software-convention)
   - [2.2 Can godeep skip Linux FDT and use Apple's native Device Tree (ADT)?](#22-can-godeep-skip-linux-fdt-and-use-apples-native-device-tree-adt)
   - [2.3 Why does Apple Silicon RAM live at high physical addresses (1 TB)?](#23-why-does-apple-silicon-ram-live-at-high-physical-addresses-1-tb)
   - [2.4 Can protobuf be used at the kernel level for Apple Silicon I/O?](#24-can-protobuf-be-used-at-the-kernel-level-for-apple-silicon-io)
   - [2.5 Can we toggle drivers like `agx` and `smp` from the console?](#25-can-we-toggle-drivers-like-agx-and-smp-from-the-console)
3. [Cores, Scheduling & Concurrency](#3-cores-scheduling--concurrency)
   - [3.1 Where does goroutine-group ("process") identity live?](#31-where-does-goroutine-group-process-identity-live)
   - [3.2 Pinning a process to each core across heterogeneous clusters](#32-pinning-a-process-to-each-core-across-heterogeneous-clusters)
   - [3.3 Learning Apple Silicon cores & building the thinnest execution layer](#33-learning-apple-silicon-cores--building-the-thinnest-execution-layer)
   - [3.4 E-cores vs. P-cores vs. Neural Engine (ANE) & task routing](#34-e-cores-vs-p-cores-vs-neural-engine-ane--task-routing)
   - [3.5 Network load balancer vs. Apple Silicon core scheduler](#35-network-load-balancer-vs-apple-silicon-core-scheduler)
   - [3.6 Multi-process boundaries & skipping POSIX threads](#36-multi-process-boundaries--skipping-posix-threads)
   - [3.7 Can Go's garbage collector be expanded to GC the SSD?](#37-can-gos-garbage-collector-be-expanded-to-gc-the-ssd)
4. [Go Toolchain, TamaGo & Self-Hosting](#4-go-toolchain-tamago--self-hosting)
   - [4.1 TamaGo limitations and when to bail on `GOOS=tamago`](#41-tamago-limitations-and-when-to-bail-on-goostamago)
   - [4.2 What does it take to run the Go compiler inside godeep?](#42-what-does-it-take-to-run-the-go-compiler-inside-godeep)
5. [Parallels Desktop Targets](#5-parallels-desktop-targets)
   - [5.1 `make parallelsmax` vs. `make parallelsnative`](#51-make-parallelsmax-vs-make-parallelsnative)

---

## 1. Apple Silicon Firmware & RTKit Coprocessors

### 1.1 What else besides the NIC has firmware on Apple Silicon?

On Apple Silicon, almost every major subsystem is abstracted behind its own embedded microcontroller running firmware—most of them running Apple's **RTKit** real-time OS on small ARM64 cores (referred to as **ASC**, or Apple System Controllers). Instead of the main CPU touching raw hardware registers, the OS communicates with these coprocessors over hardware mailboxes and shared memory.

Beyond Wi-Fi, Bluetooth, and Ethernet NICs, Apple Silicon firmware falls into three groups:

#### Core SoC Coprocessors (Pre-loaded by iBoot)
These firmware blobs live in the system's firmware partitions (and NOR flash for early boot) and are booted by iBoot before the OS executes:
- **ANS / ANS2 (Apple NVMe Storage):** Manages raw NAND flash directly (FTL, wear leveling, inline encryption) and exposes an NVMe-like mailbox interface to the main CPU.
- **DCP (Display Coprocessor):** Handles almost the entire display pipeline—panel initialization, modesetting, DisplayPort/HDMI link training, and color management—via high-level RPCs rather than raw display registers.
- **SMC (System Management Controller):** Manages power sequencing, thermals, fan control, battery charging, lid/hall sensors, and the power button.
- **SEP (Secure Enclave Processor):** Runs `sepOS` (an L4-derived microkernel, separate from RTKit) to handle hardware encryption keys, Touch ID, FileVault, and secure boot verification.
- **PMP (Power Management Processor):** Handles dynamic voltage and frequency scaling (DVFS) and SoC power-state transitions.
- **AOP (Always-On Processor):** Handles low-power background tasks such as "Hey Siri" audio buffering, ambient light sensors, IMU/accelerometers, and wake events.
- **SIO (Smart I/O):** A DMA and peripheral offload coprocessor managing low-speed buses (I2C, SPI, UART) and audio routing.

#### SoC Subsystems with OS-Loaded Firmware
These require the OS (or a driver) to load firmware at runtime after boot:
- **AGX (GPU Microcontroller):** An embedded ASC running RTKit firmware that handles GPU command scheduling, preemption, fault recovery, and GPU power management.
- **ISP (Image Signal Processor):** Runs RTKit firmware for the camera pipeline.
- **AVE (Apple Video Encoder):** Firmware-driven hardware video encoder on several generations.
- **Multi-Touch / Input (MTP & Touch Bar):** On MacBooks, the trackpad (Multi-Touch Processor) and Touch Bar require firmware loaded over SPI/HID by the OS.

#### I/O, Bus, and Board-Level Controllers
Discrete or semi-integrated controllers on the logic board carrying their own firmware (often in dedicated SPI flash or updated by macOS):
- **Thunderbolt / USB4 Controllers (ACIO) & Retimers:** Router logic and external signal retimers.
- **USB-C Power Delivery (PD) Controllers:** Dedicated chips (e.g., TI CD3217 or Apple ACE2/ACE3) negotiating USB-PD charging, DisplayPort Alt Mode, and port switching.
- **HDMI Protocol Converters:** DisplayPort-to-HDMI converter chips (e.g., Parade or MegaChips) with flash firmware.
- **SD Card Reader:** Discrete PCIe SDXC controllers (e.g., GL9755 on MacBook Pro / Mac Studio).
- **Battery Management System (BMS):** Smart battery controller handling charge telemetry and cell protection.

**Architectural takeaway:** From an OS developer's perspective, an Apple Silicon machine behaves like a **distributed system on a chip**. The main CPU (Application Processor) is one node sending mailbox messages to ~10–15 independent firmware-driven microcontrollers—which is why firmware ABI stability (especially for DCP and AGX) matters so much for non-macOS kernels.

---

### 1.2 Do we interface with Apple's RTKit or replace it?

**You interface with Apple's RTKit firmware; you do not replace it.**

- **Locked down at boot:** iBoot loads and cryptographically verifies Apple's signed firmware blobs for core coprocessors (ANS2, DCP, SMC, etc.) before your kernel executes, and those firmware memory regions are write-protected.
- **Hardware abstraction barrier:** Even if a coprocessor could be hijacked, the raw hardware interfaces behind them (such as the raw NAND bus behind ANS2 or the display engine behind DCP) are undocumented.

Your custom OS implements two layers on the Application Processor side:
1. **RTKit IPC Client (Transport Layer):** A shared kernel library (analogous to Linux's `apple_rtkit`) communicating over ASC mailboxes with 128-bit messages:
   - Boot handshake (`HELLO` and RTKit protocol version negotiation).
   - System endpoints (crash logs, syslog, ioreport, and allocating/mapping shared memory via DART/SART IOMMUs when requested).
   - Application endpoint bring-up.
2. **Subsystem Drivers (Application Layer):** Drivers for ANS2 NVMe, SMC power/thermals, AGX GPU, etc., exchanging subsystem-specific RPCs and DMA ring buffers over those endpoints.

In short, Apple's RTKit acts as the server on each coprocessor, and `godeep` implements the client protocol to drive it.

> **Status in godeep:** Implemented in [`kernel/rtkit/`](../kernel/rtkit/), [`drivers/apple/asc/`](../drivers/apple/asc/), [`drivers/apple/smc/`](../drivers/apple/smc/), [`drivers/apple/ans/`](../drivers/apple/ans/), and [`drivers/apple/agx/`](../drivers/apple/agx/).

---

### 1.3 What firmware on a Mac is readable vs. encrypted?

Per Asahi Linux's security model documentation:
- **Readable (Signed, Plaintext):** Almost all runtime firmware blobs (ANS2, DCP, AGX, ISP, AOP, Wi-Fi/BT) and macOS itself are stored in plaintext on disk (e.g., `/usr/standalone/firmware` and IPSWs). They are cryptographically signed, not encrypted.
- **Opaque (Encrypted):** Early bootloader stages (`iBoot1`/`iBoot2`), the Secure Enclave Processor (`SEP`), and two small blobs (`SMC` and `PMU`).

---

## 2. Hardware Architecture & Boot Conventions

### 2.1 What is baked into silicon (ISA/hardware) vs. software convention?

- **Baked into silicon (hardware):**
  - ARM64 instructions (`SVC`, `HVC`, `SMC`, `WFI`, `WFE`, `SEV`, memory barriers `DMB`/`DSB`/`ISB`, `MRS`/`MSR` system registers, cache/TLB ops `DC`/`IC`/`TLBI`).
  - MMIO register maps, page-table descriptor formats (`TTBR0_EL1`, `TCR_EL1`, `MAIR_EL1`).
  - Interrupt controller wire protocols (GICv3, Apple AIC/AIC2) and DART/SART IOMMU page tables.
- **Software convention:**
  - Calling conventions (`AAPCS64`, Go's register `ABIInternal`).
  - Executable binary formats (Mach-O, ELF64, Linux ARM64 `Image` header).
  - POSIX syscall numbers/layouts, RTKit RPC message schemas, ADT/FDT data layouts, and Go's goroutine/stack ABI.

---

### 2.2 Can godeep skip Linux FDT and use Apple's native Device Tree (ADT)?

Yes. `iBoot2` natively passes the binary **Apple Device Tree (ADT)** to the boot stage. Linux expects a **Flattened Device Tree (FDT)**, which is why `m1n1` translates ADT into FDT when booting Linux-style images. `godeep` can parse ADT directly if desired, or continue consuming the FDT that `m1n1` provides (which keeps `board/applem1`, QEMU `sbsa-ref` / `fakem1n1`, QEMU `virt`, and Parallels `efiboot` on one shared [`kernel/fdt`](../kernel/fdt/) parser).

---

### 2.3 Why does Apple Silicon RAM live at high physical addresses (1 TB)?

Apple Silicon does not place DRAM at `0x0`:
- Base M1 (`t8103`) starts DRAM at `0x8_0000_0000` (32 GB).
- M1 Pro / M1 Max (`t6000` / `t6001`) starts DRAM at `0x100_0000_0000` (1 TB).

A bare-metal kernel must never assume DRAM starts at low 32-bit addresses—it needs 4-level 48-bit ARM64 stage-1 page tables and a Go runtime heap address space (`heapAddrBits >= 41`) large enough to cover 1 TB+ physical addresses, validated dynamically against the device tree.

> **Status in godeep:** Implemented with 4-level 48-bit page tables in [`kernel/pgtable/`](../kernel/pgtable/), `heapAddrBits = 41` (covering up to 2 TiB with 64 MiB arenas) in `GOOS=godeep`, and dynamic memory-layout verification in [`board/applem1/`](../board/applem1/).

---

### 2.4 Can protobuf be used at the kernel level for Apple Silicon I/O?

- **At the hardware/firmware boundary — No:** Raw Apple Silicon I/O uses fixed binary layouts: MMIO registers, 128-bit RTKit mailbox messages, and DMA ring descriptors. Protobuf cannot replace those wire formats.
- **For internal `godeep` IPC — Yes (with caveats):** Protobuf can define schemas for kernel-to-driver or process-to-driver messaging. For latency-sensitive hot paths, avoid per-message heap allocations by using pre-allocated buffers, zero-allocation codecs, or typed Go structs over channels (the approach `godeep` uses in [`kernel/ipc/`](../kernel/ipc/)).

---

### 2.5 Can we toggle drivers like `agx` and `smp` from the console?

Yes. Booting with conservative defaults (e.g., 1 core, experimental hardware held back) and exposing interactive console commands to bring up subsystems on demand is a great pattern for bare-metal bring-up and bisecting hardware hangs.

> **Status in godeep:** Implemented via `enable smp`, `enable agx`, etc. in [`programs/sh/enable.go`](../programs/sh/enable.go), [`board/applem1/features.go`](../board/applem1/), and [`board/virt/`](../board/virt/).

---

## 3. Cores, Scheduling & Concurrency

### 3.1 Where does goroutine-group ("process") identity live?

Go does not expose general goroutine-local storage (GLS). There are three practical designs:
1. **Context + pprof labels (no runtime patch):** Carry `*proc.Proc` / `context.Context` explicitly and attach `runtime/pprof.Do` labels (`pid`, `proc`) so child goroutines automatically inherit accounting identity and `runtime.Stack` reports it for `ps`/`top`.
2. **Runtime `g` field (custom runtime):** Add a `pid uint64` (or `*Proc`) field directly to `runtime.g` (`runtime/runtime2.go`) inherited in `newproc`.
3. **Process table data structure:** A mutex-protected table (`map[int]*Proc` or fixed-size array) tracking PID, parent PID, root `context.CancelFunc`, state, stdio, capabilities (`*vfs.NS`, `cap.Net`, IPC ports), and resource limits.

> **Status in godeep:** Implemented in [`kernel/proc/`](../kernel/proc/) using `proc.Proc`, `p.Go(fn)` with `pprof` labels (`pid`/`proc`) for accounting and panic containment, and `proc.Snapshot()`.

---

### 3.2 Pinning a process to each core across heterogeneous clusters

To lock a process (goroutine group) to a specific physical core:
- **Standard/patched Go runtime:** Bind an OS thread (`M`) to a physical core via `MPIDR_EL1` affinity, pin the goroutine with `runtime.LockOSThread()`, and route child goroutines to a core-local runqueue.
- **Bare-metal `godeep`:** Map 1 `M` per physical core, assign one scheduler `P` per core, and restrict cross-cluster work-stealing between Efficiency (E) and Performance (P) clusters so a core's goroutines remain local to its cluster.

---

### 3.3 Learning Apple Silicon cores & building the thinnest execution layer

Key primary references:
- **Boot & bare-metal execution:** [AsahiLinux/m1n1](https://github.com/AsahiLinux/m1n1) — the canonical minimal bare-metal loader and hypervisor for Apple Silicon.
- **Hardware & boot documentation:** Asahi Linux Wiki (*Introduction to Apple Silicon*, ADT, AIC/AIC2, RTKit, DART/SART).
- **ISA & microarchitecture:** ARMv8.4-A / ARMv8.5-A Architecture Reference Manual and Dougall Johnson's Apple M1 microarchitecture notes.

---

### 3.4 E-cores vs. P-cores vs. Neural Engine (ANE) & task routing

- **E-cores & P-cores:** Both are general-purpose ARM64 CPUs executing the same instruction set, brought up via spin-table / Apple PMGR CPU-start registers using `MPIDR_EL1` cluster/core IDs. They differ in clock speed, pipeline width, cache hierarchy, and power draw.
- **Neural Engine (ANE):** Not a general-purpose CPU—it is a fixed-function ML accelerator driven by submitting compiled tensor graphs over MMIO/DMA queues. Goroutines cannot run on the ANE.
- **Where routing intelligence should live:** Inside the kernel scheduler. Processes/goroutine groups declare intent/QoS hints (e.g., `Background`, `Interactive`, `Compute`), and the scheduler places them onto E-core vs. P-core runqueues based on those hints plus thermal/power telemetry.

---

### 3.5 Network load balancer vs. Apple Silicon core scheduler

| Dimension | Network Load Balancer | Apple Silicon Core Scheduler |
|---|---|---|
| **Timescale** | Milliseconds to microseconds | Nanoseconds to microseconds |
| **State** | Stateless or connection-scoped | Shared RAM, private L1/L2 caches |
| **Constraints** | Bandwidth, latency, node health | Cache locality, E/P cluster asymmetry, memory barriers (`DMB`), thermal & power budgets |

---

### 3.6 Multi-process boundaries & skipping POSIX threads

- **What defines multiple processes (beyond single-address-space):** Hardware address-space isolation (distinct ARM64 `TTBR0_EL1` page tables), isolated capability/handle tables, and per-process CPU/memory quotas.
- **Do we gain anything by not reinventing POSIX threads (`pthreads`)?** Yes—a huge amount. POSIX threads carry decades of legacy complexity (per-thread `errno`, signal masks, cancellation points, heavy 1:1 kernel stacks). Exposing Go's M:N goroutines (plus optional core/cluster pinning) keeps the kernel dramatically smaller, faster, and simpler.

---

### 3.7 Can Go's garbage collector be expanded to GC the SSD?

**Do not extend Go's RAM mark-and-sweep GC to manage raw NAND flash.** Apple's ANS2 coprocessor firmware already runs the flash translation layer (FTL), wear leveling, bad-block management, and NAND block garbage collection internally.

What *does* make sense at the Go layer is a separate, asynchronous **filesystem / object-store garbage collector** that reclaims unreferenced extents or snapshots and issues standard NVMe `TRIM` / `Deallocate` commands to ANS2.

---

## 4. Go Toolchain, TamaGo & Self-Hosting

### 4.1 TamaGo limitations and when to bail on `GOOS=tamago`

Stock `GOOS=tamago` was designed for single-core embedded USB devices (`i.MX6ULL`), bringing four major limitations for Apple Silicon:
1. **No asynchronous goroutine preemption:** Cooperative scheduling only—a tight loop without calls or allocations starves a core forever, and there is no hardware CPU `pprof`.
2. **No native ARM64 SMP M-parking:** Multi-core support was `amd64`-only; adding ARM64 SMP on top of TamaGo required maintaining runtime workarounds for non-parking Ms.
3. **39-bit MMU / low-RAM assumptions:** TamaGo's arm64 MMU only maps the first 512 GB, below M1 Pro's 1 TB DRAM base.
4. **No executable code allocation (`MmapCodeSegment`)** for JIT engines like `wazero`.

**Takeaway:** TamaGo is great for initial single-core bring-up, but once an OS needs ARM64 SMP, async preemption, CPU profiling, 1 TB+ DRAM, and JIT execution, maintaining a dedicated upstream Go fork (`GOOS=godeep GOARCH=arm64`) is much cleaner than fighting TamaGo's assumptions.

> **Status in godeep:** Completed. `godeep` has migrated off `GOOS=tamago` onto its dedicated upstream Go 1.27.4 fork (`goos-godeep-goarch-arm64`) with native `arch/arm64`, real SMP M parking + bare-metal `netpoll`, EL1 async goroutine preemption + 100 Hz hardware CPU `pprof`, 1 TB+ 48-bit MMU (`heapAddrBits = 41`), and a 256 MB `NormalExec` JIT code pool for `wazero`'s ARM64 compiler.

---

### 4.2 What does it take to run the Go compiler inside godeep?

Running `cmd/compile`, `cmd/link`, and `cmd/go` inside `godeep` requires:
1. A writable filesystem (for `.go` sources, `.a` build artifacts, and temp build cache).
2. A VFS layer exposing `os` / WASI file primitives.
3. Isolated command execution with separate `Args`, `Env`, `Stdin`, `Stdout`, and `Stderr`.
4. Enough RAM (hundreds of MBs) and fast execution (e.g., `wazero` ARM64 JIT for WASI compiler binaries, or a native ELF64 loader for `GOOS=godeep` binaries).

> **Status in godeep:** Working today via [`programs/gocmd/`](../programs/gocmd/), [`tools/mktoolchain/`](../tools/mktoolchain/), and [`programs/wasm/`](../programs/wasm/) (running Go 1.27.4 `compile.wasm` + `link.wasm` on `wazero`'s ARM64 JIT over 9P / `ram:`, verified end-to-end with `go build`, `go run`, and `go test -v` in `make check-parallelsmax`).

---

## 5. Parallels Desktop Targets

### 5.1 `make parallelsmax` vs. `make parallelsnative`

`godeep` separates **maximum virtualized throughput** from **bare-metal M1 boot parity** into two Parallels Desktop targets:

#### `make parallelsmax` (Throughput & Feature Stress Milestone)
- **Goal:** Max out everything `godeep` supports inside Parallels without destabilizing the macOS host.
- **Configuration:** Up to `host_cores - 2` vCPUs (e.g., 8 cores on a 10-core M1 Pro), safe host RAM share, full VirtIO devices (network, framebuffer/GOP, 9P toolchain mount), SMP enabled at boot.
- **Purpose:** Stress-testing SMP scaling (`burn 8 10`), scheduler/GC throughput, `wazero` ARM64 JIT (`go build` / `go run` / `go test`), and the desktop/window manager at full speed.

#### `make parallelsnative` (Native M1 Parity Target)
- **Goal:** Maximize similarity to booting natively on Apple Silicon M1 (`m1n1` → `godeep`) for the highest-signal pre-hardware testing.
- **Configuration:** Boots with `godeep.native` (single core until `enable smp`, native autorun + desktop flow, minimal paravirtualized conveniences, raw serial console matching `m1n1` bring-up).
- **Purpose:** Catching ARM64 MMU, exception vector, interrupt, timer, and boot-sequence regressions in seconds before installing to the Mac ESP with `make native`.

> **Status in godeep:** Both targets (`make parallelsmax`, `make check-parallelsmax`, `make parallelsnative`, `make check-parallelsnative`) are implemented in [`Makefile`](../Makefile) using [`tools/efiboot/`](../tools/efiboot/) and [`tools/pdcheck/`](../tools/pdcheck/).
