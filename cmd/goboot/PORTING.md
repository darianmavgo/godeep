# Porting m1n1 to GoBoot

This file maps each m1n1 source file to its place in GoBoot. The source is upstream [AsahiLinux/m1n1](https://github.com/AsahiLinux/m1n1) plus Omarchy's aurora fork at **`bc79acc`**, the build that runs on this Mac. Fetch both with `make goboot-ref` into `bin/ref/m1n1` and `bin/ref/m1n1-aurora`. They are gitignored, never vendored. Paths below are relative to `bin/ref/m1n1-aurora/`.

Rules for the port:
- **t6000 / J316s only** (the Mac-only scope). Skip every other SoC's branch: t8103, t8112, t6020, t6031, t8122 and the M3 relocations in `start.S`. Note in a comment what was skipped.
- **Reuse godeep's code.** If a driver already exists under `drivers/apple/*`, GoBoot calls it rather than porting m1n1's version a second time. If m1n1 does something the godeep driver lacks, add it to the driver.
- **unsafe and assembly only in `board/goboot`.** Everything else goes in `pkg/goboot/*`, host-buildable, with host tests for its pure logic. No fake hardware (`tools/nofakes`).
- When a file is ported, update its state here, add or update its `godev progress` row, and say in comments which m1n1 file and function each piece comes from.

States: **done** · **partial** · **todo** · **reuse** (godeep already has it) · **skip** (not needed on this Mac, or replaced by Go).

## Start-up and core

| m1n1 | what | GoBoot | phase | state |
|---|---|---|---|---|
| `src/start.S` | vectors, entry at 0x800, AURALOAD header, M3 relocation, secondary reset | `pkg/goboot/image` (layout), `board/goboot/entry_arm64.s` | 1, 2 | partial: entry, header, relocation; reset path is phase 2 |
| `src/startup.c` | boot_args, `_start_c`, relocation fix-ups, `dump_boot_args` | `pkg/goboot/bootargs`, `board/goboot` | 1 | done (rv1–3, firmware-version rule) |
| `src/xnuboot.h` | `struct boot_args` | `pkg/goboot/bootargs` | 1 | done |
| `src/main.c` | init order, `m1n1_main` | `cmd/goboot/main.go` | 1–5 | partial: ADT, machine check, console |
| `src/exception.c`, `exception_asm.S` | EL2 vectors, HCR setup, fault reporting | `board/goboot` (early vectors), `arch/arm64` (runtime vectors) | 1 | partial: HCR and early faults; EL0/EL1 fault reflection for the hypervisor in phase 7 |
| `src/memory.c`, `memory_asm.S` | MMU, page tables, cache maintenance | `board/goboot/mmu.go` + `kernel/pgtable` | 1 | done for phase 1 (identity map); per-region attributes from the ADT in phase 2 |
| `src/utils.c`, `utils_asm.S`, `string.c`, `vsprintf.c`, `math/` | libc pieces | Go standard library | — | skip |
| `src/heapblock.c`, `dlmalloc/`, `rust/src/dlmalloc.rs` | heap | Go runtime GC | — | skip |
| `src/libfdt/`, `src/devicetree.c` | FDT editing | `kernel/fdt` (`build.go`, `early.go`) | 5 | reuse |
| `src/adt.c`, `rust/src/adt.rs` | ADT parsing, reg translation through ranges | `kernel/adt`, `pkg/goboot/adtx` | 1, 2 | done |
| `src/minilzlib/`, `src/tinf/` | xz, gzip | `compress/gzip`, an xz reader | 4 | reuse (gzip); xz not ported (GoBoot refuses xz payloads with a message; m1n1boot writes gzip) |
| `src/ringbuffer.c`, `src/iova.c` | helpers | Go slices / `kernel/dma` | — | skip / reuse |
| `src/midr.h`, `soc.h`, `cpu_regs.h`, `arm_cpu_regs.h` | register definitions | `pkg/goboot/sysreg`, `pkg/goboot/cpuinit` | 2 | done (registers GoBoot uses) |

## Platform init (phase 2)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/chickens.c`, `src/chickens/icestorm.c`, `firestorm.c` | per-core init quirks (Icestorm and Firestorm only: t6000) | `pkg/goboot/cpuinit` (the program, host-tested against m1n1's values), `pkg/goboot/sysreg` + generated `board/goboot/sysreg_arm64.s` (MRS/MSR jump table) | done |
| `src/chickens/{avalanche,blizzard,everest,sawtooth,…}.c` | other cores | — | skip |
| `src/smp.c`, `smp_asm.h` | start secondaries (PMGR CPU start), spin tables, `struct spin_table` | `pkg/goboot/smp` (ADT table, start registers), `board/goboot/smp.go`, `smp_arm64.s` (reset page, secondary entry, spin loop in assembly) | done (WFE mode only; no IPI path) |
| `src/mcc.c` | memory cache controller, carveouts | `pkg/goboot/mcc` (t6000: TZ carveouts unmapped via `board/goboot` Remap, cache enable) | done |
| `src/pmgr.c`, `src/clk.c` | power domains, clocks | `pkg/goboot/pmgr` (ADT devices/ps-regs; `drivers/apple/pmgr` is the FDT-side driver) | done (pmgr); clk skip |
| `src/tunables.c`, `tunables_static.c` | ADT and static register tunables | — | not ported (m1n1 applies them in kboot for USB, PCIe, DART users; GoBoot leaves them to the kernel) |
| `src/cpufreq.c` | CPU cluster frequencies | `pkg/goboot/cpufreq` (t6000 clusters, t8103 features) | done (fixup for macOS ≤ 13.3 skipped: this Mac runs a newer macOS) |
| `src/wdt.c` | watchdog | `pkg/goboot/wdt` (ADT addresses) | done |
| `src/gxf.c`, `gxf_asm.S` | SPRR / guarded levels | `board/goboot` | moved to phase 7 (only the hypervisor needs it) |
| `src/mitigations.c` | CPU errata | `board/goboot` | not ported (m1n1 sets Spectre-style chicken bits per macOS version) |
| `src/aic.c`, `aic_regs.h` | interrupt controller | — | skip until phase 7: GoBoot polls, the kernel inits AIC itself |
| `src/uart.c`, `uart_regs.h`, `dockchannel_uart.c` | serial | `drivers/apple/uart` | reuse |
| `src/firmware.c` | iBoot and OS firmware versions | `pkg/goboot/machine` | partial |
| `src/sep.c` | SEP handshake | — | not ported: GoBoot takes the rng seed from the ADT instead of asking the SEP |
| `src/boot_options.c` | boot options in NVRAM | — | not ported |

## Display (phase 3)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/fb.c` | iBoot framebuffer console and logo | `drivers/simplefb` + `drivers/xnufb` (`board/goboot` StartConsole) (logo: `pkg/goboot/display` ParseLogo, `simplefb` BlitRGBX) | done (logo drawn top right: the console has the whole screen) |
| `src/display.c`, `src/dcp.c`, `src/dcp_iboot.c`, `src/dcp/*` | DCP mode set, DPTX/ATC PHYs policy: `pkg/goboot/display` Decide; mode set: `drivers/apple/dcp` | policy done; **mode set not ported** (that driver runs from the FDT under the kernel; this Mac's panel comes up from iBoot with the retina flag, so the mode set is only needed for the macOS 14 iBoot bug or an external display) |
| `src/kboot_display_facts.c`, `kboot_display_handoff.c` | display state passed to the OS | `pkg/goboot/kboot` (simple-framebuffer, `apple,notch-height`) | partial: the DCP hand-off facts are not ported |
| `src/rtkit.c`, `src/afk.c`, `src/asc.c` | coprocessor mailbox and RTKit | `kernel/rtkit`, `drivers/apple/asc` | reuse |
| `src/dart.c`, `src/sart.c`, `src/dapf.c` | IOMMUs and filters | `drivers/apple/{dart,sart}` | reuse; dapf todo |

## Payloads, chainload, storage (phase 4)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/payload.c`, `payload_profile.h` | payload walk: config vars, DTBs, kernels, initramfs, logo | `pkg/goboot/payload` (used by GoBoot and `godeep goboot info`) | done (gzip; xz refused with a message: m1n1boot writes gzip) |
| `src/chainload.c`, `chainload_asm.S` | load the next stage, copy boot_args, jump | `pkg/goboot/chainload` (layout, host-tested), `board/goboot` Jump (cache clean, MMU off, `br`) | done: no stub needed, GoBoot runs from its own region so it writes the next stage in place |
| `src/stage1_config.c`, `stage1_proxy.c` | stage-1 variables and proxy window | `pkg/goboot/payload` (chainload=, chosen.*) | partial: config lines done; the stage-1 proxy window isn't (no transport) |
| `src/boot_storage.c`, `rust/src/chainload.rs`, `gpt.rs` | `boot=`: GPT, FAT, file load | `pkg/goboot/payload` ParseBoot/ParseChainload, `kernel/block` (GPT, now with partition UUIDs), `fs/fat` | done |
| `rust/src/apfs.rs` | APFS reading (stage 1 chainload from APFS) | — | skip (godeep loads from FAT) |
| `src/nvme.c`, `rust/src/nvme.rs` | NVMe over ANS | `drivers/apple/ans` run by `kernel/dev` inside GoBoot, configured from the ADT by `pkg/goboot/storage` | done |

## kboot (phase 5)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/kboot.c` | the DTB from the ADT: memory, `/chosen`, cpus, framebuffer, rng and kaslr seeds, serials, MACs, Wi-Fi and BT calibration, reserved memory, power domains, then the hand-off | `pkg/goboot/kboot` (pure tree edits and DTB encoder, host-tested on the real j316s DTB) + `cmd/goboot/kboot.go`, `board/goboot` Jump (hand-off) | done for `/chosen` (config lines, firmware versions, seeds, initramfs), framebuffer (notch hidden), memory, CPUs/spin tables, serial, MACs, Wi-Fi antenna and calibration, reservations. Not ported: Bluetooth calibration, power domains, SMBIOS, NVRAM, SEP, PMP, speaker safety |
| `src/kboot_gpu.c`, `kboot_gpu26.c` | GPU (AGX) handoff, UAT, calibration blobs | — | not ported: godeep's GPU work needs m1n1 for now |
| `src/kboot_atc.c` | USB-C PHY tunables | — | not ported |
| `src/kboot_t6031.c`, `kboot_gpu_t6031.c`, `kboot_t8122*.c`, `kboot_pmp_t8122.c`, `kboot_t6020_compat.c` | other SoCs | — | skip |
| `src/pcie.c` | PCIe pre-init (Wi-Fi/BT) | `drivers/apple/pcie` | reuse + extend |
| `src/isp.c` | ISP carveouts | — | not ported |
| `src/smc.c`, `spmi.c`, `i2c.c`, `tps6598x*.c`, `ace3.c`, `sio.c` | SMC, PMU, USB-PD chips | `drivers/apple/{smc,spmi,i2c,cd321x,sio}` | reuse |

## Proxy (phase 6)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/proxy.c`, `uartproxy.c` | proxy commands and framing | `pkg/goboot/proxy` (framing, server, client; host-tested over loopback) + `cmd/goboot/proxy.go` (target) | done for the calls listed in proxy.go; P_CALL, SMP, kboot, HV calls answer S_BADCMD |
| `src/usb*.c`, `usb_dwc3*.c`, `usb_cdc*.c` | USB-C gadget, CDC-ACM | `drivers/apple/dwc3` (gadget; add CDC-ACM next to NCM, run it from the ADT with the ATC PHY) | **todo: the proxy's only missing piece** |
| `src/iodev.c` | console and proxy device multiplexing | `cmd/goboot` | partial: one console (iBoot's framebuffer + boot log); no proxy device |
| `proxyclient/m1n1/proxy.py`, `proxyutils.py`, `tools/*.py` | host client | `tools/goboot` `proxy` (Go, wire-compatible: nop, chipid, bootargs, base, read32, write32, dump, load; serial in raw mode or TCP) | done (subset) |

## Hypervisor (phase 7)

| m1n1 | what | GoBoot | state |
|---|---|---|---|
| `src/hv/hv.c`, `hv_asm.S` | guest entry and exit, EL2 traps | `board/goboot/hv*.{go,s}` | **not built** (needs the Mac to check; shares the runtime's vector table) |
| `src/hv/hv_vm.c` | stage-2 tables, MMIO trap and forward | `pkg/goboot/hv` stage2.go (tables, hooks, trace entries; no L4 sub-page tracing), abort.go (ESR and instruction decode, emulation, trace events) | done (host-tested); used by nothing until the guest entry exists |
| `src/hv/hv_exc.c` | exception routing, timer and IPI virtualization | `board/goboot` + `pkg/goboot/hv` | not built |
| `src/hv/hv_vuart.c`, `hv_wdt.c`, `hv_aic.c`, `hv_sprr.c` | virtual UART, WDT, AIC, SPRR | `pkg/goboot/hv` | not built |
| `src/hv/hv_virtio.c` | virtio to the host | `pkg/goboot/hv` | not built |
| `proxyclient/m1n1/hv/*`, `trace/*` | host-side hypervisor logic and tracers | `tools/goboot` | not built (TraceEvent.Encode matches hv_evt_mmiotrace, so proxyclient's tracers can read GoBoot's events) |
