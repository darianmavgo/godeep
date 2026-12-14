# Apple MacBook Pro M1 Pro (`J316sAP` / `t6000`) — Built-in Hardware Inventory

> **Generated from SQLite (`docs/mac/hardware.db`).** Do not edit by hand — run `godev hardware md` (or `godev hardware pull` after a native boot).
>
> **1-to-1 baseline:** Every built-in hardware node from this Mac's `apple,j316s` device tree (`board.dtb` mapped 1-to-1 to Apple Device Tree paths) **before any Bluetooth, USB, or SD card peripherals are plugged in**, plus built-in Apple Silicon security hardware (`SecureROM`, `iBoot/1TR`, `SEPFW`, `MCC TZ carveouts`, `SEP`, `Touch ID / Mesa`, `AES`, `SPI NOR`, `SART`, and `DART` IOMMUs).
>
> **Review anywhere:**
> - **GitHub Docs:** this file (`docs/mac/Hardware.md`)
> - **GoDeep OS:** `hw`, `hw -security`, `hw -all`, `hw -status confirmed`, `hw sync`
> - **GoDeep App (macOS / Linux / Windows / iOS):** SQL tables `mac_hardware`, `mac_hardware_summary`, and `mac_hardware_security` inside `GODEEPDATA:godeep/godeep.db` (auto-updated on every native GoDeep boot)

## Summary

**236 built-in hardware nodes** (55 security/isolation blocks): **103 confirmed natively**, 1 failed, 77 no driver, 10 won't build (closed security), 44 disabled on board, 1 untested.

| Category | Total | ✅ Confirmed | ❌ Failed | ⬜ No driver | 🔒 Won't build | ⏸ Disabled | ◐ Untested |
|---|---:|---:|---:|---:|---:|---:|---:|
| [Security, Crypto & Hardware Isolation (IOMMUs / SEP / Touch ID)](#security-crypto--hardware-isolation-iommus--sep--touch-id) | 55 | 24 | 0 | 17 | 9 | 5 | 0 |
| [CPU, Timers & DVFS](#cpu-timers--dvfs) | 16 | 14 | 0 | 2 | 0 | 0 | 0 |
| [Memory Controller](#memory-controller) | 1 | 1 | 0 | 0 | 0 | 0 | 0 |
| [Storage & Card Reader](#storage--card-reader) | 4 | 2 | 0 | 0 | 0 | 1 | 1 |
| [Display & Video Output](#display--video-output) | 22 | 5 | 0 | 8 | 0 | 9 | 0 |
| [GPU & Neural Engine](#gpu--neural-engine) | 4 | 3 | 0 | 0 | 0 | 1 | 0 |
| [Hardware Media Codecs](#hardware-media-codecs) | 7 | 5 | 0 | 1 | 0 | 1 | 0 |
| [Wi-Fi & Bluetooth (Built-in)](#wi-fi--bluetooth-built-in) | 4 | 2 | 0 | 0 | 0 | 2 | 0 |
| [USB-C, USB4 & Thunderbolt 4](#usb-c-usb4--thunderbolt-4) | 29 | 15 | 0 | 10 | 0 | 4 | 0 |
| [Internal Keyboard, Trackpad & Backlight](#internal-keyboard-trackpad--backlight) | 4 | 4 | 0 | 0 | 0 | 0 | 0 |
| [Audio (Speakers, Headphone Jack, Microphones, DMA)](#audio-speakers-headphone-jack-microphones-dma) | 16 | 5 | 0 | 10 | 0 | 1 | 0 |
| [Camera (ISP)](#camera-isp) | 1 | 0 | 1 | 0 | 0 | 0 | 0 |
| [Power Management, SMC, AOP & Sensors](#power-management-smc-aop--sensors) | 51 | 12 | 0 | 22 | 0 | 17 | 0 |
| [Platform Buses, Interrupts & System Controllers](#platform-buses-interrupts--system-controllers) | 22 | 11 | 0 | 7 | 1 | 3 | 0 |
| **Total** | **236** | **103** | **1** | **77** | **10** | **44** | **1** |

## Security, Crypto & Hardware Isolation (IOMMUs / SEP / Touch ID)

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | MCC TrustZone Memory Carveouts (TZ0/TZ1/TZ2) | `/arm-io/mcc/tz-carveouts` | — | `apple,mcc-tz-carveout` | — | `pkg/goboot/mcc` | 2026-12-13 16:32 | 3 TZ carveouts unmapped & reserved in FDT — Hardware-locked DRAM ranges protected by MCC for SEP/firmware; GoBoot reads MCC registers and unmaps them so speculative loads never fault. |
| ✅ confirmed | SEP Firmware Carveout (SEPFW) | `/chosen/memory-map/SEPFW` | — | `apple,sepfw-carveout` | — | `pkg/goboot/chainload` | 2026-12-13 19:23 | preserved by GoBoot stage 1 -> stage 2 chainload — Signed SEP OS image in RAM; GoBoot relocates and preserves it across stage 1 -> stage 2 chainload without modifying it. |
| 🔒 wont_build | iBoot1 / iBoot2 & 1TR LocalPolicy (Apple Secure Boot) | `/chosen/asmb` | — | `apple,iboot-policy` | — | (none — Apple firmware / 1TR kmutil) | — | Enforces Permissive Security policy for the godeep APFS stub; only paired 1TR recoveryOS + owner password can modify stage 1. |
| 🔒 wont_build | SecureROM (BootROM / Stage 0 Root of Trust) | `/securerom` | — | `apple,securerom` | — | (none — immutable silicon ROM) | — | Burned into M1 Pro die; verifies iBoot1 signature before any OS code runs. Closed Apple hardware. |
| ⬜ no_driver | DART IOMMU — USB4/TB4 ACIO 0 (Left Back) | `/arm-io/dart-acio0` | `/soc/cio@701ac0000/iommu@a80000` | `apple,t6000-dart` | `0x701a80000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — USB4/TB4 ACIO 1 (Left Front) | `/arm-io/dart-acio1` | `/soc/cio@b01ac0000/iommu@a80000` | `apple,t6000-dart` | `0xb01a80000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — USB4/TB4 ACIO 2 (Right) | `/arm-io/dart-acio2` | `/soc/cio@f01ac0000/iommu@a80000` | `apple,t6000-dart` | `0xf01a80000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | Hardware AES Crypto Engine | `/arm-io/aes` | `/soc/crypto@39b060000` | `apple,t6000-aes` | `0x39b060000` | — | — | Dedicated AES-DMA crypto accelerator (keyslots/UID key restricted to SEP/SIO). |
| ⏸ disabled | DART IOMMU — USB-C 3 (HDMI port, unused) | `/arm-io/dart-usb3` | `/soc/iommu@1302f00000` | `apple,t6000-dart` | `0x1302f00000` | — | — | — |
| ⏸ disabled | DART IOMMU — USB-C 3 secondary (unused) | `/arm-io/dart-usb3-1` | `/soc/iommu@1302f80000` | `apple,t6000-dart` | `0x1302f80000` | — | — | — |
| ✅ confirmed | DART IOMMU — ANE 0 | `/arm-io/dart-ane0` | `/soc/iommu@285800000` | `apple,t6000-dart` | `0x285800000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for ane0 |
| ✅ confirmed | DART IOMMU — ANE 1 | `/arm-io/dart-ane1` | `/soc/iommu@285810000` | `apple,t6000-dart` | `0x285810000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for ane0 |
| ✅ confirmed | DART IOMMU — ANE 2 | `/arm-io/dart-ane2` | `/soc/iommu@285820000` | `apple,t6000-dart` | `0x285820000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for ane0 |
| ✅ confirmed | DART IOMMU — AVD Video Decoder (t8110) | `/arm-io/dart-avd` | `/soc/iommu@287010000` | `apple,t8110-dart` | `0x287010000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for avd |
| ⬜ no_driver | DART IOMMU — DispExt0 | `/arm-io/dart-dispext0` | `/soc/iommu@289304000` | `apple,t6000-dart` | `0x289304000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — DCPExt0 | `/arm-io/dart-dcpext0` | `/soc/iommu@28930c000` | `apple,t6000-dart` | `0x28930c000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — DispExt1 | `/arm-io/dart-dispext1` | `/soc/iommu@28c304000` | `apple,t6000-dart` | `0x28c304000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — DCPExt1 | `/arm-io/dart-dcpext1` | `/soc/iommu@28c30c000` | `apple,t6000-dart` | `0x28c30c000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — PMP | `/arm-io/dart-pmp` | `/soc/iommu@28e300000` | `apple,t6000-dart` | `0x28e300000` | — | — | — |
| ⬜ no_driver | DART IOMMU — AOP | `/arm-io/dart-aop` | `/soc/iommu@293808000` | `apple,t6000-dart` | `0x293808000` | — | — | — |
| ⬜ no_driver | DART IOMMU — ProRes (t8110) | `/arm-io/dart-prores` | `/soc/iommu@311008000` | `apple,t8110-dart` | `0x311008000` | — | — | — |
| ⬜ no_driver | DART IOMMU — ISP Camera (primary) | `/arm-io/dart-isp` | `/soc/iommu@3860e8000` | `apple,t6000-dart` | `0x3860e8000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — ISP Camera 1 | `/arm-io/dart-isp1` | `/soc/iommu@3860f4000` | `apple,t6000-dart` | `0x3860f4000` | `drivers/apple/dart` | — | — |
| ⬜ no_driver | DART IOMMU — ISP Camera 2 | `/arm-io/dart-isp2` | `/soc/iommu@3860fc000` | `apple,t6000-dart` | `0x3860fc000` | `drivers/apple/dart` | — | — |
| ✅ confirmed | DART IOMMU — Disp0 (built-in display pipe) | `/arm-io/dart-disp0` | `/soc/iommu@38b304000` | `apple,t6000-dart` | `0x38b304000` | `drivers/apple/dart` | 2026-12-08 22:14 | active: streams 0,4 on godeep tables (4 regions kept) — Locked by GoBoot before kernel handoff; managed by drivers/apple/dcp + dart. |
| ✅ confirmed | DART IOMMU — DCP Coprocessor | `/arm-io/dart-dcp` | `/soc/iommu@38b30c000` | `apple,t6000-dart` | `0x38b30c000` | `drivers/apple/dart` | 2026-12-07 20:24 | active for dcp0 coprocessor |
| 🔒 wont_build | DART IOMMU — SEP Secure Enclave | `/arm-io/dart-sep` | `/soc/iommu@3952c0000` | `apple,t6000-dart` | `0x3952c0000` | (none — closed Apple SEP) | — | IOMMU isolating Secure Enclave DMA. |
| ✅ confirmed | DART IOMMU — SIO (Smart I/O) | `/arm-io/dart-sio` | `/soc/iommu@39b004000` | `apple,t6000-dart` | `0x39b004000` | `drivers/apple/dart` | 2026-12-07 20:24 | active for sio |
| ✅ confirmed | DART IOMMU — SIO / ADMAC | `/arm-io/dart-sio1` | `/soc/iommu@39b008000` | `apple,t6000-dart` | `0x39b008000` | `drivers/apple/dart` | 2026-12-07 20:24 | active for sio/admac |
| ✅ confirmed | DART IOMMU — JPEG 0 | `/arm-io/dart-jpeg0` | `/soc/iommu@409004000` | `apple,t6000-dart` | `0x409004000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for jpeg0 |
| ✅ confirmed | DART IOMMU — JPEG 1 | `/arm-io/dart-jpeg1` | `/soc/iommu@40900c000` | `apple,t6000-dart` | `0x40900c000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for jpeg1 |
| ✅ confirmed | DART IOMMU — Video Scaler (t8110) | `/arm-io/dart-scaler` | `/soc/iommu@40b200000` | `apple,t8110-dart` | `0x40b200000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for scaler |
| ✅ confirmed | DART IOMMU — AVE Video Encoder 0 | `/arm-io/dart-ave0` | `/soc/iommu@40d030000` | `apple,t6000-dart` | `0x40d030000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for ave |
| ✅ confirmed | DART IOMMU — AVE Video Encoder 1 | `/arm-io/dart-ave1` | `/soc/iommu@40d040000` | `apple,t6000-dart` | `0x40d040000` | `drivers/apple/dart` | 2026-12-13 21:50 | active for ave |
| ✅ confirmed | DART IOMMU — PCIe Port 0 (Wi-Fi/BT) | `/arm-io/dart-apcie0` | `/soc/iommu@581008000` | `apple,t6000-dart` | `0x581008000` | `drivers/apple/dart` | 2026-12-05 12:37 | active for PCIe port 0 (Wi-Fi/BT) |
| ✅ confirmed | DART IOMMU — PCIe Port 1 (SD Reader) | `/arm-io/dart-apcie1` | `/soc/iommu@582008000` | `apple,t6000-dart` | `0x582008000` | `drivers/apple/dart` | 2026-12-05 12:37 | active for PCIe port 1 (SD reader) |
| ⏸ disabled | DART IOMMU — PCIe Port 2 (unused) | `/arm-io/dart-apcie2` | `/soc/iommu@583008000` | `apple,t6000-dart` | `0x583008000` | — | — | — |
| ⏸ disabled | DART IOMMU — PCIe Port 3 (unused) | `/arm-io/dart-apcie3` | `/soc/iommu@584008000` | `apple,t6000-dart` | `0x584008000` | — | — | — |
| ✅ confirmed | DART IOMMU — USB-C 0 (Left Back, DWC3) | `/arm-io/dart-usb0` | `/soc/iommu@702f00000` | `apple,t6000-dart` | `0x702f00000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd0 |
| ✅ confirmed | DART IOMMU — USB-C 0 (secondary) | `/arm-io/dart-usb0-1` | `/soc/iommu@702f80000` | `apple,t6000-dart` | `0x702f80000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd0 |
| ✅ confirmed | DART IOMMU — USB-C 1 (Left Front, DWC3) | `/arm-io/dart-usb1` | `/soc/iommu@b02f00000` | `apple,t6000-dart` | `0xb02f00000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd1 |
| ✅ confirmed | DART IOMMU — USB-C 1 (secondary) | `/arm-io/dart-usb1-1` | `/soc/iommu@b02f80000` | `apple,t6000-dart` | `0xb02f80000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd1 |
| ✅ confirmed | DART IOMMU — USB-C 2 (Right, DWC3) | `/arm-io/dart-usb2` | `/soc/iommu@f02f00000` | `apple,t6000-dart` | `0xf02f00000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd2 |
| ✅ confirmed | DART IOMMU — USB-C 2 (secondary) | `/arm-io/dart-usb2-1` | `/soc/iommu@f02f80000` | `apple,t6000-dart` | `0xf02f80000` | `drivers/apple/dart` | 2026-11-26 | active for usb-drd2 |
| 🔒 wont_build | SEP ASC Mailbox | `/arm-io/sep/iop-sep-nub` | `/soc/mbox@396408000` | `apple,t6000-asc-mailbox` | `0x396408000` | (none — closed Apple SEP) | — | AKF/RTKit mailbox to the Secure Enclave Processor. |
| ✅ confirmed | SART Coastguard (ANS2 SSD DMA Filter) | `/arm-io/sart-ans` | `/soc/sart@393c50000` | `apple,t6000-sart` | `0x393c50000` | `drivers/apple/sart` | 2026-12-05 12:37 | active for nvme0 (ANS2) — Hardware DMA address-range filter guarding NVMe/ANS2 memory access. |
| 🔒 wont_build | Secure Enclave Processor (SEP) | `/arm-io/sep` | `/soc/sep@396400000` | `apple,sep` | `0x396400000` | (none — closed Apple SEP) | — | Dedicated security coprocessor (Keychain, FileVault, Touch ID, hardware keys). Signed/proprietary protocol; won't build. |
| 🔒 wont_build | SPI NOR Boot & NVRAM Flash | `/arm-io/spi0/nor-flash` | `/soc/spi@39b104000/flash@0` | `jedec,spi-nor` | `0x0` | (none — read-protected boot/NVRAM) | — | Holds iBoot1 (LLB), Apple NVRAM, and factory calibration; never written by GoDeep. |
| 🔒 wont_build | SPI Bus 1 (Touch ID Mesa) | `/arm-io/spi1` | `/soc/spi@39b108000` | `apple,t6000-spi` | `0x39b108000` | (none — Touch ID bus) | — | — |
| 🔒 wont_build | Touch ID Fingerprint Sensor (Mesa) | `/arm-io/spi1/mesa` | `/soc/spi@39b108000/fingerprint@0` | `apple,mesa-fingerprint` | `0x0` | (none — tied to SEP) | — | Biometric sensor cryptographically paired to the Secure Enclave; won't build. |
| 🔒 wont_build | Stockholm NFC / Apple Pay Secure Element Controller | `/arm-io/aop-spmi1/stockholm` | `/soc/spmi@29382d300/nfc@c` | `apple,t6000-stockholm-spmi` | `0xc00000000` | (none — closed Apple NFC/SE) | — | Secure Element / NFC controller on AOP SPMI bus. |
| ⬜ no_driver | DART IOMMU — USB4 PCIe Tunnel 0 (t8110) | `/arm-io/dart-apciec0` | `/soc/usb4-pcie-tunnel-0/iommu@721008000` | `apple,t8110-dart` | `0x721008000` | — | — | — |
| ⬜ no_driver | DART IOMMU — USB4 PCIe Tunnel 1 (t8110) | `/arm-io/dart-apciec1` | `/soc/usb4-pcie-tunnel-1/iommu@b21008000` | `apple,t8110-dart` | `0xb21008000` | — | — | — |
| ⬜ no_driver | DART IOMMU — USB4 PCIe Tunnel 2 (t8110) | `/arm-io/dart-apciec2` | `/soc/usb4-pcie-tunnel-2/iommu@f21008000` | `apple,t8110-dart` | `0xf21008000` | — | — | — |
| ⏸ disabled | DART IOMMU — USB4 PCIe Tunnel 3 (unused) | `/arm-io/dart-apciec3` | `/soc/usb4-pcie-tunnel-3/iommu@1321008000` | `apple,t8110-dart` | `0x1321008000` | — | — | — |

## CPU, Timers & DVFS

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | CPU 0 — Icestorm E-core (cluster 0) | `/cpus/cpu0` | `/cpus/cpu@0` | `apple,icestorm` | `0x0` | `board/applem1/smp` | 2026-11-25 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 1 — Icestorm E-core (cluster 0) | `/cpus/cpu1` | `/cpus/cpu@1` | `apple,icestorm` | `0x1` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 2 — Firestorm P-core (cluster 1) | `/cpus/cpu2` | `/cpus/cpu@10100` | `apple,firestorm` | `0x10100` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 3 — Firestorm P-core (cluster 1) | `/cpus/cpu3` | `/cpus/cpu@10101` | `apple,firestorm` | `0x10101` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 4 — Firestorm P-core (cluster 1) | `/cpus/cpu4` | `/cpus/cpu@10102` | `apple,firestorm` | `0x10102` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 5 — Firestorm P-core (cluster 1) | `/cpus/cpu5` | `/cpus/cpu@10103` | `apple,firestorm` | `0x10103` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 6 — Firestorm P-core (cluster 2) | `/cpus/cpu6` | `/cpus/cpu@10200` | `apple,firestorm` | `0x10200` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 7 — Firestorm P-core (cluster 2) | `/cpus/cpu7` | `/cpus/cpu@10201` | `apple,firestorm` | `0x10201` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 8 — Firestorm P-core (cluster 2) | `/cpus/cpu8` | `/cpus/cpu@10202` | `apple,firestorm` | `0x10202` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ✅ confirmed | CPU 9 — Firestorm P-core (cluster 2) | `/cpus/cpu9` | `/cpus/cpu@10203` | `apple,firestorm` | `0x10203` | `board/applem1/smp` | 2026-12-04 21:44 | online (10 of 10 cores, smp: stable) |
| ⬜ no_driver | Icestorm E-core PMU | `/cpus/pmu-e` | `/pmu-e` | `apple,icestorm-pmu` | — | — | — | — |
| ⬜ no_driver | Firestorm P-core PMU | `/cpus/pmu-p` | `/pmu-p` | `apple,firestorm-pmu` | — | — | — | — |
| ✅ confirmed | CPU Cluster 0 DVFS (Icestorm E-cores) | `/arm-io/cpu-cpufreq0` | `/soc/cpufreq@210e20000` | `apple,t6000-cluster-cpufreq` | `0x210e20000` | `pkg/goboot/cpufreq` | 2026-12-13 16:32 | cluster p-states set by GoBoot |
| ✅ confirmed | CPU Cluster 1 DVFS (Firestorm P-cores 0-3) | `/arm-io/cpu-cpufreq1` | `/soc/cpufreq@211e20000` | `apple,t6000-cluster-cpufreq` | `0x211e20000` | `pkg/goboot/cpufreq` | 2026-12-13 16:32 | cluster p-states set by GoBoot |
| ✅ confirmed | CPU Cluster 2 DVFS (Firestorm P-cores 4-7) | `/arm-io/cpu-cpufreq2` | `/soc/cpufreq@212e20000` | `apple,t6000-cluster-cpufreq` | `0x212e20000` | `pkg/goboot/cpufreq` | 2026-12-13 16:32 | cluster p-states set by GoBoot |
| ✅ confirmed | ARMv8 Generic Timer (24 MHz) | `/arm-io/timer` | `/timer` | `arm,armv8-timer` | — | `arch/arm64` | 2026-11-25 | 24 MHz ARM generic timer + WFE event stream |

## Memory Controller

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Memory Cache Controller (MCC / 16 GB LPDDR5 + SLC) | `/arm-io/mcc` | `/soc/memory-controller@200000000` | `apple,t6000-mcc` | `0x200000000` | `pkg/goboot/mcc` | 2026-12-13 16:32 | 4 MCC instances + SLC enabled by GoBoot |

## Storage & Card Reader

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ⏸ disabled | SD Card Power Control | `/arm-io/i2c@39b050000/sd-card-control@20` | `/soc/i2c@39b050000/sd-card-control@20` | `apple,t6000-sd-card-control` | `0x20` | — | — | — |
| ✅ confirmed | ASC Mailbox — ANS2 Internal SSD | `/arm-io/ans/iop-ans-nub` | `/soc/mbox@38f408000` | `apple,t6000-asc-mailbox` | `0x38f408000` | `drivers/apple/asc` | 2026-12-05 12:37 | RTKit active for nvme0 |
| ✅ confirmed | Apple ANS2 Internal NVMe SSD (AP0512R 500 GB) | `/arm-io/ans` | `/soc/nvme@393cc0000` | `apple,t6000-nvme-ans2` | `0x393cc0000` | `drivers/apple/ans` | 2026-12-05 12:37 | ready: APPLE SSD AP0512R; GODEEPDATA + BOOTGODEEP1 mounted; TestSQLite pass |
| ◐ untested | Genesys Logic GL9755 SDXC Card Reader | `/arm-io/apcie/pci-bridge1/sd-card` | `/soc/pcie@590000000/pci@1,0/mmc@0,0` | `pci17a0,9755` | `0x0` | `drivers/sdhci` | — | probed: empty slot (CMD55 failed; no SD card inserted) — Built-in GL9755 SDHCI enumerated on PCIe port 1; needs an SD card to test I/O. |

## Display & Video Output

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Boot Firmware Framebuffer (simplefb / xnufb) | `/chosen/framebuffer` | `/chosen/framebuffer@0` | `apple,simple-framebuffer` | `0x0` | `drivers/simplefb` | 2026-11-25 19:15 | ready: 3456x2160 x2r10g10b10 xnufb/fbcon |
| ⏸ disabled | External Display Coprocessor 0 (DCPExt0) | `/arm-io/dcpext0` | `/soc/dcp@289c00000` | `apple,t6000-dcpext` | `0x289c00000` | — | — | — |
| ⬜ no_driver | External Display Coprocessor 1 (DCPExt1) | `/arm-io/dcpext1` | `/soc/dcp@28cc00000` | `apple,t6000-dcpext` | `0x28cc00000` | — | — | — |
| ✅ confirmed | Display Coprocessor (DCP — Built-in XDR Panel) | `/arm-io/dcp` | `/soc/dcp@38bc00000` | `apple,t6000-dcp` | `0x38bc00000` | `drivers/apple/dcp` | 2026-12-08 22:14 | ready: IOMFB 1.309s, 6 modes, desktop on dcp0 3456x2234 |
| ✅ confirmed | Liquid Retina XDR Mini-LED Panel (3456x2234 120Hz) | `/arm-io/disp0/panel` | `/soc/dcp@38bc00000/panel` | `apple,panel-j316` | — | `drivers/apple/dcp` | 2026-12-08 22:14 | active via dcp0 IOMFB (3456x2234@120Hz) |
| ✅ confirmed | Display Subsystem (DRM Composite) | `/arm-io/disp0` | `/soc/display-subsystem` | `apple,display-subsystem` | — | `drivers/apple/dcp` | 2026-12-08 22:14 | active via dcp0 |
| ⏸ disabled | DisplayPort Input Tunnel (0x701e50000) | `/arm-io/displayport@701e50000` | `/soc/displayport@701e50000` | `apple,t6000-dpin` | `0x701e50000` | — | — | — |
| ⏸ disabled | DisplayPort Input Tunnel (0x701e58000) | `/arm-io/displayport@701e58000` | `/soc/displayport@701e58000` | `apple,t6000-dpin` | `0x701e58000` | — | — | — |
| ⏸ disabled | DisplayPort Input Tunnel (0xb01e50000) | `/arm-io/displayport@b01e50000` | `/soc/displayport@b01e50000` | `apple,t6000-dpin` | `0xb01e50000` | — | — | — |
| ⏸ disabled | DisplayPort Input Tunnel (0xb01e58000) | `/arm-io/displayport@b01e58000` | `/soc/displayport@b01e58000` | `apple,t6000-dpin` | `0xb01e58000` | — | — | — |
| ⏸ disabled | DisplayPort Input Tunnel (0xf01e50000) | `/arm-io/displayport@f01e50000` | `/soc/displayport@f01e50000` | `apple,t6000-dpin` | `0xf01e50000` | — | — | — |
| ⏸ disabled | DisplayPort Input Tunnel (0xf01e58000) | `/arm-io/displayport@f01e58000` | `/soc/displayport@f01e58000` | `apple,t6000-dpin` | `0xf01e58000` | — | — | — |
| ⬜ no_driver | ASC Mailbox — DCPExt0 | `/arm-io/dcpext0/iop-dcpext0-nub` | `/soc/mbox@289c08000` | `apple,t6000-asc-mailbox` | `0x289c08000` | `drivers/apple/asc` | — | — |
| ⬜ no_driver | ASC Mailbox — DCPExt1 | `/arm-io/dcpext1/iop-dcpext1-nub` | `/soc/mbox@28cc08000` | `apple,t6000-asc-mailbox` | `0x28cc08000` | `drivers/apple/asc` | — | — |
| ✅ confirmed | ASC Mailbox — DCP (Built-in Display) | `/arm-io/dcp/iop-dcp-nub` | `/soc/mbox@38bc08000` | `apple,t6000-asc-mailbox` | `0x38bc08000` | `drivers/apple/asc` | 2026-12-07 20:24 | RTKit active for dcp0 |
| ⬜ no_driver | Display Crossbar Mux 3 (HDMI Port) | `/arm-io/atc-phy3/crossbar` | `/soc/mux@130304c000` | `apple,t6000-display-crossbar` | `0x130304c000` | — | — | — |
| ⬜ no_driver | Display Crossbar Mux 0 (Left Back) | `/arm-io/atc-phy0/crossbar` | `/soc/mux@70304c000` | `apple,t6000-display-crossbar` | `0x70304c000` | — | — | — |
| ⬜ no_driver | Display Crossbar Mux 1 (Left Front) | `/arm-io/atc-phy1/crossbar` | `/soc/mux@b0304c000` | `apple,t6000-display-crossbar` | `0xb0304c000` | — | — | — |
| ⬜ no_driver | Display Crossbar Mux 2 (Right) | `/arm-io/atc-phy2/crossbar` | `/soc/mux@f0304c000` | `apple,t6000-display-crossbar` | `0xf0304c000` | — | — | — |
| ⬜ no_driver | ATC Display PHY 3 (HDMI Port) | `/arm-io/atc-phy3` | `/soc/phy@1303000000` | `apple,t6000-atcphy` | `0x1303000000` | — | — | — |
| ⏸ disabled | SPI Bus 4 (DP855 TCON) | `/arm-io/spi4` | `/soc/spi@39b110000` | `apple,t6000-spi` | `0x39b110000` | — | — | — |
| ⏸ disabled | Parade DP855 Panel TCON / DP-HDMI Bridge | `/arm-io/spi4/tcon` | `/soc/spi@39b110000/panel-timing-controller@0` | `parade,dp855` | `0x0` | `drivers/apple/dp855` | — | — |

## GPU & Neural Engine

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Apple Neural Engine (16-core ANE) | `/arm-io/ane` | `/soc/ane@285c04000` | `apple,t6000-ane` | `0x285c04000` | `drivers/apple/ane` | 2026-12-13 21:50 | ready: Apple Neural Engine (16-core TQ) |
| ⏸ disabled | ANE DMA Engine | `/arm-io/dma-controller@285804000` | `/soc/dma-controller@285804000` | `apple,t6000-ane-dma` | `0x285804000` | — | — | — |
| ✅ confirmed | Apple AGX G13S GPU (16-core) | `/arm-io/sgx` | `/soc/gpu@406400000` | `apple,agx-t6000` | `0x406400000` | `drivers/apple/agx` | 2026-12-07 20:24 | ready: firmware initialized, power loop running 1s after MSG_INIT |
| ✅ confirmed | ASC Mailbox — AGX GPU | `/arm-io/sgx/iop-gfx-nub` | `/soc/mbox@406408000` | `apple,t6000-asc-mailbox` | `0x406408000` | `drivers/apple/asc` | 2026-12-07 20:24 | RTKit active for gpu0 |

## Hardware Media Codecs

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Apple Video Decoder (AVD) | `/arm-io/avd` | `/soc/avd@287080000` | `apple,t6000-avd` | `0x287080000` | `drivers/apple/media` | 2026-12-13 21:50 | ready (lsdev avd@287080000) |
| ⏸ disabled | AVE Video Encoder DMA Engine | `/arm-io/dma-controller@40d020000` | `/soc/dma-controller@40d020000` | `apple,t6000-ave-dma` | `0x40d020000` | — | — | — |
| ✅ confirmed | Hardware JPEG Codec 0 | `/arm-io/jpeg0` | `/soc/jpeg@409000000` | `apple,t6000-jpeg` | `0x409000000` | `drivers/apple/media` | 2026-12-13 21:50 | ready (lsdev jpeg@409000000) |
| ✅ confirmed | Hardware JPEG Codec 1 | `/arm-io/jpeg1` | `/soc/jpeg@409008000` | `apple,t6000-jpeg` | `0x409008000` | `drivers/apple/media` | 2026-12-13 21:50 | ready (lsdev jpeg@409008000) |
| ✅ confirmed | Hardware Video Scaler | `/arm-io/scaler` | `/soc/scaler@40b000000` | `apple,t6000-scaler` | `0x40b000000` | `drivers/apple/media` | 2026-12-13 21:50 | ready (lsdev scaler@40b000000) |
| ⬜ no_driver | Apple ProRes Video Engine | `/arm-io/prores` | `/soc/video-codec@311000000` | `apple,t6000-prores` | `0x311000000` | — | — | — |
| ✅ confirmed | Apple Video Encoder (AVE) | `/arm-io/ave` | `/soc/video-codec@40d100000` | `apple,t6000-ave` | `0x40d100000` | `drivers/apple/media` | 2026-12-13 21:50 | ready (lsdev video-codec@40d100000) |

## Wi-Fi & Bluetooth (Built-in)

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Broadcom BCM4387 Bluetooth 5.0 | `/arm-io/apcie/pci-bridge0/bluetooth` | `/soc/pcie@590000000/pci@0,0/bluetooth@0,1` | `pci14e4,5f71` | `0x0` | `drivers/broadcom/btbcm` | 2026-12-05 12:37 | ready: bt0 BCM4387 firmware booted (BAR2 0x5c1000000) |
| ✅ confirmed | Broadcom BCM4387 Wi-Fi 6 (802.11ax) | `/arm-io/apcie/pci-bridge0/wlan` | `/soc/pcie@590000000/pci@0,0/wifi@0,0` | `pci14e4,4433` | `0x0` | `drivers/broadcom/brcmfmac` | 2026-12-05 12:37 | ready: wlan0 joined WPA2 + DHCP (192.168.4.44/22) |
| ⏸ disabled | spmi-device@e (apple,t6000-wifibt-pmu) | `/arm-io/spmi@293829300/spmi-device@e` | `/soc/spmi@293829300/spmi-device@e` | `apple,t6000-wifibt-pmu` | `0xe00000000` | — | — | — |
| ⏸ disabled | spmi-device@f (apple,t6000-uwb-pmu) | `/arm-io/spmi@293829300/spmi-device@f` | `/soc/spmi@293829300/spmi-device@f` | `apple,t6000-uwb-pmu` | `0xf00000000` | — | — | — |

## USB-C, USB4 & Thunderbolt 4

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | USB4 / Thunderbolt 4 Router 0 (Left Back) | `/arm-io/acio0` | `/soc/cio@701ac0000` | `apple,t6000-usb4-acio` | `0x701ac0000` | `drivers/apple/acio` | 2026-12-13 21:50 | ready: acio0 (bound; awaits USB4 cable) |
| ⬜ no_driver | USB4 NHI 0 (Left Back) | `/arm-io/acio0/nhi` | `/soc/cio@701ac0000/nhi@f00000` | `apple,t6000-usb4-nhi` | `0x701f00000` | `drivers/apple/acio` | — | — |
| ✅ confirmed | USB4 / Thunderbolt 4 Router 1 (Left Front) | `/arm-io/acio1` | `/soc/cio@b01ac0000` | `apple,t6000-usb4-acio` | `0xb01ac0000` | `drivers/apple/acio` | 2026-12-13 21:50 | ready: acio1 (bound; awaits USB4 cable) |
| ⬜ no_driver | USB4 NHI 1 (Left Front) | `/arm-io/acio1/nhi` | `/soc/cio@b01ac0000/nhi@f00000` | `apple,t6000-usb4-nhi` | `0xb01f00000` | `drivers/apple/acio` | — | — |
| ✅ confirmed | USB4 / Thunderbolt 4 Router 2 (Right) | `/arm-io/acio2` | `/soc/cio@f01ac0000` | `apple,t6000-usb4-acio` | `0xf01ac0000` | `drivers/apple/acio` | 2026-12-13 21:50 | ready: acio2 (bound; awaits USB4 cable) |
| ⬜ no_driver | USB4 NHI 2 (Right) | `/arm-io/acio2/nhi` | `/soc/cio@f01ac0000/nhi@f00000` | `apple,t6000-usb4-nhi` | `0xf01f00000` | `drivers/apple/acio` | — | — |
| ⏸ disabled | USB4 PCIe Tunnel PIODMA (0x722000000) | `/arm-io/dma-controller@722000000` | `/soc/dma-controller@722000000` | `apple,t6000-pciec-piodma` | `0x722000000` | — | — | — |
| ⏸ disabled | USB4 PCIe Tunnel PIODMA (0xb22000000) | `/arm-io/dma-controller@b22000000` | `/soc/dma-controller@b22000000` | `apple,t6000-pciec-piodma` | `0xb22000000` | — | — | — |
| ⏸ disabled | USB4 PCIe Tunnel PIODMA (0xf22000000) | `/arm-io/dma-controller@f22000000` | `/soc/dma-controller@f22000000` | `apple,t6000-pciec-piodma` | `0xf22000000` | — | — | — |
| ✅ confirmed | TI CD3217 USB-C PD Controller 0 (Left Back) | `/arm-io/i2c0/hpm0` | `/soc/i2c@39b040000/usb-pd@38` | `apple,cd321x` | `0x38` | `drivers/apple/cd321x` | 2026-11-26 | ready: CD321x @0x38 (APP): unplugged |
| ✅ confirmed | USB-C Physical Receptacle (usb-pd@38) | `/arm-io/i2c@39b040000/usb-pd@38/connector` | `/soc/i2c@39b040000/usb-pd@38/connector` | `usb-c-connector` | — | `drivers/apple/cd321x` | 2026-11-26 | monitored by usb-pd@38 |
| ✅ confirmed | TI CD3217 USB-C PD Controller 2 (Right) | `/arm-io/i2c0/hpm2` | `/soc/i2c@39b040000/usb-pd@3b` | `apple,cd321x` | `0x3b` | `drivers/apple/cd321x` | 2026-11-26 | ready: CD321x @0x3b (APP): unplugged |
| ✅ confirmed | USB-C Physical Receptacle (usb-pd@3b) | `/arm-io/i2c@39b040000/usb-pd@3b/connector` | `/soc/i2c@39b040000/usb-pd@3b/connector` | `usb-c-connector` | — | `drivers/apple/cd321x` | 2026-11-26 | monitored by usb-pd@3b |
| ✅ confirmed | TI CD3217 USB-C PD Controller 1 (Left Front) | `/arm-io/i2c0/hpm1` | `/soc/i2c@39b040000/usb-pd@3f` | `apple,cd321x` | `0x3f` | `drivers/apple/cd321x` | 2026-11-26 | ready: CD321x @0x3f (APP): unplugged |
| ✅ confirmed | USB-C Physical Receptacle (usb-pd@3f) | `/arm-io/i2c@39b040000/usb-pd@3f/connector` | `/soc/i2c@39b040000/usb-pd@3f/connector` | `usb-c-connector` | — | `drivers/apple/cd321x` | 2026-11-26 | monitored by usb-pd@3f |
| ⬜ no_driver | M3 Mailbox — USB4/TB4 ACIO 0 (Left Back) | `/arm-io/acio0/iop-acio0-nub` | `/soc/mailbox@701100000` | `apple,t6000-m3-mailbox` | `0x701100000` | `drivers/apple/acio` | — | — |
| ⬜ no_driver | M3 Mailbox — USB4/TB4 ACIO 1 (Left Front) | `/arm-io/acio1/iop-acio1-nub` | `/soc/mailbox@b01100000` | `apple,t6000-m3-mailbox` | `0xb01100000` | `drivers/apple/acio` | — | — |
| ⬜ no_driver | M3 Mailbox — USB4/TB4 ACIO 2 (Right) | `/arm-io/acio2/iop-acio2-nub` | `/soc/mailbox@f01100000` | `apple,t6000-m3-mailbox` | `0xf01100000` | `drivers/apple/acio` | — | — |
| ✅ confirmed | ATC Type-C PHY 0 (Left Back) | `/arm-io/atc-phy0` | `/soc/phy@703000000` | `apple,t6000-atcphy` | `0x703000000` | `drivers/apple/dwc3` | 2026-11-26 | active for usb-drd0 |
| ✅ confirmed | ATC Type-C PHY 1 (Left Front) | `/arm-io/atc-phy1` | `/soc/phy@b03000000` | `apple,t6000-atcphy` | `0xb03000000` | `drivers/apple/dwc3` | 2026-11-26 | active for usb-drd1 |
| ✅ confirmed | ATC Type-C PHY 2 (Right) | `/arm-io/atc-phy2` | `/soc/phy@f03000000` | `apple,t6000-atcphy` | `0xf03000000` | `drivers/apple/dwc3` | 2026-11-26 | active for usb-drd2 |
| ⬜ no_driver | USB4/ACIO Reset Controller | `/arm-io/pmgr/cio-reset` | `/soc/power-management@28e080000/reset-controller@1a034` | `apple,t6000-cio-reset` | `0x1a034` | `drivers/apple/acio` | — | — |
| ⬜ no_driver | USB4 PCIe Tunnel Controller (usb4-pcie-tunnel-0) | `/arm-io/usb4-pcie-tunnel-0/pcie@730000000` | `/soc/usb4-pcie-tunnel-0/pcie@730000000` | `apple,t6000-pciec` | `0x730000000` | — | — | — |
| ⬜ no_driver | USB4 PCIe Tunnel Controller (usb4-pcie-tunnel-1) | `/arm-io/usb4-pcie-tunnel-1/pcie@b30000000` | `/soc/usb4-pcie-tunnel-1/pcie@b30000000` | `apple,t6000-pciec` | `0xb30000000` | — | — | — |
| ⬜ no_driver | USB4 PCIe Tunnel Controller (usb4-pcie-tunnel-2) | `/arm-io/usb4-pcie-tunnel-2/pcie@f30000000` | `/soc/usb4-pcie-tunnel-2/pcie@f30000000` | `apple,t6000-pciec` | `0xf30000000` | — | — | — |
| ⏸ disabled | USB4 PCIe Tunnel Controller (usb4-pcie-tunnel-3) | `/arm-io/usb4-pcie-tunnel-3/pcie@1330000000` | `/soc/usb4-pcie-tunnel-3/pcie@1330000000` | `apple,t6000-pciec` | `0x1330000000` | — | — | — |
| ✅ confirmed | USB-C DWC3 Controller 0 (Left Back) | `/arm-io/usb-drd0` | `/soc/usb@702280000` | `apple,t6000-dwc3` | `0x702280000` | `drivers/apple/dwc3` | 2026-11-26 | ready: USB-C Left Back waiting for cable |
| ✅ confirmed | USB-C DWC3 Controller 1 (Left Front) | `/arm-io/usb-drd1` | `/soc/usb@b02280000` | `apple,t6000-dwc3` | `0xb02280000` | `drivers/apple/dwc3` | 2026-11-26 | ready: USB-C Left Front waiting for cable |
| ✅ confirmed | USB-C DWC3 Controller 2 (Right) | `/arm-io/usb-drd2` | `/soc/usb@f02280000` | `apple,t6000-dwc3` | `0xf02280000` | `drivers/apple/dwc3` | 2026-11-26 | ready: USB-C Right waiting for cable |

## Internal Keyboard, Trackpad & Backlight

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ✅ confirmed | Keyboard Backlight LED | `/arm-io/pwm0/kbd-backlight` | `/led-controller` | `pwm-leds` | — | `drivers/apple/fpwm` | 2026-11-26 | active via kbdlight (fpwm) |
| ✅ confirmed | Keyboard Backlight PWM Controller (FPWM) | `/arm-io/pwm0` | `/soc/pwm@39b030000` | `apple,t6000-fpwm` | `0x39b030000` | `drivers/apple/fpwm` | 2026-11-26 | ready: keyboard backlight PWM |
| ✅ confirmed | SPI Bus 3 (Internal Keyboard + Trackpad) | `/arm-io/spi3` | `/soc/spi@39b10c000` | `apple,t6000-spi` | `0x39b10c000` | `drivers/apple/spi` | 2026-11-26 | active for internal keyboard/trackpad |
| ✅ confirmed | Internal Keyboard & Force Touch Trackpad (SPI-HID) | `/arm-io/spi3/ipd` | `/soc/spi@39b10c000/hid-transport@0` | `apple,spi-hid-transport` | `0x0` | `drivers/apple/spihid` | 2026-11-26 | ready: internal keyboard + Force Touch trackpad (121/121 CRC ok) |

## Audio (Speakers, Headphone Jack, Microphones, DMA)

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ⬜ no_driver | AOP Built-in Microphone Array (PDM) | `/arm-io/aop/iop-aop-nub/aop-audio` | `/soc/aop@293c00000/audio` | `apple,t6000-aop-audio` | — | `drivers/apple/audio` | — | — |
| ⏸ disabled | DisplayPort Audio Controller (0x39b500000) | `/arm-io/audio-controller@39b500000` | `/soc/audio-controller@39b500000` | `apple,t6000-dpaudio` | `0x39b500000` | — | — | — |
| ⬜ no_driver | DisplayPort Audio Controller (0x39b540000) | `/arm-io/audio-controller@39b540000` | `/soc/audio-controller@39b540000` | `apple,t6000-dpaudio` | `0x39b540000` | — | — | — |
| ⬜ no_driver | DisplayPort Audio Controller (0x39b580000) | `/arm-io/audio-controller@39b580000` | `/soc/audio-controller@39b580000` | `apple,t6000-dpaudio` | `0x39b580000` | — | — | — |
| ✅ confirmed | Numerically Controlled Oscillators (NCO Audio Clocks) | `/arm-io/nco` | `/soc/clock-controller@28e03c000` | `apple,t6000-nco` | `0x28e03c000` | `drivers/apple/mca` | 2026-12-13 21:50 | active for mca |
| ✅ confirmed | Audio DMA Controller (AOP) | `/arm-io/admac-aop` | `/soc/dma-controller@293980000` | `apple,t6000-admac` | `0x293980000` | `drivers/apple/admac` | 2026-12-13 21:50 | ready (admac-aop) |
| ✅ confirmed | Audio DMA Controller (SIO) | `/arm-io/admac-sio` | `/soc/dma-controller@39b400000` | `apple,t6000-admac` | `0x39b400000` | `drivers/apple/admac` | 2026-12-13 21:50 | ready (admac-sio) |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Left Woofer 1) | `/arm-io/i2c1/audio-speaker-left-woofer-1` | `/soc/i2c@39b044000/codec@38` | `ti,sn012776` | `0x38` | `drivers/apple/audio` | — | — |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Left Woofer 2) | `/arm-io/i2c1/audio-speaker-left-woofer-2` | `/soc/i2c@39b044000/codec@39` | `ti,sn012776` | `0x39` | `drivers/apple/audio` | — | — |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Left Tweeter) | `/arm-io/i2c1/audio-speaker-left-tweeter` | `/soc/i2c@39b044000/codec@3a` | `ti,sn012776` | `0x3a` | `drivers/apple/audio` | — | — |
| ✅ confirmed | Cirrus Logic CS42L84 Headphone Jack Codec | `/arm-io/i2c2/audio-codec-output` | `/soc/i2c@39b048000/codec@4b` | `cirrus,cs42l84` | `0x4b` | `drivers/apple/audio` | 2026-12-13 21:50 | ready: Cirrus CS42L84 identified (ID 0x42a84 rev 0x36); playback not ported |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Right Woofer 1) | `/arm-io/i2c3/audio-speaker-right-woofer-1` | `/soc/i2c@39b04c000/codec@3b` | `ti,sn012776` | `0x3b` | `drivers/apple/audio` | — | — |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Right Woofer 2) | `/arm-io/i2c3/audio-speaker-right-woofer-2` | `/soc/i2c@39b04c000/codec@3c` | `ti,sn012776` | `0x3c` | `drivers/apple/audio` | — | — |
| ⬜ no_driver | TI TAS2764 Speaker Amp (Right Tweeter) | `/arm-io/i2c3/audio-speaker-right-tweeter` | `/soc/i2c@39b04c000/codec@3d` | `ti,sn012776` | `0x3d` | `drivers/apple/audio` | — | — |
| ✅ confirmed | Multi-Channel Audio (MCA I2S/TDM) | `/arm-io/mca-switch` | `/soc/mca@39b600000` | `apple,t6000-mca` | `0x39b600000` | `drivers/apple/mca` | 2026-12-13 21:50 | ready (mca-switch) |
| ⬜ no_driver | MacBook Pro Audio Card (6 Speakers + Jack + Mics) | `/arm-io/mca-switch/sound` | `/sound` | `apple,j316-macaudio` | — | `drivers/apple/audio` | — | — |

## Camera (ISP)

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ❌ failed | FaceTime HD 1080p Camera ISP | `/arm-io/isp` | `/soc/isp@384000000` | `apple,t6000-isp` | `0x384000000` | `drivers/apple/isp` | — | failed: boot stage 1: coprocessor not in WFI (status 0x28) — ISP driver ran natively 2026-12-13 21:50; failed stage 1 WFI check after 3 restarts. |

## Power Management, SMC, AOP & Sensors

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ⏸ disabled | PMGR Clock Controller | `/clock-controller` | `/clock-controller` | `apple,t6000-pmgr-clocks` | — | — | — | — |
| ⬜ no_driver | Always-On Processor (AOP) | `/arm-io/aop` | `/soc/aop@293c00000` | `apple,t6000-aop` | `0x293c00000` | — | — | — |
| ⬜ no_driver | AOP Accelerometer | `/arm-io/aop/iop-aop-nub/accel` | `/soc/aop@293c00000/accel` | `apple,t6000-aop-accel` | — | — | — | — |
| ⬜ no_driver | AOP Ambient Light Sensor (ALS) | `/arm-io/aop/iop-aop-nub/als` | `/soc/aop@293c00000/als` | `apple,t6000-aop-als` | — | — | — | — |
| ⬜ no_driver | AOP Gyroscope | `/arm-io/aop/iop-aop-nub/gyro` | `/soc/aop@293c00000/gyro` | `apple,t6000-aop-gyro` | — | — | — | — |
| ⬜ no_driver | AOP Lid Angle Sensor (LAS) | `/arm-io/aop/iop-aop-nub/las` | `/soc/aop@293c00000/las` | `apple,t6000-aop-las` | — | — | — | — |
| ⬜ no_driver | DWI Power/Voltage Bus Controller | `/arm-io/bus-controller@28e208000` | `/soc/bus-controller@28e208000` | `apple,t6000-dwi` | `0x28e208000` | — | — | — |
| ✅ confirmed | TI CD3217 PD Controller 3 (MagSafe 3) | `/arm-io/i2c0/hpm3` | `/soc/i2c@39b040000/usb-pd@3a` | `apple,cd321x` | `0x3a` | `drivers/apple/cd321x` | 2026-11-26 | ready: CD321x @0x3a (MagSafe) |
| ⬜ no_driver | ASC Mailbox — PMP (Power Mgmt Processor) | `/arm-io/pmp/iop-pmp-nub` | `/soc/mbox@28ec08000` | `apple,t6000-asc-mailbox` | `0x28ec08000` | — | — | — |
| ✅ confirmed | ASC Mailbox — SMC | `/arm-io/smc/iop-smc-nub` | `/soc/mbox@290408000` | `apple,t6000-asc-mailbox` | `0x290408000` | `drivers/apple/asc` | 2026-12-02 22:21 | RTKit active for smc |
| ⬜ no_driver | ASC Mailbox — AOP (Always-On Processor) | `/arm-io/aop/iop-aop-nub` | `/soc/mbox@293408000` | `apple,t6000-asc-mailbox` | `0x293408000` | — | — | — |
| ⏸ disabled | Power Management Processor (PMP v2) | `/arm-io/pmp-coproc` | `/soc/pmp@28e700000` | `apple,t6000-pmp-v2` | `0x28e700000` | — | — | — |
| ⬜ no_driver | PMP v2 Power/Clock Report Controller | `/arm-io/pmp` | `/soc/pmp_report@28e3c0000` | `apple,t6000-pmp-v2-report` | `0x28e3c0000` | — | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@10) | `/arm-io/pmp/report@10` | `/soc/pmp_report@28e3c0000/report@10` | `apple,t6000-pmp-v2-report-entry` | `0x10` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@11) | `/arm-io/pmp/report@11` | `/soc/pmp_report@28e3c0000/report@11` | `apple,t6000-pmp-v2-report-entry` | `0x11` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@12) | `/arm-io/pmp/report@12` | `/soc/pmp_report@28e3c0000/report@12` | `apple,t6000-pmp-v2-report-entry` | `0x12` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@13) | `/arm-io/pmp/report@13` | `/soc/pmp_report@28e3c0000/report@13` | `apple,t6000-pmp-v2-report-entry` | `0x13` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@14) | `/arm-io/pmp/report@14` | `/soc/pmp_report@28e3c0000/report@14` | `apple,t6000-pmp-v2-report-entry` | `0x14` | `drivers/apple/pmgr` | — | — |
| ⏸ disabled | PMP v2 Report Entry (report@a) | `/arm-io/pmp/report@a` | `/soc/pmp_report@28e3c0000/report@a` | `apple,t6000-pmp-v2-report-entry` | `0xa` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@b) | `/arm-io/pmp/report@b` | `/soc/pmp_report@28e3c0000/report@b` | `apple,t6000-pmp-v2-report-entry` | `0xb` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@c) | `/arm-io/pmp/report@c` | `/soc/pmp_report@28e3c0000/report@c` | `apple,t6000-pmp-v2-report-entry` | `0xc` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@d) | `/arm-io/pmp/report@d` | `/soc/pmp_report@28e3c0000/report@d` | `apple,t6000-pmp-v2-report-entry` | `0xd` | `drivers/apple/pmgr` | — | — |
| ⬜ no_driver | PMP v2 Report Entry (report@e) | `/arm-io/pmp/report@e` | `/soc/pmp_report@28e3c0000/report@e` | `apple,t6000-pmp-v2-report-entry` | `0xe` | `drivers/apple/pmgr` | — | — |
| ✅ confirmed | Power Manager (PMGR — Main SoC Domains) | `/arm-io/pmgr` | `/soc/power-management@28e080000` | `apple,t6000-pmgr` | `0x28e080000` | `drivers/apple/pmgr` | 2026-11-26 | PMGR active (355 devices in GoBoot + kernel) |
| ⬜ no_driver | PMGR Misc Control | `/arm-io/pmgr/misc` | `/soc/power-management@28e20c000` | `apple,t6000-pmgr-misc` | `0x28e20c000` | — | — | — |
| ✅ confirmed | Power Manager (PMGR — East/Media Domains) | `/arm-io/pmgr-east` | `/soc/power-management@28e580000` | `apple,t6000-pmgr` | `0x28e580000` | `drivers/apple/pmgr` | 2026-11-26 | PMGR east active |
| ✅ confirmed | Power Manager (PMGR-Mini — Always-On Domains) | `/arm-io/pmgr-mini` | `/soc/power-management@292280000` | `apple,t6000-pmgr` | `0x292280000` | `drivers/apple/pmgr` | 2026-11-26 | PMGR mini active |
| ✅ confirmed | System Management Controller (SMC) | `/arm-io/smc` | `/soc/smc@290400000` | `apple,t6000-smc` | `0x290400000` | `drivers/apple/smc` | 2026-12-02 22:21 | ready: RTKit v12, battery/charger/lid/temps |
| ✅ confirmed | SMC GPIO (Wi-Fi/BT power, lid, power button) | `/arm-io/smc/smc-gpio` | `/soc/smc@290400000/gpio` | `apple,smc-gpio` | — | `drivers/apple/smc` | 2026-12-05 12:37 | active via smc |
| ✅ confirmed | SMC Thermal, Voltage, Fan & Battery Sensors | `/arm-io/smc/smc-tempsensor` | `/soc/smc@290400000/hwmon` | `apple,smc-hwmon` | — | `drivers/apple/smc` | 2026-12-05 12:37 | active via smc (TB0T/Ts0P/battery) |
| ✅ confirmed | SMC Power-Off & Reboot | `/arm-io/smc/smc-reboot` | `/soc/smc@290400000/reboot` | `apple,smc-reboot` | — | `drivers/apple/smc` | 2026-12-05 12:37 | active via smc |
| ✅ confirmed | SMC Real-Time Clock (RTC) | `/arm-io/smc/smc-rtc` | `/soc/smc@290400000/rtc` | `apple,smc-rtc` | — | `drivers/apple/smc` | 2026-12-09 18:34 | ready: smc-rtc wall clock |
| ⏸ disabled | TI TMP103 Display Temperature Sensor (temperature-sensor@70) | `/arm-io/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@70` | `/soc/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@70` | `ti,tmp103` | `0x70` | `drivers/apple/tmp103` | — | — |
| ⏸ disabled | TI TMP103 Display Temperature Sensor (temperature-sensor@71) | `/arm-io/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@71` | `/soc/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@71` | `ti,tmp103` | `0x71` | `drivers/apple/tmp103` | — | — |
| ⏸ disabled | TI TMP103 Display Temperature Sensor (temperature-sensor@72) | `/arm-io/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@72` | `/soc/spi@39b110000/panel-timing-controller@0/i2c/temperature-sensor@72` | `ti,tmp103` | `0x72` | `drivers/apple/tmp103` | — | — |
| ⬜ no_driver | spmi-monitor@2920a0e00 (apple,t6000-spmi-monitor) | `/arm-io/spmi-monitor@2920a0e00` | `/soc/spmi-monitor@2920a0e00` | `apple,t6000-spmi-monitor` | `0x2920a0e00` | — | — | — |
| ⏸ disabled | spmi@28e501100 (apple,t6000-spmi) | `/arm-io/spmi@28e501100` | `/soc/spmi@28e501100` | `apple,t6000-spmi` | `0x28e501100` | — | — | — |
| ⏸ disabled | pmic@f (apple,monaco-pmic) | `/arm-io/spmi@28e501100/pmic@f` | `/soc/spmi@28e501100/pmic@f` | `apple,monaco-pmic` | `0xf00000000` | — | — | — |
| ⏸ disabled | spmi@28e509100 (apple,t6000-spmi) | `/arm-io/spmi@28e509100` | `/soc/spmi@28e509100` | `apple,t6000-spmi` | `0x28e509100` | — | — | — |
| ⏸ disabled | pmic@f (apple,monaco-pmic) | `/arm-io/spmi@28e509100/pmic@f` | `/soc/spmi@28e509100/pmic@f` | `apple,monaco-pmic` | `0xf00000000` | — | — | — |
| ⏸ disabled | spmi@28e511100 (apple,t6000-spmi) | `/arm-io/spmi@28e511100` | `/soc/spmi@28e511100` | `apple,t6000-spmi` | `0x28e511100` | — | — | — |
| ⏸ disabled | pmic@f (apple,monaco-pmic) | `/arm-io/spmi@28e511100/pmic@f` | `/soc/spmi@28e511100/pmic@f` | `apple,monaco-pmic` | `0xf00000000` | — | — | — |
| ✅ confirmed | SPMI Bus 0 (Primary PMIC) | `/arm-io/nub-spmi0` | `/soc/spmi@2920a1300` | `apple,t6000-spmi` | `0x2920a1300` | `drivers/apple/spmi` | 2026-11-26 | ready (lsdev spmi@2920a1300) |
| ⬜ no_driver | Apple Maverick Primary PMIC | `/arm-io/nub-spmi0/spmi-pmu` | `/soc/spmi@2920a1300/pmic@f` | `apple,maverick-pmic` | `0xf00000000` | — | — | — |
| ⏸ disabled | battery-monitor (apple,t6000-battery-monitor) | `/arm-io/spmi@2920a1300/pmic@f/battery-monitor` | `/soc/spmi@2920a1300/pmic@f/battery-monitor` | `apple,t6000-battery-monitor` | — | — | — | — |
| ⬜ no_driver | PMIC Hardware RTC | `/arm-io/nub-spmi0/spmi-pmu/rtc` | `/soc/spmi@2920a1300/pmic@f/rtc` | `apple,t6000-pmu-rtc` | — | — | — | — |
| ⏸ disabled | spmi@2920a9300 (apple,t6000-spmi) | `/arm-io/spmi@2920a9300` | `/soc/spmi@2920a9300` | `apple,t6000-spmi` | `0x2920a9300` | — | — | — |
| ⏸ disabled | pmic@e (apple,maverick-pmic) | `/arm-io/spmi@2920a9300/pmic@e` | `/soc/spmi@2920a9300/pmic@e` | `apple,maverick-pmic` | `0xe00000000` | — | — | — |
| ⏸ disabled | spmi-device@d (apple,t6000-viper-spmi) | `/arm-io/spmi@2920a9300/spmi-device@d` | `/soc/spmi@2920a9300/spmi-device@d` | `apple,t6000-viper-spmi` | `0xd00000000` | — | — | — |
| ⏸ disabled | spmi@293829300 (apple,t6000-spmi) | `/arm-io/spmi@293829300` | `/soc/spmi@293829300` | `apple,t6000-spmi` | `0x293829300` | — | — | — |
| ✅ confirmed | SPMI Bus (AOP / Stockholm NFC) | `/arm-io/aop-spmi1` | `/soc/spmi@29382d300` | `apple,t6000-spmi` | `0x29382d300` | `drivers/apple/spmi` | 2026-12-13 21:50 | ready (lsdev spmi@29382d300) |

## Platform Buses, Interrupts & System Controllers

| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Boot State / Notes |
|---|---|---|---|---|---|---|---|---|
| ⬜ no_driver | SoC Fabric Error Handler | `/arm-io/error-handler@395440000` | `/soc/error-handler@395440000` | `apple,t6000-error-handler` | `0x395440000` | — | — | — |
| ⬜ no_driver | SoC Hardware Event Log | `/arm-io/event-log@28e080000` | `/soc/event-log@28e080000` | `apple,t6000-event-log` | `0x28e080000` | — | — | — |
| ✅ confirmed | I2C Bus 0 (USB-C PD / MagSafe) | `/arm-io/i2c0` | `/soc/i2c@39b040000` | `apple,t6000-i2c` | `0x39b040000` | `drivers/apple/i2c` | 2026-11-26 | ready (USB-C PD bus) |
| ✅ confirmed | I2C Bus 1 (Left Speakers) | `/arm-io/i2c1` | `/soc/i2c@39b044000` | `apple,t6000-i2c` | `0x39b044000` | `drivers/apple/i2c` | 2026-12-13 21:50 | ready (left speaker bus) |
| ✅ confirmed | I2C Bus 2 (Headphone Codec) | `/arm-io/i2c2` | `/soc/i2c@39b048000` | `apple,t6000-i2c` | `0x39b048000` | `drivers/apple/i2c` | 2026-12-13 21:50 | ready (headphone codec bus) |
| ✅ confirmed | I2C Bus 3 (Right Speakers) | `/arm-io/i2c3` | `/soc/i2c@39b04c000` | `apple,t6000-i2c` | `0x39b04c000` | `drivers/apple/i2c` | 2026-12-13 21:50 | ready (right speaker bus) |
| ⏸ disabled | I2C Bus 4 (SD Card Control) | `/arm-io/i2c4` | `/soc/i2c@39b050000` | `apple,t6000-i2c` | `0x39b050000` | — | — | — |
| ⏸ disabled | I2C Bus 5 (unused) | `/arm-io/i2c5` | `/soc/i2c@39b054000` | `apple,t6000-i2c` | `0x39b054000` | — | — | — |
| ✅ confirmed | Apple Interrupt Controller v2 (AIC2) | `/arm-io/aic` | `/soc/interrupt-controller@28e100000` | `apple,t6000-aic` | `0x28e100000` | `drivers/apple/aic` | 2026-11-26 | AIC2: 1806 IRQs, 1 die, events polled every 1ms |
| ✅ confirmed | ASC Mailbox — SIO (Smart I/O) | `/arm-io/sio/iop-sio-nub` | `/soc/mbox@39bc08000` | `apple,t6000-asc-mailbox` | `0x39bc08000` | `drivers/apple/asc` | 2026-12-07 20:24 | RTKit active for sio |
| ✅ confirmed | Apple PCIe Root Complex (Internal) | `/arm-io/apcie` | `/soc/pcie@590000000` | `apple,t6000-pcie` | `0x590000000` | `drivers/apple/pcie` | 2026-12-05 12:37 | ready: port 0 Wi-Fi/BT + port 1 SD reader enumerated |
| ⬜ no_driver | GPIO / Pinctrl — SMC Bank | `/arm-io/gpio-smc` | `/soc/pinctrl@290820000` | `apple,t6000-pinctrl` | `0x290820000` | `drivers/apple/gpio` | — | — |
| ⬜ no_driver | GPIO / Pinctrl — Nub (Always-On) Bank | `/arm-io/gpio-nub` | `/soc/pinctrl@2921f0000` | `apple,t6000-pinctrl` | `0x2921f0000` | `drivers/apple/gpio` | — | — |
| ⬜ no_driver | GPIO / Pinctrl — AOP Bank | `/arm-io/gpio-aop` | `/soc/pinctrl@293820000` | `apple,t6000-pinctrl` | `0x293820000` | `drivers/apple/gpio` | — | — |
| ✅ confirmed | GPIO / Pinctrl — Main SoC Bank | `/arm-io/gpio` | `/soc/pinctrl@39b028000` | `apple,t6000-pinctrl` | `0x39b028000` | `drivers/apple/gpio` | 2026-11-26 | active for SPI-HID keyboard/trackpad |
| ⬜ no_driver | DockChannel Debug UART | `/arm-io/dockchannel-uart` | `/soc/serial@29252c000` | `apple,t6000-dockchannel-uart` | `0x29252c000` | — | — | — |
| ✅ confirmed | Samsung Debug UART 0 | `/arm-io/uart0` | `/soc/serial@39b200000` | `apple,s5l-uart` | `0x39b200000` | `drivers/apple/uart` | 2026-12-13 21:50 | ready (lsdev serial@39b200000) |
| ✅ confirmed | Smart I/O DMA Coprocessor (SIO) | `/arm-io/sio` | `/soc/sio@39bc00000` | `apple,t6000-sio` | `0x39bc00000` | `drivers/apple/sio` | 2026-12-07 20:24 | ready: SIO RTKit v9 (TestRTKit pass) |
| 🔒 wont_build | SPI Bus 0 (Boot NOR Flash) | `/arm-io/spi0` | `/soc/spi@39b104000` | `apple,t6000-spi` | `0x39b104000` | (none — boot NOR bus) | — | — |
| ⏸ disabled | Timer PWM Controller | `/arm-io/timer-pwm@39b030000` | `/soc/timer-pwm@39b030000` | `apple,t6000-pwm` | `0x39b030000` | — | — | — |
| ⬜ no_driver | AIC2 Timebase | `/arm-io/aic-timebase` | `/soc/timer@28e148000` | `apple,t6000-aic-timebase` | `0x28e148000` | — | — | — |
| ✅ confirmed | Apple Watchdog Timer (WDT) | `/arm-io/wdt` | `/soc/watchdog@2922b0000` | `apple,t6000-wdt` | `0x2922b0000` | `drivers/apple/wdt` | 2026-11-26 | ready: armed 30s timeout; reboot via watchdog confirmed |

