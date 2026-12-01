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
6. [Follow-Up Q&A: ANE, ARM64 ISA, XNU, Go Runtime, VFS & Boot Chain](#6-follow-up-qa-ane-arm64-isa-xnu-go-runtime-vfs--boot-chain)
   - [6.1 Does Go or any language besides Metal offer an API to the Neural Engine (ANE)?](#61-does-go-or-any-language-besides-metal-offer-an-api-to-the-neural-engine-ane)
   - [6.2 What do I lose by targeting generic `arm64`/`aarch64` instead of Apple-specific `arm64`?](#62-what-do-i-lose-by-targeting-generic-arm64aarch64-instead-of-apple-specific-arm64)
   - [6.3 Does XNU have example code for E-core / P-core scheduler routing?](#63-does-xnu-have-example-code-for-e-core--p-core-scheduler-routing)
   - [6.4 Does XNU have documented example code for interfacing with RTKit?](#64-does-xnu-have-documented-example-code-for-interfacing-with-rtkit)
   - [6.5 Since network I/O and hardware I/O are both I/O, why isn't Go dominant in hardware orchestration?](#65-since-network-io-and-hardware-io-are-both-io-why-isnt-go-dominant-in-hardware-orchestration)
   - [6.6 What breaks in `godeep` if I remove `wasm` and `wazero` imports?](#66-what-breaks-in-godeep-if-i-remove-wasm-and-wazero-imports)
   - [6.7 With Apple Silicon's hardware memory safety plus Go's memory safety, what is still missing?](#67-with-apple-silicons-hardware-memory-safety-plus-gos-memory-safety-what-is-still-missing)
   - [6.8 What is Go's goroutine ABI?](#68-what-is-gos-goroutine-abi)
   - [6.9 Can we make the VFS the real filesystem backing Go's `os` and `io/fs`?](#69-can-we-make-the-vfs-the-real-filesystem-backing-gos-os-and-iofs)
   - [6.10 How much design simplicity do I still get when everything is goroutines despite Go's process assumptions?](#610-how-much-design-simplicity-do-i-still-get-when-everything-is-goroutines-despite-gos-process-assumptions)
   - [6.11 Asynchronous Go-level GC for a persistent object store with NVMe `TRIM` / `Deallocate` to ANS2](#611-asynchronous-go-level-gc-for-a-persistent-object-store-with-nvme-trim--deallocate-to-ans2)
   - [6.12 Can `godeep` skip both FDT and the `m1n1` boot dependency?](#612-can-godeep-skip-both-fdt-and-the-m1n1-boot-dependency)
   - [6.13 iBoot-loaded controllers (`ANS2`, `DCP`, `SMC`, `SEP`, `PMP`, `AOP`, `SIO`) — why leaving them to iBoot is a win](#613-iboot-loaded-controllers-ans2-dcp-smc-sep-pmp-aop-sio--why-leaving-them-to-iboot-is-a-win)
   - [6.14 Does `m1n1` run on top of `iBoot1` and `iBoot2`, or instead of them?](#614-does-m1n1-run-on-top-of-iboot1-and-iboot2-or-instead-of-them)
   - [6.15 Why is there a mix of iBoot-loaded vs. OS-loaded controllers (like AGX)?](#615-why-is-there-a-mix-of-iboot-loaded-vs-os-loaded-controllers-like-agx)
   - [6.16 Listing the Apple Device Tree directly (`adt` / `devtree` and `make adt`)](#616-listing-the-apple-device-tree-directly-adt--devtree-and-make-adt)
   - [6.17 What are DMA buffers (and why are they outside Go's GC)?](#617-what-are-dma-buffers-and-why-are-they-outside-gos-gc)
   - [6.18 How does XNU address the 6 remaining memory/hardware safety risks?](#618-how-does-xnu-address-the-6-remaining-memoryhardware-safety-risks)
   - [6.19 What is Go's GMP scheduler?](#619-what-is-gos-gmp-scheduler)
   - [6.20 Summary: What changed when we bailed on TamaGo for a from-scratch kernel?](#620-summary-what-changed-when-we-bailed-on-tamago-for-a-from-scratch-kernel)
   - [6.21 Do I still need `fakem1n1`?](#621-do-i-still-need-fakem1n1)
   - [6.22 What is FTL (ANS2's internal FTL)?](#622-what-is-ftl-ans2s-internal-ftl)
   - [6.23 What are errata / chicken bits?](#623-what-are-errata--chicken-bits)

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

Yes. `iBoot2` natively passes the binary **Apple Device Tree (ADT)** to the boot stage. Linux expects a **Flattened Device Tree (FDT)**, which is why `m1n1` translates ADT into FDT when booting Linux-style images. `godeep` can parse ADT directly if desired, or continue consuming the FDT that `m1n1` provides (which keeps `board/applem1`, Parallels `sbsa-ref` / `fakem1n1`, Parallels `virt`, and Parallels `efiboot` on one shared [`kernel/fdt`](../kernel/fdt/) parser).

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

> **Status in godeep (2026-11-29):** merged into one target: `make parallels` boots with the max profile (and `check-parallels` checks it); `make parallels BOOTARGS=godeep.native` gives the native boot policy. Previously both targets (`make parallelsmax`, `make check-parallelsmax`, `make parallelsnative`, `make check-parallelsnative`) were implemented in [`Makefile`](../Makefile) using [`tools/efiboot/`](../tools/efiboot/) and [`tools/pdcheck/`](../tools/pdcheck/).

---

## 6. Follow-Up Q&A: ANE, ARM64 ISA, XNU, Go Runtime, VFS & Boot Chain

### 6.1 Does Go or any language besides Metal offer an API to the Neural Engine (ANE)?

No official public low-level API exists for the Apple Neural Engine—**not even in Metal**.
- **On macOS/iOS:** Apple exposes the ANE publicly only through **Core ML** (and frameworks that delegate to Core ML, such as Vision, NaturalLanguage, or ONNX Runtime's Core ML execution provider; note Metal/MLX target the GPU, not the ANE directly). Under the hood, `AppleNeuralEngine.framework` and the `H11ANEIn` IOKit driver are private and undocumented.
- **Why:** The ANE is a fixed-function tensor-graph accelerator, not a general-purpose CPU or programmable shader GPU. Models are compiled into proprietary ANE microcode/graphs (`MIL` → `ANECompiler`), mapped through a DART IOMMU into DMA buffers, and submitted over MMIO/queue registers. You cannot run Go goroutines on it.
- **In `godeep` / bare metal:** There is no official bare-metal ABI; community reverse-engineering (e.g., Asahi-adjacent ANE work) is still experimental. Any future `godeep` driver would be a graph-submission driver over MMIO/DMA/DART, not a goroutine execution target.

---

### 6.2 What do I lose by targeting generic `arm64`/`aarch64` instead of Apple-specific `arm64`?

Targeting standard `arm64`/`aarch64` preserves the entire ARMv8 base ISA, NEON/AdvSIMD, crypto extensions, standard stage-1 MMU page tables, and portability across Parallels `virt`, Parallels, and Apple Silicon. What you give up unless you opt in:

- **AMX (Apple Matrix Coprocessor):** Undocumented Apple-only matrix tile instructions built into every P- and E-core (the source of Accelerate/BLAS's huge matrix-multiply speedup).
- **16 KB page tables (vs. 4 KB):** Apple Silicon's TLBs are tuned for 16 KB translation granules (4× larger TLB reach and shallower walks than 4 KB). Apple Silicon *does* support 4 KB granules in EL1—which `godeep` uses today so [`kernel/pgtable/`](../kernel/pgtable/) works uniformly across Parallels, Parallels, and M1.
- **Apple TSO (Total Store Order) mode:** A proprietary `ACTLR_EL1` bit enabling x86-like memory ordering (used by Rosetta 2).
- **ARMv8.4/8.5-A instructions if building with Go's default `GOARM64=v8.0`:** LSE atomics (`LDADD`/`CAS`), dot-product (`UDOT`/`SDOT`), FP16, Pointer Authentication (`PAC`), and Branch Target Identification (`BTI`). M1 implements ARMv8.5-A (without SVE/MTE), so raising `GOARM64=v8.4` or `v8.5` recovers standard ARM extensions without breaking portability on modern v8.4+ hosts.
- **Apple-proprietary system registers (`IMPDEF` / `HID*` / Apple PMU / fast IPI):** Core microarchitecture tuning, hardware performance counters (`PMCR0`), and Apple's fast IPI registers (`IPI_RR_LOCAL`/`GLOBAL`).

*(Note: M1–M3 do not implement ARM SVE/SVE2, so targeting generic `arm64` does not forfeit SVE on M1.)*

---

### 6.3 Does XNU have example code for E-core / P-core scheduler routing?

**Yes.** Apple's open-source XNU repository (`apple-oss-distributions/xnu`) contains the real Asymmetric Multi-Processing (AMP) scheduler used on Apple Silicon:
- **`osfmk/kern/sched_amp.c` & `osfmk/kern/sched_amp_common.c`:** Separate E-cluster and P-cluster runqueues, spill/steal thresholds when P-cores are saturated or idle, and core recommendation masks.
- **`osfmk/kern/sched_clutch.c` & `osfmk/kern/sched_edge.c`:** Apple's modern **Clutch / Edge** scheduler, which groups threads by thread-group and QoS bucket (`Background` → E-cores, `UserInteractive`/`UserInitiated` → P-cores) and balances across clusters using latency and energy models.
- **`osfmk/kern/thread_policy.c` & `osfmk/kern/clpc.c`:** Policy/QoS inheritance and hooks into the Closed-Loop Performance Controller (CLPC) for thermal and power telemetry.

This is a great reference if `godeep` later adds E-cluster vs. P-cluster `P` runqueues in `goos-godeep-goarch-arm64`.

---

### 6.4 Does XNU have documented example code for interfacing with RTKit?

**No.** Apple's RTKit client (`AppleRTKit` / `AppleASCWrap`) and coprocessor drivers (`AppleANS2`, `AppleDCP`, `AppleSMC`, `AGX`) live in **closed-source IOKit kexts**, not in open-source XNU.

The clearest open references for implementing an RTKit client are:
- **Linux mainline / Asahi Linux:** `drivers/soc/apple/rtkit.c`, `drivers/soc/apple/rtkit-internal.h`, and `drivers/mailbox/apple-mailbox.c`.
- **Asahi `m1n1`:** `src/rtkit.c` and `src/asc.c` (minimal bare-metal C, closest to `godeep`'s design).
- **`godeep` itself:** [`kernel/rtkit/`](../kernel/rtkit/) and [`drivers/apple/asc/`](../drivers/apple/asc/).

---

### 6.5 Since network I/O and hardware I/O are both I/O, why isn't Go dominant in hardware orchestration?

Network orchestration operates in the microsecond–millisecond range behind an OS kernel that abstracts interrupts, virtual memory, and DMA. Low-level hardware orchestration runs into several friction points with stock Go:
1. **GC latency & ISR constraints:** Hard real-time interrupt handlers and microsecond hardware loops cannot tolerate GC write barriers, stack splits, or heap allocation (`//go:nosplit` forbids allocations and interface calls).
2. **Missing bare-metal language ergonomics:** Stock Go has no `volatile` MMIO qualifier, no inline assembly inside `.go` files (requiring separate Plan 9 `.s` files), no packed register bitfield types, and assumes a host OS for threads/signals/memory (`godeep` maintains a custom Go fork, `goos-godeep-goarch-arm64`, to bridge this).
3. **DMA & memory ownership:** Go's GC owns the Go heap; device-visible buffers must live in a separate unmanaged DMA pool with explicit physical/IOVA lifetimes and cache coherency ([`kernel/dma/`](../kernel/dma/)).
4. **Runtime footprint:** A Go runtime + scheduler + GC costs several megabytes of RAM and binary size—negligible on a 16 GB Mac, impossible on 64 KB microcontrollers where C and Rust dominate.
5. **Ecosystem inertia:** Decades of C/C++ (and now Rust) driver codebases, vendor SDKs, and static analysis tools.

**Why Go works well for `godeep` on Apple Silicon anyway:** On Apple Silicon, hard real-time microsecond loops (NAND FTL, display timing, thermal loops) already run on the coprocessors in Apple's RTKit firmware. The main CPU OS is predominantly a **message-passing and I/O orchestrator**—which plays directly to Go's strengths.

---

### 6.6 What breaks in `godeep` if I remove `wasm` and `wazero` imports?

The core kernel (`arch/`, `board/`, `drivers/`, `fs/`, `net/`, `kernel/proc`, `kernel/dev`, `kernel/vfs`, `kernel/tty`, `kernel/wm`, `programs/sshd`, `programs/coreutils`) has **zero dependency** on `wasm` or `wazero` and will boot and run normally without them.

Removing `programs/wasm` and `github.com/tetratelabs/wazero` breaks exactly four areas:
1. **[`programs/wasm/`](../programs/wasm/):** The WASI preview 1 runtime and compiled-module `Cache`.
2. **[`programs/gocmd/`](../programs/gocmd/):** The in-OS `go build` / `go run` / `go test` toolchain runner (which executes Go's `compile.wasm` and `link.wasm` via `wazero`'s ARM64 JIT).
3. **Thin wiring in [`kernel/kernel.go`](../kernel/kernel.go) and [`programs/sh/sh.go`](../programs/sh/sh.go):** Initializing/closing `env.WASM` and executing `.wasm` binaries or the `go` builtin from the shell.
4. **Build/test plumbing:** [`tools/wazero-overlay/`](../tools/wazero-overlay/), `make wasm`, `make push`, the WASI steps in `make check-virt`, and the self-hosted Go compiler steps in `make check-parallelsmax`.

**Trade-off:** Removing `wazero` shrinks the kernel image by several megabytes, drops the overlay step, and allows plain `go vet ./...` (without `-stdmethods=false`), at the cost of losing dynamic `.wasm` binaries and in-OS `go build`/`go run` until replaced with a native `GOOS=godeep` binary loader.

---

### 6.7 With Apple Silicon's hardware memory safety plus Go's memory safety, what is still missing?

Apple Silicon gives you MMU permissions (`WXN`/`PAN`/`PXN`), Pointer Authentication (`PAC`), DART/SART IOMMU isolation, SEP, and verified boot; Go gives you bounds checks, type safety, and garbage-collected heap lifetimes. Even with both combined, six real risk classes remain:

1. **Data races in Go:** Go does not prevent data races at compile time. Unsynchronized concurrent writes to multi-word values (slices, interfaces, maps) can tear headers/pointers and break Go's memory safety at runtime (which is why `go test -race -count=50` is mandatory for kernel/driver code).
2. **The `unsafe` & assembly Trusted Computing Base (TCB):** [`arch/arm64/`](../arch/arm64/), [`board/*`](../board/), [`kernel/mmio/`](../kernel/mmio/), [`kernel/dma/`](../kernel/dma/), [`kernel/pgtable/`](../kernel/pgtable/), and the `GOOS=godeep` runtime bypass Go's type system. A single bad address or missing cache/barrier op (`DC CIVAC` / `DSB`) can corrupt arbitrary RAM.
3. **DMA & hardware/firmware bugs outside Go's GC:** DMA buffers live outside the Go heap and are freed manually (`buf.Free()`). Freeing a buffer while a device still holds its descriptor causes DMA use-after-free, and misconfigured DART/SART tables can let peripherals overwrite kernel memory.
4. **Availability / resource exhaustion:** Memory safety does not prevent goroutine leaks, deadlocks, livelocks, or unbounded allocations causing an OOM crash of the entire single-address-space kernel.
5. **Single-address-space blast radius:** Without per-process `TTBR0_EL1` page tables, an unrecovered panic in a third-party goroutine (spawned with bare `go` instead of `p.Go`) or a runtime `throw` kills the whole OS, and kernel secrets in RAM are not hardware-isolated from arbitrary native code (unless isolated via WASI or separate address spaces).
6. **Microarchitectural side channels:** Speculative execution and prefetcher leaks (e.g., Apple Silicon DMP / GoFetch) sit below both the language and page-table layers.

---

### 6.8 What is Go's goroutine ABI?

Go's goroutine & calling ABI (`ABIInternal` on ARM64) is the contract between the Go compiler and runtime that makes millions of tiny, preemptible, garbage-collected goroutines possible:
- **Dedicated `g` register (`R28` on ARM64):** Always holds the pointer to the current goroutine's `runtime.g` struct (`stack.lo`, `stack.hi`, `stackguard0`, `m`, `sched`).
- **Register calling convention (`ABIInternal`, Go 1.18+):** Passes up to 16 integer arguments in `R0–R15` and 16 FP arguments in `F0–F15` (whereas `ABI0` passes arguments on the stack and is used across Go↔assembly boundaries).
- **Growable contiguous stacks & preemption check:** Function prologues check `SP <= g.stackguard0`. If triggered, the function enters `runtime.morestack` to either allocate a larger stack and copy/adjust pointers, or yield if the runtime set `stackguard0 = stackPreempt` to request preemption.
- **Liveness / pointer stack maps & async safe points:** The compiler emits metadata at call sites and async-preemption points telling the GC which stack slots and registers hold live pointers.
- **Write barriers & `//go:nosplit`:** Heap pointer stores emit GC write-barrier checks. Low-level exception/IRQ handlers (`//go:nosplit`, such as [`arch/arm64/`](../arch/arm64/) and `preempt_godeep_arm64.s`) must preserve `R28`, avoid stack growth, and strictly respect `ABIInternal` register spill/save conventions.

---

### 6.9 Can we make the VFS the real filesystem backing Go's `os` and `io/fs`?

**Yes—and `godeep` is already halfway there.**
- Today [`kernel/vfs/`](../kernel/vfs/) (`*vfs.NS`) implements Go's `io/fs.FS` plus `vfs.Writable` across `ram:` (`memfs`), `fat`, `ext4`, `ninep`, `proc:`, and `sys:` with per-`Proc` capability passing (`VOLUME:PATH`).
- To make standard Go `os.Open`, `os.Create`, `os.Stat`, `os.ReadDir`, etc. work transparently against `kernel/vfs`, wire `GOOS=godeep`'s `syscall` file hooks (`open`, `read`, `write`, `close`, `stat`, `getdents`, `unlink`, `mkdir`, `rename`) in `goos-godeep-goarch-arm64` to call a registered kernel VFS backend—ideally resolving the calling goroutine's `*proc.Proc` namespace (via a `g`-attached handle or fallback root namespace).
- **Payoff:** Unmodified Go standard library code and native Go tools (`cmd/compile`, `cmd/go`, user programs) can use standard `os.*` directly on top of `godeep`'s capability-isolated VFS with no WASI translation layer.

---

### 6.10 How much design simplicity do I still get when everything is goroutines despite Go's process assumptions?

Even though Go's standard library assumes one process per address space, keeping everything as goroutines eliminates **most of a traditional OS kernel**:
- **No syscall ABI or user↔kernel crossings:** Capabilities (`*vfs.NS`, `cap.Net`, `*ipc.Namespace`) are ordinary Go interfaces—zero trap overhead, zero `copy_from_user`, compile-time type checking.
- **No POSIX process/thread machinery:** No `fork()` CoW page-table cloning, no `pthreads`, no POSIX signal masks, no `futex` kernel/user split, no `epoll`/`kqueue` boilerplate—just `proc.Spawn`, `p.Go`, channels, and `context.Context`.
- **One unified scheduler:** Drivers, TCP/IP (`netstack`), `sshd`, the window manager, and shell commands all share Go's GMP scheduler.
- **Clean panic & lifetime boundaries:** Canceling a `Proc`'s root `context.Context` tears down its goroutine tree; panics inside `p.Go` kill only that `Proc`.

**Where Go's process assumptions still add friction:**
- Standard-library globals (`os.Args`, `os.Stdin`/`Stdout`/`Stderr`, `os.Getenv`, working directory, `flag.CommandLine`, `http.DefaultServeMux`) are process-wide. Running arbitrary unmodified third-party `main()` binaries concurrently in one address space therefore requires either passing explicit `Env` capabilities (as `godeep` built-ins do), isolating them inside `wazero` (as `godeep` does for `.wasm` and `cmd/compile`), or running separate address spaces.
- Third-party libraries that spawn bare `go` goroutines can still crash the kernel on an unrecovered panic.

---

### 6.11 Asynchronous Go-level GC for a persistent object store with NVMe `TRIM` / `Deallocate` to ANS2

This is a clean, idiomatic storage design for `godeep`—distinct from Go's RAM garbage collector:
- **Architecture:** Build a **log-structured / copy-on-write (CoW) / content-addressed object store** (in the spirit of LFS, ZFS, or Plan 9's Venti/Fossil) that appends immutable extents sequentially to NVMe and commits atomic root pointers.
- **Background SSD GC `Proc`:** A supervised kernel `Proc` periodically walks live root snapshots, marks reachable extents, compacts sparse segments, and issues **NVMe Dataset Management (`DSM` / `Deallocate` / `TRIM`)** commands for dead LBA ranges to ANS2.
- **Why it pairs well with Apple Silicon ANS2:** Sequential writes plus explicit `Deallocate` align with NAND erase blocks and ANS2's internal FTL, cutting write amplification while giving `godeep` crash-safe atomic snapshots and deduplication.
- **What `godeep` needs to enable it:** [`drivers/apple/ans/`](../drivers/apple/ans/) and [`drivers/nvme/`](../drivers/nvme/) already implement NVMe block read/write ([`kernel/block/`](../kernel/block/)); adding a `Discard(lba, count)` / NVMe `DSM` (`opcode 0x09`, `AD` attribute) method to `block.Writer` provides the hardware hook.

---

### 6.12 Can `godeep` skip both FDT and the `m1n1` boot dependency?

**Yes, technically—`godeep` can boot directly from `iBoot2` as a custom Mach-O kernel without `m1n1` or FDT—but there is a clear engineering trade-off.**

To boot directly from `iBoot2` (blessed via `kmutil configure-boot -c <macho>` in macOS Recovery, the exact same hook Asahi uses to install `m1n1`), `board/applem1` would have to supply everything `m1n1` currently handles:
1. **Mach-O (`MH_EXECUTE`) packaging:** Wrap `godeep` with a Mach-O header and `LC_SEGMENT_64` / `LC_UNIXTHREAD` load commands instead of a Linux ARM64 `Image` header.
2. **Apple `boot_args` in `x0`:** Decode XNU's `boot_args` struct directly (DRAM base/size, framebuffer geometry, command line, and pointer/size of the binary **Apple Device Tree (ADT)**).
3. **Native ADT parser:** Parse Apple's binary ADT format directly (now implemented in [`kernel/adt/`](../kernel/adt/)).
4. **Early Apple Silicon bring-up:** CPU `HID*` errata/chicken bits, enabling EL1 timer/FP/PMU access, and starting secondary cores via Apple PMGR CPU-start registers instead of `m1n1`'s spin table.
5. **Loss of `m1n1`'s dev/debug safety net:** Without `m1n1`, you lose 2-second tethered USB-C kernel reloading (proxy/chainload) and `m1n1`'s EL2 hypervisor for tracing hardware faults.

**Recommended path:** Keep `m1n1` as the boot/debug loader while bringing up Apple Silicon drivers, and treat direct `iBoot2` Mach-O + [`kernel/adt/`](../kernel/adt/) boot as an optional "zero-dependency native" milestone once hardware bring-up is mature.

---

### 6.13 iBoot-loaded controllers (`ANS2`, `DCP`, `SMC`, `SEP`, `PMP`, `AOP`, `SIO`) — why leaving them to iBoot is a win

Not having to touch or replace iBoot's pre-loaded firmware is a major advantage for `godeep`:
- **Instant display (`DCP`):** The 3456×2234 Liquid Retina XDR panel is already initialized and scanning out from frame 1.
- **Safe storage (`ANS2`):** Raw NAND FTL, wear leveling, bad-block management, and encryption stay safely inside Apple's verified firmware.
- **Hardware safety (`SMC` & `PMP`):** Power rails, battery protection, thermal limits, and fans are already guarded, making it very hard for an experimental kernel to damage hardware.
- **Minimal kernel surface:** `godeep` only needs a clean RTKit client ([`kernel/rtkit/`](../kernel/rtkit/)) talking mailbox RPCs to already-booted coprocessors.

---

### 6.14 Does `m1n1` run on top of `iBoot1` and `iBoot2`, or instead of them?

**Always on top of (after) both `iBoot1` and `iBoot2`—never instead of them.**

Apple Silicon's boot chain is anchored in immutable silicon BootROM:
```text
BootROM (silicon)
  └─▶ LLB / iBoot1 (NOR flash, Apple-signed)
        └─▶ iBoot2 (APFS Preboot/Recovery, Apple-signed; loads ANS2/DCP/SMC/SEP/PMP/AOP/SIO)
              └─▶ LocalPolicy-blessed custom Mach-O: m1n1 (or a direct Mach-O godeep)
                    └─▶ godeep arm64 Image (with FDT in x0)
```
Even in Permissive Security mode, `iBoot1` and `iBoot2` always execute first; `kmutil configure-boot` simply configures `iBoot2`'s LocalPolicy to launch `m1n1` as the OS kernel stage instead of macOS's `kernelcache`.

---

### 6.15 Why is there a mix of iBoot-loaded vs. OS-loaded controllers (like AGX)?

The split follows **boot necessity vs. size, churn, and OS-driver coupling**:
- **Pre-loaded by `iBoot` (`SEP`, `SMC`, `PMP`, `ANS2`, `DCP`, `AOP`, `SIO`):** Everything required *before* the OS root filesystem is mounted—secure boot and keys (`SEP`), power/thermal safety (`SMC`, `PMP`), reading the OS off NAND (`ANS2`), and drawing the boot/FileVault/Recovery UI (`DCP`).
- **Loaded at runtime by the OS (`AGX`, `ISP`, `AVE`, `MTP`/Trackpad, Wi-Fi/BT):**
  - **Large & tightly version-coupled:** GPU (`AGX`) and camera (`ISP`) firmware blobs are large and tightly coupled to macOS's userspace Metal/camera stacks, so updating them with macOS avoids risking early-boot breakage in NOR/Preboot.
  - **Unnecessary for Recovery/early boot:** Booting and Recovery Mode do not need 3D GPU scheduling, webcam ISP pipelines, hardware video encoding, or Wi-Fi.
  - **Board/regulatory variation:** Discrete Wi-Fi/BT chips (Broadcom) and trackpad/Touch Bar controllers vary by model and region, so the OS loads their blobs from `/usr/standalone/firmware` at driver startup.

---

### 6.16 Listing the Apple Device Tree directly (`adt` / `devtree` and `make adt`)

`godeep` provides direct device-tree inspection both **inside the `godeep` shell** and **from macOS**:

- **Inside `godeep` (`adt` / `devtree`):**
  - `adt` (or `devtree`): Lists every node in the active booted device tree (on Apple Silicon via `m1n1`, the full Apple Silicon device tree; on Parallels, the VM FDT) with path, `compatible`, `status`, and `reg` ranges.
  - `adt /cpus` or `adt -v /soc`: Filters to a subtree and (`-v`) prints all properties with decoded strings, integers, and hex values.
  - `adt -f VOLUME:PATH [-v] [NODE_PATH]` (or `devtree -adt VOLUME:PATH`): Parses and lists a raw binary **Apple Device Tree (ADT)** blob directly using [`kernel/adt/`](../kernel/adt/) without needing `m1n1` FDT conversion.
- **On macOS host (`make adt`):**
  - `make adt` lists this Mac's live native Apple Device Tree via `ioreg -p IODeviceTree` (supports `ADT_DEPTH=3`, `ADT_NAME=arm-io`, or `ADT_VERBOSE=1`).

> **Status in godeep:** Implemented in [`kernel/adt/`](../kernel/adt/) (native binary ADT parser & formatter), [`kernel/fdt/format.go`](../kernel/fdt/format.go), [`programs/sh/devtree.go`](../programs/sh/devtree.go) (`adt` and `devtree` builtins), [`board/applem1/board.go`](../board/applem1/board.go), [`board/virt/board.go`](../board/virt/board.go), and `make adt` in [`Makefile`](../Makefile).

---

### 6.17 What are DMA buffers (and why are they outside Go's GC)?

**DMA (Direct Memory Access)** lets a hardware peripheral (NVMe/ANS2, VirtIO NIC, xHCI USB, AGX GPU, DCP) read and write system RAM directly over the bus without the CPU copying every byte. A **DMA buffer** is the physically contiguous (or IOMMU/DART-mapped) region of RAM handed to that device via a physical address or IOVA in a descriptor ring.

**Why DMA buffers must live outside Go's garbage collector:**
- **GC lifetime blindness:** Go's GC only tracks Go pointers in registers, stacks, and the Go heap. It has no idea that an NVMe controller or NIC still holds a physical address to a buffer in hardware.
- **Alignment & physical contiguity:** Hardware requires strict physical alignment (128 B minimum in `godeep`, 16 KB for Apple DART IOMMUs) and contiguous physical pages, which Go's heap allocator does not guarantee.
- **Cache coherency & memory ordering:** Peripherals on non-coherent buses may bypass CPU caches, requiring explicit cache maintenance (`DC CIVAC`) and acquire/release barriers (`DSB`, `dma.Load32`/`Store32`).

**Why they remain a safety risk:** Because DMA buffers live in an unmanaged pool ([`kernel/dma/`](../kernel/dma/)) with manual `Alloc`/`Free`, freeing or reusing a buffer while a device is still transferring into it causes a **DMA use-after-free** that corrupts whatever later reuses that memory. Likewise, a misconfigured DART/SART IOMMU table can let a buggy peripheral or firmware write anywhere in kernel RAM.

---

### 6.18 How does XNU address the 6 remaining memory/hardware safety risks?

Section [6.7](#67-with-apple-silicons-hardware-memory-safety-plus-gos-memory-safety-what-is-still-missing) lists 6 risk classes that remain even when combining Go's memory safety with Apple Silicon's hardware safety. Because XNU is written in C/C++ (without Go's language-level memory safety), Apple mitigates these 6 risks primarily through **hardware privilege boundaries, IOMMUs, and kernel hardening**:

1. **Data races:** C/C++ has *more* data-race exposure than Go. XNU mitigates with explicit kernel locks (`lck_mtx`, `lck_spin`, `lck_rw`), atomic refcounts (`os_refcnt`), lock-ordering/witness checks, and Kernel ThreadSanitizer (KTSAN) in development builds.
2. **The `unsafe` & assembly TCB:** XNU's entire kernel is C/C++/assembly, so Apple shrinks the blast radius with:
   - **`PPL` (Page Protection Layer) / `SPTM` (Secure Page Table Monitor):** Moves page-table and IOMMU management into a higher-privileged hardware domain (`GL2`/EL2) so even a compromised kernel cannot arbitrarily remap memory.
   - **`KTRR`/`CTRR`:** Locks kernel code and read-only data in hardware so it can never be overwritten.
   - **`PAN`/`PXN`/`WXN`, `PAC` (Pointer Authentication), and `kalloc_type`:** Enforces execute-never/user-access barriers, signs kernel pointers/return addresses, and segregates heap allocations by type to block type-confusion exploits.
3. **DMA & hardware/firmware bugs outside GC:** XNU enforces strict per-device **DART/SART IOMMU** isolation—each peripheral can only DMA into pages explicitly mapped into its own DART stream. `IOMemoryDescriptor` reference-counts buffers and unmaps them from DART before freeing, and `PPL`/`SPTM` owns the DART tables so a buggy driver cannot bypass them.
4. **Availability / resource exhaustion:** Per-process memory limits (`jetsam` / `memorystatus`), Mach port queue limits, zone caps, hardware watchdogs, and preemptive scheduling ensure a runaway process is terminated (`SIGKILL`) instead of bringing down the OS.
5. **Single-address-space blast radius:** Every user process gets its own hardware `TTBR0_EL1` page table and ASID, isolated from the kernel (`TTBR1_EL1`) across `SVC` traps and `PAN`-guarded `copyin`/`copyout`. Apple also moved third-party drivers out of kernel space into userspace **DriverKit** processes so a driver crash does not panic the kernel.
6. **Microarchitectural side channels:** Mitigated via hardware address-space isolation (ASIDs, kernel/user split), Apple Silicon's **`PSTATE.DIT` (Data Independent Timing)** bit to disable the Data Memory-Dependent Prefetcher (DMP / GoFetch) during crypto operations, speculative-execution barriers on privilege transitions, and isolating cryptographic keys inside the separate **SEP** processor.

---

### 6.19 What is Go's GMP scheduler?

**GMP** is Go's M:N work-stealing scheduler, named after its three core runtime structures (`runtime/runtime2.go`):

- **`G` (Goroutine):** A lightweight execution unit with a small growable stack (starting at 2 KB), instruction pointer, and scheduling state (`runtime.g`). Programs can run tens of thousands of `G`s simultaneously.
- **`M` (Machine):** An OS thread on hosted Go—or a **physical CPU core** on bare-metal `godeep` (`runtime.m`).
- **`P` (Processor):** A logical scheduling context (`runtime.p`, count set by `GOMAXPROCS`) that holds a local runqueue of runnable `G`s and a per-P heap cache (`mcache`) for lock-free allocation.

**How it works:** An `M` must hold a `P` to execute Go code. Each `P` pulls `G`s from its local runqueue, periodically checks the global runqueue for fairness, and **work-steals** half of another `P`'s runqueue when idle. When a `G` blocks on a channel, timer, or I/O, the `M` immediately switches to another runnable `G` on its `P` without blocking the core.

In bare-metal `godeep`, there is **1 `M` per physical ARM64 core** and **1 `P` per core**, backed by bare-metal `netpoll` and EL1 asynchronous preemption so no single goroutine can starve a core.

---

### 6.20 Summary: What changed when we bailed on TamaGo for a from-scratch kernel?

In commit `dd2ff54` (and the follow-up SMP/ARM64 commits), `godeep` dropped `GOOS=tamago` and moved to its own native ARM64 kernel + custom Go 1.27.4 fork (`GOOS=godeep GOARCH=arm64`):

- **Removed ~50,000 lines of vendored TamaGo code:** Deleted `third_party/tamago/` (NXP i.MX, SiFive, x86/amd64, and USB armory packages), `third_party/tamago-go/godeep-runtime.patch`, and `board/microvm/` (`amd64`), focusing `godeep` cleanly on `arm64`.
- **Added ~600 lines of native `godeep`-owned ARM64 core:** Created [`arch/arm64/`](../arch/arm64/) (`cpu.go`, `cpu_arm64.s`) and [`arch/arm64/gic/`](../arch/arm64/gic/) (`gic.go`, `gic_arm64.s`) directly in the repo—no external bare-metal framework layer.
- **Dedicated `GOOS=godeep GOARCH=arm64` runtime fork (`goos-godeep-goarch-arm64`):**
  - **Real ARM64 SMP with M-parking:** Proper `futexsleep`/`futexwakeup` wired to `WFE`/`SEV` and IPIs instead of non-parking workarounds.
  - **EL1 asynchronous goroutine preemption & 100 Hz CPU `pprof`:** Tight loops can no longer starve a core, and hardware CPU profiling works.
  - **Bare-metal `netpoll`:** Native runtime integration for waking goroutines on device/timer events.
  - **48-bit 4-level MMU & `heapAddrBits = 41`:** Supports Apple Silicon's 1 TB+ DRAM base natively.
  - **256 MB `NormalExec` JIT code pool (`MmapCodeSegment`):** Enables `wazero`'s ARM64 JIT compiler (and self-hosted `go build`/`go test`).
- **Cleaner build & tags:** Replaced `//go:build tamago` with `//go:build godeep`, renamed `kernel/mmio/window_tamago.go` → `window_godeep.go`, and simplified [`Makefile`](../Makefile) and [`go.mod`](../go.mod).

---

### 6.21 Do I still need `fakem1n1`?

**Mostly no for day-to-day development; yes only as a headless CI/pre-flight check for `board/applem1` early boot and fault screens.**

- **What `tools/fakem1n1` does:** It is a minimal stub loader that lets Parallels `sbsa-ref` (under TCG emulation) mimic `m1n1`'s boot handoff—testing `board/applem1`'s early framebuffer, high-RAM boot path, and red fault screens (`make check-applem1`, which is run automatically by `make native`).
- **Why you rarely need it interactively anymore:**
  - **Parallels (`make parallelsnative` / `make parallelsmax`)** runs natively on Apple Silicon HVF in seconds with real SMP, MMU, timers, and desktop/toolchain coverage.
  - **Real Mac + `m1n1` (`make native`)** is the ground truth for actual Apple Silicon hardware (ANS2, DCP, SMC, SPI keyboard/trackpad, DART).
- **Bottom line:** Keep `tools/fakem1n1` for now if you want `make check-applem1` to catch `board/applem1` early-boot and fault-screen regressions headlessly before flashing the Mac ESP. Once `parallelsnative` (or a tethered Mac) covers those checks, `fakem1n1` can be safely retired.

---

### 6.22 What is FTL (ANS2's internal FTL)?

**FTL** stands for **Flash Translation Layer**.

Raw NAND flash cannot overwrite bytes in place:
- Reads and writes happen in **pages** (e.g., 16 KB).
- Erases only happen in much larger **erase blocks** (several MBs).
- Flash cells wear out after a finite number of program/erase cycles and develop bad blocks over time.

An **FTL** is the firmware layer that hides raw NAND physics behind a standard block-device interface (Logical Block Addresses / LBAs). It handles:
1. **LBA-to-physical mapping:** Redirects writes to fresh erased pages and updates an indirection table.
2. **Wear leveling:** Spreads writes across all NAND blocks so no single block wears out prematurely.
3. **Internal garbage collection:** Copies live pages out of partially stale erase blocks so those blocks can be erased and reused (which is why NVMe `TRIM` / `Deallocate` improves performance and reduces write amplification).
4. **Bad-block management & ECC:** Detects/corrects bit errors and retires failing blocks.

**ANS2's internal FTL:** On Apple Silicon, Apple does not use an off-the-shelf SSD controller chip. Instead, the **ANS2** coprocessor runs Apple's signed RTKit firmware to implement the entire FTL, inline AES encryption, and raw NAND bus management directly on the SoC, exposing an NVMe-like mailbox queue to `godeep`.

---

### 6.23 What are errata / chicken bits?

- **Silicon errata:** Hardware bugs discovered in a CPU or SoC *after* tape-out (too late to change the physical silicon masks for that chip revision).
- **Chicken bits:** Implementation-defined (`IMPDEF`), usually undocumented control bits baked into CPU system registers—on Apple Silicon, mostly **`HID*`** registers (`HID0`, `HID1`, `HID4`, `HID5`, `HID11`, etc.)—that hardware architects include as "escape hatches" to disable or tune risky microarchitectural features (speculative execution, prefetchers, store forwarding, cache/TLB policies, power-gating) if a silicon bug is found after manufacturing.

**Why they matter for `godeep`:** `iBoot2` and `m1n1` apply the known Apple Silicon `HID*` chicken bits during early boot before jumping to `godeep`. If `godeep` ever skips `m1n1` and boots directly from `iBoot2` (see [6.12](#612-can-godeep-skip-both-fdt-and-the-m1n1-boot-dependency)), `board/applem1` would need to set any remaining `HID*` errata bits itself (mirroring `m1n1`'s `cpu_regs.c`).
