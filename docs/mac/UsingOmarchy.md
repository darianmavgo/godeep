# Using Omarchy (Asahi Linux) for godeep Driver Development

Omarchy (Arch/Asahi Linux) is installed on this MacBook Pro (`J316sAP`, M1 Pro) and can be used both to capture hardware IO / RTKit traces (`tools/omarchy/`) and to **incrementally develop and test `godeep` Go drivers against real M1 Pro hardware without rebooting back and forth**.

---

## Swapping Out Linux Drivers for Go Userspace Drivers

Because `godeep`'s portable drivers in `drivers/apple/*` take `mmio.Regs`, `dma.Allocator`, and Go channels (with no bare-metal build tags), a small Linux userspace harness (e.g., `board/linuxuser` or `cmd/drvtest`) can map real M1 Pro hardware into a normal Go process on Omarchy, unbind Linux's driver, and iterate with `go run` in 1-second cycles.

### Tier 1: Easy & Immediate (MMIO-only / polled devices)

- **Targets:** **SMC + ASC/RTKit** (Phase 1 blocker in [`NativeMac.md`](NativeMac.md)), **SPMI**, **FPWM** (keyboard backlight), **I²C**, **TMP103** sensors, **GPIO**, **SPI-HID**, **UART**.
- **How:**
  1. Unbind the Linux driver via `/sys/bus/platform/drivers/<driver>/unbind`.
  2. Implement `mmio.Regs` in Go by `mmap`-ing the device's physical MMIO range via `/dev/mem` (with `iomem=relaxed` on the Linux kernel command line) or `uio_pdrv_genirq` if IRQs are also needed via `read()`/`epoll`.
- **Payoff:** Run `drivers/apple/asc`, `kernel/rtkit`, and `drivers/apple/smc` directly on the M1 Pro, log every mailbox message, fix the handshake, and re-run in a second.

### Tier 2: Doable with VFIO (DMA devices behind DART / PCIe)

- **Targets:** **PCIe / Wi-Fi (BCM4387)**, **SDHCI**, **USB-C (DWC3/xHCI)**, **Audio (MCA/ADMAC/SIO)**, **DCP**, **AGX**.
- **How:** These devices perform DMA through Apple's DART IOMMU (or PCIe), so `/dev/mem` alone is insufficient. Bind the device to Linux's **VFIO** (`vfio-pci` for Wi-Fi/SDHCI, `vfio-platform` for SoC blocks), which exposes:
  - MMIO regions (`mmap`)
  - Interrupts (`eventfd` → Go channel)
  - DMA buffers (`VFIO_IOMMU_MAP_DMA`, programming DART automatically)
- **Caveats:**
  - **SSD (ANS2):** Cannot unbind the internal NVMe while Omarchy is booted from it — boot Omarchy from a USB-C drive to test `ans` + `nvme` from Linux.
  - **DCP (Display):** Unbinding DCP blanks the screen; run the Go test binary over SSH from another machine.

### Tier 3: Bare-Metal Only (Cannot Be Swapped in Linux Userspace)

- **Targets:** **SMP (multi-core bringup)**, **AIC2 (EL1 IRQ/FIQ exceptions)**, **EL2→EL1 drop**, **`pgtable` MMU**.
- **Dev loop:** Adding `kexec` to `board/applem1` (Phase 0.4 in [`NativeMac.md`](NativeMac.md)) eliminates the reboot-through-iBoot loop for these.

---

## Gotcha: Warm vs. Cold Hardware State

Linux's `pmgr` (power domains/clocks) and the Linux driver you just unbound may leave a device **already powered on, clocked, or with firmware loaded**. A Go driver that passes under Omarchy can still fail on a cold `godeep` boot if `godeep` is missing a `pmgr` enable or reset sequence. Even with that caveat, running Go drivers under Omarchy is a major win for nailing the **protocol** (RTKit, SMC, DCP, Wi-Fi, audio) before testing cold boot.
