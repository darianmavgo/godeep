# godeep on this Mac: what works, and the plan to finish

The single place for **native status** (MacBook Pro 14", M1 Pro, `t6000`, `J316sAP`, booted by m1n1 with `make native`). Hardware inventory, driver references and the boot path stay in [`TargetMyMac.md`](TargetMyMac.md); partitioning in [`PartitioningMac.md`](PartitioningMac.md); graphics layers in [`GUIProgress.md`](../os/GUIProgress.md). Dated facts go in the append-only [`TargetMyMacProgress.log`](../TargetMyMacProgress.log) (`tools/progress-log.sh`).

Rules for this file: **✅ only from a native boot** (a photo in `screens/`, a log, or ssh output), with its date. **◐** built, never run on the Mac: not tested against real hardware (the host tests that existed used fakes and were deleted 2026-12-02; `docs/Testing.md`). **✗** ran on the Mac and failed. Parallels results never count here: Parallels runs `board/virt` (GIC, PSCI, virtio), not the Mac's hardware, and the QEMU rehearsal of the Mac image (`fakem1n1`) was removed on 2026-11-28.

Status as of **2026-12-01**. Testing is on real hardware only (no fakes since 2026-12-02); which packages are tested where: [`docs/Testing.md`](../Testing.md).

## 1. The native boots so far

| Date | What happened | Evidence |
|---|---|---|
| 2026-11-25 | First boot: m1n1 → godeep at EL2, shell text on the built-in display. No input | `screens/IMG_2341.JPG` |
| 2026-11-26 | Internal keyboard types into the shell (SPI-HID, 121/121 packets CRC-ok), trackpad multitouch on, WFE idle, watchdog armed | `IMG_2342` |
| 2026-11-26 evening | Shell, keyboard, idle (50.7% idle, 748 wake-ups/s), watchdog, SPMI, keyboard backlight ready, the three USB-C ports waiting for a cable. **✗ SMC** and **✗ SSD (ANS2)**: RTKit handshake never finished | `IMG_2343..2346` |
| 2026-11-27 | **Hung before the shell** (first build with SMP + ANS2 reset every boot); watchdog reset → iBoot recovery screen | log entry 2026-11-27 14:52 |
| 2026-11-27 evening | Looped on the boot icon, no godeep output | `IMG_2348..2351` |
| 2026-11-28 → 12-01 | SMP and AGX made opt-in; safe mode (`godeep.safe`) added | progress log |
| 2026-12-01 morning | Goroutine dump on screen: `drv/nvme0` blocked in `rtkit.Boot`, a USB-C port looping in `dwc3.resetAssert`; AGX handoff crash → risky drivers opt-in again | `IMG_2367..2371` |
| 2026-12-01 afternoon | **Desktop runs natively** (wm, terminals, bar, fonts on the m1n1 framebuffer). Safe-mode run: **✗ `enable smp`** force-restarts the Mac; **✗ SSD** "RTKit deadline exceeded, 2 sent / 2 received"; **✗ SMC** "INIT sent, nothing back"; no network (nothing plugged in) | `IMG_2372..2381`, `screens/text-*.txt` |

## 2. Status by subsystem

| Subsystem | Code | Native | Notes |
|---|---|---|---|
| m1n1 handoff, EL2→EL1, relocation, 4-level MMU, RAM at 1 TB | `board/applem1`, `kernel/pgtable` | ✅ 11-25 | |
| Boot breadcrumbs + previous boot's log after a warm reset (pstore) | `board/applem1/bootlog.go` | ◐ | shows in grey at the bottom of the screen and `ram:/bootlog.prev.txt` |
| Fault → panic of one Proc (page 0 unmapped, `FaultPanics`) | `arch/arm64`, runtime | ◐ | |
| Framebuffer console (m1n1's framebuffer, 3456x2234) | `drivers/simplefb` | ✅ 11-25 | 12-04 (4ed329e): much faster on the display. Wide fills, one paint per multi-line write, write-back map with a clean of only the bytes just written. Old ~160 ms/line not remeasured |
| Internal keyboard + trackpad (SPI-HID, polled) | `drivers/apple/{spi,spihid,gpio,pmgr}` | ✅ 11-26 | |
| Idle (WFE + timer event stream) | `board/applem1/idle*.go` | ✅ 11-26 | ~750 wake-ups/s; WFI needs real interrupts |
| Watchdog, `reboot` | `drivers/apple/wdt` | ✅ 11-26 | |
| SPMI, keyboard backlight | `drivers/apple/{spmi,fpwm}` | ✅ 11-26 (ready) | `kbdlight` not exercised |
| Desktop: wm, workspaces, terminals, bar, fonts, emoji | `kernel/wm`, `apps/sh/desktop.go` | ✅ 12-01 | today's menu/Tab/`clear`/UTF-8 changes not yet run natively |
| Safe mode (`make native SAFE=1`), `enable NAME` | `board/applem1/safemode.go`, `features.go` | ✅ 12-01 | 12-03: defaults follow Linux's bindings on this Mac: dcp, pcie, isp, ane on at boot (godeep.noNAME keeps one off); agx stays off (its handoff crashed a boot). 12-04: SMP is on at boot too (GOMAXPROCS = cores that come up), not yet booted that way. acio binds but powers nothing without a USB4/Thunderbolt cable. Not yet booted this way |
| **More cores (SMP)** | `board/applem1/smp*.go` | ✅ 12-04 with `godeep.smp` | 12-04: **on by default**, `GOMAXPROCS` = cores that come up (`smppolicy.go`). Not yet booted as the default. `godeep.nosmp` stays on one core; `godeep.smp=N` caps; a previous boot that logged `smp: releasing` and never `smp: stable` stays on one core until `godeep.smp`. 12-04 21:44: **first normal boot with SMP that worked** (still opt-in): 10 of 10 cores run Go, `smp: stable`, TestSMP/TestSMPStress pass, ran 7 min. Cause of the resets: a Normal-NC load of m1n1's spin table; those pages are now mapped Normal WB (d374bc5). /sched/latencies max 268 ms to look into. Earlier: 12-03: SMP at boot (with preemptibleloops + `godeep.Retake`) black-screened two boots, then a watchdog reset; never reached logd. Diagnostics: [`SMPDebug.md`](SMPDebug.md) |
| **Interrupts (AIC2)** | `drivers/apple/aic` | ◐ | events polled every 1 ms; no IRQ/FIQ exceptions yet |
| **RTKit coprocessors (ASC mailbox)** | `drivers/apple/asc`, `kernel/rtkit` | ✗ | the common failure under SMC and the SSD. 12-01: endpoint-map reply bug fixed (explains the SSD's stall), unverified; mailboxes now trace their last 16 messages into the error |
| **SMC**: power off, battery, lid, power button, RTC, Wi-Fi power GPIO | `drivers/apple/smc` | ✓ 12-02 boots, key reads work | 12-02 22:21: every message answered after the rtkit buffer fix; `TB0T`/`Ts0P` ≈ 30 °C, `CLKM` read each second. Power off on `halt`, notifications, battery: not checked yet |
| **Internal SSD (ANS2 + SART)**, GODEEPDATA, `godeep/log.txt` | `drivers/apple/{ans,sart}`, `drivers/nvme` | ✗ 11-26, 12-01 | writes fenced to GODEEPDATA, on (`ssdWrites`) |
| Entropy from `/chosen` seeds | `board/applem1/rng.go` | ◐ | |
| USB-C host (DWC3, CD321x, I²C, DART, ATC PHY) → keyboards, sticks, Ethernet | `drivers/apple/{dwc3,cd321x,i2c,dart}`, `drivers/usb/xhci` | ◐ | ports reach "waiting for a cable" (11-26); nothing ever plugged in |
| USB-C gadget (the Mac as a network adapter for another computer) | `drivers/apple/dwc3/gadget.go`, `ncm.go` | ◐ | the dev station's link (`docs/mac/DevStation.md`): CDC-NCM for Windows 11's inbox UsbNcm; never connected to another computer yet |
| Boot slots: stable (kernel in `m1n1/boot.bin`) and latest (aurora m1n1 `boot=` loads it from GODEEPDATA) | `tools/m1n1boot`, `tools/omarchy/native.sh` | ◐ | 12-03: built, dry-run on the real partitions; aurora's `boot=` and m1n1 leaving ANS running are not tested on this Mac yet (`docs/mac/DevStation.md`) |
| Network stack, DHCP, sshd, SFTP, debug server (`godeep.debughost` → `tools/logrecv`) | `net/netstack`, `apps/sshd`, `kernel/debugd.go` | ◐ | works on Parallels; needs a NIC on the Mac |
| Debug UART | `drivers/apple/uart` | ◐ | |
| PCIe → Wi-Fi (BCM4387), Bluetooth, SD reader | `drivers/apple/pcie`, `drivers/broadcom/{brcmfmac,btbcm}`, `drivers/sdhci` | ◐ | Wi-Fi: driver only probes (`WiFi.md`). Bluetooth: `btbcm` (port of `hci_bcm4377.c`, 2026-12-03): on the 12-03 10:52 native boot the OTP read through BAR0 worked, then the first BAR2 read (boot stage, 0x5c2600454) faulted, every restart; cause unknown (same config writes as Linux; Linux puts BAR2 at 0x5c1000000, below BAR0). It now reads BAR2 with the fault caught, logs which offsets read, and retries once without the FLR; needs the next native boot. 12-04: still faulting at 0x5c2400000; BARs are now placed largest first, which reproduces Linux's layout on this Mac (BT BAR2 at 0x5c1000000), not yet booted. Wi-Fi 12-04: clmload ioctl timed out. 12-05: msgbuf, the doorbell, and the WPA2 `join` iovar are ported from Linux v6.12 and host-tested as byte layouts; not booted. SD: an empty slot now waits for a card. The host stack above it (LE + BR/EDR, `docs/os/Layout.md`) runs against this controller through Linux's HCI user channel |
| Display coprocessor (DCP): brightness, vsync, page flips | `drivers/apple/dcp` | ◐ off | `enable dcp`. 12-04 boot: "dart attach: locked by the boot loader"; locked DARTs now take our tables in iBoot's L1 (as Linux), not tested on the Mac |
| Audio (MCA, ADMAC, amps, codec, mics), SIO | `drivers/apple/{mca,admac,audio,sio}` | ◐ on | on at boot, never seen working. SIO ✗ 12-02 "no HELLO"; rewritten 12-02 after Linux's apple-sio.c and its trace on this Mac (cold boot, firmware regions in both DARTs, real message layout, params, shared buffer), not tested on the Mac yet; SIO DMA transfers not implemented. 12-04: sio "stopped: killed" with the cause dropped; RTKit errors now reach the log and restart the driver. Codec (CS42L84): reset GPIO released and real 16-bit registers since 12-04, probe only |
| Temperature sensors, DP→HDMI bridge, media engines | `drivers/apple/{tmp103,dp855,media}` | ◐ on | |
| GPU (AGX) | `drivers/apple/agx` | ✗ 12-01 | handoff crash; off (`enable agx`) |
| Thunderbolt/USB4 host routers (ACIO) | `drivers/apple/acio`, `drivers/usb4`, `drivers/apple/dwc3` (PHY USB4 mode, CD321x data status) | ◐ | 12-03 rewritten after Linux's `thunderbolt/apple.c`: binds `apple,t6000-usb4-acio` as acio0..2, powered only while its port reports a USB4/TB3 partner; per cable: PHY USB4 mode → power → CIO reset → M3 RTKit (M3 mailbox) → tunables → NHI DART + control ring 0 → root router enumerated, Apple cable info written. Protocol (packets, CRC32C, DROM, cable info) host-tested, incl. this Mac's DROMs; config tested on this Mac's real DTB. **Not tested against real ACIO; needs a USB4 or Thunderbolt device on a port, and there is none here (12-03): parked.** With a plain USB device the port reads the CD321x and stays on USB, as Linux does (checked live on Omarchy 12-03). Missing: connection manager past the root router (no devices, no PCIe/USB3/DP tunnels), pinctrl, interrupts (polled) |
| Camera (ISP), Neural Engine | `drivers/apple/{isp,ane}` | ◐ | ISP rewritten 12-04 after Asahi's isp-fw.c (it is not RTKit: coproc start, GPIO magic-number boot, IPC channel table); boot only, no command processor or capture; not tested on the Mac |
| Touch ID / SEP, NOR flash | — | won't build | |

## 3. What "complete" means

godeep is a usable OS on this Mac when a normal boot (not safe mode) gives:

1. **all 10 cores** and **real interrupts** (AIC2 IRQ/FIQ, WFI idle);
2. the **internal SSD**: GODEEPDATA read/write, the kernel log on it, `selftest` (including `TestSQLite` on fat32) passing;
3. **power**: `halt` powers off, power button, lid, battery level, keyboard backlight, temperatures;
4. **network without cables**: Wi-Fi joins WPA2 and sshd answers; USB-C Ethernet as the fallback;
5. **display through DCP**: brightness keys, vsync-paced desktop; the boot framebuffer only as a fallback;
6. **audio out** through the speakers and headphone jack;
7. **USB-C host** for keyboards, sticks, hubs and Ethernet (USB 3 where the PHY allows);
8. a **dev loop without photos**: logs and `selftest` results come back over the network or the SSD, and new kernels arrive without a reboot through iBoot.

The GPU (AGX), external displays, camera, Neural Engine and Thunderbolt tunnels come after that, in that order. Touch ID never.

## 4. The plan

Order is by leverage: each phase unblocks the ones after it. One risky change per native boot; anything that can be tested on the host is, first.

### Phase 0: make every boot report itself (the loop)

Today each native boot ends in phone photos of a screen. Fix that first.

1. ◐ **Autorun `selftest` on the Mac** (built 2026-12-01). init now runs the autorun before the desktop (before, a normal boot's desktop swallowed the typed autorun, so it never ran) and it ends with `selftest`, whose lines also go to `dmesg` and `godeep/log.txt`. `TestRTKit` fails with each coprocessor's error and last mailbox messages. Back on macOS, `make check-native` (or `LOG=FILE`) reads that log as go test results: the selftest report, failed drivers, and the RTKit traces against Linux's (`docs/Testing.md`). Still to add: `TestUSBPorts`, `TestAIC`.
2. **Get logs off the Mac without the SSD**: plug a USB stick formatted FAT32 labelled `GODEEPDATA`. dwc3 + xHCI + `logd` already write `godeep/log.txt` there. Exit: the log is readable in macOS after a godeep boot. This is also the first real test of the USB-C host stack.
3. **Network on a cable**: a USB-C Ethernet adapter (CDC NCM/ECM, e.g. RTL8153) on the same router as the other computer, which runs `tools/logrecv` (`godeep.debughost=IP:5642`) and ssh. Exit: `ssh root@<mac>` runs `lsdev` and `dmesg`.
4. **kexec on `board/applem1`** (board/virt has `kexec.go`): push a new image over SFTP and jump to it, keeping m1n1's device tree. Exit: one Mac boot, many kernels.

### Phase 1: RTKit (SMC and the SSD)

Both fail at the same place, which is also the base of DCP, SIO, AGX, ISP and ANE: the ASC mailbox and RTKit handshake. Highest-leverage fix in the tree.

0. ◐ **Found by reading Linux and m1n1 (2026-12-01):** godeep set LAST on every endpoint-map reply, so the firmware stopped after the first page: exactly the SSD's "2 sent / 2 received" stall. Fixed; not tested against real hardware yet (the next normal boot shows whether the SSD now starts). The SMC never sends HELLO at all, so it has a different cause: steps 1–2.
1. **Get a reference trace on this exact Mac**: boot Omarchy (Asahi Linux, already installed), where the SMC and NVMe drivers work, and record their RTKit exchange; then compare it message by message with godeep's (`godeep.rtkittrace`). Built 2026-12-02: the kit, the importer, replay tests and `rtkitdiff`, step by step in [`UseOmarchy.md`](UseOmarchy.md). The traces recorded before kit 2 (2026-12-03) miss every AP message on endpoints 0x00–0x04; why, and the loop as it stands: [`DriverDevLoop.md`](DriverDevLoop.md).
2. Check the known suspects against that trace: the ASC CPU start (`CPU_CONTROL` run bit, what m1n1 leaves running), mailbox A2I/I2A control and empty flags (single 32-bit accesses), the IOP power-state handshake order, endpoint map paging, and the ANS2 reset sequence (`ps_ans2`) versus leaving iBoot's firmware running.
3. Exit: `lsdev smc nvme0` both ready; `halt` powers off; the SSD's GPT lists; **GODEEPDATA mounts from the SSD**; `selftest SQLite` prints `(fat32)`; `godeep/log.txt` appears in macOS.

### Phase 2: all cores

1. `enable smp` in safe mode with the 12-01 TPIDR_EL1 fix. If it still restarts: release one core at a time (`enable smp1`), with breadcrumbs per core in pstore.
2. Exit: `selftest SMP` 10 cores, `burn 10` steady for a minute; then make SMP the default.

### Phase 3: real interrupts

1. AIC2 as a true `irq.Controller`: IRQ and FIQ exceptions on EL1, the timer FIQ, per-core IPIs for wake-ups (instead of event-stream polling).
2. Exit: idle wake-ups drop from ~750/s to near the timer rate; keyboard and mailbox latency measured; WFI idle.

### Phase 4: power, sensors, input polish

SMC notifications (power button, lid, AC), battery percent in the bar, `kbdlight`, `tmp103` readings, RTC wall time. Lid closed → backlight off. Exit: each shows in `lsdev` and the desktop bar.

### Phase 5: network without cables

1. Wi-Fi: SMC GPIO powers the slot → pcie (on by default) → BCM4387 probe → firmware from GODEEPDATA (`make wififw` copies it; needs Phase 1) → `wifi join SSID PASS` (`WiFi.md` W2–W5). Exit: DHCP and ssh over Wi-Fi.
2. Then Bluetooth HCI up (pcie is on by default since 12-03), SD reader.

### Phase 6: display (DCP)

`enable dcp`: RTKit display endpoint, `swap_submit` of the desktop's surface, vsync channel, brightness. Exit: the desktop presents through DCP at the panel's refresh; brightness keys work; falls back to simplefb if DCP fails.

### Phase 7: audio and USB

Speakers and headphones through MCA/ADMAC/TAS2764/CS42L84 (a `play` command and a test tone); USB 3 on the ATC PHY, hubs on the SuperSpeed side, role switching from CD321x.

### Phase 8: GPU and the rest

AGX stage by stage (`AGX.md`), starting from the 12-01 handoff crash, only after DCP and RTKit are solid. Then DP855 external displays, ISP, ANE, ACIO tunnels.

## 5. Working rules for native work

- Boot the **default image** first; if it fails, **safe mode** and `enable` one feature at a time. Never two new risky drivers in one boot.
- Every native result goes into the progress log the same day (`tools/progress-log.sh`), and this file's tables get updated from it.
- Port from Asahi Linux / m1n1 for this machine's device tree only; no fallbacks for other SoCs.
- Note which toolchain and commit built each image (the banner shows the version).
