# Using Omarchy to finish godeep's Apple Silicon drivers

Omarchy (Arch + Hyprland on Asahi Linux) is installed on this Mac next to macOS and godeep, and every coprocessor works under it: the SMC, the SSD (ANS2), the display coprocessor (DCP), audio (AOP, SIO, MCA, ADMAC), Wi-Fi and Bluetooth, USB-C, the camera (ISP), the GPU. godeep has a driver for almost all of them, written from Asahi's and m1n1's source and tested against hand-made fakes; on the Mac, the SMC and the SSD fail the RTKit handshake (`NativeMac.md` Phase 1). Omarchy is the one place that shows what *working* looks like on this exact machine.

This guide turns it into godeep's reference, with no second computer: boot Omarchy, record, reboot, compare. The three OSes exchange files through **GODEEPDATA** (the FAT32 partition, `disk0s5`): macOS mounts it at `/Volumes/GODEEPDATA`, Omarchy at `/mnt/godeepdata`, godeep as `GODEEPDATA:`.

## The loop

```
 macOS                          Omarchy                              macOS                         godeep
 make omarchy-kit  ──reboot──▶  setup.sh --boot-trace ─reboot─┐
                                capture.sh boot ◀─────────────┘
                                scenarios.sh        ──reboot──▶  make omarchy-ref
                                                                  (fixtures, coverage, traces)
                                                                  fix the driver, go test
                                                                  make native BOOTARGS=godeep.rtkittrace ──reboot──▶  selftest, rtkit -o
                                                                  rtkitdiff  ◀──────────────────────────reboot────────
```

1. **macOS:** `make omarchy-kit` copies `tools/omarchy/*.sh` to `GODEEPDATA/godeep-omarchy/`.
2. **Boot Omarchy** (hold the power button at startup, pick Omarchy). In a terminal:
   ```
   sudo sh /mnt/godeepdata/godeep-omarchy/setup.sh --boot-trace
   ```
   If GODEEPDATA isn't mounted yet: `sudo mkdir -p /mnt/godeepdata && sudo mount -L GODEEPDATA /mnt/godeepdata` first. `setup.sh` checks the machine, installs the capture tools (pacman), adds GODEEPDATA to `/etc/fstab` (`nofail`), reports what the kernel lets us trace, and, with `--boot-trace`, adds boot-time tracing to the kernel command line (backed up first).
3. **Reboot into Omarchy** (the boot is what gets traced), then:
   ```
   sudo sh /mnt/godeepdata/godeep-omarchy/capture.sh boot
   sudo sh /mnt/godeepdata/godeep-omarchy/scenarios.sh
   ```
   `scenarios.sh` asks before each step; some need a hand (close the lid, plug a USB device).
4. **Reboot into macOS:** `make omarchy-ref`. It imports every new capture into `testdata/linuxref/<date>-<tag>/` (sanitized), splits the RTKit traces per coprocessor into `rtkit/NAME.trace` (godeep's trace format), writes `rtkit/NAME.events` (rtkit.c's own log lines), and regenerates `docs/mac/LinuxCoverage.md`.
5. **Read what Linux did and fix the driver** to do the same. The traces are reference reading, not test fixtures: nothing replays them as a stand-in firmware (CLAUDE.md, "No fake hardware"); the only test is the real coprocessor, in step 6.
6. **Boot godeep with the trace on:** `make native BOOTARGS=godeep.rtkittrace` (or `SAFE=1` too). Every RTKit mailbox message goes to the kernel log (`dmesg`, `godeep/log.txt` once the SSD works), as `smc: mbox +12ms > ep 0x00 0x…`. Save them: `rtkit -o GODEEPDATA:/godeep-smc.trace smc` (or to a USB stick labelled GODEEPDATA), or photograph `rtkit smc`.
7. **Compare**, on macOS:
   ```
   go run ./tools/linuxref rtkitdiff -dev smc testdata/linuxref/<capture>/rtkit/smc.boot.trace /Volumes/GODEEPDATA/godeep-smc.trace
   ```
   It compares the two exchanges endpoint by endpoint (each endpoint is its own conversation; the order between endpoints depends on timing): the AP's messages the way RTKit defines them, ignoring IOVAs each OS picks; the firmware's exactly. Every message shown is described in words (`kernel/rtkit/describe.go`; the SMC's endpoint by `smc.NewDescriber`). On a system endpoint where Linux's trace has no AP messages (a pre-kit-2 capture), godeep's aren't compared, and it says so. When the firmware went quiet early, it ends with the firmware's last message to godeep and what godeep sent after it, which is usually where the missing reply is. `-mgmt` compares only the handshake. `tools/omarchy/gosmc.sh` runs it after every run.

`sh setup.sh --undo` puts Omarchy's boot configuration back.

### A reboot came up in Omarchy

`gooutside push -reboot`, and godeep's own `reboot`, reset the machine. The boot that was running may have been a one-shot (`asahi-bless --next`). The default volume is then Omarchy, so the machine comes back here instead of godeep. The kernel the dev station pushed is already in the latest slot (`/mnt/godeepdata/godeep/latest/Image.gz`). From this repo:

```
sh tools/omarchy/bootgodeep.sh -d -y
```

`-d` makes godeep the default boot volume, so the next reboot from godeep stays on godeep. `-y` reboots immediately. Without `-d`, only the next boot is godeep and the one after returns here.

If the GoBoot menu appears and is counting down on Omarchy, choose GoDeep before it reaches zero. That choice follows `default=` in `/mnt/godeepdata/goboot/goboot.conf`. Set it with `default=godeep` and leave the rest of the file. If the picker does not offer godeep, hold the power button and pick GoDeep.

### Native godeep from Omarchy, without macOS

`make native` (host tests first) or `sh tools/omarchy/native.sh` builds the Mac image here and installs it as `make native` does from macOS, then runs `asahi-bless --next` so the next boot (only that one) is godeep. `-r` reboots, `-t` adds `godeep.rtkittrace`, `-s` safe mode, `-b ARGS` more boot arguments, `-n` a dry run. Its `m1n1/boot.bin` starts from Omarchy's own (`/boot/efi/m1n1/boot.bin`): the same m1n1 and the device trees of the kernel Omarchy runs, so godeep sees exactly the devices Linux sees (the install-time trees lack the Neural Engine node, for one). `-o` uses godeep's partition's install-time `m1n1/boot.bin.uboot` instead. It needs the godeep toolchain (`make goos-godeep-goarch-arm64`, one time). Wi-Fi firmware without macOS: `sh tools/omarchy/wififw.sh`. Which system comes up after godeep's own `reboot` depends on the default boot volume (`sudo asahi-bless --get-boot`). To boot the godeep already installed, without building: `sh tools/omarchy/bootgodeep.sh` (next boot only is godeep, then reboots after 5 s; `-y` at once, `-n` no reboot, `-d` godeep stays the default). The host tests aren't run: run `make test` yourself.

## What the kit records

| File (per capture) | What | Feeds |
|---|---|---|
| `rtkit-boot.trace` | every RTKit mailbox message from boot (kprobes from `--boot-trace`) | `rtkit/NAME.boot.trace`, the handshake tests |
| `rtkit.trace` (per `trace.sh` / scenario) | the same, around one action | `rtkit/NAME.trace` |
| `dmesg.txt`, `journal-kernel.txt`, `rtkit-dmesg.txt` | the kernel log, with dynamic debug of rtkit.c, the mailbox, macsmc, apple-nvme | `rtkit/NAME.events`; driver behaviour |
| `devicetree.dts` | the device tree m1n1 gave Linux (the same one godeep gets) | checking godeep's FDT parsing (`devtree`) |
| `bindings.tsv` | every platform device: compatibles, the Linux driver bound | `LinuxCoverage.md` |
| `interrupts-0.txt`, `-1.txt` | `/proc/interrupts` 10 s apart | the AIC lines that fire, and how often (Phase 3) |
| `pm_genpd_summary.txt`, `clk_summary.txt`, `regulator_summary.txt` | power domains, clocks, regulators as Linux left them | PMGR ordering, what must be on for each device |
| `lspci.txt`, `lsusb.txt`, `typec.txt`, `i2c.txt` | buses | PCIe (Wi-Fi/BT/SD), USB-C, I²C devices |
| `sensors.txt`, `backlight.txt` | hwmon, battery, SMC keys, backlight | SMC key names and units, DCP brightness range |
| `alsa-*.txt` | sound cards and every mixer control | the audio drivers' defaults |
| `drm*.txt` | display modes | DCP modes |
| `wifi-dmesg.txt`, `iw.txt`, `bluetooth.txt` | firmware files loaded, interfaces | brcmfmac/btbcm |
| `nvme-*.txt` | the SSD's identify data | ANS2 |
| `tbt-plugged.txt`, `tbt-unplugged.txt` (scenario `thunderbolt`, `tbt.sh`) | Type-C partners and alternate modes, every USB4/Thunderbolt router's sysfs attributes, and from debugfs each router's and adapter's configuration space, with a device in and after it's out | `drivers/apple/acio` root-router bring-up (header, capability list, Apple capability, adapter types), `drivers/usb4` |

Only those text files are imported, after sanitizing: MAC and Bluetooth addresses, serial numbers, chip IDs, partition UUIDs and identifying device-tree properties are removed. The binary device tree and anything else stay on GODEEPDATA, outside the repository.

## How the RTKit trace works, and its limits

`setup.sh` reports which of these the running kernel allows; `MANIFEST` records it per capture.

- **kprobes (raw messages).** Probes on `apple_mbox_send` (`mbox_tx`, every AP → coprocessor message, named by its mailbox; kit 2, 2026-12-03), `apple_rtkit_send_message` (`rtkit_tx`, the AP's sends from drivers like macsmc) and `apple_rtkit_rx` (coprocessor → AP). `rtkit_tx` alone misses everything rtkit.c sends itself: the management handshake, buffer replies, the IOReport echo. Those calls were inlined (`apple_rtkit_management_send` and `apple_rtkit_ioreport_rx` aren't in `/proc/kallsyms` on 7.2.11), so **captures before kit 2 have no AP messages on endpoints 0x00–0x04 for any coprocessor** (none at all for the SSD). `capture.sh` and `trace.sh` write `mailboxes.tsv` (mailbox → coprocessor, from sysfs device links: the SSD's mailbox is `38f408000.mbox` for `393cc0000.nvme`), which the importer uses to file `mbox_tx` messages; a send both probes saw is kept once. On kernels with the SoC mailbox (`drivers/soc/apple/mailbox.c`) the received message comes by value (`msg0` in x1, `msg1` in x2, the RTKit in x3); on older ones (`drivers/mailbox/apple-mailbox.c`) by pointer, and the device name has to be guessed (files marked `-guessed`). The device name is read through `struct apple_rtkit`'s device pointer at two possible offsets; the importer keeps whichever reads as a device name.
- **At boot:** the same probes through the `kprobe_event=` kernel argument, which defines and enables them before userspace, with an 8 MiB-per-CPU buffer (`trace_buf_size`) that keeps its oldest events when full (`trace_options=nooverwrite`), so the handshakes survive the GPU's and DCP's steady traffic. That top-level buffer is the boot trace: `capture.sh boot` copies it, and `trace.sh` records into its own tracefs instance so it never clears it (until 2026-12-02 it did, which erased the boot trace whenever a trace ran first). This only works when the RTKit code is built into the kernel; if it's a module loaded from the initramfs, the boot probes can't attach (`setup.sh` says so) and the handshakes still come from the **suspend** scenario: every RTKit coprocessor sleeps and wakes, and the SSD's resume reboots its firmware from HELLO.
- **dynamic debug (events, not raw messages).** `rtkit.c`'s own debug lines: endpoints discovered, power-state transitions, syslog messages from the firmware. Always on with `--boot-trace`, and during `trace.sh`. Less complete, but the order of events is there.
- If `apple_rtkit_rx` was inlined (not in `/proc/kallsyms`), only dynamic debug is available.

Nothing in the kit unbinds the NVMe driver (Omarchy runs from that SSD) or the SMC.

## Hardware, what to record, and where it goes

In the order `NativeMac.md` works in. "Scenario" is a `scenarios.sh` step (`sh scenarios.sh NAME` runs one).

| Hardware | Linux driver (compatible) | Record | godeep driver | Use it for |
|---|---|---|---|---|
| **SMC** (power, battery, lid, power button, RTC, Wi-Fi power GPIO) | `macsmc` (`apple,t6000-smc`) | boot trace; scenarios `idle`, `lid`, `power-button`; `sensors.txt` | `drivers/apple/smc` | why godeep's INIT gets no HELLO (Phase 1): `rtkitdiff -dev smc` |
| **SSD** (ANS2 + SART) | `nvme-apple` (`apple,t6000-nvme-ans2`) | boot trace; scenario `suspend`; `nvme-*.txt` | `drivers/apple/ans`, `sart` | the reset/boot order, queues, the endpoint map fix of 2026-12-01 |
| **Interrupts** (AIC2) | `irq-apple-aic` | `interrupts-*.txt` (`LinuxCoverage.md`) | `drivers/apple/aic` | which lines to wire first (Phase 3) |
| **Display** (DCP) | Asahi's DCP DRM driver (`apple,t6000-dcp`) | boot trace; scenario `brightness`; `drm*.txt`, `backlight.txt` | `drivers/apple/dcp` | swap and brightness messages (Phase 6) |
| **Audio** (AOP, SIO, MCA, ADMAC, TAS2764, CS42L84) | `apple-aop`, `apple-sio`, `mca`, `apple-admac`, codecs | scenario `audio`; `alsa-*.txt` | `drivers/apple/{audio,sio,mca,admac}` | the SIO/AOP exchanges, codec setup (Phase 7) |
| **Wi-Fi / Bluetooth** (BCM4387 on PCIe) | `brcmfmac`, `hci_bcm4377`, `pcie-apple` | scenario `wifi`; `lspci.txt`, `wifi-dmesg.txt` | `drivers/broadcom/{brcmfmac,btbcm}`, `drivers/apple/pcie` | firmware files and order, PCIe bring-up (Phase 5) |
| **USB-C** (CD3217, ATC PHY, DWC3) | `tps6598x`, `atcphy`, `dwc3` | scenario `usb-c`; `typec.txt`, `lsusb.txt` | `drivers/apple/{cd321x,dwc3}` | port states, role switching |
| **Thunderbolt/USB4** (ACIO, NHI) | `thunderbolt_apple`, `thunderbolt` | scenario `thunderbolt` (needs a USB4 or Thunderbolt device): ACIO's RTKit boot in `rtkit.trace`, the connection manager's steps in `dmesg.txt`, `tbt-*.txt` | `drivers/apple/acio`, `drivers/usb4` | ACIO only starts with a device plugged in, so nothing at boot shows it |
| **Camera** (ISP) | `apple-isp` | scenario `camera` | `drivers/apple/isp` | ISP firmware messages |
| **GPU** (AGX) | `asahi` DRM (`apple,agx-t6000`) | boot trace (the GPU firmware's RTKit side) | `drivers/apple/agx` | after DCP; also build Mesa's `asahi_clc` on Omarchy (`AGX.md`) |
| **Power domains, clocks** (PMGR) | `apple-pmgr-pwrstate`, clocks | `pm_genpd_summary.txt`, `clk_summary.txt` | `drivers/apple/pmgr` | what each device needs powered |
| everything else | see `LinuxCoverage.md` | `bindings.tsv` | | gaps: compatibles Linux drives and godeep doesn't (PMP, for one) |

## Swapping out Linux drivers for Go userspace drivers

Beyond recording traces, Omarchy can also run `godeep`'s portable Go drivers directly against real M1 Pro hardware in Linux userspace — letting you iterate with `go run` in 1-second cycles instead of rebooting back and forth. Because `drivers/apple/*` take `mmio.Regs`, `dma.Allocator`, and Go channels (with no bare-metal build tags), a small Linux harness (e.g. `board/linuxuser` or `cmd/drvtest`) can unbind Linux's driver and drive the hardware from Go.

### Tier 1: Easy & immediate (MMIO-only / polled devices)

- **Targets:** **SMC + ASC/RTKit** (`NativeMac.md` Phase 1), **SPMI**, **FPWM** (keyboard backlight), **I²C**, **TMP103** sensors, **GPIO**, **SPI-HID**, **UART**.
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

### Tier 3: Bare-metal only (cannot be swapped in Linux userspace)

- **Targets:** **SMP (multi-core bringup)**, **AIC2 (EL1 IRQ/FIQ exceptions)**, **EL2→EL1 drop**, **`pgtable` MMU**.
- **Dev loop:** Adding `kexec` to `board/applem1` (`NativeMac.md` Phase 0.4) eliminates the reboot-through-iBoot loop for these.

### Gotcha: warm vs. cold hardware state

Linux's `pmgr` (power domains/clocks) and the Linux driver you just unbound may leave a device **already powered on, clocked, or with firmware loaded**. A Go driver that passes under Omarchy can still fail on a cold `godeep` boot if `godeep` is missing a `pmgr` enable or reset sequence. Even with that caveat, running Go drivers under Omarchy is a major win for nailing the **protocol** (RTKit, SMC, DCP, Wi-Fi, audio) before testing cold boot.

## Files

- `tools/omarchy/`: `lib.sh` (shared), `setup.sh`, `capture.sh`, `trace.sh`, `scenarios.sh`. POSIX sh. First real run on Omarchy 2026-12-02 (kernel 7.2.11, Omarchy for Mac boots Limine with its command line derived from `/etc/default/grub`); the fixes it needed are in the progress log. Not yet run on Omarchy: a full boot trace (`--boot-trace` across a reboot reached the kernel on 2026-12-02, but `trace.sh` then erased it; fixed, not yet re-run: `setup.sh --undo`, `--boot-trace`, reboot, `capture.sh boot` before anything else), the fixed device-name probe in a full scenario run (checked live only, by hand), and the `suspend` scenario. `make omarchy-ref` and `make test` have run on Omarchy (Go installed there 2026-12-02).
- `tools/linuxref/`: `all` (what `make omarchy-ref` runs), `import`, `rtkit`, `coverage`, `rtkitdiff`.
- `drivers/apple/asc`: `Mailbox.SetTrace` (the full trace under `godeep.rtkittrace`); `kernel/rtkit`: `ParseTrace`, `MatchMessage` (the trace format and comparison `rtkitdiff` uses).
- `kernel/dev`: `Manager.SetLog`, `Device.Logf`: drivers' trace lines, and every driver that fails or restarts, go to the kernel log.
- Shell: `rtkit [-o VOLUME:PATH] [DEV]`.
- Make: `omarchy-kit`, `linuxref`.
