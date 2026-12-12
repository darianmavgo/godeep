# GoBoot

GoBoot is [m1n1](https://github.com/AsahiLinux/m1n1) ported to Go. m1n1 is the Asahi Linux boot loader that sits between Apple's iBoot and the OS. GoBoot runs on godeep's own `GOOS=godeep` runtime and targets one machine: this MacBook Pro (14-inch, M1 Pro, `t6000`, `J316sAP`).

**Status (2026-12-11): phase 1 of 8 is built. GoBoot is not installed and has never run on the Mac.** It boots nothing yet: it decodes boot_args and the ADT, draws on iBoot's framebuffer and halts. Everything below about running it is "not tested against the real Mac; needs install". The [status table](#status) is the one to trust.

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
make goboot        # bin/goboot/goboot.bin (also goboot.elf, goboot.img)
make goboot-ref    # optional: m1n1 sources into bin/ref/ (gitignored) for porting
godeep goboot info bin/goboot/goboot.bin
```

`make goboot` builds `./cmd/goboot` with the godeep toolchain (`GOOS=godeep GOARCH=arm64`, tags `tamago,goboot`), linked at `0x10280100000`. `tools/mkimage` turns that into an arm64 Image, and `godeep goboot wrap` puts the Image in GoBoot's raw image. The toolchain must exist first: `make goos-godeep-goarch-arm64`, as for the kernel.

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
| `0x0000` | reset page, 16 slots of `0x80`. iBoot locks the secondary cores' RVBAR to the image's load address, so a core that starts or resets begins here. Phase 1 parks them (`wfe; b .`); phase 2 puts the spin-table code here |
| `0x0800` | entry. iBoot (`kmutil --entry-point 2048`) and chainloaders jump here with `x0 = boot_args`. It is one branch to `0x4000` |
| `0x0808` | m1n1's load header: `AURALOAD`, version 1, flags, **footprint** (where payloads start, 16 KB aligned), run_base (0 in files) |
| `0x0840` | GoBoot block: `GOBOOT`, version, the Image's offset, size and link address |
| `0x4000` | the godeep arm64 Image. Its first instruction branches to `board/goboot`'s entry |
| footprint | payloads, as with m1n1: config lines (`chainload=`, `boot=`, `chosen.*=`), the logo, DTBs, gzip/xz kernels, initramfs, then 4 zero bytes |

At entry, `board/goboot/entry_arm64.s` does the following:

1. Checks that GoBoot's region (`DRAM + 10 GB`, 320 MB long) lies inside the RAM boot_args hands over and above `top_of_kernel_data`. If it doesn't, GoBoot parks and logs `!`.
2. Copies boot_args.
3. Records where it was loaded, because the payloads stay there.
4. Relocates to its link address.
5. Stays at **EL2**, with `HCR_EL2 = E2H|TGE|RW|API|APK` as in m1n1. Apple cores fix E2H at 1, so the runtime's `_EL1` register names reach the EL2 registers, and EL1 stays free for a guest.
6. Turns on the MMU and starts the Go runtime.

Each step appends a letter to GoBoot's boot log at `DRAM + 10 GB + 320 MB - 4 KB`, in `kernel/pstore`'s BootLog format: `E C A R H V X M G`. The log survives a warm reset. The next GoBoot boot prints the previous log, and godeep can read it too.

## Making a boot.bin

GoBoot reads the same payloads as m1n1, so the existing tools work. Put GoBoot in place of m1n1 in a boot.bin you already have. The payloads (logo, this Mac's DTB, `boot=`) are kept byte for byte:

```sh
# On Omarchy, or from a copy of a boot.bin:
godeep goboot rebase -goboot bin/goboot/goboot.bin -o bin/goboot/latest.bin /boot/efi/m1n1/boot.bin

# or rebuild the payloads with m1n1boot, using a GoBoot base:
godeep m1n1boot -base bin/goboot/latest.bin \
    -boot "<GODEEPDATA PARTUUID>;godeep/latest/Image.gz;godeep/latest/board.dtb;-" \
    -logo assets/logo/m1n1.logo -o bin/goboot/latest.bin
godeep goboot info bin/goboot/latest.bin
```

None of these commands writes anywhere except `-o`.

## Installing

> **Don't install phase 1.** It halts after printing what it found, so whichever stage it replaces, the `godeep` boot entry stops reaching godeep. macOS and Omarchy are not affected, and every step below can be undone, but there is no point until GoBoot can boot something. Step A becomes useful at phase 5 (kboot). Step B needs phase 4 (`chainload=`) as well.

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

Reboot and pick **godeep**. GoBoot's text should appear on the panel: the boot log letters, boot_args, the machine line and, from phase 5 on, the hand-off to godeep.

**Undo** from Omarchy: `make slot SLOT=stable` copies `godeep/stable.bin` (m1n1 with an embedded kernel) back over `m1n1/boot.bin`. You can also copy `~/boot.bin.m1n1-backup` back.

### Step B: GoBoot as stage 1 (replaces m1n1 entirely)

Stage 1 is the godeep stub's **custom boot object**, registered with Apple's boot policy. Only the stub's own recoveryOS (1TR) can change it, and the machine owner has to enter a password. GoBoot as stage 1 carries one config payload that says where stage 2 is, as Asahi's does:

```
chosen.asahi,efi-system-partition=<BOOTGODEEP1 PARTUUID, lowercase>
chainload=<BOOTGODEEP1 PARTUUID, lowercase>;m1n1/boot.bin
```

1. **Prepare on macOS or Omarchy.** Build the stage 1 file and copy it to a place 1TR can read: the godeep stub's data volume, a USB stick, or GODEEPDATA.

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
| The watchdog resets into the same failure | After `make boot DEFAULT=godeep`, godeep is the default entry. Hold power, pick macOS, and set the startup disk back in System Settings → General → Startup Disk |

GoBoot doesn't arm the watchdog in phase 1, so a hang stays on screen until you hold the power button.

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

Each phase is one dev cycle with its own row in `docs/progress.db` (`godev progress ls goboot`). Nothing has run on the Mac.

| phase | what | state |
|---|---|---|
| 1 | entry, boot_args, ADT, EL2/VHE, MMU, console on iBoot's framebuffer, image format, `make goboot`, `goboot info/wrap/rebase` | **built** (bare-metal build passes; host tests: `pkg/goboot/{bootargs,image,machine}`, `tools/goboot`, 50× under the race detector, with fuzzing). Not tested against the real Mac; needs install |
| 2 | chickens (Icestorm/Firestorm), MCC carveouts and cache, PMGR, cpufreq, WDT, SMP (secondaries in m1n1-layout spin tables) | **built** (host tests for the tables and chicken values; register code bare-metal only). SPRR/GXF moved to phase 7; tunables go with their users in phases 3–5 |
| 3 | display: m1n1's policy, logo payload | **built**: policy (keep iBoot's panel, or report why m1n1 would set a mode) and logo drawing; the DCP mode set is not ported, so GoBoot keeps iBoot's framebuffer in those cases |
| 4 | payload walk, `chainload=` and `boot=` (ANS, SART, NVMe, GPT, FAT), proxy fallback | **built**: payload walk (host-tested and fuzzed), `chainload=` end to end (SSD read through godeep's ANS driver, m1n1's layout, jump), `boot=` loads its files and stops until phase 5. Proxy fallback waits for phase 6. Dumping boot_args/ADT to GODEEPDATA needs FAT writes from GoBoot: later |
| 5 | kboot: DTB fixups from the ADT, hand-off to godeep | **built**: fixups host-tested on the real j316s tree; hand-off (cpufreq, secondaries into spin tables, SLC on, kernel + tree + initramfs above iBoot's data, MMU off, x0 = tree). GPU, DCP hand-off facts, ATC/PCIe tunables and Bluetooth calibration are not ported, so godeep's GPU and Bluetooth need m1n1 for now |
| 6 | proxy (UART, USB CDC-ACM) and the Go client | **built: protocol, server, client**. `pkg/goboot/proxy` matches the Python proxyclient's framing byte for byte (host-tested, real client and server over loopback); GoBoot answers register, memory, boot_args, base, chip ID, delay and reboot calls; `godeep goboot proxy` is the client. **Not reachable on the Mac yet**: the USB CDC-ACM gadget isn't ported and this Mac has no exposed UART |
| 7 | hypervisor | **core built, can't run a guest yet**: `pkg/goboot/hv` has stage-2 tables in m1n1's 16 KB layout with its software entries (trace, hook, proxy hook), data-abort decoding and emulation of the MMIO load/store forms, and MMIO trace events; all host-tested (instruction vectors from llvm-mc). Not built: the EL2 guest entry/exit and lower-EL vectors in `board/goboot` (they share the vector table with godeep's runtime and can only be checked on the Mac), timer/IPI/AIC virtualization, vUART, vWDT, SPRR/GXF, and the host side of `run-guest` |
| 8 | docs finished, links | README written in phase 1 |

Known gap: no real boot_args or ADT has been captured. m1n1 gives godeep a DTB, not the ADT. GoBoot's first boot will be the first to see them. Phase 4 writes them to `GODEEPDATA:goboot/` so they can become host-test inputs.

## Code map

| path | what |
|---|---|
| `cmd/goboot/` | the program (bare metal, `//go:build godeep`). `main_hosted.go` only tells you to use `make goboot` |
| `board/goboot/` | everything that uses unsafe or assembly: entry, EL2, MMU, boot log, faults, RNG, physical memory, console. Later: chickens, SMP, SPRR, hypervisor entry and exit |
| `pkg/goboot/bootargs` | iBoot's `struct boot_args` (m1n1 `xnuboot.h`, `startup.c`) |
| `pkg/goboot/image` | the raw image format above |
| `pkg/goboot/machine` | which Mac this is, from the ADT, and the refusal on any other |
| `tools/goboot/` | `godeep goboot wrap`, `info`, `rebase`, `proxy` |
| `cmd/godev/goboot.go` | `make goboot`, `make goboot-ref` |
| [`PORTING.md`](PORTING.md) | each m1n1 source file and where it goes in GoBoot |

m1n1 is MIT licensed (`bin/ref/m1n1/LICENSE` after `make goboot-ref`). GoBoot is a port of it, and the comments name the m1n1 file each piece comes from.
