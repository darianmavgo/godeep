# godeep progress, by driver and capability

Generated from `docs/progress.db` by `godev progress md`. **Don't edit this file**: change a row with `godev progress set` (`docs/Progress.md` is rewritten each time) and commit with `godev progress commit`. The append-only log before 2026-12-09 is `docs/TargetMyMacProgress.log`.

Times are local (`YYYY-MM-DD HH:MM`, or a day). **Started**: work on it began. **Parallels**: first seen working on Parallels. **Native**: confirmed by a native boot of the Mac (a log, a photo, ssh). `n/a`: it can't run there. Empty: not yet.

93 capabilities of 64 drivers and subsystems: 35 confirmed native, 10 seen on Parallels.

## `apps/sh`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| AI agents claude, grok, antigravity (Omarchy-style) | 2026-12-09 18:36 |  |  | claude, grok, antigravity (gemini) and ai are shell builtins over pkg/ai: interactive chat with streamed replies, file/shell tools that ask before writing or running, chats kept in godeep.db ai.sessions; Super+A / Super+Shift+A / Super+Alt+A and the System Panel's AI section open each in a terminal. Host build, vet, nofakes and unit tests pass; not run on Parallels or the Mac yet, and no live API call made (needs credentials via ai sync on the target). |
| git over HTTPS: gh auth token in godeep.db (dev.git) | 2026-12-09 18:43 |  |  | gh auth login\|status\|logout keeps the GitHub token in godeep.db dev.git (view dev_git hides it); GH_TOKEN/GITHUB_TOKEN still win. Adds the helpers the git port called but never defined, so apps/sh builds again. Host tests: git round trip and hello-file pass; ls-remote against github.com not run here (no token on this machine). Not run on Parallels or the Mac. |

## `board/applem1/smp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 10 of 10 cores | 2026-11-27 11:37 | n/a | 2026-12-04 21:44 | smp: stable, TestSMP/TestSMPStress pass. Default on since 12-05. |

## `cmd/godev`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| progress table (docs/progress.db) | 2026-12-09 05:00 | n/a | n/a | Replaces the frozen TargetMyMacProgress.log: set, ls, md, message, commit; seeded with 78 rows from NativeMac.md, GUIProgress.md and git history. Commit tested in a scratch repo. |

## `drivers/apple/acio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Thunderbolt/USB4 routers | 2026-11-29 22:44 | n/a |  | Binds acio0..2; powers nothing without a USB4/TB cable. |

## `drivers/apple/admac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| audio DMA | 2026-11-29 22:01 | n/a |  |  |

## `drivers/apple/agx`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| UAT handoff, InitData, RTKit up | 2026-11-27 18:04 | n/a | 2026-12-07 20:24 | Ran about 54 s with no fault. On by default (godeep.noagx). |
| firmware init, first compute job | 2026-11-27 18:04 | n/a |  |  |

## `drivers/apple/aic`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IRQ/FIQ exceptions, WFI idle | 2026-11-26 16:28 | n/a |  | Not written yet; idle is WFE + timer event stream. |
| interrupt events (polled every 1 ms) | 2026-11-26 16:28 | n/a | 2026-11-26 |  |

## `drivers/apple/ane`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Neural Engine | 2026-11-29 22:52 | n/a |  |  |

## `drivers/apple/ans`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SSD (ANS2) RTKit and NVMe queues | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | APPLE SSD AP0512R, 103 reads, 320 writes, 17 flushes. |

## `drivers/apple/asc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| RTKit boot: nvme0, smc | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | Endpoint-map LAST bug fixed 12-01. |
| RTKit boot: sio, dcp0 | 2026-11-26 16:28 | n/a | 2026-12-07 20:24 | Needed dma.Bus (the DART) for their buffers. |

## `drivers/apple/audio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| speakers and mics | 2026-11-29 22:44 | n/a |  |  |

## `drivers/apple/cd321x`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB-C port controller | 2026-11-29 22:09 | n/a | 2026-11-26 |  |

## `drivers/apple/dart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IOMMU for coprocessor buffers (dma.Bus) | 2026-11-26 15:48 | n/a | 2026-12-07 20:24 |  |

## `drivers/apple/dcp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IOMFB at boot, desktop waits for it | 2026-11-28 21:56 | n/a | 2026-12-08 22:14 | IOMFB up at boot in 720 ms. |
| IOMFB start, display modes | 2026-11-28 21:56 | n/a | 2026-12-08 11:47 | IOMFB ready in 560 ms; 3456x2234 at 120/60/59.94/50/48/47.95 Hz. |
| RTKit up, firmware syslog | 2026-11-28 21:56 | n/a | 2026-12-07 20:24 |  |
| brightness (F1/F2, dcp brightness) | 2026-12-08 | n/a |  | Built 12-08 evening (Asahi nits to DAC tables). Not run on the Mac. |
| desktop swaps through dcp0 | 2026-11-28 21:56 | n/a | 2026-12-08 11:47 | 43 swaps all complete, 12 ms each. 12-08 22:14: 392 frames. |
| hardware cursor plane |  | n/a |  |  |
| vsync-paced presents (no tearing) |  | n/a |  | Plan: docs/mac/DCP.md section 5. |

## `drivers/apple/dp855`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| DP to HDMI bridge, external display | 2026-11-29 22:44 | n/a |  | Needs DCP. |

## `drivers/apple/dwc3`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB gadget CDC-NCM (dev station link) | 2026-11-26 15:48 | n/a |  | Never connected to another computer yet. |
| USB host: keyboards, sticks, Ethernet | 2026-11-26 15:48 | n/a |  | Nothing ever plugged in. |
| USB-C ports waiting for a cable | 2026-11-26 15:48 | n/a | 2026-11-26 |  |

## `drivers/apple/fpwm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| keyboard backlight | 2026-11-26 16:28 | n/a | 2026-11-26 | Ready on 11-26; kbdlight not exercised. |

## `drivers/apple/gpio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GPIO (keyboard, Wi-Fi power) | 2026-11-25 21:24 | n/a | 2026-11-26 |  |

## `drivers/apple/i2c`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| I2C (port controllers) | 2026-11-26 15:48 | n/a | 2026-11-26 |  |

## `drivers/apple/isp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| camera (ISP) boot | 2026-11-29 22:52 | n/a |  | Rewritten 12-04 after Asahi's isp-fw.c; boot only. |

## `drivers/apple/mca`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| audio output (MCA, ADMAC, amps, codec) | 2026-11-29 22:01 | n/a |  | On at boot, never seen working. |

## `drivers/apple/media`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| media engines | 2026-11-29 22:52 | n/a |  |  |

## `drivers/apple/pcie`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| PCIe links (Wi-Fi, Bluetooth) | 2026-11-28 10:30 | n/a | 2026-12-05 12:37 |  |

## `drivers/apple/pmgr`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| power domains | 2026-11-25 21:24 | n/a | 2026-11-26 |  |

## `drivers/apple/sart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SART for the SSD | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 |  |

## `drivers/apple/sio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SIO RTKit, shared buffer | 2026-11-29 22:01 | n/a | 2026-12-07 20:24 | SIO protocol v9. |

## `drivers/apple/smc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| battery, charger, lid, temperatures | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | lsdev: battery 100%, charger connected, lid open. |
| key reads | 2026-11-26 16:28 | n/a | 2026-12-02 22:21 | TB0T/Ts0P about 30 C, CLKM each second. |
| power off, power button | 2026-11-26 16:28 | n/a |  |  |

## `drivers/apple/spi`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SPI controller for the keyboard | 2026-11-25 21:24 | n/a | 2026-11-26 |  |

## `drivers/apple/spihid`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| internal keyboard (SPI-HID, polled) | 2026-11-25 21:24 | n/a | 2026-11-26 | 121/121 packets CRC-ok. screens/IMG_2342.JPG |
| trackpad pointer | 2026-11-25 21:24 | n/a |  | Multitouch mode on 2026-11-26; pointer not yet checked on screen. |

## `drivers/apple/spmi`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SPMI bus ready | 2026-11-26 16:28 | n/a | 2026-11-26 |  |

## `drivers/apple/tmp103`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| temperature sensors | 2026-11-29 22:01 | n/a |  |  |

## `drivers/apple/uart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| debug UART | 2026-11-29 22:01 | n/a |  |  |

## `drivers/apple/wdt`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| watchdog, reboot | 2026-11-25 20:04 | n/a | 2026-11-26 |  |

## `drivers/arm/pl011`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| serial console | 2026-11-25 22:10 |  | n/a | Parallels date not recorded yet. |

## `drivers/arm/pl031`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| RTC | 2026-11-25 16:53 |  | n/a | Parallels has an ACPI time device, not a PL031. |

## `drivers/arm/pl061`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GPIO | 2026-11-25 16:53 |  | n/a |  |

## `drivers/arm/smmuv3`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SMMUv3 IOMMU | 2026-11-26 16:58 |  | n/a |  |

## `drivers/bluetooth/hci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| encrypted HID mouse connection | 2026-12-03 08:38 |  | 2026-12-05 12:37 |  |
| mouse pointer motion | 2026-12-03 08:38 |  |  | No pointer motion in the 12-05 log. |

## `drivers/broadcom/brcmfmac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Wi-Fi join (WPA) and DHCP | 2026-11-29 22:01 | n/a | 2026-12-05 12:37 | wlan0 joined, CLM, TxCap, calibration; DHCP 192.168.4.44/22. |

## `drivers/broadcom/btbcm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Bluetooth firmware boot (BCM4387) | 2026-11-29 22:44 | n/a | 2026-12-05 12:37 |  |

## `drivers/hda`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| reset, capabilities, codec mask | 2026-11-29 20:07 | 2026-11-29 | n/a | No streams yet. |

## `drivers/nvme`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GODEEPDATA mounted, SQLite on it | 2026-11-25 22:10 | n/a | 2026-12-05 12:37 | vfs: mounted nvme0p5 on GODEEPDATA; TestSQLite pass; logd wrote godeep/log.txt. |

## `drivers/pci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| PCI bus scan | 2026-11-25 22:10 |  |  |  |

## `drivers/sdhci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SD card reader | 2026-11-26 16:42 |  |  |  |

## `drivers/simplefb`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| boot screen: logo and progress bar | 2026-12-09 10:00 |  |  | The Mac boots to a splash (logo, godeep, gradient bar with a gopher riding it, step names from init) instead of console text; ends on compositor Suspend, desktop DropSplash (DCP), EndSplash before the console shell, or a runtime fatal error; godeep.verbose keeps text. Host tests 50x race (picture, trickle, console handover, 32- and 30-bit). Not seen on the Mac: needs a native boot. |
| framebuffer as gpu.Display for the desktop | 2026-11-25 17:39 | 2026-11-28 08:37 | 2026-12-01 14:47 |  |
| framebuffer text console | 2026-11-25 17:39 | 2026-11-27 | 2026-11-25 19:15 | screens/IMG_2341.JPG |
| pointer select and paste | 2026-11-25 17:39 | 2026-11-27 |  |  |

## `drivers/usb/xhci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| xHCI host controller | 2026-11-26 09:51 |  |  |  |

## `drivers/usb4`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB4 tunnels | 2026-12-03 08:38 | n/a |  |  |

## `drivers/virtio/gpu`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 2D scanout, damage flushes | 2026-11-27 11:37 | 2026-11-27 11:37 | n/a |  |
| display follows the window size, Retina | 2026-11-27 11:37 | 2026-11-29 | n/a |  |
| hardware cursor plane | 2026-11-27 11:37 |  | n/a | Device accepts the commands (12-01 16:45); not yet seen in the Parallels window. |

## `drivers/virtio/mmio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| virtio-mmio transport | 2026-11-25 16:53 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/net`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| network device | 2026-11-26 12:05 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/p9`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 9P file sharing | 2026-11-26 12:05 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/pci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| virtio-pci transport | 2026-11-27 21:18 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/rng`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| entropy | 2026-11-26 12:05 |  | n/a | Parallels exposes no virtio-rng. |

## `drivers/xnufb`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| iBoot framebuffer fallback | 2026-12-04 22:56 | n/a |  |  |

## `kernel/font`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| anti-aliased text, glyph cache | 2026-11-28 08:37 | 2026-11-28 08:37 | 2026-12-01 14:47 |  |
| color emoji | 2026-11-28 08:37 | 2026-11-29 00:06 |  |  |
| symbols the font has draw as text, not emoji badges | 2026-12-09 05:45 |  |  | ✓ in JetBrains Mono now text (was a colour badge). Badge only for emoji with a sprite or no glyph in any font. CJK still the replacement glyph: no CJK font. |
| terminal font from godeep.db (JetBrainsMono Nerd Font) | 2026-12-09 05:30 |  |  | font.MonoFrom with Go Mono fallback; omarchystyle stores foot's font (fonts table, schema 13). Rendered from the real godeep.db on Omarchy: text, Nerd icons, fallback. Not yet on screen: needs make parallels / make native. |

## `kernel/gpu`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| vector toolkit, gpu demo | 2026-11-27 11:37 | 2026-12-01 16:14 |  | 129 fps at 1024x768 on 8 cores. |

## `kernel/klog`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| console tape: 32 MB UTF-8, saved as console.txt | 2026-12-09 10:00 |  |  | klog.Tape records all console output (escapes stripped, invalid UTF-8 replaced, oldest dropped 1 MB at a time); Mac and Parallels boards tee into it; logd saves godeep/console.txt (+ .prev) every 0.5 s until the disk is found, then every 5 s. Host tests 50x race. Not seen on a real boot yet. |

## `kernel/wm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| desktop: tiling, workspaces, bar, terminals | 2026-11-27 14:48 | 2026-11-28 23:20 | 2026-12-01 14:47 |  |
| style and wallpaper from godeep.db | 2026-12-08 22:58 |  |  | Omarchy's sheet and 12 pictures (7.1 MB) in godeep.db schema 12; read back on Omarchy at 3456x2234. Not yet on screen: needs make parallels / make native. |
| style sheets (.gss) | 2026-12-02 |  |  | Host tests only; not yet looked at. |
| top bar in the style's font with Nerd Font icons | 2026-12-09 06:48 |  |  | Bar text is the style's terminal font from godeep.db (JetBrainsMono Nerd Font); tray and power are icons when the font has them, words otherwise; tray pills lost their boxes (Omarchy look); labels ending in a wide icon are measured to its ink. Seen on host through the real GDL layout/paint/raster from the db style; not yet seen on Parallels or a native boot. |
| wallpaper screen copy (fast decode) | 2026-12-09 05:30 |  |  | omarchystyle stores NAME.screen.webp (lossy q90) covering 3456x2234; desktop decodes it first: 115 ms vs 691 ms on Omarchy for 0-liftoff.webp. Not timed on the Mac yet. |

## `net/netstack`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| DHCP, sshd listening | 2026-11-26 12:05 |  | 2026-12-05 12:37 | No remote client session in the log yet. |

## `pkg/gdl`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| state precedence: active over occupied | 2026-12-09 06:48 |  |  | Fixed: the active workspace (always occupied) was drawn as merely occupied and hover lost to every state; gdl.States is now weakest first. Test: TestStates with an active+occupied item. |

## `pkg/gioapp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Gio apps in godeep windows (CPU-drawn) | 2026-12-09 09:17 |  |  | Decided: Gio for apps, GDL for chrome. Fork third_party/gioui adds cpurender (rects, rounded rects, paths, strokes, clips, opacity, gradients, images, Material text and buttons; host tests 50x race); pkg/gioapp maps input/resizes and presents (translation host-tested); Cmd+D opens a demo in the desktop style. Builds for GOOS=godeep; kernel +4.7 MB. Not tested in a real window: needs a Parallels or native desktop run. |
| Gio demo by default at a native boot | 2026-12-09 09:36 |  |  | Board.Desktop: init runs kernel.NativeDesktop (desktop -g 1) on the Mac and under godeep.native; the demo opens after the boot's terminals so it is on top with the keyboard; Esc closes it (host test: also with the text field focused), Cmd+D reopens. Both kernels build. Not run yet: needs a native boot or Parallels godeep.native. |

## `pkg/gooutside`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| discovery | 2026-12-09 12:25 |  |  | Peers on one host see each other. Linux gives a shared UDP port's unicast and broadcast to only one socket, so NodeAlpha missed NodeBeta (TestGoShareLoopbackDiscovery). Beacons also go to 239.255.56.45, which every listener joins, and the socket no longer sets SO_REUSEPORT. go test -count=20 of that test passed, and pkg/gooutside plus tests/gooutside passed on this host. Not seen on Parallels or a native boot. |

## `pkg/hostipc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| protobuf | 2026-12-09 10:54 |  |  | Native UIs speak protobuf on the control plane. Requests, responses, resize, ui.listen, telemetry.subscribe and goshare.subscribe are protobuf (pkg/hostipc/hostipc.proto). tty.open, exec.run and dmesg.subscribe data frames stay raw bytes. Settings values in godeep.db stay JSON. Linux godeep-ui tests reported 15 passed, 0 failed on this Omarchy host. Swift and C# codecs compiled on Linux and matched proto.Marshal golden bytes. Go tests for pkg/hostipc and kernel hostipc passed. Mac GoDeep.app, iOS GoDeep.app and Windows GoDeepUI.exe were not built or run. Not seen on Parallels or a native boot. |

## `pkg/settings`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| pictures in godeep.db are WebP | 2026-12-09 06:10 | n/a | n/a | Rule: convert only when no worse and smaller. WebP kept as is; PNG to lossless WebP when smaller (all 3 here); JPEG kept (lossless WebP 4.6x bigger). Encoder github.com/deepteams/webp, chosen by benchmark (docs/os/StyleSheets.md). Screen copies lossy WebP q90. |
