# godeep on this Mac: what works, and the plan to finish

The single place for **native status** (MacBook Pro 14", M1 Pro, `t6000`, `J316sAP`, booted by GoBoot with `make native`). Full 1-to-1 built-in hardware table (including security hardware, generated from SQLite `docs/mac/hardware.db` and auto-updated on every native boot in `godeep.db`): [`Hardware.md`](Hardware.md). Hardware inventory, driver references and the boot path stay in [`TargetMyMac.md`](TargetMyMac.md); partitioning in [`PartitioningMac.md`](PartitioningMac.md); graphics layers in [`GUIProgress.md`](../os/GUIProgress.md). New dated facts go in the progress table (`godev progress set`, view [`Progress.md`](../Progress.md)). [`TargetMyMacProgress.log`](../TargetMyMacProgress.log) is the log before 2026-12-09 and is frozen.

Rules for this file: **✅ only from a native boot** (a photo in `screens/`, a log, or ssh output), with its date. **◐** built, never run on the Mac: not tested against real hardware (the host tests that existed used fakes and were deleted 2026-12-02; `docs/Testing.md`). **✗** ran on the Mac and failed. Parallels results never count here: Parallels runs `board/virt` (GIC, PSCI, virtio), not the Mac's hardware, and the QEMU rehearsal of the Mac image (`fakem1n1`) was removed on 2026-11-28.

Status as of **2026-12-09**. Testing is on real hardware only (no fakes since 2026-12-02); which packages are tested where: [`docs/Testing.md`](../Testing.md).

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
| 2026-12-05 12:37 | **10 of 10 cores**, `smp: stable`. **Wi-Fi** joined `patrick-eero`, DHCP `192.168.4.44/22`. **Bluetooth** HCI up and an encrypted HID mouse connected. **SSD** `nvme0p5` mounted, `TestSQLite` pass. `sshd` on `:22`, `gooutside` on `:5640` (no mTLS). Halt at 355 s. `sio` and `dcp0` still no HELLO. No remote login and no pointer motion in the log. Banner `godeep 0.1.0`, no git revision | `GODEEPDATA:/godeep/log.txt`, `nextboot-3-wifi.txt`, `nextboot-1-devices.txt` |
| 2026-12-08 11:47 and 22:14 | **DCP**: IOMFB up (560 ms, then 720 ms at boot) and the desktop drawn through `dcp0` (43 swaps, then 392 frames, swaps complete). Brightness is built and was not part of these boots | section 2, DCP row; [`DCP.md`](DCP.md) |
| 2026-12-09 | On `192.168.4.28`, up over 32 minutes: **GoOutside** (`udp :5640`) and **GoShare** (`udp :5644`) answered a Windows 11 dev station on Wi-Fi (`goshare ping` 25.5 ms over `lan-quic`; `hello-from-win11.txt` landed on `GODEEPDATA:/goshare`). `tailscale up` reached `controlplane.tailscale.com` and stopped on a wall-clock of 1970-01-01. The `latest` slot (`godeep/latest/Image.gz`) booted. `slot-a` / `slot-b` are built and not booted | section 2, Tailscale and boot-slot rows |
| 2026-12-14 12:09 | **AGX GPU compute shaders confirmed native on M1 Pro** (booted via GoBoot): `agx test` → `PASS: nop 1.482ms (stamp 0x300), seq32 256 words verified 1.332ms (stamp 0x400, gpu dt 0 ticks)` | `screens/IMG_2487.MOV` |

## 2. Status by subsystem

| Subsystem | Code | Native | Notes |
|---|---|---|---|
| m1n1 handoff, EL2→EL1, relocation, 4-level MMU, RAM at 1 TB | `board/applem1`, `kernel/pgtable` | ✅ 11-25 | |
| Boot breadcrumbs + previous boot's log after a warm reset (pstore) | `board/applem1/bootlog.go` | ◐ | shows in grey at the bottom of the screen and `ram:/bootlog.prev.txt` |
| Boot screen: logo + progress bar instead of console text; all console output in a 32 MB tape, saved as `GODEEPDATA:/godeep/console.txt` as soon as the disk is up | `drivers/simplefb/splash.go`, `kernel/klog/tape.go`, `kernel/logd.go` | ◐ | built 2026-12-09, host-tested, not seen on the Mac yet; `godeep.verbose` shows the text boot instead |
| Fault → panic of one Proc (page 0 unmapped, `FaultPanics`) | `arch/arm64`, runtime | ◐ | |
| Framebuffer console (m1n1's framebuffer, 3456x2234) | `drivers/simplefb` | ✅ 11-25 | 12-04 (4ed329e): much faster on the display. Wide fills, one paint per multi-line write, write-back map with a clean of only the bytes just written. Old ~160 ms/line not remeasured |
| Internal keyboard + trackpad (SPI-HID, polled) | `drivers/apple/{spi,spihid,gpio,pmgr}` | ✅ 11-26 | |
| Idle (WFE + timer event stream) | `board/applem1/idle*.go` | ✅ 11-26 | ~750 wake-ups/s; WFI needs real interrupts |
| Watchdog, `reboot` | `drivers/apple/wdt` | ✅ 11-26 | |
| SPMI, keyboard backlight | `drivers/apple/{spmi,fpwm}` | ✅ 11-26 (ready) | `kbdlight` not exercised |
| Desktop: wm, workspaces, terminals, bar, fonts, emoji | `kernel/wm`, `apps/sh/desktop.go` | ✅ 12-01 | today's menu/Tab/`clear`/UTF-8 changes not yet run natively |
| Safe mode (`make native SAFE=1`), `enable NAME` | `board/applem1/safemode.go`, `features.go` | ✅ 12-01 | 12-03: defaults follow Linux's bindings on this Mac: dcp, pcie, isp, ane on at boot (godeep.noNAME keeps one off); agx stays off until a boot shows the firmware up (the 12-01 reset was the UAT pages mapped non-cacheable; they are write-back now). 12-05 12:37 came up with `GOMAXPROCS=10` and `10 of 10 cores` on the first line (boot arguments not in the log). acio binds but powers nothing without a USB4/Thunderbolt cable |
| **More cores (SMP)** | `board/applem1/smp*.go` | ✅ 12-04 and 12-05 | 12-04 21:44, opt-in `godeep.smp`: 10 of 10, `smp: stable`, TestSMP/TestSMPStress pass, ran 7 min, sched max 268 ms. Cause of the earlier resets: a Normal-NC load of m1n1's spin table; those pages are now Normal WB (d374bc5). 12-05 12:37: `GOMAXPROCS=10` and `10 of 10 cores` from the first line, `smp: stable` at 20 s, both SMP tests pass, selftest sched max 918 µs (later `lsdev` max 5.243 ms). Boot arguments are not in that log. Policy is on by default (`smppolicy.go`); `godeep.nosmp` stays on one core; a previous boot that logged `smp: releasing` and never `smp: stable` stays on one core until `godeep.smp`. Diagnostics: [`SMPDebug.md`](SMPDebug.md) |
| **Interrupts (AIC2)** | `drivers/apple/aic` | ◐ | events polled every 1 ms; no IRQ/FIQ exceptions yet |
| **RTKit coprocessors (ASC mailbox)** | `drivers/apple/asc`, `kernel/rtkit` | ✅ 12-07 | 12-05 12:37: `nvme0` and `smc` reached ready. `sio` and `dcp0` still fail (no DMA allocator, then no HELLO). 12-01: endpoint-map reply bug fixed; mailboxes trace their last 16 messages into the error. 12-07: sio and dcp had no IOMMU for the buffers they ask for (sio crashlog, dcp IOReport): both now pass `dma.Bus`. 12-07 20:24 boot: `sio` ready (SIO protocol v9, shared buffer at bus 0x12534000), `dcp0` RTKit up with its firmware syslog in the log, no restarts; `TestRTKit` pass |
| **SMC**: power off, battery, lid, power button, RTC, Wi-Fi power GPIO | `drivers/apple/smc` | ✓ 12-02 boots, key reads work | 12-02 22:21: every message answered after the rtkit buffer fix; `TB0T`/`Ts0P` ≈ 30 °C, `CLKM` read each second. 12-05 12:37 `lsdev`: ready, battery 100%, charger connected, lid open, temps reported. Power off on `halt` and notifications: not checked yet |
| **Internal SSD (ANS2 + SART)**, GODEEPDATA, `godeep/log.txt` | `drivers/apple/{ans,sart}`, `drivers/nvme` | ✅ 12-05 (`GODEEPDATA`); ◐ `BOOTGODEEP1` fence | 12-05 12:37: `nvme0` ready (APPLE SSD AP0512R, 500 GB, RTKit v12, 103 reads, 320 writes, 17 flushes). `vfs: mounted nvme0p5 on GODEEPDATA:/`, `TestSQLite` pass, logd wrote `godeep/log.txt`. 12-09: `ans.Fence` now allows `BOOTGODEEP1` (`EFI system`, FAT32 label `BOOTGODEEP1`) alongside `GODEEPDATA` (`BasicDataFAT32`) and `logd` mounts `BOOTGODEEP1` so the `slot` builtin / self-hosted `make native` can update `m1n1/boot.bin` across the `slot-a` ↔ `slot-b` ring without touching macOS or Omarchy partitions (ring not yet booted natively). |
| Entropy from `/chosen` seeds | `board/applem1/rng.go` | ◐ | |
| USB-C host (DWC3, CD321x, I²C, DART, ATC PHY) → keyboards, sticks, Ethernet | `drivers/apple/{dwc3,cd321x,i2c,dart}`, `drivers/usb/xhci` | ◐ | ports reach "waiting for a cable" (11-26); nothing ever plugged in |
| USB-C gadget (the Mac as a network adapter for another computer) | `drivers/apple/dwc3/gadget.go`, `ncm.go` | ◐ | the dev station's link (`docs/mac/DevStation.md`): CDC-NCM for Windows 11's inbox UsbNcm; never connected to another computer yet |
| Boot slots: `slot-a` ↔ `slot-b` ring, `latest`, and `stable` | `pkg/bootslot`, `tools/m1n1boot`, `apps/sh/slot.go`, `cmd/godev/native.go`, `tools/omarchy/native.sh` | ◐ (`latest` booted 12-09; `slot-a`/`slot-b` built, pending boot) | 12-09: aurora `boot=` (`godeep/latest/Image.gz`) ran natively (`192.168.4.28`). Added `slot-a` ↔ `slot-b` A/B ring (`pkg/bootslot`, `slot` builtin, self-hosted `make native`, `native.sh -k a|b|next`) so each running slot targets the opposite slot cleanly; unit-tested with `memfs` and `tools/m1n1boot`, staged for next boot (`docs/mac/DevStation.md`). |
| GoBoot (m1n1 in Go): stage 1/2 loader | `cmd/goboot`, `board/goboot`, `pkg/goboot/*`, `tools/goboot` | ✅ stage 1 + stage 2 native 12-13; ◐ GPU/DCP/SIO/ISP/ACIO/ATC handoff staged | 12-13 19:23 & 21:14 (`GODEEPDATA:/godeep/log.prev.txt`, `log.txt`): full m1n1-free boot confirmed (`loader stage1=goboot-da5a9fe stage2=goboot-da5a9fe`) from iBoot → GoBoot stage 1 (`chainload=` from BOOTGODEEP1) → GoBoot stage 2 → godeep (10/10 cores, SMP stress, Display, VFS, SQLite passing; 110 min uptime). Since then (built & host-tested 50× `-race`, not yet tested against real Mac; needs native boot): ported kboot firmware version table (`13.5` etc.), live DART walker + `dart-disp0` lock for DCP/VRAM reserved regions, GPU UAT hand-off + t6000 fuse/power OPP math, SIO ASC segments + `sio-firmware-data`/`apple,sio-firmware-params` via `TopAllocator`, ISP ASC segments + `isp-heap`, ACIO/PCIEC/ATC PHY tunables + USB4 DROM UUID/CRC8 + t6000 ATC efuses, and `drivers/apple/pmgr` PMP report genpd wrapper unwrapping (`apple,t6000-pmp-v2-report-entry`). Still not ported: DCP mode set, proxy USB CDC-ACM gadget, hypervisor guest entry. |
| Network stack, DHCP, sshd, SFTP, debug server (`godeep.debughost` → `tools/logrecv`) | `net/netstack`, `apps/sshd`, `kernel/debugd.go` | ✅ DHCP 12-05 | 12-05 12:37: `netd` on `wlan0`, `192.168.4.44/22` from `192.168.4.1`, `sshd` listening on `:22`, `gooutside` on `udp :5640`, NTP corrected the clock. No client session is in the log. SFTP and `godeep.debughost` not shown. `TestNet` skipped before the join |
| Tailscale (`tsnet`), dual GoOutside (`:5640`), GoShare (`:5644`) | `net/netstack/stdnet_godeep.go`, `net/tailscale`, `pkg/gooutside`, `kernel/{gooutside,clock,autorun}.go`, `apps/sh/{tailscalecmd,goshare,target}.go`, `goos-godeep-goarch-arm64/src/runtime/{os_godeep,godeep/godeep}.go` | ✅ GoOutside+GoShare LAN 12-09; ◐ `tsnet` fix staged | 12-09 on `192.168.4.28` (`up 32m30s`+): `gooutside` (`udp :5640`) and `goshare` (`udp :5644`) verified live over Wi-Fi from Windows 11 (`DarianPC`), including `goshare ping` (`pong via lan-quic 25.5 ms`) and persistent file transfer (`hello-from-win11.txt` verified on `GODEEPDATA:/goshare`). Live `tailscale up --hostname godeep-mac` initialized `GODEEPDATA:/tailscale/5f6d616368696e656b6579.state`, resolved DNS, and reached `https://controlplane.tailscale.com/key?v=152`, where it exposed two real bugs: `runtime.walltime()` returned `1970-01-01` (failing `x509` cert validation) and `sh.report` dereferenced nil `env.TTY` on `gooutside exec` errors. Both fixes (`godeep.WallOffset` shifted by `kernel/clock` RTC/NTP sync — including inside the `ntpd` retry loop before Wi-Fi joins — plus `env.errOut()` guard), `clock.config` `date_format` (`yyyy-MM-dd hh:mm` saved in `godeep.db`), and OS-wide `cap.Clipboard` + Gio `Cmd+A/C/V` routing are host-tested and staged in `GODEEPDATA:/godeep/latest/Image.gz` (`f31d475`, without rebooting); completing live `tailscale up` login needs a reboot into that staged slot. |
| Native UI apps driving native (sshd forward to the IPC service, `localhost:5643`) | `apps/sshd` `forwardIPC`, `kernel/hostipc.go` | ◐ | works against godeep in Parallels (2026-12-07: GoDeep.app rendered every page from the VM). Not tested against real native yet: needs a native boot with this kernel and the Windows dev station's WPF app (`GODEEP_CONTROL=tcp://127.0.0.1:5643`, built there) over Wi-Fi |
| Debug UART | `drivers/apple/uart` | ◐ | |
| PCIe → Wi-Fi (BCM4387), Bluetooth, SD reader | `drivers/apple/pcie`, `drivers/broadcom/{brcmfmac,btbcm}`, `drivers/sdhci` | ✅ Wi-Fi and Bluetooth 12-05 | 12-05 12:37: `wlan0` joined `patrick-eero` (CLM, TxCap, calibration, then DHCP). `bt0` read BAR2 at `0x5c1000000`, booted `brcmbt4387c2-apple,madagascar-u.bin`, and connected an encrypted HID mouse (MX Master 3S, battery 90% in `lsdev`). The log does not show pointer motion or a remote login. The 12-04 image died at clmload ioctl 263, and that day's BAR2 fault loop was a different image. SD: empty slot, `mmc0` CMD55 failed. Details: [`WiFi.md`](WiFi.md) |
| Display coprocessor (DCP): brightness, vsync, page flips | `drivers/apple/dcp` | ◐ IOMFB + desktop on dcp0 12-08 | 12-08 11:47 boot: IOMFB ready in 560 ms, the desktop drew through dcp0 (43 swaps, all complete, 12 ms each), silicon ran on it. Since 12-08 evening (built, not run on the Mac): IOMFB starts at boot (`godeep.noiomfb` keeps it down) and the desktop waits for it (`gpu.Pending`, at most 3 s) instead of settling on xnufb; brightness through the swap's backlight value (`iomfb/backlight.go`, Asahi's MIT-licensed nits→DAC tables), shell `dcp brightness [NITS|+N|-N]`, F1/F2 in the desktop. 12-08 22:14 boot: IOMFB up at boot in 720 ms and the desktop drew on dcp0 (392 frames, all swaps complete). Since 22:50 (built, not run on the Mac): the boot goes straight to the desktop, which opened `notes` beside the first terminal on workspace 1 (Notes removed 2026-12-11); `nextboot` is gone (`checkup` is a read-only device summary). Earlier, 12-08: IOMFB written for firmware 13.5 (`drivers/apple/dcp/iomfb`: transport, callback table, TimingElements parser, swap encoder; driver side `display.go`: map_reg/map_physical into the DCP DART above the DMA window, allocate_buffer, piodma and display-pipe DART on godeep's tables, swaps) and the shell `dcp` command (`dcp up`, `dcp modes`, `dcp mode N`, `dcp swap`, `dcp notch ruler`); nextboot step 6/7 runs them. **Not tested against real DCP**: needs a native boot and nextboot; host tests cover encoders, layouts and the device-tree reading only. 12-07 20:24: RTKit boots on the Mac (firmware lines `dcp0: fw: ... LACS_ERROR: DCP took too long to respond to LAS stats`, harmless until IOMFB runs). Before that: the 12-07 19:26 boot failed on endpoint 4's IOReport buffer (no IOMMU given to RTKit); now `dma.Bus` (the DART maps the DMA window linearly) and the firmware's syslog goes to the log (`dcp0: fw: ...`). Plan for IOMFB, to a bar beside the notch: [`DCP.md`](DCP.md). The made-up swap protocol (endpoint 0x25) is removed: the real one is IOMFB on endpoint 0x37 (SET_SHMEM, then tagged calls/callbacks in shared memory; system EPIC on 0x20 first), not written. Linux's traffic: `testdata/linuxref/20261202-215842-boot/rtkit/dcp.boot.trace`. The boot framebuffer stays the display |
| Audio (MCA, ADMAC, amps, codec, mics), SIO | `drivers/apple/{mca,admac,audio,sio}` | ◐ on | on at boot, never seen working. SIO ✗ 12-02 "no HELLO"; rewritten 12-02 after Linux's apple-sio.c and its trace on this Mac (cold boot, firmware regions in both DARTs, real message layout, params, shared buffer), not tested on the Mac yet; SIO DMA transfers not implemented. 12-04: sio "stopped: killed" with the cause dropped; RTKit errors now reach the log and restart the driver. Codec (CS42L84): reset GPIO released and real 16-bit registers since 12-04, probe only |
| Temperature sensors, DP→HDMI bridge, media engines | `drivers/apple/{tmp103,dp855,media}` | ◐ on | |
| GPU (AGX) | `drivers/apple/agx` | ✅ compute shaders native 12-14 12:09 | 12-07 20:24 (`enable agx`): UAT handoff answered, TTB1 0x103fff78000, InitData built, RTKit up; ran ~54 s with no fault. On by default since (`godeep.noagx`). 12-08 11:47 (`nextboot-5-agx.txt`): "firmware initialized", power loop running, HwDataA and Globals match the calibration blobs. 12-14 12:09 (`screens/IMG_2487.MOV`, GoBoot): Stage 3–4 compute pipeline (`EventManager`, `ComputeQueue`, `RunCompute`, 4-op `microseq`, CDM/USC/G13 ISA encoders, 4 GiB USC shader heap, outer-shareable `TLBI`) confirmed native on real M1 Pro silicon: `agx test` → `PASS: nop 1.482ms (stamp 0x300), seq32 256 words verified 1.332ms (stamp 0x400, gpu dt 0 ticks)`. Stage 5 (tiler/3D render) next. |
| Thunderbolt/USB4 host routers (ACIO) | `drivers/apple/acio`, `drivers/usb4`, `drivers/apple/dwc3` (PHY USB4 mode, CD321x data status) | ◐ | 12-03 rewritten after Linux's `thunderbolt/apple.c`: binds `apple,t6000-usb4-acio` as acio0..2, powered only while its port reports a USB4/TB3 partner; per cable: PHY USB4 mode → power → CIO reset → M3 RTKit (M3 mailbox) → tunables → NHI DART + control ring 0 → root router enumerated, Apple cable info written. Protocol (packets, CRC32C, DROM, cable info) host-tested, incl. this Mac's DROMs; config tested on this Mac's real DTB. **Not tested against real ACIO; needs a USB4 or Thunderbolt device on a port, and there is none here (12-03): parked.** With a plain USB device the port reads the CD321x and stays on USB, as Linux does (checked live on Omarchy 12-03). Missing: connection manager past the root router (no devices, no PCIe/USB3/DP tunnels), pinctrl, interrupts (polled) |
| Camera (ISP), Neural Engine | `drivers/apple/{isp,ane}` | ◐ | ISP rewritten 12-04 after Asahi's isp-fw.c (it is not RTKit: coproc start, GPIO magic-number boot, IPC channel table); boot only, no command processor or capture; not tested on the Mac. ANE: the invented queue at engine offset 0 is gone. Bring-up follows Aurora `ane_tm_enable` (Eileen Yoon): after the FDT power domains read ACTIVE, the first engine access is TM_TQ_EN at +0x2000c (OR bit 12 onto the readback and keep every other bit, including bit 13), then the eight queue priorities and IRQ enables `0x4000000` and `0x6`, then TM_STATUS and TM_ERROR1..3 are logged. The SET block is not mapped. No task is submitted. Not tested against this M1 Pro; needs a native boot. `godeep.noane` keeps ane0 off |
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

As of 2026-12-09, phase 1 (SMC reads, the SSD, GODEEPDATA, SQLite, `log.txt`), phase 2 (10 cores, on by default), phase 5's Wi-Fi DHCP, and the desktop-through-DCP part of phase 6 have landed. Section 2 has the evidence. The steps below keep the original order, with those exits noted where a boot already met them.

### Phase 0: make every boot report itself (the loop)

Today each native boot ends in phone photos of a screen. Fix that first.

1. ◐ **Autorun `selftest` on the Mac** (built 2026-12-01). init runs the autorun itself, not typed into the console (before, a normal boot's desktop swallowed the typed autorun, so it never ran); since 2026-12-09 its chains run alongside the desktop instead of before it and it ends with `selftest`, whose lines also go to `dmesg` and `godeep/log.txt`. `TestRTKit` fails with each coprocessor's error and last mailbox messages. Back on macOS, `make check-native` (or `LOG=FILE`) reads that log as go test results: the selftest report, failed drivers, and the RTKit traces against Linux's (`docs/Testing.md`). Still to add: `TestUSBPorts`, `TestAIC`.
2. **Get logs off the Mac without the SSD**: plug a USB stick formatted FAT32 labelled `GODEEPDATA`. dwc3 + xHCI + `logd` already write `godeep/log.txt` there. Exit: the log is readable in macOS after a godeep boot. This is also the first real test of the USB-C host stack.
3. **Network on a cable**: a USB-C Ethernet adapter (CDC NCM/ECM, e.g. RTL8153) on the same router as the other computer, which runs `tools/logrecv` (`godeep.debughost=IP:5642`) and ssh. Exit: `ssh root@<mac>` runs `lsdev` and `dmesg`.
4. **kexec on `board/applem1`** (board/virt has `kexec.go`): push a new image over SFTP and jump to it, keeping m1n1's device tree. Exit: one Mac boot, many kernels.

### Phase 1: RTKit (SMC and the SSD)

The 12-05 12:37 boot reached ready on `smc` and `nvme0` and mounted GODEEPDATA. `sio` and `dcp0` still stop with no HELLO. The ASC mailbox is still the base of DCP, SIO, AGX, ISP and ANE.

0. ◐ **Found by reading Linux and m1n1 (2026-12-01):** godeep set LAST on every endpoint-map reply, so the firmware stopped after the first page: exactly the SSD's "2 sent / 2 received" stall. Fixed. The 12-05 boot started the SSD (`nvme0` ready, `nvme0p5` mounted, `TestSQLite` pass). The log does not record which change caused that. SMC key reads were already working on 12-02; 12-05 reports battery, charger, lid and temps. `sio` and `dcp0` still have no HELLO.
1. **Get a reference trace on this exact Mac**: boot Omarchy (Asahi Linux, already installed), where the SMC and NVMe drivers work, and record their RTKit exchange; then compare it message by message with godeep's (`godeep.rtkittrace`). Built 2026-12-02: the kit, the importer, replay tests and `rtkitdiff`, step by step in [`UseOmarchy.md`](UseOmarchy.md). The traces recorded before kit 2 (2026-12-03) miss every AP message on endpoints 0x00–0x04; why, and the loop as it stands: [`DriverDevLoop.md`](DriverDevLoop.md).
2. Check the known suspects against that trace: the ASC CPU start (`CPU_CONTROL` run bit, what m1n1 leaves running), mailbox A2I/I2A control and empty flags (single 32-bit accesses), the IOP power-state handshake order, endpoint map paging, and the ANS2 reset sequence (`ps_ans2`) versus leaving iBoot's firmware running.
3. Exit: `lsdev smc nvme0` both ready; `halt` powers off; the SSD's GPT lists; **GODEEPDATA mounts from the SSD**; `selftest SQLite` prints `(fat32)`; `godeep/log.txt` appears in macOS. 12-05 12:37: `smc` and `nvme0` ready, GODEEPDATA mounted, `TestSQLite` pass, `godeep/log.txt` on the volume, log ends `godeep: halt`. Whether `halt` powered the machine off is not a separate line in that log.

### Phase 2: all cores

1. `enable smp` in safe mode with the 12-01 TPIDR_EL1 fix. If it still restarts: release one core at a time (`enable smp1`), with breadcrumbs per core in pstore.
2. Exit: `selftest SMP` 10 cores, `burn 10` steady for a minute; then make SMP the default. 12-04 21:44 and 12-05 12:37 both passed `TestSMP` and `TestSMPStress` on 10 cores. `burn 10` is not in either log. The 12-05 boot started at `GOMAXPROCS=10`; its boot arguments were not recorded.

### Phase 3: real interrupts

1. AIC2 as a true `irq.Controller`: IRQ and FIQ exceptions on EL1, the timer FIQ, per-core IPIs for wake-ups (instead of event-stream polling).
2. Exit: idle wake-ups drop from ~750/s to near the timer rate; keyboard and mailbox latency measured; WFI idle.

### Phase 4: power, sensors, input polish

SMC notifications (power button, lid, AC), battery percent in the bar, `kbdlight`, `tmp103` readings, RTC wall time. Lid closed → backlight off. Exit: each shows in `lsdev` and the desktop bar.

### Phase 5: network without cables

1. Wi-Fi: SMC GPIO powers the slot → pcie (on by default) → BCM4387 probe → firmware from GODEEPDATA (`make wififw` copies it; needs Phase 1) → `wifi join SSID PASS` (`WiFi.md` W2–W5). Exit: DHCP and ssh over Wi-Fi. 12-05 12:37 met DHCP (`192.168.4.44/22` on `patrick-eero`) and `sshd` was listening. No SSH client session is in the log.
2. Bluetooth HCI came up on that same boot (encrypted HID mouse). The SD slot was empty and `mmc0` failed CMD55.

### Phase 6: display (DCP)

`enable dcp`: RTKit display endpoint, `swap_submit` of the desktop's surface, vsync channel, brightness. Exit: the desktop presents through DCP at the panel's refresh; brightness keys work; falls back to simplefb if DCP fails. 12-08: IOMFB starts at boot and the desktop's swaps go through `dcp0` (392 frames at 22:14, all complete). Brightness (`dcp brightness`, F1/F2) and vsync-paced presents are built and have not been confirmed on the Mac.

### Phase 7: audio and USB

Speakers and headphones through MCA/ADMAC/TAS2764/CS42L84 (a `play` command and a test tone); USB 3 on the ATC PHY, hubs on the SuperSpeed side, role switching from CD321x.

### Phase 8: GPU and the rest

AGX stage by stage (`AGX.md`). 12-08 11:47: "firmware initialized" and the power loop running (`nextboot-5-agx.txt`); on by default (`godeep.noagx`). No compute job yet. After that: DP855 external displays, ISP, ANE, ACIO tunnels.

## 5. Working rules for native work

- Boot the **default image** first; if it fails, **safe mode** and `enable` one feature at a time. Never two new risky drivers in one boot.
- Every native result goes into the progress table the same day (`godev progress set DRIVER CAPABILITY --native "YYYY-MM-DD HH:MM"`, `docs/Progress.md`), and this file's tables get updated from it.
- Port from Asahi Linux / m1n1 for this machine's device tree only; no fallbacks for other SoCs.
- Note which toolchain and commit built each image (the banner shows the version).
