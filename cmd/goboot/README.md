# GoBoot

GoBoot is [m1n1](https://github.com/AsahiLinux/m1n1) ported to Go. m1n1 is the Asahi Linux boot loader that sits between Apple's iBoot and the OS. GoBoot runs on godeep's own `GOOS=godeep` runtime and targets one machine: this MacBook Pro (14-inch, M1 Pro, `t6000`, `J316sAP`).

**Status (2026-12-13): GoBoot stage 1 and stage 2 are both confirmed native on this Mac (`loader stage1=goboot-da5a9fe stage2=goboot-da5a9fe`, zero m1n1 in the godeep boot chain).** Phases 1–5 (entry, platform init, display/logo, payload walk, SSD `chainload=` and `boot=`, kboot DTB fixups and kernel hand-off) run natively into godeep with 10/10 cores, SMP stress, Display, VFS, and SQLite passing. Full kboot hardware hand-offs for DCP (live DART lookup + `dart-disp0` lock), GPU (UAT regions + t6000 fuses/OPPs), SIO (fwdata + params), ISP (segments + heap), and ACIO/PCIEC/ATC PHY tunables + USB4 DROM are now built and host-tested, pending next native boot. Remaining gaps: DCP mode set, proxy USB CDC-ACM transport, and hypervisor guest entry. See the [status table](#status).

## Contents

1. [Why](#why)
2. [The boot chain, before and after](#the-boot-chain-before-and-after)
3. [Building](#building)
4. [The image format](#the-image-format)
5. [Making a boot.bin](#making-a-bootbin)
6. [Installing](#installing), safest first
7. [Recovery](#recovery)
8. [Proxy and hypervisor](#proxy-and-hypervisor)
9. [Status](#status)
10. [Code map](#code-map)

## Why

On the Mac, godeep depends on everything m1n1 does before it runs: the device tree built from Apple's ADT, the CPU init ("chicken bits"), the spin tables the cores wait in, the framebuffer, the rng seeds, the Wi-Fi calibration, the GPU handoff, and loading the kernel from the SSD (`boot=`). Today that is C and Rust that godeep can neither see into nor change. GoBoot replaces it with Go that lives in this repository, builds with `make`, and shares code with the kernel: `kernel/adt`, `kernel/fdt`, `drivers/apple/*`, `drivers/simplefb`, `drivers/xnufb`.

## The boot chain, before and after

Today (`docs/mac/DevStation.md`):

```
iBoot ─▶ m1n1 stage 1          ─▶ m1n1 stage 2                 ─▶ godeep (EL2, x0 = DTB)
         kernelcache of the        BOOTGODEEP1:m1n1/boot.bin
         "godeep" APFS stub        + logo + DTBs + boot=/kernel
         (Asahi installer)         (tools/m1n1boot, pkg/bootslot)
```

With GoBoot, in two steps (see [Installing](#installing)):

```
step A:  iBoot ─▶ m1n1 stage 1   ─▶ GoBoot stage 2 ─▶ godeep
step B:  iBoot ─▶ GoBoot stage 1 ─▶ GoBoot stage 2 ─▶ godeep
                  (chainload=)      (boot= or an embedded kernel)
```

GoBoot keeps m1n1's contract on both sides, so every pairing works: m1n1 can chainload GoBoot, and GoBoot can chainload m1n1. That makes each step reversible on its own.

## Building

```sh
make goboot          # boot image only: bin/goboot/goboot.bin and bin/godeep-arm64/godeep-applem1.img. No deploy, no reboot
make goboot deploy   # build that image and deploy it in the latest boot slot (REBOOT=1 reboots; DRY=1 previews)
make goboot-ref      # optional: m1n1 sources into bin/ref/ (gitignored) for porting
godeep goboot info bin/goboot/goboot.bin
```

`make goboot` builds `./cmd/goboot` with the godeep toolchain (`GOOS=godeep GOARCH=arm64`, tags `tamago,goboot`), linked at `0x10280100000`. `tools/mkimage` turns that into an arm64 Image, and `godeep goboot wrap` puts the Image in GoBoot's raw image. It also builds the Mac kernel image, `bin/godeep-arm64/godeep-applem1.img`, and stops. `make goboot deploy` writes that pair into the latest boot slot. The toolchain must exist first: `make toolchain-godeep` (alias: `make goos-godeep-goarch-arm64`), as for the kernel.

`goboot info` checks and prints the header:

```
GoBoot raw image: entry 0x800, footprint 0x31c000 (payloads start there), flags 0x0
  Image at 0x4000, 0x316000 bytes with bss, linked at 0x102800ff000
  payloads: none (a bare image: nothing to boot; m1n1boot adds them)
```

## The image format

`pkg/goboot/image` defines the format. It follows m1n1's `src/start.S` and `src/chainload.h`:

| offset | contents |
|---|---|
| `0x0000` | reset page, 16 slots of `0x80` that park a core (`wfe; b .`). A core that resets before GoBoot sets its RVBAR lands here. GoBoot points every core's RVBAR at its own reset page in the DMA region (`board/goboot/smp.go`) before it starts them |
| `0x0800` | entry. iBoot (`kmutil --entry-point 2048`) and chainloaders jump here with `x0 = boot_args`. It is one branch to `0x4000` |
| `0x0808` | m1n1's load header: `AURALOAD`, version 1, flags, **footprint** (where payloads start, 16 KB aligned), run_base (0 in files) |
| `0x0840` | GoBoot block: `GOBOOT`, version, the Image's offset, size and link address |
| `0x4000` | the godeep arm64 Image. Its first instruction branches to `board/goboot`'s entry |
| footprint | payloads, as with m1n1: config lines (`chainload=`, `boot=`, `chosen.*=`), the logo, DTBs, gzip/xz kernels, initramfs, then 4 zero bytes |

At entry, `board/goboot/entry_arm64.s` does the following:

1. Checks that GoBoot's region (`DRAM + 10 GB`, 832 MB long) lies inside the RAM boot_args hands over and above `top_of_kernel_data`. If it doesn't, GoBoot parks and logs `!`.
2. Copies boot_args.
3. Records where it was loaded, because the payloads stay there.
4. Relocates to its link address.
5. Stays at **EL2**, with `HCR_EL2 = E2H|TGE|RW|API|APK` as in m1n1. Apple cores fix E2H at 1, so the runtime's `_EL1` register names reach the EL2 registers, and EL1 stays free for a guest.
6. Turns on the MMU and starts the Go runtime.

Each step appends a letter to GoBoot's boot log at `DRAM + 10 GB + 832 MB - 4 KB`, in `kernel/pstore`'s BootLog format: `E C A R H V X M G`. The log survives a warm reset. The next GoBoot boot prints the previous log, and godeep can read it too.

## Making a boot.bin

GoBoot embeds this Mac's clean `apple,j316s` device tree (`assets/dtb/j316s.dtb`) and GoBoot logo (`assets/logo/goboot.logo`), so `godeep goboot pack` builds a self-contained stage-2 `boot.bin` directly from `bin/goboot/goboot.bin` with no m1n1 or `/boot/efi/m1n1/boot.bin` needed:

```sh
# Storage boot= slot (latest, slot-a, slot-b): uses GoBoot's built-in DTB & logo
godeep goboot pack -goboot bin/goboot/goboot.bin \
    -boot "<GODEEPDATA PARTUUID>;godeep/latest/Image.gz;-;-" \
    -o bin/goboot/latest.bin

# Embedded kernel slot (stable): kernel gzipped inside boot.bin, built-in DTB & logo
godeep goboot pack -goboot bin/goboot/goboot.bin \
    -kernel bin/godeep-arm64/godeep-applem1.img \
    -o bin/goboot/stable.bin

godeep goboot info bin/goboot/latest.bin
```

None of these commands writes anywhere except `-o`. `make native` runs `goboot pack` automatically for all slots (`latest`, `slot-a`, `slot-b`, `stable`, `promote`).

## Installing

> **Read this first.** Both steps A and B have been confirmed native on this Mac (2026-12-13). macOS and Omarchy are not affected, and every step below can be undone from the startup picker and Omarchy (step A) or the godeep stub's recoveryOS (step B). Known gaps: GoBoot doesn't yet hand off the GPU (UAT), SIO/ISP firmware regions, or ATC/ACIO/PCIe tunables, so godeep features that rely on those need m1n1 for now. Start with step A: its undo is one command from Omarchy.

Ground rules, for both steps:

- Never write to the macOS container, the Omarchy stub, NOR flash or the Recovery partition. GoBoot only ever replaces files on **BOOTGODEEP1** (step A) or the custom boot object of the **godeep** stub (step B).
- Holding the power button at startup opens the startup picker. From there you can always get back to macOS or Omarchy.
- Keep a copy of whatever you replace, *before* you replace it.

### Step A: GoBoot as stage 2 (Asahi's stage 1 stays)

Stage 1 m1n1 in the godeep stub chainloads `m1n1/boot.bin` from BOOTGODEEP1. GoBoot goes into that file, using the boot slots godeep already has (`docs/mac/DevStation.md`).

On Omarchy:

```sh
# 1. Back up the current loader (it is also kept as godeep/stable.bin).
sudo mount /dev/disk/by-partlabel/bootgodeep1 /mnt
cp /mnt/m1n1/boot.bin ~/boot.bin.m1n1-backup

# 2. Build a GoBoot boot.bin from the current one (same payloads).
godeep goboot rebase -goboot bin/goboot/goboot.bin -o /tmp/goboot-latest.bin /mnt/m1n1/boot.bin
godeep goboot info /tmp/goboot-latest.bin    # must say "GoBoot" and list your DTB and boot= line

# 3. Install it as the latest slot's loader and make it active.
cp /tmp/goboot-latest.bin /mnt/godeep/latest.bin
cp /mnt/godeep/latest.bin /mnt/m1n1/boot.bin
sync; sudo umount /mnt
```

Reboot and pick **godeep**. GoBoot's text should appear on the panel: the previous boot log, boot_args, the machine line, the platform setup (chickens, MCC carveouts, watchdog off, PMGR, SMP table), the display decision and the logo, then the payloads. With a `boot=` line it reads the kernel and tree from the SSD, starts the cores and prints `kboot: ... entering the kernel`. godeep then starts as it does under m1n1. If GoBoot stops instead, its last line says why.

**Undo** from Omarchy: `make slot SLOT=stable` copies `godeep/stable.bin` (m1n1 with an embedded kernel) back over `m1n1/boot.bin`. You can also copy `~/boot.bin.m1n1-backup` back.

### Step B: GoBoot as stage 1 (replaces m1n1 entirely)

Stage 1 is the godeep stub's **custom boot object**, registered with Apple's boot policy. Only the stub's own recoveryOS (1TR) can change it, and the machine owner has to enter a password. GoBoot as stage 1 carries one config payload that says where stage 2 is, as Asahi's does:

```
chosen.asahi,efi-system-partition=<BOOTGODEEP1 PARTUUID, lowercase>
chainload=<BOOTGODEEP1 PARTUUID, lowercase>;m1n1/boot.bin
```

1. **Prepare on macOS or Omarchy.** Build the stage 1 file and copy it to a place 1TR can read: the godeep stub's data volume, a USB stick, or GODEEPDATA.

   **`make goboot-stage1` does all of step 1** (and `GODEEPDATA:goboot/stage1.sh` does steps 2–3's checks and the kmutil call): it builds `bin/goboot/goboot-stage1.bin` with the config lines taken from Asahi's stage 1 on the stub (`Finish Installation.app/Contents/Resources/boot.bin`), walks the payloads to check them, and writes it, a copy of Asahi's stage 1 and `stage1.sh` to `GODEEPDATA:goboot/`. In 1TR: `sh /Volumes/GODEEPDATA/goboot/stage1.sh`; undo: `sh /Volumes/GODEEPDATA/goboot/stage1.sh undo`. By hand:

   ```sh
   U=$(lsblk -no PARTUUID /dev/disk/by-partlabel/bootgodeep1 | tr A-F a-f)   # on Omarchy
   cp bin/goboot/goboot.bin goboot-stage1.bin
   printf 'chosen.asahi,efi-system-partition=%s\nchainload=%s;m1n1/boot.bin\n' "$U" "$U" >> goboot-stage1.bin
   printf '\0\0\0\0' >> goboot-stage1.bin
   godeep goboot info goboot-stage1.bin    # must show both lines under "config"
   ```

   Also keep **Asahi's stage 1** for rollback. It is m1n1 plus the same two lines. The Asahi installer wrote it, and the m1n1 user guide's "Configuring for stage 1" section shows how to rebuild it (`m1n1.bin` with the two lines appended). Keep that file next to GoBoot's.

2. **Boot into the godeep stub's recoveryOS.** Shut down and wait 15 seconds. Hold the power button until "Loading startup options" appears. Every OS has its own recoveryOS, and kmutil refuses with `not paired` if you run it from the wrong one. The Asahi guide says to switch to the right one with the stub's own step 2 script: open **Options**, then **Utilities → Terminal**, and run `/Volumes/godeep/Finish\ Installation.app/Contents/Resources/step2.sh`. Follow its prompts. They are the same prompts as when the godeep entry was first created (`docs/mac/PartitioningMac.md` §6.5).

3. **Register GoBoot.** In that recoveryOS's Terminal, run the exact command Asahi uses for m1n1 (m1n1 README, `tools/kmutil.py`):

   ```sh
   kmutil configure-boot -c /path/to/goboot-stage1.bin --raw --entry-point 2048 --lowest-virtual-address 0 -v /Volumes/godeep
   ```

   It asks for the Mac owner's password. Then `reboot`.

   The godeep entry already runs at Permissive Security, which is what lets m1n1 run. **Do not** choose full security if a prompt offers it: that removes the custom boot object. (The Asahi guide warns of this for `csrutil enable`.)

4. **What a good boot looks like.** GoBoot stage 1 prints its boot log and the machine line, then chainloads `m1n1/boot.bin` from BOOTGODEEP1. That is either GoBoot stage 2 (step A) or Asahi's m1n1 stage 2, and from there the boot goes on as before.

**Undo:** repeat steps 2–3 with Asahi's stage 1 file in place of `goboot-stage1.bin`.

## Recovery

| symptom | way out |
|---|---|
| The godeep entry shows GoBoot's text and stops | Hold power, pick Omarchy or macOS. Then step A's undo, or step B's undo from 1TR |
| A black screen on the godeep entry | Same. Hold power for 10 s to turn off first. Read GoBoot's boot log on the next GoBoot boot (it shows the previous one) |
| m1n1's text and "waiting for proxy" | stage 2 couldn't load its `boot=` files. Run `make slot SLOT=stable` from Omarchy (as for m1n1 today) |
| `kmutil` says `not paired` | You're in the wrong recoveryOS. Run the godeep stub's `step2.sh` (step B, 2) |
| The watchdog resets into the same failure | godeep is the default entry (`DEFAULT=godeep`). Hold power, pick macOS, and set the startup disk back in System Settings → General → Startup Disk |

GoBoot turns the watchdog off at start, as m1n1 does, so a hang stays on screen until you hold the power button.

## Network load (destation → GoBoot)

GoBoot can receive a new GoDeep Image over TCP from a destation and store it in one of two **GoDeep boot partitions**, then boot that slot on the next reset. Both slots are GoDeep (not Omarchy/macOS). USB-C serial is not used; the live path is Wi-Fi + LAN DHCP (Tailscale/sshd are optional later).

| slot | partition (FAT label) | path on that partition |
|---|---|---|
| **1** | **BOOTGODEEP1** (existing ESP) | `godeep/Image.gz` |
| **2** | **BOOTGODEEP2** (new, same ~500 MB size) | `godeep/Image.gz` |

Active pointer: `BOOTGODEEP1:godeep/active` (one line, `1` or `2`). Create slot 2 with `tools/godeep-partition.sh slot2` (see `docs/mac/PartitioningMac.md` §6.6a). Protocol: `pkg/goboot/netload` on TCP port **5650**. Destation:

```
make godeep-native                         # print + run the exact go build for GoDeep (board/applem1), not GoBoot
make deploy ADDR=<mac-lan-ip>:5650               # dry-run (default)
make deploy ADDR=…:5650 CONFIRM=1                # push to inactive slot; SELECT=0 skips select-after
make deploy ADDR=…:5650 SLOT=2 REBOOT=1 CONFIRM=1
make deploy MODE=local CONFIRM=1                 # copy Image.gz onto mounted BOOTGODEEP1|2
# lower-level:
godeep goboot push -addr …:5650 bin/godeep-arm64/godeep-applem1.img   # default: inactive slot
godeep goboot push -addr …:5650 -slot 2 -boot IMAGE
make goboot-push ADDR=192.168.x.y:5650 SLOT=2 REBOOT=1
godeep goboot netstatus -addr …:5650
godeep goboot netselect -addr …:5650 -slot 1
```

When GoBoot has nothing to boot it enters netload wait mode: prepare the Wi-Fi FDT from the built-in `apple,j316s` tree + ADT (`pkg/goboot/netbringup`), start **SMC → PCIe → brcmfmac** (same drivers as `board/applem1`), join the SSID in `BOOTGODEEP1:godeep/wifi.conf`, DHCP on `wlan0`, then `Listen :5650`. Image checks: gzip + `ARM\x64` magic; SHA-256 on the wire.

**Wi-Fi credentials (decide):** put a plain file on the Mac before expecting netload:

```
# BOOTGODEEP1:godeep/wifi.conf
ssid=YourNetwork
passphrase=YourPassphrase
# transport=lan   (default; transport=tailscale is recognized but not started yet)
```

Fallback: `BOOTGODEEP1:godeep/wifi/networks.json` (same JSON as the old wifi export). Reading `GODEEPDATA:godeep/godeep.db` `wifi.networks` from GoBoot is not wired yet.

**Firmware (decide):** `make wififw` on macOS, then `make goboot`, so BCM4387 blobs are embedded in the GoBoot image (~2 MB). Without that, the radio probes and stops with "no firmware".

**What only the real M1 can verify:** SMC `gP0d` power, PCIe port-0 link + DART, brcmfmac firmware boot/join, and DHCP. Host tests cover conf parsing, FDT prep (APCIE/MAC/cal), device-node wiring, and the stage/blocker plan. AIC is not required for the poll-based brcmfmac path (same nil-IRQ pattern as GoBoot's ANS). Tailscale and sshd are **not** started in GoBoot yet — use LAN IP for the first live push.

## Proxy and hypervisor

**Proxy (phase 6).** GoBoot speaks m1n1's proxy protocol (`pkg/goboot/proxy`): the same 64-byte requests, 36-byte replies, checksums and memory transfers, so Asahi's Python `proxyclient` and GoBoot's own client both work against it. The client:

```
godeep goboot proxy -dev /dev/cu.usbmodemXXXX nop          # also M1N1DEVICE, as proxyclient
godeep goboot proxy -dev ... chipid | bootargs | base
godeep goboot proxy -dev ... read32 0x23b700000
godeep goboot proxy -dev ... dump 0x10000000000 0x4000 page.bin
godeep goboot proxy -dev ... load 0x10010000000 Image
```

The client works with m1n1's proxy today, since the wire format is the same. **GoBoot's side has no cable yet:** m1n1 reaches the host through a USB CDC-ACM gadget on the USB-C port (`usb_dwc3.c`, `usb_cdc.c`), and that isn't ported (godeep's `drivers/apple/dwc3` gadget does NCM networking, needs the FDT and the Type-C PHY setup). Until it is, GoBoot can't fall back to the proxy as m1n1 does when it has nothing to boot: it stops with a message.

**Hypervisor (phase 7).** Runs godeep at EL1 under GoBoot at EL2 and logs every MMIO access to the proxy client, as `run_guest.py` does with m1n1. See the status table.

## Status

Each phase is one dev cycle with its own row in `docs/progress.db` (`godev progress ls goboot`). Phases 1–5 and both stage 1 (`chainload=`) and stage 2 (`boot=`) are confirmed native on this Mac (2026-12-13).

| phase | what | state |
|---|---|---|
| 1 | entry, boot_args, ADT, EL2/VHE, MMU, console on iBoot's framebuffer, image format, `make goboot`, `goboot info/wrap/rebase` | **confirmed native** (2026-12-11 `IMG_2464`, 2026-12-13 stage 1 + stage 2 boots): EL2/VHE entry, page tables, 3456×2234 xnufb console, `boot_args` v2 + ADT decoded, raw image booted from iBoot (`kmutil --raw --entry-point 2048`) and via `chainload=` |
| 2 | chickens (Icestorm/Firestorm), MCC carveouts and cache, PMGR, cpufreq, WDT, SMP (secondaries in m1n1-layout spin tables) | **confirmed native** (2026-12-13 `IMG_2478.JPG`): 13 chicken/init edits, 3 MCC TZ carveouts unmapped, 4 MCC instances + SLC on, WDT off, PMGR 355 devices, cpufreq default p-states, all 9 secondaries in spin tables. SPRR/GXF moved to phase 7 |
| 3 | display: m1n1's policy, logo payload | **confirmed native** (2026-12-13 `IMG_2478.JPG`): panel already initialized 3456×2234 and 256×256 GoBoot payload logo drawn top-right; DCP mode set still not ported |
| 4 | payload walk, `chainload=` and `boot=` (ANS, SART, NVMe, GPT, FAT), proxy fallback | **confirmed native** (2026-12-13 `IMG_2478.JPG`, `log.prev.txt`, `log.txt`): payload walk, `chainload=` (stage 1 → stage 2 `goboot-da5a9fe` via ANS SSD + clean ASC/PMGR teardown), and `boot=` (ANS/GPT/FAT32 read of `Image.gz` + `board.dtb`, chunked unpack). No proxy fallback yet (phase 6 USB transport). Dumping boot_args/ADT to GODEEPDATA needs FAT writes from GoBoot |
| 5 | kboot: DTB fixups from the ADT, hand-off to godeep | **confirmed native** (2026-12-13 `log.txt`) + **full device hand-offs staged**: core DTB fixups (BT calibration, notch, CPUs, memory) confirmed native; DCP DART/VRAM reserved-memory, GPU UAT + t6000 power/OPPs, SIO fwdata/params, ISP heap, and ACIO/PCIEC/ATC PHY tunables + USB4 DROM are built and host-tested (50× `-race`) against godeep's FDT parsers, not yet tested on real Mac (needs next native boot) |
| 6 | proxy (UART, USB CDC-ACM) and the Go client | **built: protocol, server, client**. `pkg/goboot/proxy` matches the Python proxyclient's framing byte for byte (host-tested, real client and server over loopback); GoBoot answers register, memory, boot_args, base, chip ID, delay and reboot calls; `godeep goboot proxy` is the client. **Not reachable on the Mac yet**: the USB CDC-ACM gadget isn't ported and this Mac has no exposed UART |
| 7 | hypervisor | **core built, can't run a guest yet**: `pkg/goboot/hv` has stage-2 tables in m1n1's 16 KB layout with its software entries (trace, hook, proxy hook), data-abort decoding and emulation of the MMIO load/store forms, and MMIO trace events; all host-tested (instruction vectors from llvm-mc). Not built: the EL2 guest entry/exit and lower-EL vectors in `board/goboot` (they share the vector table with godeep's runtime and can only be checked on the Mac), timer/IPI/AIC virtualization, vUART, vWDT, SPRR/GXF, and the host side of `run-guest` |
| 8 | docs finished, links | **done**: this README, [`PORTING.md`](PORTING.md) (state of every m1n1 file), links from `docs/os/Layout.md`, `docs/mac/NativeMac.md`, `docs/mac/DevStation.md`, `docs/mac/TargetMyMac.md` |

Known gap: no real boot_args or ADT has been captured. m1n1 gives godeep a DTB, not the ADT, so the ADT-reading code (`pkg/goboot/{machine,smp,pmgr,mcc,storage,kboot}`) is tested only on hand-built trees. GoBoot's first boot will be the first to read the real ones. Saving them to `GODEEPDATA:goboot/` for host tests needs FAT writes from GoBoot, which aren't built. Until then, the proxy's `dump` command, once it has a transport, or a photo of the screen are the ways to capture them.

## Code map

| path | what |
|---|---|
| `cmd/goboot/` | the program (bare metal, `//go:build godeep`). `main_hosted.go` only tells you to use `make goboot` |
| `board/goboot/` | everything that uses unsafe or assembly: entry, EL2, MMU (with holes for carveouts), boot log, faults, RNG, physical memory, console and logo, the generated MRS/MSR table, SMP (reset page, secondary entry, spin loop), the final jump |
| `cmd/goboot/` `platform.go`, `boot.go`, `storage.go`, `kboot.go`, `proxy.go` | m1n1's `main.c` order, payloads, chainload, the SSD, the kernel hand-off, the proxy target |
| `pkg/goboot/bootargs` | iBoot's `struct boot_args` (m1n1 `xnuboot.h`, `startup.c`) |
| `pkg/goboot/image` | the raw image format above |
| `pkg/goboot/machine` | which Mac this is, from the ADT, and the refusal on any other |
| `pkg/goboot/adtx` | ADT property helpers and `reg` translation through `ranges` |
| `pkg/goboot/sysreg`, `cpuinit` | Apple system registers; the per-core init and chicken-bit program |
| `pkg/goboot/smp`, `pmgr`, `cpufreq`, `mcc`, `wdt` | platform init from the ADT |
| `pkg/goboot/display` | m1n1's display policy and the logo payload |
| `pkg/goboot/payload` | the payload walk, `boot=` and `chainload=` |
| `pkg/goboot/storage` | the SSD's driver config from the ADT (for `drivers/apple/ans`) |
| `pkg/goboot/chainload` | the next stage's memory layout |
| `pkg/goboot/kboot` | the device tree fixups and DTB encoder |
| `pkg/goboot/proxy` | m1n1's proxy protocol: server and client |
| `pkg/goboot/netslot` | GoDeep boot slots 1/2 = BOOTGODEEP1 / BOOTGODEEP2 |
| `pkg/goboot/netload` | TCP receive/store/select protocol (port 5650); destation `goboot push` |
| `pkg/goboot/netbringup` | Wi-Fi/FDT/DHCP plan for netload: reuse SMC+PCIe+brcmfmac+netstack |
| `pkg/goboot/hv` | hypervisor core: stage-2 tables, MMIO decode and emulation, trace events |
| `tools/goboot/` | `godeep goboot wrap`, `info`, `rebase`, `proxy`, `push`, `netstatus`, `netselect` |
| `cmd/godev/goboot.go` | `make goboot`, `make goboot deploy`, `make goboot-ref` |
| [`PORTING.md`](PORTING.md) | each m1n1 source file and where it goes in GoBoot |

m1n1 is MIT licensed (`bin/ref/m1n1/LICENSE` after `make goboot-ref`). GoBoot is a port of it, and the comments name the m1n1 file each piece comes from.
