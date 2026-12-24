# TargetParallels — Parallels Desktop ARM64 VM (`board/virt`)

Reference for the **GoDeep** Parallels Desktop 27 ARM64 VM: its virtual hardware inventory, which Go package drives each block, current status, and remaining gaps.

For the boot mechanics (`tools/efiboot`, `mkdtb`), daily commands (`make parallels`, `make hot`, `make check-parallels`), `godeep.native` parity mode, virtio-gpu resize, and gotchas, see [`Parallels.md`](Parallels.md).

---

## 1. VM Profile (`tools/parallels/GoDeep.config.pvs`)

- **Host:** Apple Silicon Mac running Parallels Desktop 27+ (HVF hardware virtualization).
- **Board:** `board/virt` (`GOOS=godeep GOARCH=arm64`, default `BOARD=virt`).
- **Resources (`make parallels`):** Host cores minus 2 (up to 8 cores via PSCI SMC), ~62% of host RAM (base `0x40000000`), Retina virtio-gpu display following the VM window size.
- **Boot path:** Parallels UEFI (EDK2) → `tools/efiboot` (`BOOTAA64.EFI`) → loads `\godeep.img` + `\parallels.dtb` (`tools/efiboot/mkdtb`) → jumps to `board/virt` entry at EL1.

---

## 2. Hardware Inventory & Driver Coverage

Status key: **✅** verified on Parallels (`make parallels` / `make check-parallels`), **◐** partial or probe-only, **—** not implemented.

| Subsystem | Parallels VM Hardware | godeep Package | Status | Notes |
|---|---|---|---|---|
| **CPU & SMP** | EL1 (no EL2), PSCI over SMC (`CPU_ON`, `SYSTEM_OFF`) | `board/virt/psci*.go`, `arch/arm64` | ✅ | All VM cores up at boot; `burn` scales linearly |
| **Interrupts** | GICv3 (`GICD 0x02010000`, `GICR 0x02500000`) | `board/virt`, `kernel/irq` | ✅ | SPI/PPI/SGI working; GICv2m MSI frame (`0x02250000`) unused |
| **Timer & Idle** | ARM Generic Timer (24 MHz, virtual PPI 27) | `board/virt` | ✅ | Drives scheduler tick and WFI idle |
| **Serial Console** | PL011 UART COM1 (`0x02110000`, GSI 32) | `drivers/arm/pl011` | ✅ | Exposed on `bin/parallels/serial.sock` |
| **Boot Display** | UEFI GOP framebuffer (`simple-framebuffer`) | `drivers/simplefb` | ✅ | Early console + fallback until `gpu0` is ready |
| **2D Display** | virtio-gpu PCI `00:0a` (`1af4:1050`) | `drivers/virtio/gpu`, `pkg/ca`, `pkg/compositor`, `kernel/wm` | ✅ | Dynamic window resize + Retina HiDPI |
| **PCIe Host** | ECAM `0x02300000`, bus 0, firmware-assigned BARs | `drivers/pci` | ✅ | Enumerates bus 0 and binds PCI drivers |
| **Network** | Legacy virtio-net PCI `00:05` (`1af4:1000`, BAR0) | `drivers/virtio/pci`, `drivers/virtio/net`, `net/netstack`, `apps/sshd` | ✅ | Polled (INTx not routed); DHCP on `10.211.55.x`, SSH/SFTP, NAT |
| **USB 3.0 Host** | NEC xHCI PCI `00:03` (`1033:0194`) | `drivers/usb/xhci`, `drivers/usb` | ✅ | Keyboard, pointer/trackpad, hubs, mass storage (`usbdisk<N>`) |
| **Clipboard** | Host TCP bridge (`10.211.55.2:5641`) | `kernel/clip.go`, `tools/clipd` | ✅ | `Cmd+C`/`Cmd+V` and `pbcopy`/`pbpaste` |
| **Audio** | Intel HDA PCI `00:01` | `drivers/hda` | ◐ | Reset, capabilities, and codec mask reported in `lsdev`; PCM streams not wired yet |
| **Block Storage** | AHCI `PRL4010` (`0x02140000`, GSI 34) | — | — | No AHCI driver yet; USB mass storage and `ram:` / 9P cover storage |
| **RTC** | ACPI000E time/alarm (`0x02121000`) | — | — | Clock starts at 1970 unless synced via NTP |
| **Power Button** | ACPI GED (GSI 48, 117) | — | — | `halt` uses PSCI `SYSTEM_OFF` |
| **RNG** | None exposed (no `EFI_RNG_PROTOCOL`, no virtio-rng) | `board/virt` | ◐ | Counter-seeded DRBG (dev-only) |
| **Parallels Tools** | PCI `00:09` (`1ab8:4000`) & Config Mailbox (`0x02100000`) | `tools/efiboot` (probe only) | — | Mailbox read during UEFI probe; guest tools not needed |

---

## 3. What "Complete" on Parallels Means

Parallels is `godeep`'s **primary fast-iteration bare-metal environment** (`docs/Testing.md`). Core OS work—SMP, `netstack`, `sshd`, `vfs`, `wm`/desktop, `gomium`, and `tests/parallels`—is already green here. Remaining hardware-specific gaps on Parallels are optional polish:

1. **Intel HDA audio playback** (`drivers/hda` PCM output stream) for testing `kernel/audio` and desktop media without rebooting to bare-metal Mac.
2. **AHCI (`PRL4010`) block driver** if a persistent virtual SATA disk is needed alongside USB mass storage.
3. **ACPI000E RTC** so boot timestamps start at wall-clock time before NTP sync.
4. **PCI MSI/INTx** (GICv2m `0x02250000`) to move `virtio-net` off polling and lower idle host CPU usage.

---

## 4. Development & Verification Loop

```sh
make parallels-setup               # one-time VM creation & boot disk setup
make parallels                     # build + boot GoDeep VM + visual check (bin/parallels/look/latest/)
make hot                           # auto-rebuild & reboot on .go/.s changes (starts tools/clipd)
make check-parallels                         # full Parallels integration suite (tests/parallels/)
make ssh-parallels                 # interactive SSH into the running VM
make parallels BOOTARGS=godeep.native  # rehearse Mac single-core/safe-mode boot flow
```
