# godeep on Parallels Desktop

The arm64 godeep Image (the same `bin/godeep-arm64/godeep-virt.img` Parallels boots) runs
under Parallels Desktop 27 on this Mac, on all of the VM's cores, with a
framebuffer console (USB keyboard and trackpad through the VM window), a
serial console, and the network: DHCP on Parallels' shared network, ssh/scp
from the Mac straight to the VM's address, the internet through Parallels'
NAT (DNS, NTP, HTTPS). First booted 2026-11-27 on Parallels Desktop 27.0.3
(VM firmware 27.1.0 (58756)).

```
make parallels-setup   # once: boot disk, serial socket, boot order on the VM (PD_VM=GoDeep)
make parallels         # build, copy to the boot disk, (re)start the VM
nc -U bin/parallels/serial.sock   # serial console (the shell is on the VM window too)
make ssh-parallels [CMD='"lsdev net0"']   # ssh to the VM's address (from Parallels' DHCP leases)
make check             # boot, then every Parallels functionality test (same as make check-parallels)
```

Needs a Parallels license (trial is fine; `prlctl` needs Pro), `brew install
lld mtools`, and an arm64 VM of type "Other" with **4 GB of RAM** (board/virt
uses RAM 0x40000000-0x13fffffff, see below). The VM's own disk can stay.

Measured (4 cores, M1 Pro host): `burn 1 5` 2374 MB/s, `burn 4 10` 8841
MB/s (3.7x), the VM process at 4.0 host cores during it; idle about 16% of a
host core (Parallels HVF: ~2%; not investigated).

## How it boots

Parallels has no `-kernel`: a VM always starts in its UEFI firmware (EDK2
style), which describes the machine with ACPI only. So:

- **`tools/efiboot`** is a UEFI application (`BOOTAA64.EFI`, freestanding
  C, `clang --target=aarch64-windows` + `lld-link`; ~450 lines with `efi.h`).
  It reads `\godeep.img` and `\parallels.dtb` from its own FAT volume,
  copies the Image to its link address (RAM + `text_offset` = 0x4000f000,
  claimed with `AllocateAddress`), fills the tree's framebuffer from GOP,
  exits boot services, cleans and invalidates all 4 GB of RAM to the point
  of coherency, turns the MMU and caches off and jumps with x0 = tree: the
  Linux arm64 boot protocol, what Parallels' `-kernel` does. Without
  `\godeep.img` it is a **probe**: CPU registers, memory map, GOP,
  Parallels' config mailbox, PCI bus 0, every ACPI table summarized, and
  hex-dumped on the SPCR UART (see [Re-deriving](#re-deriving-the-tree)).
- **`tools/efiboot/mkdtb`** writes the device tree from what the ACPI tables
  say (`kernel/fdt.Builder`). The framebuffer cells are placeholders
  (`0xfbfb000N`) the loader replaces with GOP's values; the rest is fixed
  per VM configuration (`-cpus`, `-mem`).
- **The boot disk** is a Parallels *plain* disk (`prl_disk_tool create`):
  the `.hds` inside the `.hdd` bundle is a raw image, so `mformat`/`mcopy`
  write it directly (whole-disk FAT32, no partition table; the firmware
  accepts it).

## What the VM has (Parallels 27.1, from its ACPI tables)

| | Parallels arm64 VM | godeep uses |
|---|---|---|
| CPU | EL1 (no EL2), MIDR 0x410f0000, MPIDR 0..N-1 (Aff0) | yes |
| RAM | 0x40000000 + VM size, one range (UEFI: ACPI NVS at 0xffff0000) | 0x40000000-0x13fffffff: identical to Parallels (`board/virt`) `-m 4G` |
| PSCI | over **SMC** (FADT arm_boot_flags = compliant, not HVC) | CPU_ON, SYSTEM_OFF |
| GIC | v3: GICD 0x02010000, GICR 0x02500000 (0x20000 per core), GICv2m MSI frame 0x02250000 | yes (no MSI) |
| Timer | generic timer, 24 MHz, virtual timer PPI 27 | yes (idle governor) |
| UART | PL011 COM1 0x02110000 (GSI 32, the SPCR console), COM2-4 0x02220000-0x02240000 | COM1 = serial0 |
| Display | UEFI GOP 1024x768 BGRX at 0x20000000 (3 MB); DSDT GPU0 `PRL4005` (Parallels video). With `--video-adapter-type virtio`: virtio-gpu PCI 00:0a `1af4:1050`, GOP at 0x10000000 | GOP as simple-framebuffer until `gpu0` (virtio-gpu, the window's size) is up |
| PCI | ECAM 0x02300000, bus 0 only; windows 0x02400000 (1 MB), 0x10000000 (256 MB); BARs firmware-assigned | scanned (no drivers bound yet) |
| PCI devices | 00:01 Intel HDA (`drivers/hda`, 2026-11-29: reset + capabilities and codec mask in `lsdev`; no streams yet), 00:02 Intel EHCI, 00:03 NEC xHCI `1033:0194`, 00:05 virtio-net **legacy** `1af4:1000` (BAR0 memory, MSI-X), 00:09 Parallels tools `1ab8:4000` | — |
| Platform devices | AHCI `PRL4010` 0x02140000 (GSI 34); virtio-mmio (`LNRO0005`) slots for net/balloon/GPU at 0x021c0000.. (enabled per the mailbox) | — |
| Config mailbox | 0x02100000: MVER RAM CPUM MUSB MUFS MAHC VRAM MSER MHDA GPU LOON TOOL NET MTPM MPCI FLGS MGIC PINT MINT (DSDT `MBOX`); `_STA` methods read it | read by the probe |
| RTC | ACPI000E time/alarm device at 0x02121000 (not a PL031) | no (clock starts at 1970) |
| Power button | ACPI GED (GSI 48, 117) | no: `halt` uses PSCI; `prlctl stop --kill` |
| RNG | no EFI_RNG_PROTOCOL, no virtio-rng | DRBG seeded from the counter (insecure, as board/applem1) |

On this VM config (net0 virtio, USB 3.0 on) the mailbox has NET = 0 and
MPCI = 3: the NIC is the legacy virtio-pci function, not virtio-mmio.

## Kernel changes (all in board/virt; Parallels unchanged)

- `board/virt/early.go`: Hwinit1 takes the UART, GIC, RTC (absent = none),
  PSCI conduit and framebuffer from the tree with the allocation-free
  `fdt.ScanEarly` (which gained `GICD`/`GICR`, `RTC` and `PSCI`). The
  defaults stay Parallels (`board/virt`)'s. GIC addresses are variables now.
- `board/virt/mmu.go`: a framebuffer below RAM is mapped Normal
  non-cacheable (as Device memory, Go's stores fault); Hwinit0 also points
  the UART at the tree's before anything can print.
- `board/virt/psci*.go`: CPU_ON over SMC when the tree says so.
- The console UART's IRQ and the framebuffer console come from the tree.

## Gotchas found

- **A guest access to an address nothing answers stops the VM** (not a
  data abort): Parallels aborts with `PRL_ERR_VM_MONITOR`. So does any
  exception taken before godeep installs its vectors (it goes to the stale
  UEFI vectors: `UEFI-exception-NULL`). Nothing may touch Parallels' addresses
  (PL011 0x09000000, PL031) on this board: everything comes from the tree.
- **Debugging:** `~/Parallels/GoDeep.pvm/parallels.log` has the full
  register dump of an abort (ELR, ESR, FAR, X0-X30, LR); symbolize with an
  unstripped build: `go build` without `-s -w`, then `go tool addr2line`.
  The first Parallels boot died this way: `pgtable.Add` rejected an
  out-of-order region and the error path concatenated a string before the
  heap existed.
- `prlctl capture VM --file x.png` screenshots the VM window.
- Closing the VM window suspends it by default, and a suspended VM can't be
  reconfigured: parallels-setup sets `--on-window-close keep-running`.
- The first serial port works (a forum report said ttyAMA0 stays silent
  under Linux; not so here).

## Network

Whatever adapter type the VM is given (`virtio`, `e1000`, `e1000e`, `rtl`),
an arm64 VM gets the same NIC: PCI 00:05, legacy virtio-net `1af4:1000`
(the config mailbox keeps the virtio-mmio NIC slots off). godeep drives it
with `drivers/virtio/pci` (the legacy transport: an 8/16/32-bit register
block in BAR0, `mmio.NarrowRegs`; one page-aligned block per queue,
`vmmio.NewLegacyQueue`) under the same virtio-net driver as Parallels'
virtio-mmio (`net.PCIDriver`; 10-byte header without VERSION_1). Polled
(2 ms busy / 20 ms idle): INTx isn't routed. Host-tested against a legacy
device model that flags any access of the wrong width
(`drivers/virtio/pci/legacytest`).

Parallels' shared network: the VM gets 10.211.55.x from Parallels' DHCP
(10.211.55.1 is gateway and DNS); the Mac is 10.211.55.2 on `bridge100`
and reaches the VM directly, so sshd needs no port forwarding.
`/Library/Preferences/Parallels/parallels_dhcp_leases` maps the VM's MAC to
its address (make ssh-parallels). The first attempt once failed with "No
route to host" and an incomplete ARP entry on the Mac; with a fresh address
the Mac resolved the VM at once, so it looked like a stale entry, not a
guest problem.

## Two profiles: parallelsmax and parallelsnative (2026-11-28)

**Since 2026-11-29 there is one target:** `make parallels` boots with what
was parallelsmax's profile (host cores - 2, ~62% of RAM, `max` mode, Retina,
`--faster-vm on --pmu-virt on`) and `check-parallels` runs the merged checks.
`parallelsnative` no longer exists; `make parallels BOOTARGS=godeep.native`
gives its boot policy at the max profile's cores. The history below is kept.

| | `make parallels` | `make parallelsmax` | `make parallelsnative` |
|---|---|---|---|
| Purpose | everyday | everything godeep can do in Parallels without starving the host | the most relevant test short of the Mac |
| vCPUs | `PD_CPUS` (4) | host cores - 2 (8 on this Mac; macOS keeps 2) | 10, like the M1 Pro |
| Cores running at boot | all | all | **1**; `enable smp` (or `godeep.smp`) starts the rest |
| Autorun + desktop | no | no | the Mac's (`kernel.NativeAutorun`, `DesktopAutorun`); `godeep.nodesktop` skips it |
| Display mode asked for | firmware's | `max` | `3456x2234` (the Mac's panel) |
| Retina video (`--high-resolution`) | off | on | on |
| Network, ssh | on | on | on; `godeep.nonet` turns it off |
| Bootargs | `BOOTARGS` | `BOOTARGS` | `godeep.native` + `BOOTARGS` |
| Check | `check-parallels` | `check-parallelsmax`: 8 cores, `burn 8` uses 8.0 host cores, Go compiler (`go version`/`build`/`run`/`test` over 9P), desktop with 2 terminals | `check-parallelsnative` (over ssh: the desktop owns the console): GOMAXPROCS=1, `enable` says smp off, `term1` up, `enable smp` gives 10 cores |

All three passed on 2026-11-28. How it works:

- `make parallels` now passes `BOOTARGS` to `mkdtb -bootargs` (`/chosen/bootargs`).
  board/virt reads them (`kernel/fdt.HasArg`, shared with the Mac board).
- `parallels` sets the VM's cores to match the tree every time: a tree with
  more cores than the VM makes `CPU_ON` fail.
- `PD_MODE` writes `\godeep.mode` on the boot disk. efiboot lists the GOP
  modes on the serial port and sets the requested one (`max`, or the
  closest to `WxH`).
- `godeep.native` (board/virt `NewBoard`): SMP off, the Mac's autorun typed
  into `consoleIn`, a note in the banner. The `features` device offers
  `smp` on every board/virt boot (`enable smp` starts `startSMP` once, at run
  time).

**Limits found:**

- **GOP's display is 1024x768** (its only mode, with either adapter); the
  real size comes after boot from the virtio-gpu (next section).
- **RAM stays 4 GB**: board/virt's map is fixed at 0x40000000-0x13fffffff
  (ParallelsImitateNative.md §4.6).
- **10 vCPUs on a 10-core host** is fine while godeep idles (WFI). A
  10-core `burn` in parallelsnative takes the whole host for its duration.
  parallelsmax's cap (cores - 2) is the safe maximum for load.

## Parallels vs the Mac image on Parallels (2026-11-28)

The same checks were run on both: `make check-parallels` (which now also
runs `enable` and a `desktop` and screenshots it into
`bin/parallels/desktop.png`) and `make check-applem1` (the Mac image on
Parallels `sbsa-ref` through `tools/fakem1n1`). They're two different kernels.
Parallels boots the `board/virt` Image. fakem1n1 boots
`bin/godeep-arm64/godeep-applem1.img`, the image `make native` installs on the Mac.
Both passed.

| | Parallels (board/virt) | Parallels sbsa-ref + fakem1n1 (board/applem1) |
|---|---|---|
| Speed | Hypervisor.framework, native | TCG (sbsa-ref needs EL3), emulated |
| Entry | EL1, from tools/efiboot (UEFI) | EL2 with VHE (E2H=1) from the m1n1 stand-in, dropped to EL1 |
| Device tree | static, from mkdtb (transcribed ACPI): 3 board devices + PCI | m1n1-style, Apple nodes: 22 devices from the tree, 25 in all |
| Cores at boot | all (4): PSCI `CPU_ON`, GIC SGIs | **1**: SMP is off by default on the Mac image |
| `enable` | "this board has no optional features" | `smp` and `agx`; `enable smp` releases 10 of 10 cores at run time |
| GPU | none (Parallels' virtio-gpu not enabled) | no AGX node in fakem1n1's tree: `enable agx` says "no GPU in the device tree" |
| Desktop | started by hand (`desktop`), or by check-parallels | starts from autorun (`godeep.nodesktop` skips it) |
| Framebuffer | GOP 1024x768 x8r8g8b8: desktop at scale 1 | 3456x2234 x2r10g10b10: same desktop, larger window, same theme |
| Keyboard/pointer | USB (xHCI: HID boot keyboard, tablet, mouse) | PL011 serial only. The SPI keyboard path runs over preloaded RAM pages, so you can't type through it |
| Interrupts | GICv3; UART in irq mode | AIC2 polled every 1 ms; no GIC |
| Idle | WFI + virtual timer | WFE + event stream every 66 µs; under TCG it barely sleeps (~280k wake-ups/s; ~1,500/s on the Mac) |
| Network | legacy virtio-net over PCI, DHCP, ssh to 10.211.55.x | none (the Mac needs a USB Ethernet adapter) |
| Entropy | none yet (no RNG device) | 72 bytes of /chosen seeds |
| After boot | 14.8 MiB heap, 57 goroutines (network, sshd, 4 cores) | 2 MiB heap, 30 goroutines |

What each one can tell you: Parallels is the fast loop for anything above
the board (shell, desktop, wm, network, SMP scheduling on real
virtualization). fakem1n1 is the only rehearsal of the Mac's boot path
(m1n1 handoff, EL2/VHE drop, spin-table release, Apple device tree,
fault screen). Neither one exercises the Mac's own hardware: AGX, the SPI
keyboard's timing, the SSD, or what m1n1 really leaves in the caches. A
failure seen only on the Mac lies in that gap.

Gotcha: `prlctl stop --kill` does nothing to a **suspended** VM, and
`prlctl start` then *resumes* the old kernel instead of booting the new
image (the checks passed against a stale kernel until `enable` came back
"command not found"). `make parallels` now resumes a suspended VM before it
kills it.

## The display follows the window: virtio-gpu (2026-11-29)

`make parallels` gives the VM `--video-adapter-type virtio` (`PD_VIDEO`).
That adapter is a modern virtio-gpu on PCI (00:0a, `1af4:1050`, class
030000, BARs firmware-assigned: BAR0 video memory with GOP's framebuffer at
0x10000000, BAR4 the virtio structures). godeep drives it with
`drivers/virtio/pci` (`modern.go`: capabilities, common configuration,
notify) under `drivers/virtio/gpu` (`PCIDriver`, polled), published as
`gpu0`. The host reports the VM window's size, in device pixels (3456x2168
full screen on the 16" MacBook Pro), and raises `VIRTIO_GPU_EVENT_DISPLAY`
whenever it changes; the driver polls the config every 200 ms, re-reads the
display info and tells `gpu.Resizer` watchers. The compositor (`wm`)
rebuilds its screen at the new size and retiles; terminals follow their
window (`vt.Term.Resize`, the tty's size); the desktop rescales (2x on
Retina, `scaleFor`: 18x38 px cells, a 56 px bar) and picks the GPU over
GOP's console (`settleDisplays` waits up to 3 s for it at boot).

What Parallels 27.1 needs, each found by a failing boot:

- **Keep the firmware's BARs.** `drivers/pci` used to re-place every BAR
  from the window's start, which put the sound card's registers over GOP's
  live framebuffer: the next console write stopped the VM. Firmware-assigned
  BARs now stay; a display controller that's decoding is never turned off,
  and its video memory BAR isn't sized (that would stop the framebuffer).
- **Rings at the device's queue size.** Parallels ignores a smaller
  `queue_size` and runs its 256-entry ring regardless: with 64-entry rings
  the 65th command went to a slot we never filled (a hang after ~27
  frames). The transport reads the size back and builds rings to match.
- **Page-aligned rings.** With 16-byte-aligned rings the first command is
  never answered.
- **Queue address and enable registers read back as 0**: no read-back check
  is possible.
- **`RESOURCE_ATTACH_BACKING`'s memory entries in their own descriptor**
  (RenkuOS #567; the same Parallels build).
- **Transfers of whole rows only** (`TRANSFER_TO_HOST_2D` of full-width
  bands; the compositor presents just the damaged rows: a full Retina frame
  is ~25-100 ms, a typed line a few).

`lsdev gpu0` shows the size, surfaces, flushes, resizes, the slowest command
and the last error. Not yet right: **windowed** mode. `prlctl capture` of a
VM in a window (2284x1418 here) returns a tiled, squashed image with macOS
window chrome in it, so pdlook's `present` check fails there and what the
window itself shows is unchecked. Full screen (the default `PD_VIEW`) is
checked and matches.


**Quitting the desktop (Cmd+Q).** Cmd+Q opens a quit screen: Return/S shuts down, R restarts, C (or Cmd+Q again) leaves for the console, Esc stays. Once virtio-gpu has the screen, Parallels no longer shows the firmware framebuffer the console draws into, so quitting used to leave the desktop's last frame frozen on screen. Now `conmirror` (started by initd) mirrors the console onto gpu0 as its *background* (`gpu.Backgrounder`), scaled up by a whole factor and centered. The background shows whenever no program's surface does (`drivers/simplefb/mirror.go`).

## Visual feedback: part of `make parallels` (2026-11-29)

After booting, `make parallels` runs `tools/pdlook` (`LOOK=0` skips it; the
`check-parallels*` targets do), which plays a scenario (`tools/pdlook/scenarios/*.look`) on the
desktop and, at each `shot:`, keeps three views of the screen: Parallels'
(`prlctl capture`), the guest's composed frame and the guest's scene (the
shell builtin `look png` / `look state` over ssh). The running desktop serves
these on the ipc port `desktop` (`programs/sh/lookcmd.go`, `wm.Manager.Inspect`
/ `Snapshot`); `look key|type|click` inject synthetic input the same way, so
scenarios don't depend on host keyboard focus. The desktop itself is started
over the serial console (an ssh session's processes die with it).

Checks compare those views: blank or fault frames, the guest frame against
Parallels' (presentation bugs), window geometry, every terminal cell against
the pixels (missing glyphs, ink in blank cells, grids bigger than their
window), `expecttext:` assertions, golden frames (`APPROVE=1`), and panics on
the serial console. The report is `bin/parallels/look/latest/report.md`; the
`look` skill (`.claude/skills/look`) tells Claude to run it after visual
changes and read the PNGs. A full `desktop` run takes about 10 s.

Its first run found two bugs: the tty line editor drops UTF-8 input
(`kernel/tty/tty.go` inserts only bytes 0x20–0x7e, so typed or pasted
é → 漢字 😀 vanish), and terminals keep the full-screen grid when tiled, so
long lines run past the window's edge (the desktop never resizes `vt`/tty
to the tile).

## Not done (by size)

- **Disk**: AHCI (platform, `PRL4010`): a new driver. Files can come in
  over the network (`mount9p`) once there is one.
- RTC (`ACPI000E` registers unknown; NTP sets the clock once the network
  is up), power button (GED), RNG.
- The tree is static per VM configuration (cores, RAM); efiboot could
  check MADT's core count against it.

## Re-deriving the tree

If a Parallels update changes the hardware, boot the probe (delete
`godeep.img` from the boot disk, or `mdel -i .../*.hds ::/godeep.img`),
point serial0 at a file (`prlctl set VM --device-set serial0 --output
FILE`), and rebuild the tables (`brew install acpica`):

```
python3 - FILE <<'EOF'   # TABLE SIG ADDR LEN / H hex... / END  ->  SIG.dat
import sys
cur=None
for l in open(sys.argv[1], errors="replace"):
    l=l.strip()
    if l.startswith("TABLE "): cur, data = l.split()[1], b""
    elif l.startswith("H ") and cur: data += bytes.fromhex(l[2:])
    elif l == "END" and cur: open(cur+".dat","wb").write(data); cur=None
EOF
for f in *.dat; do iasl -d $f; done   # APIC.dsl (MADT) FACP GTDT MCFG SPCR DSDT ...
```

## Sources

- The probe's dump of this VM's ACPI tables (above).
- RenkuOS, [virtio_pci: legacy registers in a memory BAR (#560)](https://github.com/RenkuOS/Source/pull/560) and [virtio_gpu: attach backing as Parallels Desktop expects (#567)](https://github.com/RenkuOS/Source/pull/567): the legacy virtio-net, and a virtio-gpu descriptor quirk (Parallels' virtio-gpu wasn't enabled on this VM).
- Parallels developer guide: [virtual serial port](https://docs.parallels.com/parallels-desktop-developers-guide/command-line-interface-utility/manage-virtual-machines-from-cli/virtual-machine-configuration-tasks/device-management/virtual-serial-port).
