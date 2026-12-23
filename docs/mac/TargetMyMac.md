# Targeting my Mac: hardware, Go drivers, and a place to boot godeep

This doc covers everything about running godeep on the actual machine it's developed on, instead of in Parallels: the hardware, which Go drivers can talk to it, godeep's driver foundation, the remaining blockers, how godeep boots here, a guide to carving out a godeep partition, how to develop native drivers incrementally, and the milestone order.

## Contents

- [TL;DR](#tldr)
- [1. Hardware inventory](#1-hardware-inventory)
  - [Machine](#machine)
  - [SoC, CPU, memory](#soc-cpu-memory)
  - [Interrupts, timers, power and housekeeping](#interrupts-timers-power-and-housekeeping)
  - [Storage](#storage)
  - [Display, GPU, media](#display-gpu-media)
  - [Networking and wireless](#networking-and-wireless)
  - [USB, Thunderbolt, PCIe](#usb-thunderbolt-pcie)
  - [Input, audio, camera, biometrics, power](#input-audio-camera-biometrics-power)
- [2. Which Go code can talk to it](#2-which-go-code-can-talk-to-it)
  - [CPU-level (where Go is strong)](#cpu-level-where-go-is-strong)
  - [Peripherals](#peripherals)
- [3. godeep's driver foundation (built, 2026-11-25)](#3-godeeps-driver-foundation-built-2026-11-25)
  - [3.1 Booting like a Linux kernel (built, 2026-11-25)](#31-booting-like-a-linux-kernel-built-2026-11-25)
  - [3.2 Decision: how godeep handles an EL2 entry (2026-11-25)](#32-decision-how-godeep-handles-an-el2-entry-2026-11-25)
  - [3.3 After the first native boot: keyboard, idle, watchdog, storage (built 2026-11-25, keyboard and trackpad confirmed on the Mac 2026-11-26)](#33-after-the-first-native-boot-keyboard-idle-watchdog-storage-built-2026-11-25-keyboard-and-trackpad-confirmed-on-the-mac-2026-11-26)
  - [3.5 Drivers the Mac's device tree asks for (from `lsdev`, 2026-11-25/26)](#35-drivers-the-macs-device-tree-asks-for-from-lsdev-2026-11-2526)
  - [3.6 Native drivers: built, and what to write next (2026-11-26)](#36-native-drivers-built-and-what-to-write-next-2026-11-26)
- [4. Boot blockers specific to this Mac](#4-boot-blockers-specific-to-this-mac)
- [5. How godeep would boot on this Mac](#5-how-godeep-would-boot-on-this-mac)
- [6. Carving out a godeep partition next to Macintosh HD and Omarchy](#6-carving-out-a-godeep-partition-next-to-macintosh-hd-and-omarchy) *(moved to [`PartitioningMac.md`](PartitioningMac.md))*
- [7. Developing native drivers incrementally](#7-developing-native-drivers-incrementally)
  - [7.1 The principle: one kernel, swappable boards, drivers behind interfaces](#71-the-principle-one-kernel-swappable-boards-drivers-behind-interfaces)
  - [7.2 The development ladder for each driver](#72-the-development-ladder-for-each-driver)
  - [7.5 Definition of done for a native driver](#75-definition-of-done-for-a-native-driver)
- [8. Status and plan](#8-status-and-plan) *(moved to [`NativeMac.md`](NativeMac.md))*
- [References](#references)

**How the inventory was gathered (2026-11-25).** Everything came from the running machine through system tools; no web lookups were needed:
- `system_profiler` (hardware, displays, memory, NVMe, storage, Wi-Fi, Bluetooth, Thunderbolt, card reader, audio, camera, power, SPI)
- `sysctl` (CPU topology, caches, `hw.optional.arm.FEAT_*`)
- `diskutil list`, `diskutil apfs list`
- `ioreg -p IODeviceTree`: Apple's device tree. Its `compatible` strings are the names Linux and Asahi drivers bind to, so they're the key for finding driver code.

The serial number is deliberately left out of this file, since the repo may be shared.

---

## TL;DR

- **The machine:** a 14-inch MacBook Pro (2021), `MacBookPro18,1`, board `J316sAP`, **Apple M1 Pro** (SoC `t6000`). 8 performance + 2 efficiency cores, 16-core GPU, 16 GB LPDDR5, 512 GB SSD. macOS 26.6.2, plus Omarchy (Asahi-based Linux) on the same SSD.
- **This file is the reference:** the hardware (§1), which Go code drives each block and what it was ported from (§2), the driver foundation and boot path (§3–§5), partitioning (§6, now `PartitioningMac.md`) and how a driver goes from host tests to the Mac (§7).
- **What works on the Mac today, and the plan to finish native support: [`NativeMac.md`](NativeMac.md).** Status lives only there (as of 2026-12-09: 10 cores, the SSD and `GODEEPDATA`, Wi-Fi, Bluetooth, DCP desktop swaps, AGX firmware init). Tables below are the hardware map and the November inventory; where they disagree with `NativeMac.md`, `NativeMac.md` is the one to trust.
- **The boot chain:** iBoot → m1n1 (from the Omarchy install) → godeep at EL2, with m1n1's device tree in `x0` and its framebuffer already set up. godeep has its own boot entry and ESP between Macintosh HD and Omarchy (`make native`).

---

## 1. Hardware inventory

> **Full 1-to-1 device-tree hardware table (SQLite-backed):** [`Hardware.md`](Hardware.md) (generated from `docs/mac/hardware.db`, auto-updated in `GODEEPDATA:godeep/godeep.db` on every native GoDeep boot, and reviewable in GoDeep OS via `hw` or in the GoDeep App SQL/Table view as `mac_hardware`, `mac_hardware_summary`, and `mac_hardware_security`). Includes all built-in security hardware (SecureROM, iBoot/1TR, SEP, Touch ID, AES, SPI NOR, SART, DARTs).

### Machine

| Item | Value |
|---|---|
| Model | MacBook Pro, `MacBookPro18,1` (model number MK183LL/A) |
| Board ID (device tree) | `J316sAP` |
| OS | macOS 26.6.2 (Darwin 25.6) + Omarchy Linux (Asahi-based) on the same SSD |
| System firmware | 18000.161.10 |

### SoC, CPU, memory

| Component | Details | Device-tree `compatible` |
|---|---|---|
| SoC | Apple M1 Pro (`t6000`) | `arm-io,t6000` |
| Performance cores | 8 × Firestorm | `apple,firestorm` |
| Efficiency cores | 2 × Icestorm | `apple,icestorm` |
| ISA features | AES, PMULL, SHA3, DotProd, FP16, LSE atomics, PAuth, SSBS. **No** FEAT_RNG, SME, SVE, BF16, I8MM, MTE, BTI, WFxT, ECV | (`sysctl hw.optional.arm.*`) |
| Caches | L1D 64 KB, L2 4 MB (per cluster), 128 B cache lines; macOS page size 16 KB | |
| Memory | 16 GB LPDDR5 (Hynix). **DRAM base `0x100_0000_0000`**, size `0x4_0000_0000` | `/chosen dram-base`, `dram-size` |
| Memory controller | | `mcc,t6000` |
| Peripheral (MMIO) space | starts around `0x2_0000_0000` | `arm-io` ranges |

### Interrupts, timers, power and housekeeping

| Component | Details | `compatible` |
|---|---|---|
| Interrupt controller | **Apple AIC2** (not an ARM GIC) | `aic,2` |
| Timers | ARM generic timer (24 MHz) | (CPU architected) |
| Power manager | PMGR (per-device power and clock gates) | `pmgr1,t6000` |
| Watchdog | used for reboot | `wdt,t6000` |
| GPIO / pin control | 4 controllers | `gpio,t6000` |
| I²C | 6 buses (PASemi-style) | `i2c,t6000` |
| SPMI + PMU | power-management IC, RTC | `aapl,spmi`, `pmu,spmi` |
| SMC | battery, charging, sensors, power button, lid | `smc-pmu`, `smc-tempsensor` |
| Coprocessors | about 9 ARM coprocessors running Apple's RTKit firmware (SMC, NVMe, display, audio, …) | `iop,ascwrap-v4`, `iop-nub,rtbuddy-v2` |
| IOMMUs | DART IOMMUs in front of every DMA device | `dart,t6000`, `dart,t8110`, `sart,coastguard` |
| Hardware crypto | AES engine, Secure Enclave | `aes,s8000`, `iop-sep` |
| Boot / NVRAM flash | SPI NOR | `nor-flash,spi`, `nvram,nor` |
| Debug UART | Samsung-style UART (reachable through a USB-C port with Apple debug tooling) | `uart-1,samsung` |

### Storage

| Component | Details | `compatible` / bus |
|---|---|---|
| SSD | APPLE SSD AP0512R, 500 GB, NVMe-like **ANS2** controller ("Apple Fabric", not PCIe), behind RTKit + SART | (NVMExpress: "Apple SSD Controller") |
| Partitions | macOS APFS (357 GB, 75% unallocated), **Omarchy APFS stub (2.5 GB), `EFI - OMARC` (524 MB), 2 Linux filesystems (2.1 + 132 GB)**, Recovery (5.4 GB). Full table in §6 | `diskutil list` |
| SD card reader | Genesys Logic **GL9755** (PCIe SDHCI) | `pci17a0,9755` |

### Display, GPU, media

| Component | Details | `compatible` |
|---|---|---|
| Built-in display | Liquid Retina XDR, 3456×2234 | `disp0,t600x` |
| Display controller | DCP (runs RTKit firmware) | `dcp-expert-v1`, `display-crossbar,t600x` |
| External display | 2 × DisplayPort-over-Thunderbolt + HDMI via Parade **DP855** | `dispext0/1,t600x`, `parade,DP855` |
| GPU | Apple AGX, 16 cores, Metal 4 | `gpu,t6000` |
| Neural Engine | ANE | `ane,t8020` |
| Video | AVD decoder, AVE encoder, JPEG, scaler | `avd,t8103`, `ave2`, `jpeg,t6000`, `scaler,t6000` |

### Networking and wireless

| Component | Details | `compatible` / bus |
|---|---|---|
| Wi-Fi | Broadcom **BCM4387**, 802.11ax (Wi-Fi 6), PCIe | `wlan-pcie,bcm4387` |
| Bluetooth | Broadcom BCM4387, over PCIe | `bluetooth,n88` |
| Ethernet | none built in | |

### USB, Thunderbolt, PCIe

| Component | Details | `compatible` |
|---|---|---|
| USB-C ports | 3 × Thunderbolt 4 / USB4, 40 Gb/s | `acio`, `atc-phy,t6000` |
| USB controllers | DWC3 dual-role: **host or device** | `usb-drd,t6000` |
| USB-C power-delivery controllers | TI **CD3217** (TPS6598x family) on I²C | `usbc,cd3217` |
| PCIe | Apple PCIe root complex (Wi-Fi/BT and SD reader hang off it) | `apcie,t6000`, `apciec,t6000` |
| MagSafe | charging (140 W USB-C adapter attached) | |

### Input, audio, camera, biometrics, power

| Component | Details | `compatible` |
|---|---|---|
| Keyboard + trackpad | Apple internal, **HID over SPI** | `hid-transport,spi`, `spi-1,spimc` |
| Keyboard backlight | PWM | `fpwm,t6000` |
| Speakers | 6 × TI **TAS2764** amplifiers | `audio-control,sn012776` |
| Headphone jack | Cirrus Logic **CS42L84** | `audio-control,cs42l84` |
| Microphones | PDM array via the AOP coprocessor | `audio-aop-pdm2` |
| Audio plumbing | MCA (I²S), ADMAC DMA | `mca,t600x`, `admac,t600x` |
| Camera | FaceTime HD via ISP | `isp,h13-generic` |
| Touch ID | sensor tied to the Secure Enclave | `biosensor,mesa` |
| Battery | TI **bq40z651** fuel gauge, 472 cycles, condition Normal (read via SMC) | |
| Temperature sensors | TI TMP103 + SMC sensors | `temperature,tmp103` |

---

## 2. Which Go code can talk to it

Which godeep package drives each block, and what it was ported from. Whether it works on the Mac yet: [`NativeMac.md`](NativeMac.md) §2.

Legend:
- ✅ works as-is
- ◐ partial: Go code exists for part of the job (often godeep's own foundation, §3) and the rest is a small adapter
- ✗ no Go driver exists; port from the reference code

Effort is what's **left**: XS = hours, S = days, M = 1–3 weeks, L = 1–3 months, XL = a project of its own. "Reference" is what you'd port from.

### CPU-level (where Go is strong)

| Hardware | Go code | Notes / reference | Effort |
|---|---|---|---|
| CPU boot, exceptions, caches | `arch/arm64` + `board/{virt,applem1}/entry_arm64.s` | Self-relocation, VHE-aware EL2→EL1 drop (`E2H=1`, `VTTBR_EL2=0`), early identity map, and boot-stage/fault screens all running natively on the Mac (§3.1, §3.3) | — |
| MMU / page tables | `kernel/pgtable` + `board/*/mmu.go` (`Hwinit0`) | Allocation-free 4-level 48-bit VA tables reaching DRAM at `0x100_0000_0000` (1 TB), `HeapAddrBits=41`, 16 KB-aligned DMA region; running on both `board/virt` and `board/applem1` | — |
| Generic timer | `arch/arm64` generic timer | Architected and identical to Parallels. The timer *interrupt* arrives as a FIQ through AIC, not the GIC | — |
| AES, SHA-1/2/3, GHASH | Go std `crypto/*` (arm64 assembly) | Uses the CPU's AES, SHA3 and PMULL instructions directly | — |
| NEON SIMD | Go `simd`, `simd/archsimd` (GOEXPERIMENT=simd) | Already enabled in the Makefile | — |
| Atomics | Go `sync/atomic` (LSE) | | — |
| Random numbers | software DRBG in each board (`board/*/rng.go`) | Parallels: seeded by virtio-rng. The Mac: m1n1's `/chosen` `rng-seed` and `kaslr-seed` (from iBoot) plus CPU jitter (`kernel/entropy`); no FEAT_RNG on M1 Pro and no reachable SEP TRNG | — |
| More cores (SMP) | `board/applem1` `smp.go`, `smp_arm64.s` + the godeep Go fork (SMP runtime) | m1n1 parks the other 9 cores on a spin table; godeep releases them, each with its own IRQ stack in `TPIDR_EL1`. On by default as of 12-04 (`GOMAXPROCS` = cores that come up; `godeep.smp=N` caps, `godeep.nosmp` off; crash-loop guard in `smppolicy.go`). Not yet booted as the default. Reference: m1n1 `smp.c`, `SMPComparison.md` | — |
| **Interrupt controller (AIC2)** | `drivers/apple/aic` + the `kernel/irq` bridge | AIC2 masked, enabled and wrapped as an `irq.Controller`; the `irq` thread polls the event register every 1 ms. Left: real IRQ/FIQ exceptions, the timer FIQ and IPIs. Reference: Linux `irq-apple-aic.c`, m1n1 `aic.c` | S |
| Power off / reboot | `drivers/apple/wdt` (reboot) | No PSCI firmware on Apple Silicon. **Reboot works** through the watchdog. Power-off needs SMC; the kernel's shutdown path (`Board.PowerOff`) is ready | M (SMC) |
| **Device discovery + driver supervision** | **godeep `kernel/dev`** device manager + **`kernel/fdt`** parser | Drivers run as supervised, restartable processes, and the device list comes from the FDT in `x0` (§3.1). m1n1 converts Apple's ADT into an FDT for its payload, so no ADT parser is needed. Left: check m1n1's FDT for this Mac, and map AIC2's interrupt cells | XS |

### Peripherals

| Hardware | Go code | Reference to port | Effort |
|---|---|---|---|
| **Boot framebuffer** (screen, as set up by iBoot/m1n1) | `drivers/simplefb` | **Built and running on the Mac.** Text console with 2000 lines of scrollback; the trackpad moves a pointer, two-finger scroll goes back through history, click-drag selects (`simplefb.Mouse`, fed by `inputd`) | — |
| **Debug UART (Samsung)** | **`drivers/apple/uart`** (built 2026-11-29) | Built from Linux `samsung_tty.c` and m1n1 `uart.c`: keeps m1n1's baud rate, powers its domains, feeds the console channel or a `net.Conn` for serial SSH. Not yet run on the Mac. Was: **next driver** (`serial@39b200000`, `apple,s5l-uart`, in the tree). Linux `samsung_tty.c`, m1n1 `uart.c`; ~100 lines. Natively it needs Apple debug-USB tooling or a second Apple Silicon Mac (`macvdmtool`); under m1n1's hypervisor it's forwarded to a second computer as a USB serial port (a workflow dropped 2026-11-26), which gives text console and even SSH ([`docs/os/SSHServer.md`](../os/SSHServer.md) §2.3) | XS |
| Watchdog | `drivers/apple/wdt` | Built from Linux `apple_wdt.c`; **armed and petted on the Mac** (2026-11-26), `reboot`. Left: confirm it stays up past 30 s | XS |
| GPIO / pin control | `drivers/apple/gpio` | Outputs, input levels, pin mux (Linux `pinctrl-apple-gpio.c`, U-Boot `pinctrl-apple.c`); no interrupts yet | S |
| I²C | **`drivers/apple/i2c`** (built 2026-11-26) | Polled PA Semi controller, TI-style register reads only (what the **CD321x** USB-C port controllers need: `usb-pd@38/3a/3b/3f`). Keeps m1n1's clock setup. Not yet run on the Mac | — |
| **SPMI** (PMIC bus) | `drivers/apple/spmi` (built 2026-11-26) | `spmi@2920a1300` (`apple,t6000-spmi`) in the tree. Linux `spmi-apple-controller.c`; the PMIC behind it holds boot flags (NVMEM) | S |
| PMGR power gates | `drivers/apple/pmgr` | Turning domains on, parents first, from `power-domains` (Linux `apple-pmgr-pwrstate.c`) | S |
| **DART IOMMU** | **`drivers/apple/dart`** (built 2026-11-26) + `kernel/dma` (`Buffer.Bus`, `Allocator.Translated`) | t6000 DART only: the whole DMA region mapped linearly once at bus `0x10000000` (16 KB pages, TTBR 0), used by the USB controllers. No per-buffer `Map`/`Unmap`. Not yet run on the Mac | — |
| **RTKit coprocessors** | **godeep `kernel/rtkit`**: handshake, endpoint discovery, power states, shared-buffer requests (via `kernel/dma`), crash detection, per-endpoint channels | Left: the ASC mailbox hardware driver (implements `rtkit.Mailbox`), and checking the message encodings on real hardware. Reference: Linux `apple-mailbox.c`, `drivers/soc/apple/rtkit*.c`, m1n1 `rtkit.c` | S |
| SMC (battery, sensors, lid, power button) | `drivers/apple/smc` over `drivers/apple/asc` + `kernel/rtkit` (built 2026-11-26, §3.6) | The SMC protocol on top of an RTKit endpoint. Asahi `macsmc` | S–M |
| **Keyboard / trackpad** (HID over SPI) | `drivers/apple/spi` + `drivers/apple/spihid` + `kernel/input` | **Working on the Mac (2026-11-26)**, polled like U-Boot's `apple_spi_kbd.c` (no AIC needed): reads the ready line (nub GPIO 6), 121/121 packets CRC-ok. Keyboard: US layout, Ctrl, Caps Lock, repeat. Trackpad (after Asahi's `hid-magicmouse.c`): multitouch on, one finger moves the console pointer, two scroll, click. Left: interrupts (AIC2), other layouts | — |
| **SSD** (ANS2) | `drivers/nvme` (command layer, read & write) + `kernel/rtkit` + `kernel/dma` | `drivers/apple/ans` (linear submission, NVMMU TCBs) and `drivers/apple/sart` over RTKit. **Working on the Mac (2026-12-05):** `nvme0` ready, `GODEEPDATA` mounted, reads and writes. Linux `drivers/nvme/host/apple.c` | M |
| Filesystems on the SSD | `kernel/block` (GPT, read/write), `fs/ext4` (ro), `fs/fat` (FAT16/32 rw), `kernel/vfs` | `kernel/vfs` names volumes (`nvme0p5:`, `GODEEPDATA:`, `ram:`, `host:`). **2026-12-05:** `nvme0p5` mounted as `GODEEPDATA` and `TestSQLite` passed. Writes stay off APFS (the fence). SART is `sart@393c50000` | M |
| PCIe root complex | **`drivers/apple/pcie`** → `drivers/pci` (built 2026-11-28) | Port of Asahi's `pcie-apple.c` (`WiFi.md` W1): ports, MSIs, RID→SID, DARTs. On by default (`godeep.nopcie` keeps it off). **2026-12-05:** Wi-Fi and Bluetooth came up behind it | — |
| SD reader (GL9755, SDHCI) | `drivers/sdhci` (same SD protocol) | Linux `sdhci-pci-gli.c`; reuse the SD command logic from usdhc | M |
| **USB-C in device mode** (gadget) | CDC-ECM framing: `usbarmory/go-net/imx-usb` (written for NXP's controller) as reference | Needs a Go DWC3 *device-mode* driver (Linux `dwc3`) that publishes a `netdev.NIC`. Everything above it is **built**: `netd` runs the TCP/IP stack on the first NIC it finds, then DHCP, sshd, SFTP, WASM loading, 9P all work over the cable | M–L |
| USB host (DWC3 xHCI) | **`drivers/apple/dwc3`** + `drivers/usb/xhci` + `drivers/usb` (built 2026-11-26) | Per cable (CD321x status polled): USB2 PHY up in host mode, DWC3 reset into host mode, a fresh xHCI instance behind the DARTs, torn down on unplug. **USB 2 speed only** (pipehandler on the dummy PHY). xHCI: HID keyboards/mice, hubs with **transaction translators** (docks), USB sticks, Ethernet adapters (CDC **NCM** and ECM). Not yet run on the Mac. Left: SuperSpeed (full ATC PHY), device mode | M (USB 3) |
| USB-C PD controller (CD3217) | **`drivers/apple/cd321x`** (built 2026-11-29) + `drivers/apple/i2c` | Port of Linux `tipd/core.c`: TI length-prefixed register reads and writes, one device per `usb-pd@…`. Not yet run on the Mac. Left: role and alt-mode switching driven from dwc3 | S |
| Thunderbolt / USB4 | **`drivers/apple/acio`** (built 2026-11-29) | NHI host router after Linux `thunderbolt/nhi.c`: TX/RX descriptor rings behind DART for USB4 control packets. Off by default: `enable acio` / `godeep.acio`. No tunnels (PCIe/DP/USB3) yet; not run on the Mac | XL |
| **Wi-Fi** (BCM4387) | **`drivers/broadcom/brcmfmac`** (built 2026-11-29) behind `drivers/apple/pcie` | `WiFi.md`: chip/core enumeration, TCM firmware + NVRAM upload, msgbuf rings, iovars, scan, connect, WPA2 PMK, `netdev.NIC` Send/Recv, all fake-tested (tests deleted 2026-12-02). The registered driver only probes the chip so far: firmware isn't embedded, there's no `wifi` command, and `netd` doesn't get the NIC | L (wiring + first boot) |
| Bluetooth (BCM4387) | **`drivers/broadcom/btbcm`** (built 2026-11-29) behind `drivers/apple/pcie` | Port of Linux `hci_bcm4377.c`: HCI command/event/ACL rings over BAR0 doorbells. No firmware load or host stack (L2CAP, HID) above HCI | L |
| Network stack (TCP/IP) | **`net/netstack`**: gVisor's TCP/IP with godeep's own glue | Built and running on Parallels: any `netdev.NIC`, DHCP, DNS, `cap.Net` listeners and dials; sshd + SFTP on top. On the Mac it waits for a NIC (USB-C gadget Ethernet) | — |
| Display controller (DCP) | **`drivers/apple/dcp`** (built 2026-11-28) on `kernel/rtkit` + DART | RTKit display endpoint, `swap_submit` planes, vsync as a channel, a `compositor.DisplayBackend`. Off by default: `enable dcp` / `godeep.dcp`; the boot framebuffer stays the console. Not run on the Mac | XL |
| External displays / HDMI | **`drivers/apple/dp855`** (built 2026-11-29) | Parade DP855 DP→HDMI bridge over I²C and EDID parsing. Needs DCP's external-display path and Type-C alt modes to show anything | XL |
| GPU (AGX) | **`drivers/apple/agx`** (2026-11-27, stages 3–5 scaffolding 2026-11-29) | Port of Asahi's `drm/asahi` (`AGX.md`): stages 1–2 built; GPU VMs, work queues, compute/render submission and a `gpu.Display` fake-tested (tests deleted 2026-12-02) against a simulated firmware, with placeholder shaders. Off by default: `enable agx` / `godeep.agx`. Not run on the Mac | XL+ |
| Neural Engine | **`drivers/apple/ane`** (built 2026-11-29) | Task Queue submission with DART-mapped task descriptors, weights and tensors. Reverse-engineered and unofficial; nothing compiles ANE programs yet. Off by default: `enable ane` / `godeep.ane` | XL+ |
| Video encode/decode, JPEG, scaler | **`drivers/apple/{avd,ave,jpeg,scaler,prores}`** | one driver per engine, after Linux Aurora's; state in [Progress](../Progress.md) | L–XL |
| Speakers, headphones, mics | **`drivers/apple/{mca,admac,audio}`** (built 2026-11-29) | Ports of Asahi's `mca.c` (I²S/TDM clusters), `apple-admac.c` (audio DMA rings) and the TAS2764 amps, CS42L84 headphone codec and AOP PDM mics (`audio`). No mixer or `play` command; not run on the Mac | L |
| Camera (ISP) | **`drivers/apple/isp`** (built 2026-11-29) | After Asahi's ISP driver: ASC coprocessor + DART, shared-memory command and frame rings. Needs Apple's camera firmware. Off by default: `enable isp` / `godeep.isp` | XL |
| Touch ID / Secure Enclave | none | Closed SEP firmware; not feasible | — |
| AES engine / SEP crypto | none | Not needed: the CPU's crypto instructions (✅) are faster for godeep | — |
| Boot NOR flash / NVRAM | none | **Don't touch**: writing here can make the Mac unbootable | — |
| Battery / charging info | `drivers/apple/smc` | Battery, charger and lid keys shown in `lsdev smc` (§3.6). Not yet run on the Mac | — |
| Keyboard backlight (PWM) | `drivers/apple/fpwm` (built 2026-11-26) | Shell `kbdlight [0-100]` (§3.6). Not yet run on the Mac | — |
| Temperature sensors (TMP103) | **`drivers/apple/tmp103`** (built 2026-11-29) | Port of Linux `hwmon/tmp103.c` over I²C: one device per sensor, °C in `lsdev`. Not yet run on the Mac | — |
| SIO coprocessor | **`drivers/apple/sio`** (built 2026-11-29) on `kernel/rtkit` | Port of Asahi's `apple-sio.c`: RTKit firmware behind DART, DMA channels for audio, DisplayPort, SPI and UART. Not yet run on the Mac | — |

---

## 3. godeep's driver foundation (built, 2026-11-25)

Almost every device in §1 needs the same four things: memory it can DMA into, a way to receive interrupts, a place in a startup order with its dependencies, and, for about 9 of them, the RTKit mailbox protocol. These were built first, as portable kernel packages:
- tested on the host, 50× under the race detector;
- running on Parallels arm64 + HVF.

Design and rules are in [`DriverModel.md`](../os/DriverModel.md).

| Piece | Package | What it gives every M1 driver | Running on Parallels now | M1 adapter still needed |
|---|---|---|---|---|
| DMA memory + IOMMU | `kernel/dma` | buffers outside the Go heap with stable physical addresses, 16 KB alignment for DART, single ownership (double free panics), stats; `dma.IOMMU` so drivers hand devices an IOVA | 512 MB region at `0x1_2000_0000` (`dmastat`); `dma.Identity` IOMMU | **DART** implementing `Map`/`Unmap` |
| Interrupt bridge | `kernel/irq` | interrupts arrive as channel events; the line stays masked until the driver calls `Done` (oneshot, safe for level-triggered lines); per-line counts and service time | GICv3: power button + timer probe (`irqstat`, `irqlat`) | **AIC2** implementing `irq.Controller` + its ack loop |
| Device manager | `kernel/dev` | each driver is a process `drv/<name>` supervised by `devmgr`: dependency ordering (`Needs`), readiness (`Ready`/`Get`), restart with backoff when any driver goroutine panics | PL061 power button, PL031 RTC, virtio-mmio scanner, timer probe; PCIe host + NVMe + xHCI added at run time (`lsdev`) | **Done via `kernel/fdt`**: m1n1 converts Apple's ADT into an FDT in `x0`, so `board/applem1` builds `dev.Node`s directly (only AIC2 interrupt-cell mapping remains) |
| RTKit coprocessors | `kernel/rtkit` | version handshake (11–12), endpoint map, starting system endpoints, IOP power states, the firmware's shared-buffer requests (allocated from `kernel/dma`, mapped through the IOMMU), crash detection, one channel per application endpoint | protocol engine; not tested against a real coprocessor (the fake-coprocessor tests were deleted 2026-12-02) | **ASC mailbox** driver implementing `rtkit.Mailbox`; **verify the message encodings** on the real Mac (they follow Asahi's `rtkit.c`) |

**Measured on this Mac (Parallels + HVF):**

| What | Value |
|---|---|
| Interrupt → driver goroutine, CPU awake | median **~11 µs** (exception, runtime signal relay, `irq` thread, bridge, scheduler) |
| Same, CPU asleep in WFI | ~300 µs, which is the host waking the vCPU thread; real hardware wakes in microseconds |
| Bridge service time | ~10–27 µs |
| Idle host CPU | ~2% under HVF (UART polled, see below), ~0.2% under TCG |

### 3.1 Booting like a Linux kernel (built, 2026-11-25)

m1n1, U-Boot's `booti` and Parallels' `-kernel` all load kernels the same way: a raw arm64 **Image** at a 2 MB-aligned RAM base + `text_offset`, entered at its first instruction with the **device tree address in `x0`**. On this Mac, m1n1 enters at **EL2**. godeep now does all of this, and it's tested in Parallels:

| Piece | Where | What it does | Tested |
|---|---|---|---|
| `make image` | `tools/mkimage` | turns the godeep ELF into an arm64 Linux Image: 64-byte header (branch to entry, `text_offset`, size incl. bss, magic `ARM\x64`) over the never-executed ELF header, so no code moves | host test on the real kernel; Parallels boots it (now the default `make parallels`) |
| EL2 → EL1 entry | `board/virt/entry_arm64.s` (the board's own `cpuinit`) | at EL2: `HCR_EL2.RW`, EL1 timer access (`CNTHCTL_EL2`), no FP/cp15 traps, `ICC_SRE_EL2.Enable` for the GIC, then `ERET` to EL1 with interrupts masked | `make parallels`: Parallels TCG with `virtualization=on` enters at EL2 like m1n1; full shell, GIC, timers and power-off work |
| device tree capture | same file | keeps `x0`, validates the FDT magic, copies it (up to 2 MB) to the start of the DMA region **before the Go heap exists**, since the loader may have put it where the heap will grow | Parallels Image boot |
| device list from the FDT | `kernel/fdt` (parser with `ranges` translation for `/soc`-style buses, GIC interrupt cells) + `board/virt/devices.go` | every node with a `compatible` becomes a `dev.Node`; empty virtio slots are skipped; nodes without a driver show as `no driver` in `lsdev` (like `lspci`); `/psci` `method` picks the power-off conduit (`hvc`/`smc`) | host tests against Parallels' real DTB; `lsdev` lists 10 devices from the tree |
| register access | `kernel/mmio` (`Regs`; `Window`, the only implementation; `Modify` documented as never-for-W1C) | §7.2 rung 2 | host tests |
| portable drivers | `drivers/arm/pl061` (power button), `drivers/arm/pl031` (RTC), `drivers/virtio/mmio` (slot probe) | moved out of the board touch only its own bit | host tests + Parallels |

Added for the M1 (2026-11-25), all tested in Parallels except where noted:

| Piece | Where | What it does |
|---|---|---|
| **self-relocation** | top of `cpuinit` in both boards' `entry_arm64.s` | m1n1 doesn't honour `text_offset`: it copies the kernel to *any* 2 MB-aligned block of its heap (`payload.c`) and jumps to it with the FDT in `x0` (`kboot.c`). U-Boot's `booti` puts it at `ALIGN(usable RAM start, 2 MB) + text_offset`, and usable RAM starts at iBoot's `phys_base`, which varies. So `cpuinit` checks where it's running (PC-relative), copies the image to its link address if different (either direction, overlap-safe), invalidates the I-cache and restarts. Parallels tests: loaded 2 MB above, 60 KB below and exactly at the link address |
| **4-level, 48-bit page tables** | `kernel/pgtable` (fake-tested (tests deleted 2026-12-02), allocation-free) + each board's `mmu.go` (`Hwinit0`) | reaches RAM at 1 TB; 1 GB/2 MB blocks, 4 KB pages only at region edges; Device, Normal, Normal-exec and Normal non-cacheable (framebuffer) types. `board/virt` runs it daily |
| **early identity map** | `cpuinit` | Go code can't run with the MMU off (every access is Device memory, and Go's vector loads/stores take alignment faults), so `cpuinit` maps RAM with 1 GB blocks in assembly before the runtime starts, as Linux does |
| **VHE-aware EL2 drop** | `cpuinit` | Apple cores force `HCR_EL2.E2H = 1`, which changes the `CPTR_EL2` and `CNTHCTL_EL2` layouts. `cpuinit` reads E2H back and programs the right one, so FP/SIMD and the EL1 timer aren't left trapped. Also writes `VTTBR_EL2 = 0` (§3.2) and a fully known `SCTLR_EL1`. *E2H = 1 can only be tested on the Mac* |
| **framebuffer console** | `drivers/simplefb` (fake-tested (tests deleted 2026-12-02), renders to PNG) | text on m1n1's `simple-framebuffer`: `x8r8g8b8`, `x2r10g10b10` (the XDR panel), `r5g6b5`; scaled font, scrolling |
| **`board/applem1`** | `make image BOARD=applem1` → `bin/godeep-arm64/godeep-applem1.img` | the Mac board: memory map below, framebuffer console (and runtime panics on screen), device list from m1n1's FDT, check that godeep's RAM is inside m1n1's usable memory and clear of `/reserved-memory`, **autorun** of `lsdev`, `ps`, `mem`, `uptime`, then `sleep 5` and `lsdev idle watchdog hid` (the keyboard row says how far bring-up got), the internal keyboard (`drivers/apple/spihid`, polled), WFE idle woken by the timer event stream (`board/applem1/idle.go`; the `idle` row in lsdev gives the wake-up rate: ~1,500/s means WFE sleeps, millions means it spins), the watchdog (`drivers/apple/wdt`: armed with 30 s, petted every 10 s, used by `reboot`, stopped on `halt` and on fault screens so they stay readable), boot-stage squares and a fault screen before the console (§6.8). *Booted to the shell under QEMU sbsa-ref (`check-applem1`, removed 2026-11-28) and on this Mac (2026-11-25, via m1n1, `screens/IMG_2341.JPG`)* |

`board/applem1` memory map (16 GB model): DRAM `0x100_0000_0000`–`0x104_0000_0000`; godeep RAM `0x101_0000_0000` + 4 GB (kernel linked at `+1 MB`, page tables below it); DMA region `0x102_0000_0000` + 512 MB (first 2 MB hold the boot device tree); everything else in DRAM mapped non-cacheable (firmware, the framebuffer). The Go heap starts in godeep RAM and goes on in all other RAM that the boot loader reports as usable and nothing has reserved (`board/applem1/heapmore.go`, computed from the device tree at each boot, GoBoot's own 832 MB left alone); the runtime's `sbrk` moves from one range to the next. The boot argument `godeep.heap4g` keeps it in the first 4 GB.

The first boot line says how godeep was entered, for example:

```
board: virt; entered at EL2, dropped to EL1; linux,dummy-virt, device tree from boot loader (10 devices); PSCI via smc
```

### 3.2 Decision: how godeep handles an EL2 entry (2026-11-25)

**Decision: Option A, drop from EL2 to EL1** in `board/applem1`'s early assembly, before Go's runtime or the MMU starts. After the `eret`, the stock EL1 runtime and `arch/arm64` MMU code runs unchanged. This is the simplest path and the same one `board/virt` already uses and tests.

The sequence:
1. Read `CurrentEL`. If it's EL2 (raw register value `0x8`, i.e. EL field = 2), continue; if EL1, skip to the Go entry.
2. `HCR_EL2`: set bit 31 (`RW = 1`), so EL1 runs in 64-bit AArch64 mode.
3. Turn EL2's stage-2 translation off: `VTTBR_EL2 = 0` (and `HCR_EL2.VM = 0`).
4. `SPSR_EL2 = 0x3c5`: return to EL1h with D, A, I and F masked.
5. `ELR_EL2 =` the Go entry address.
6. `eret`. From the next instruction on, the CPU is at EL1 and `arch/arm64`'s code applies as-is.

How that maps to today's implementation (`board/virt/entry_arm64.s`, tested with `make parallels`):

| Step | In `entry_arm64.s` today | Note |
|---|---|---|
| Check `CurrentEL` | yes: shifts the EL field out and compares with 2 (same test as raw `0x8`) | |
| `HCR_EL2.RW = 1` | yes: writes `HCR_EL2 = 1<<31` | writing only bit 31 also clears `VM`, `IMO`/`FMO` (interrupts go to EL1) and all trap bits |
| Stage 2 off | via `HCR_EL2.VM = 0` and explicit `VTTBR_EL2 = 0` | belt and braces against firmware leaving a stale table pointer (added to both `board/virt` and `board/applem1`) |
| `SPSR_EL2 = 0x3c5` | yes | |
| `ELR_EL2` = entry | yes: `·el1entry`, which captures the device tree and then starts the Go runtime | |
| `eret` | yes | |
| extra setup it also does | VHE-aware (`HCR_EL2.E2H`) `CNTHCTL_EL2` and `CPTR_EL2` (EL1 timer and FP/SIMD without traps), `CNTVOFF_EL2 = 0`, `HSTR_EL2 = 0`, `SCTLR_EL1` initialized, plus `ICC_SRE_EL2 = SRE\|Enable` on `board/virt` | needed on Parallels and M1 (Apple cores force `E2H=1`; AIC2 is MMIO so `board/applem1` skips `ICC_SRE_EL2`) |

**Why not stay at EL2?** Running the kernel at EL2 (as Asahi's Linux does with VHE, `HCR_EL2.E2H`) would mean porting `arch/arm64`'s exception, MMU and timer code to EL2 registers, all for features godeep doesn't need: it hosts no VMs. Dropping to EL1 keeps godeep on the tested EL1 path. If godeep ever wants to be a hypervisor, the EL2 vectors can be added then.

**Action items (all done ✅):**
- `VTTBR_EL2 = 0` added to `entry_arm64.s` in both boards;
- `board/applem1` reuses the same EL2→EL1 sequence with VHE (`E2H=1`) handling and without the GIC line.

**Lessons from building it that carry over to the M1:**
- **Never read-modify-write a write-1-to-set/clear register.** The original GIC driver did exactly that on `GICD_ICENABLER`: disabling one interrupt disabled its whole bank, and the first keystroke silently disabled the power button. AIC2's mask registers have the same semantics, so its adapter must write single bits.
- **`godeep.Idle(until)` gets `until == 0` for "no timer pending",** not "due now". Treating it as due spun the CPU.
- **Device registers: single 32-bit atomic loads and stores.** That's what hypervisors (and m1n1's hypervisor mode) can decode.
- **Parallels 11.1.x HVF WFI bug.** After the first device interrupt, idle vCPUs spin (Parallels issue 959). Guest state is clean, and TCG and real hardware are unaffected. `board/virt` polls the UART under HVF to avoid it.
- **A second HVF problem: the vCPU can stall in `WFI` for minutes (seen 2026-11-27, cause not found).** With `make parallels`, one core, the whole guest stopped: shell, SSH (no banner), keystrokes queued. The idle code had armed its ≤100 ms timer as usual, yet the vCPU stayed asleep, and the guest clock stalled with it (18 min of uptime after 32 min of Parallels). A QMP `screendump` didn't wake it; a QMP `info registers` (which stops the vCPU) did, every time. Suspect: macOS App Nap throttling Parallels while its window is in the background. Workaround: use plain `make parallels` (no window) for SSH work. To diagnose a stall: two `lsdev cpus` readings a few seconds apart (if `idle`/`timer` stop climbing, the core isn't waking). The Mac idles with WFE and the event stream, so it isn't exposed to this.
- **Running tests 50× under the race detector found most of the real bugs.** Keep doing it for M1 drivers.

### 3.3 After the first native boot: keyboard, idle, watchdog, storage (built 2026-11-25, keyboard and trackpad confirmed on the Mac 2026-11-26)

**Second native boot (2026-11-26, `screens/IMG_2342.JPG`): keyboard and trackpad work.** What the autorun's `lsdev idle watchdog hid` showed, about 5 s after boot:

| Row | On the Mac | Reading |
|---|---|---|
| `hid-transport@0` | `ready pin`, 10 power domains (0 switched on), 0 pins muxed, 8 MHz, 121 packets (20 keyboard, CRC ok 121), 0 empty, 9 keys (0 dropped), 0 restarts | The ready line works, so no blind-read fallback. m1n1 had already powered the domains and muxed the pins, so godeep had nothing to switch. Every packet passed CRC |
| trackpad (same row) | `98 reports`, `multitouch on: 1 sent, status ok`, `booted packets 1, 1 replies` | The multitouch write was accepted on the first try |
| `idle` | WFE + event stream every 683 µs: 53.5% idle, 796 wake-ups/s | WFE sleeps (a spinning core would show millions of wake-ups). The 53.5% is averaged since boot, over the autorun output scrolling a 3456×2234 framebuffer in software. **To check:** `lsdev idle` after a quiet minute should be well above 90% |
| `watchdog@2922b0000` | armed, 30s timeout, bites in 25.003s | Armed and petted. `ps` at 22.9 s showed every process running. **To check:** that it stays up past 30 s |

Typing worked: `Darian is Hickman` → `Darian: command not found`, `ls` → its usage line, then `ps` (7 processes, `drv/hid-transport@0` and `drv/idle` among them).

**How it was built (2026-11-25).** Parallels can't emulate Apple hardware, so each piece is fake-tested (tests deleted 2026-12-02) against a model of the hardware (exact register sequences), wired up and exercised under QEMU `sbsa-ref` through `tools/fakem1n1` (RAM-backed stand-ins for the Apple registers; both removed 2026-11-28), and reports what it did in `lsdev`, so one photo of the screen says how far it got.

| Piece | Where | What it does | How to read it on the Mac |
|---|---|---|---|
| **Idle** | `board/applem1/idle.go` | WFE woken by the generic timer's **event stream** (`CNTKCTL_EL1.EVNTEN`, ~0.7 ms): needs no interrupt controller and no Apple timer-FIQ setup. The core sleeps to the next Go timer instead of spinning | `idle` row: ~1,500 wake-ups/s means WFE sleeps; millions means it spins (Parallels TCG's WFE never sleeps) |
| **Watchdog** | `drivers/apple/wdt` (after Linux `apple_wdt.c`) | WD1 armed at 30 s, petted every 10 s: a kernel that stops scheduling reboots. `reboot` resets through it (`dev.Rebooter`). Stopped on `halt` and on fault screens, so they stay readable | `watchdog@2922b0000` row: `armed, 30s timeout, bites in …` |
| **Keyboard** | `drivers/apple/{pmgr,gpio,spi,spihid}` (after U-Boot's polled `apple_spi_kbd.c`, Linux `spi-apple.c`, `pinctrl-apple-gpio.c`, `apple-pmgr-pwrstate.c`) | from the tree: power domains (8, parents first), spi3 pin mux, SPI at 8 MHz, spien pulse 1-0-1; then polls the keyboard's ready line (nub GPIO 6) every 5 ms, or reads blind every 10 ms if it never asserts within 3 s. Decodes 256-byte packets into keys: US layout, Shift, Caps Lock, Ctrl (Ctrl-C kills the foreground program), arrows, repeat. Bytes go into the console after autorun | `hid-transport@0` row: mode (`ready pin` / `blind reads`), power domains switched on, pins muxed, packets (keyboard, CRC ok), empty reads, keys. A `first other packet` hex dump appears if packets aren't keyboard reports |
| `kernel/fdt` phandles | `Refs`, `ByPhandle`, `TranslateAddr` | resolves `power-domains`, `*-gpios`, `interrupts-extended`, `pinctrl-0`, `clocks` | — |
| `dev.Node.Config` | `kernel/dev` | board-resolved driver settings, or the error that prevented them (shown in `lsdev` instead of lost) | `failed` rows carry the reason |
| **Trackpad** | `drivers/apple/spihid` (`trackpad.go`), `kernel/input` | after the booted packet (or 1 s), one write: the multitouch set-report (device 2, report 0x02 = 01, with both CRCs; the device answers `ac 27 68 d5`). Reports: 6-byte mouse header, 38-byte touch header, 30-byte contacts, reassembled across packets. One finger → pointer motion, two → wheel, click → button 0, every contact → touch events | `hid-transport@0` row: `trackpad: N reports (multitouch), multitouch on: 1 sent, status ok`; `evtest` prints the events. `first unrecognized trackpad report` shows hex if the format differs |
| `make native` | Makefile | host tests → `bin/godeep-arm64/godeep-applem1.img` → `tools/godeep-partition.sh install` (`SAFE=1` for safe mode, `DRY=1` to preview) | — |

**Built on Parallels (`board/virt`), for the Mac's SSD later.** `make check-virt` (QEMU; removed 2026-11-28, the same stack now runs on Parallels' NVMe) booted headless and read both partitions of an NVMe disk from the shell:

| Layer | Package | Status |
|---|---|---|
| PCIe | `drivers/pci` | ECAM host bridge: scans bus 0, sizes and assigns BARs from `ranges`, enables decoding and bus mastering, adds each function as a device named by class (`nvme0`), compatible `pciclass,CCSSPP`. Apple's root complex needs its own bring-up, then this applies |
| NVMe | `drivers/nvme` | polled; admin + one I/O queue pair in the DMA region, identify, reads and writes with PRP lists, split at MDTS; one goroutine owns the controller. This is the command layer ANS2 shares (§2) |
| Block | `kernel/block` | `block.Device`, `block.Writer`, GPT (CRC-checked) and MBR, a cached `io.ReaderAt`/`io.WriterAt` |
| Filesystems | `fs/fat`, `fs/ext4` (over `fs/rofs`) | `io/fs.FS`: FAT12/16/32 read + FAT16/32 write (LFN & FSInfo); ext2/3/4 read-only (extents, block maps, 64-bit, htree, symlinks). Tested on images made by `mke2fs`/`mkfs.fat` and with `testing/fstest` |
| Shell | `lsblk`, `ls DISK:PATH`, `cat DISK:PATH` | no mount table: `cat nvme0p2:/hello.txt` |
| USB | `drivers/usb/xhci`, `drivers/usb` | polled xHCI: controller, rings, port reset, addressing, descriptors, HID boot keyboard (types into the console) and mouse (`evtest`); hubs and USB sticks since 2026-11-26. For the Mac's USB-C ports once their Apple-specific setup exists |

### 3.5 Drivers the Mac's device tree asks for (from `lsdev`, 2026-11-25/26)

Progress is logged in `TargetMyMacProgress.log` (append-only). Both native boots printed `lsdev` with every node m1n1's tree describes (`screens/IMG_2341.JPG`, `IMG_2342.JPG`). The start of the list scrolled off the screen; the next boot can show all of it (two-finger scroll goes back through the console's history), and a text copy will come over the UART or SSH. What the photos show as **"no driver"**, with what each is:

| Node(s) | Compatible | What it is | Status / plan |
|---|---|---|---|
| `serial@39b200000` | `apple,s5l-uart` | Samsung debug UART | built 2026-11-29 (`drivers/apple/uart`), not yet booted |
| `smc@290400000` | `apple,t6000-smc` | System Management Controller (RTKit) | built 2026-11-26 (`drivers/apple/smc`, §3.6): power-off, lid, battery, RTC; power button only counted |
| `sart@393c50000` | `apple,t6000-sart` | the SSD's address filter | built 2026-11-26 (`drivers/apple/sart`, with ANS2) |
| `usb@702280000`, `usb@b02280000`, `usb@f02280000` | `apple,t6000-dwc3` | the USB-C controllers (host and device) | **host mode built** (`drivers/apple/dwc3`, USB 2, §3.6); device mode later |
| `usb-pd@38`, `@3a`, `@3b`, `@3f` | `apple,cd321x` | USB-C power-delivery/port controllers (on I²C) | plug state read by `drivers/apple/dwc3` over `drivers/apple/i2c`; `drivers/apple/cd321x` (2026-11-29) adds TI register writes; no role/alt-mode switching yet |
| `spmi@2920a1300` | `apple,t6000-spmi` | bus to the PMIC | built 2026-11-26 (`drivers/apple/spmi`): NVMEM reads, the RTC offset |
| `sio@39bc00000`, `sio-firmware-data@…` | `apple,t6000-sio`, `apple,asc-mem` | DMA coprocessor for audio and DisplayPort | built 2026-11-29 (`drivers/apple/sio`), not yet booted |
| `spi@39b104000`, `spi@39b10c000` | `apple,t6000-spi` | other SPI buses (the keyboard's is driven through `hid-transport@0`) | as needed |
| `fpwm@…` | `apple,t6000-fpwm` | keyboard backlight PWM | built 2026-11-26 (`drivers/apple/fpwm`, `kbdlight`) |
| `wifi@0` | `pci14e4,4433` | BCM4387 Wi-Fi, behind PCIe | root complex built 2026-11-28 (`drivers/apple/pcie`), driver library 2026-11-29 (`drivers/broadcom/brcmfmac`); `WiFi.md` |
| `power-controller@…` (dozens), `power-management@…` | `apple,t6000-pmgr-pwrstate`, `-pmgr`, `-pmgr-misc` | power domains | driven as a library (`drivers/apple/pmgr`) by the drivers that need them; no standalone driver planned |
| `region@…`, `report@…` | `apple,asc-mem`, `apple,t6000-pap-v2-report-entry` | coprocessor memory regions, PAP report entries | consumed by their coprocessor drivers; no driver of their own |

Learned on Parallels and needed for the Mac too: **real entropy** (the `/chosen` seed). Transaction translators and DHCP lease renewal are done.

### 3.6 Native drivers: built, and what to write next (2026-11-26)

Scope: this Mac only (t6000, J316sAP, the Asahi device tree m1n1 hands over), developed on the Mac itself with `make native`: no second computer. Class drivers over vendor ports; no fallbacks for other SoCs or older trees.

**Built for the Mac** (every one fake-tested (tests deleted 2026-12-02); ✅ = confirmed on the Mac, ◐ = built, waiting for a boot):

| Driver | Compatible / node | What it does | On the Mac |
|---|---|---|---|
| `board/applem1` | the board | EL2 entry, 1 TB MMU (DMA region Normal non-cacheable since 2026-11-26), framebuffer console, FDT devices, autorun | ✅ |
| `drivers/simplefb` | `simple-framebuffer` | text console, history, mouse pointer/scroll/select/paste | ✅ |
| `drivers/apple/wdt` | `apple,t6000-wdt` | watchdog (30 s) and `reboot` | ✅ |
| `drivers/apple/pmgr` | `apple,pmgr-pwrstate` | power domains on (library) | ✅ |
| `drivers/apple/gpio` | `apple,pinctrl` | pins and pinmux (library) | ✅ |
| `drivers/apple/spi` | `apple,t6000-spi` | SPI controller, polled | ✅ |
| `drivers/apple/spihid` | `apple,spi-hid-transport` | internal keyboard and trackpad (multitouch) | ✅ |
| `drivers/apple/dart` | `apple,t6000-dart` | IOMMU: DMA region mapped linearly for the USB controllers | ◐ |
| `drivers/apple/i2c` | `apple,t6000-i2c` | polled I2C, register reads | ◐ |
| `drivers/apple/dwc3` | `apple,t6000-dwc3` (+ `apple,cd321x`, the ATC PHY's USB 2 half) | USB-C ports in USB 2 host mode, one xHCI instance per cable | ◐ |
| `drivers/usb/xhci` | (under dwc3) | keyboards, mice, hubs + TTs, USB sticks (`usbdisk<N>`), Ethernet adapters CDC NCM/ECM (`usbnet<N>`) | ◐ |
| `kernel/net.go` (`netd`) | — | waits for a USB Ethernet adapter as long as it takes (`Board.NetWait`), then DHCP, sshd, SFTP, 9P | ◐ |

**First check on the next boot:** plug a USB-C Ethernet adapter (any CDC NCM/ECM one, e.g. RTL8153) and a USB keyboard into a USB-C port; the autorun's `lsdev usb` shows each port's state, its port-controller status and any DART fault; then `ifconfig`, and `ssh` in from another machine on the LAN.

**Built next (2026-11-26, same day; fake-tested (tests deleted 2026-12-02) against device models; not yet run on the Mac):**

| Driver | Compatible / node | What it does | Rehearsal under fakem1n1 (removed 2026-11-28) |
|---|---|---|---|
| `board/applem1/rng.go` | `/chosen` `rng-seed`, `kaslr-seed` | mixes m1n1's iBoot entropy into the DRBG at boot, wipes the seeds | fakem1n1 passes a seed; check expects "entropy: 72 bytes" |
| `drivers/apple/asc` | ASC CPU control + mailbox | RTKit transport, polled or on the recv-not-empty interrupt; `SendNow` for power-off | — |
| `kernel/rtkit` (fixed) | — | Linux's boot handshake (wait IOP on, then AP power on), `Wake`, `Shutdown`, OSLog buffer layout | — |
| `drivers/apple/sart` | `apple,t6000-sart` (v3) | allows the DMA region for the SSD firmware, keeps iBoot's entries | — |
| `drivers/apple/ans` | `apple,t6000-nvme-ans2` → `nvme0` | internal SSD: RTKit boot, linear SQ + NVMMU TCBs, identify, reads with PRP lists. **Read-only** | placeholder node fails cleanly |
| `drivers/apple/smc` | `apple,t6000-smc` → `smc` | keys over RTKit; `halt` powers off (MBSE=off1); battery, charger, lid in lsdev | placeholder node fails cleanly |
| `drivers/apple/spmi` | `apple,t6000-spmi` | PMIC NVMEM reads | — |
| RTC (`smc.RTCDriver`) | `rtc` (SMC `CLKM` + PMIC offset @0x1411) | wall time for `date` and TLS (`get https`); the system clock still counts from boot | — |
| `drivers/apple/aic` | `apple,t6000-aic` | AIC2: mask all, enable, `irq.Controller`; the `irq` thread polls the event register every 1 ms (no IRQ exceptions yet) | fake AIC2: "AIC2: 64 IRQs, 1 dies" |
| `drivers/apple/dwc3/atc.go` | ATC PHY (`apple,tunable-*` from m1n1) | USB 3 (5 Gb/s) per cable: tunables, lanes by plug orientation, pipehandler BIST; falls back to USB 2 | — |
| `drivers/apple/dwc3/gadget.go` | (per port) → `usbgadget-usb@…` | device mode: the Mac as a CDC ECM Ethernet adapter when another computer is the host | — |
| `drivers/apple/agx` (2026-11-27) | `apple,agx-t6000` → `gpu0` | the GPU, stage 1 of 5 (`AGX.md`): ID, UAT page tables, handoff with the GPU firmware, the kernel's slot; off by default (`enable agx` / `godeep.agx`; `godeep.noagx` keeps it off) | — (no GPU node in fakem1n1); fake-tested (tests deleted 2026-12-02) |
| `drivers/apple/fpwm` | `apple,t6000-fpwm` → `kbdlight` | keyboard backlight; shell `kbdlight [0-100]` | fake page: "keyboard backlight 0%" |

The autorun's last line is now `lsdev idle watchdog hid usb nvme smc rtc kbdlight`: one photo of the next boot covers everything above.

**Built 2026-11-28/29 (fake-tested (tests deleted 2026-12-02) against register, I²C or firmware models; none run on the Mac yet).** All are registered in `board/applem1/drivers.go` and bound from the device tree in `devices.go`. The ones marked *off* are held back until `enable NAME` in the shell or `godeep.NAME` in bootargs (`board/applem1/features.go`), so a bad first contact can't stop a boot:

| Driver | Compatible / node → name | What it does | Ported from | Default |
|---|---|---|---|---|
| `drivers/apple/uart` | `apple,s5l-uart` | Samsung debug UART: console input, or a `net.Conn` for serial SSH | Linux `samsung_tty.c`, m1n1 `uart.c` | on |
| `drivers/apple/pcie` (11-28) | `apple,t6000-pcie` → `pcie0` | internal PCIe: Wi-Fi/BT on port 0, SD reader on port 1 (`WiFi.md` W1) | Asahi `pcie-apple.c` | off (`pcie`) |
| `drivers/apple/dcp` (11-28) | `apple,t6000-dcp` → `dcp0` | display coprocessor: RTKit display endpoint, swaps, vsync channel, `compositor.DisplayBackend` | Asahi DCP | off (`dcp`) |
| `drivers/broadcom/brcmfmac` | `pciclass,028000` (`14e4:4433`) | BCM4387 Wi-Fi: chip/cores, firmware upload, msgbuf rings, iovars, scan, connect, WPA2 PMK, `netdev.NIC`. Probes only for now (`WiFi.md` W2–W5) | Linux `brcmfmac` | via `pcie` |
| `drivers/broadcom/btbcm` | `pciclass,0d1100` (`14e4:5f69`) | BCM4387 Bluetooth: HCI command/event/ACL rings | Linux `hci_bcm4377.c` | via `pcie` |
| `drivers/apple/cd321x` | `apple,cd321x` (`usb-pd@38/3a/3b/3f`) | USB-C PD controllers: TI register reads and writes over I²C | Linux `tipd/core.c` | on |
| `drivers/apple/acio` | `apple,t6000-acio` | Thunderbolt 4 / USB4 NHI: TX/RX descriptor rings for control packets; no tunnels | Linux `thunderbolt/nhi.c` | off (`acio`) |
| `drivers/apple/dp855` | `parade,DP855` | DP→HDMI bridge over I²C, EDID parsing | — | on |
| `drivers/apple/sio` | `apple,t6000-sio` → `sio` | Smart I/O DMA coprocessor (RTKit): channels for audio, DP, SPI, UART | Asahi `apple-sio.c` | on |
| `drivers/apple/admac` | `apple,t6000-admac` | audio DMA: per-channel descriptor and report rings | Asahi `apple-admac.c` | on |
| `drivers/apple/mca` | `apple,t6000-mca` | I²S/TDM clusters (MCLK, BCLK/LRCLK, SERDES) | Asahi `mca.c` | on |
| `drivers/apple/audio` | `ti,tas2764`, `cirrus,cs42l84`, `apple,aop-audio` | speaker amps (6×), headphone codec, AOP PDM mics | Asahi `macaudio` codecs | on |
| `drivers/apple/tmp103` | `ti,tmp103` | I²C temperature sensors | Linux `hwmon/tmp103.c` | on |
| `drivers/apple/isp` | `apple,t6000-isp` → `isp0` | FaceTime HD camera ISP: ASC + DART, command and frame rings | Asahi ISP | off (`isp`) |
| `drivers/apple/ane` | `apple,t6000-ane` → `ane0` | Neural Engine Task Queue with DART-mapped buffers | reverse-engineered | off (`ane`) |
| `drivers/apple/{avd,ave,jpeg,scaler}` | `apple,t6000-{avd,ave,jpeg,scaler}` | video decode/encode, JPEG, scaler engines behind DART | Linux Aurora | on |
| `drivers/apple/agx` (stages 3–5) | → `gpu0` | GPU VMs in UAT slots 1–63, stamp tracker, compute/render submission, an AGX `gpu.Display`; placeholder shaders (`AGX.md`) | Asahi `drm/asahi` | off (`agx`) |

**Before trusting any of these, boot:** the 2026-11-27 build hung before the shell (`mac-smp-boot-hang`, TL;DR), and the drivers that default *on* run at every boot. If the next native build misbehaves, bisect by commenting registrations out of `board/applem1/drivers.go`, starting with the 2026-11-29 ones.

**Then, validated on Parallels (2026-11-26):** `halt` is a clean shutdown everywhere (drivers stop, the SSD shuts its firmware down, then `Board.PowerOff`; the Parallels tests fail on an unclean halt); `drivers/pci` follows bridges (root ports, switches: bus numbers and memory windows), which the Mac's PCIe devices sit behind; `drivers/sdhci` (the Mac's GL9755 card reader is an SDHCI controller) reads and writes SD cards; and `block.Fence` confines writes to chosen partitions. The SSD driver can now write, fenced to the FAT32 partition labelled GODEEPDATA, and `ssdWrites` in `board/applem1/devices.go` is now on (`godeep.ssdwrites` also turns it on). The fence is tested on the host with a Mac-layout disk (APFS stand-in, GODEEPDATA, a decoy FAT32): the write lands in GODEEPDATA only.

**And:** the kernel log is saved to `godeep/log.txt` (previous boot: `log.prev.txt`) on any writable FAT32 partition labelled GODEEPDATA, every 5 s and on `halt` (`kernel/logd.go`, `Board.LogLabel`). On the Mac that is the SSD's GODEEPDATA, which has been mounted since 2026-12-05. A USB stick with the same label is the fallback. Since 2026-12-09 the console tape is `godeep/console.txt` as well (`kernel/klog`). Read the log on macOS or Omarchy instead of photographing the screen.

---

## 4. Boot blockers specific to this Mac

These must be fixed before godeep can print a single character on the real hardware:

1. ✅ **Entry at EL2.** *Decided (§3.2: Option A, drop to EL1) and done (§3.1): `board/virt/entry_arm64.s` drops EL2 → EL1 and is tested at EL2 in Parallels. Small follow-up: write `VTTBR_EL2 = 0` explicitly. `board/applem1` reuses it.* Background: m1n1 starts payloads at **EL2** (Asahi kernels run in EL2/VHE). The generic arm64 `cpuinit` handled EL1 or EL3 only: from EL2 it would execute EL3 register writes, which is an undefined-instruction fault. The fix is an EL2→EL1 drop (set `HCR_EL2.RW`, then `ERET` to EL1), about 15 lines of assembly in the board's own `cpuinit`.
2. ✅ **RAM is above 1 TiB.** *Done: `kernel/pgtable` (4-level, 48-bit) plus an early identity map in `cpuinit`; the 4-level path runs daily on `board/virt`, RAM at 1 TB is first exercised on the Mac.* Background: DRAM starts at `0x100_0000_0000`. A 39-bit VA with a 40-bit physical range and flat mapping can't reach it, so godeep uses a 48-bit VA with 4-level tables and keeps the flat mapping. The DMA region (§3) must sit in RAM the Go heap doesn't own, exactly as `board/virt` does it.
3. **AIC, not GIC.** *Not needed yet:* `board/applem1` idles in WFE (timer event stream), and the keyboard is polled (§3.3). AIC2 (an `irq.Controller` adapter, plus checking how the timer FIQ reaches EL1 under m1n1) replaces the polling and allows WFI on a timer deadline: fewer wake-ups, deeper sleep.
4. **No PSCI.** ◐ *Reboot done:* `reboot` resets through the watchdog (§3.3). Power-off needs SMC (M3); until then `halt` stops godeep with the screen kept, and you hold the power button.
5. ✅ **Image format.** *Done: `make image` (`tools/mkimage`) builds a raw arm64 Image, and Parallels boots it by default.* For the M1, link `board/applem1` at the RAM base m1n1 uses and set `-ram` to match.
6. **16 KB IOMMU pages.** DART works in 16 KB pages, so DMA buffers must be 16 KB-aligned (`dma.Alloc(size, 16384)`) even if the CPU uses 4 KB pages.

---

## 5. How godeep would boot on this Mac

Thanks to the Omarchy (Asahi-based) install, Asahi's boot chain already exists:

```
iBoot (Apple)  →  m1n1 stage 1 (in the "Omarchy" APFS stub)
               →  m1n1 stage 2 + device tree (on "EFI - OMARC")  →  U-Boot  →  GRUB/Linux
```

Ways to slot godeep in, safest first:

| Option | How | Needs | Risk |
|---|---|---|---|
| **A. m1n1 proxy + hypervisor** (dev loop) | Reboot into m1n1 proxy mode and push godeep over USB-C with m1n1's `proxyclient` tools (`chainload.py` / `run_guest.py`). In hypervisor mode, m1n1 runs godeep as a guest and **logs every hardware access**, which is the ideal way to debug new drivers | A **second computer** connected over USB-C | Nothing is written to disk |
| B. Omarchy's U-Boot | Copy `godeep.img` to the `EFI - OMARC` partition and boot it from the U-Boot prompt (`booti`) | Only this Mac | Low, but you're editing Omarchy's boot partition, so back it up first |
| **C. Its own boot entry** (recommended) | A separate godeep stub + ESP + data partition, created with the Asahi installer between Macintosh HD and Omarchy. **Step by step in §6** | Only this Mac | Low; leaves macOS and Omarchy untouched; uses about 12 GB |

**GoBoot** (`cmd/goboot/README.md`) will replace both m1n1 stages with Go, keeping this chain's shape. All 8 phases are built as far as they can be without the Mac; it is not installed.

Never write to the macOS container, the APFS stub internals, NOR flash or the Recovery partition. Holding the power button at boot opens the startup picker, which always gets you back.

---

## 6. Carving out a godeep partition next to Macintosh HD and Omarchy

The step-by-step macOS partitioning, ESP installation, boot-stage/fault-screen reference, and undo runbook now lives in its own guide: **[`PartitioningMac.md`](PartitioningMac.md)**.

Quick links (preserving the §6.x numbering used by `tools/godeep-partition.sh` and source comments):
- Automated script: `tools/godeep-partition.sh` (`status`, `finish`, `install`, `undo`, `--dry-run`) and `make native`
- Layout & safety: [`PartitioningMac.md` §6.1–§6.4](PartitioningMac.md#61-what-youll-end-up-with)
- Asahi stub & `GODEEPDATA` FAT32 partition: [`PartitioningMac.md` §6.5–§6.7](PartitioningMac.md#65-step-2-create-the-bootable-godeep-stub-asahi-installer)
- Installing `bin/godeep-arm64/godeep-applem1.img` onto the ESP & early boot/fault diagnostics: [`PartitioningMac.md` §6.8](PartitioningMac.md#68-step-5-put-godeep-on-its-esp-and-boot-it)
- Undo & troubleshooting: [`PartitioningMac.md` §6.9–§6.10](PartitioningMac.md#69-undo-remove-godeep-and-give-the-space-back)

---

## 7. Developing native drivers incrementally

The goal is to replace about 40 hardware blocks with native Go drivers **one at a time**, without ever losing a working system. At every step, godeep should boot and be useful, with whatever isn't native yet covered by Parallels, an existing Go driver, or state the firmware already set up.

### 7.1 The principle: one kernel, swappable boards, drivers behind interfaces

godeep is already shaped for this:

```
             ┌──────────────── kernel/ (identical everywhere) ────────────────┐
             │ proc · tty · sh · dev (manager) · irq (bridge) · dma · rtkit   │
             └──────▲─────────────▲──────────────▲──────────────▲─────────────┘
                    │ interfaces: irq.Controller · dma.IOMMU · rtkit.Mailbox ·
                    │ kernel.Console · dev.Clock · dev.LatencyProbe · …
     board/hosted   board/virt (Parallels, HVF)       board/applem1
     host OS shims  GIC · PL011 · PL031 · PL061   AIC2 · DART · ASC ·
                    · virtio · Identity IOMMU      Samsung UART · …
```

- **The kernel never knows which board it's on.** A board supplies a `kernel.Board`: console, interrupt bridge, DMA region, device list, power-off.
- **Drivers bind by `compatible` string** through `dev.Register`, so a board's device list decides which drivers run.
- **Consumers ask for services, not drivers.** The shell asks the device manager for "a `dev.Clock`", not "the PL031". Whether that's Parallels' RTC or the M1's SMC RTC, nothing above the driver changes.

**So "partially native" is a supported state.** `board/applem1` can start with three real drivers and borrow everything else, and the same kernel keeps running on `board/virt` for everything not yet ported.

### 7.2 The development ladder for each driver

Every rung is a real environment; no rung uses a stand-in for the hardware (CLAUDE.md, "No fake hardware"; `docs/Testing.md`). The rungs with fakes (a driver against a fake device or a recording register fake on the host) were deleted on 2026-12-02, with every test that used them.

| Rung | Where | What you test |
|---|---|---|
| **1. Pure logic on the host** | `go test` on macOS | Only code with no device behind it, on plain data: message encodings, parsers, arithmetic (e.g. `kernel/rtkit` trace parsing and matching) |
| **2. The same godeep plumbing on Parallels** | `make parallels`, `make check-parallels` | Where Parallels has the same kind of device (GIC for interrupts, virtio-net for a NIC, virtio-gpu for a display): the kernel side of the driver model (`devmgr` supervision, the interrupt bridge, `kernel/dma`), on real virtual hardware. This tests godeep, not the Apple driver |
| **3. Native boot, safe mode first** | the godeep boot entry (§6) | The real device: `make native SAFE=1`, then `enable NAME`; then on by default. `lsdev`, `selftest`, the log on GODEEPDATA or a USB stick (`NativeMac.md` Phase 0). The only test of an Apple driver |

Until rung 3 has run, an Apple driver's status is **not tested against real hardware**, and the docs say so. For a coprocessor that won't talk, the reference is Asahi Linux (Omarchy) on this Mac: what it sends, read from its trace (`UseOmarchy.md`); it's compared with godeep's on the Mac, never replayed as a stand-in. The m1n1 hypervisor rung (godeep as a guest under m1n1, every MMIO access logged from a second computer) was dropped on 2026-11-26 for a single-Mac workflow.

### 7.5 Definition of done for a native driver

A driver counts as done on the Mac (and its `NativeMac.md` row turns ✅) when:
1. a native boot (rung 3) shows it `ready` in `lsdev` and doing its job (a `selftest` test where one can be written), with the result in the progress log;
2. `kill <drv pid>` is followed by a clean restart, and idle CPU is unchanged;
3. its `NativeMac.md` row, `docs/Testing.md`, [`docs/os/DriverModel.md`](../os/DriverModel.md) and any new service interface are updated.

## 8. Status and plan

Moved to [`NativeMac.md`](NativeMac.md): every native boot so far, the status of each subsystem with its evidence, what "complete" means, and the phases to get there.

---

## References

- Asahi Linux docs: the hardware feature table for `t6000`/J316s; the m1n1 user guide (proxy, chainloading, hypervisor); the installer and its "UEFI environment only" / "Tethered boot" options; partitioning and removing an install; device-tree bindings
- m1n1 source (`aic.c`, `uart.c`, `smp.c`, `rtkit.c`, `dart.c`, `proxyclient/`)
- Linux / Asahi kernel drivers named in the tables above (`drivers/irqchip/irq-apple-aic.c`, `drivers/mailbox/apple-mailbox.c`, `drivers/soc/apple/rtkit*.c`, `drivers/nvme/host/apple.c`, `drivers/iommu/apple-dart.c`, `drivers/pci/controller/pcie-apple.c`, …)
- usbarmory `go-net` (incl. `go-net/imx-usb`, CDC-ECM reference)
- `diskutil apfs resizeContainer`, `diskutil addPartition`, `diskutil apfs deleteContainer` (`diskutil <verb>` with no arguments prints usage)
- godeep: [`DriverModel.md`](../os/DriverModel.md) (the §3 foundation), `board/virt` (the Parallels arm64 board an M1 board would sit next to), [`docs/research/ReUsingGVisor.md`](../research/ReUsingGVisor.md)
