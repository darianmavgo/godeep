# Dev station and boot slots

Started 2026-12-03. The goal is a faster driver loop on the Mac. Kernels are built on a separate dev station (Windows 11 to start with) and go to the Mac over a USB-C cable, so each try needs no trip through Omarchy. A known-good godeep stays one switch away.

```
 Windows 11 dev station                      USB-C cable                 MacBook Pro (M1 Pro)
 ┌───────────────────────────────┐   CDC-NCM (UsbNcm.sys, inbox)  ┌──────────────────────────────┐
 │ godeep-hosted.exe  (godeep$)  │   169.254.x.y ⇄ 169.254.15.15  │ godeep (latest or stable)    │
 │  host: = the build directory  │ ─────────── QUIC ────────────▶ │  gooutside :5640             │
 │  target sh / logs / shot      │   GoOutside: exec, logs,       │  dwc3 gadget (USB device)    │
 │  target push [-reboot]        │   frames, put (StreamPut)      │  writes GODEEPDATA (p5)      │
 │  godeep-hosted gooutside      │                                │                              │
 └───────────────────────────────┘                                └──────────────────────────────┘
```

## Boot slots: stable and latest

Omarchy's m1n1 (the aurora fork, commit `bc79acc`) can load a kernel from a FAT partition on the internal SSD. A `boot=` line among its payloads does this (`src/boot_storage.c`, `rust/src/chainload.rs`):

```
boot=<GPT partition UUID>;<Image or Image.gz>;<dtb>;-
```

godeep uses boot partitions next to macOS and Omarchy. **BOOTGODEEP1** (GPT name `bootgodeep1`, formerly "EFI - GODEE…") is the first GoDeep boot slot. **BOOTGODEEP2** (GPT name `bootgodeep2`, FAT label `BOOTGODEEP2`) is the second GoDeep boot slot — same ~500 MB size, created with `tools/godeep-partition.sh slot2`. **GODEEPDATA** remains the shared data volume (FAT label `GODEEPDATA`; its old GPT name was also `bootgodeep2` before the second boot slot existed — rename that GPT name to `godeepdata` if both are present). Boot finds partitions by PARTUUID or FAT label.

| slot | where the kernel is | what `m1n1/boot.bin` is |
|---|---|---|
| **stable** | inside `godeep/stable.bin` on the boot partition bootgodeep1 (p4) | m1n1 + logo + device trees + gzip(godeep): the way every boot worked before 12-03 |
| **latest** | `godeep/latest/Image.gz` + `board.dtb` on **GODEEPDATA** (bootgodeep2, p5) | m1n1 + logo + device trees + `boot=<p5 PARTUUID>;godeep/latest/Image.gz;godeep/latest/board.dtb;-` |
| **slot-a** / **slot-b** | `godeep/slot-{a,b}/Image.gz` + `board.dtb` on **GODEEPDATA** (p5), loader `godeep/slot-{a,b}.bin` on **BOOTGODEEP1** (p4) | A/B ring for self-hosted `make native` and `slot install`: booting `godeep.slot=a` installs into `slot-b` (and vice versa), updating `BOOTGODEEP1:/m1n1/boot.bin` without touching the running slot. Apple ANS write fence (`drivers/apple/ans`) allows writes only to `GODEEPDATA` and `BOOTGODEEP1`. |

**Which slot booted is on the screen:** the loader of the **stable** slot draws the plain gopher (`assets/logo/m1n1.logo`), the loaders of the dev slots (**latest**, **slot-a**, **slot-b**) draw the gopher in a lab coat (`assets/logo/m1n1-dev.logo`, from `assets/labcoat.png`; `make logo` or `godeep mklogo -devonly` remakes it). `native.sh`, `make native` self-hosted and the shell's `slot install` put the lab coat on every dev slot; `make promote` and `STABLE=1` put the plain one on stable. m1n1 and GoBoot both draw it.

The boot partition's `m1n1/boot.bin` is a copy of one of `godeep/stable.bin` and `godeep/latest.bin`. Switching slots means copying the other one over it. A new latest kernel only changes files on GODEEPDATA. godeep's own NVMe driver is allowed to write there (it writes nowhere else), so a running godeep can take a new kernel from the dev station and reboot into it.

From Omarchy:

```
make native                     # build -> opposite ring slot if on slot-a/slot-b, else latest slot
make native SLOT=next           # explicitly initialize/alternate the A/B ring (slot-a <-> slot-b)
make native STABLE=1            # build -> stable slot (embedded, as before), switch to it
make slots                      # what each slot holds (slot-a, slot-b, latest, stable), which is active
make slot SLOT=a|b|latest|stable # switch slot (no build)      [REBOOT=1] [DEFAULT=godeep]
make promote                    # latest's kernel -> stable slot (keeps godeep/stable.prev.bin)
make native DEFAULT=godeep      # godeep becomes the default boot, so its own reboot returns to godeep
make goboot                     # build the boot image only (GoBoot + the Mac kernel). No deploy, no reboot
make goboot deploy              # build that image and deploy it in the latest slot (REBOOT=1 reboots)
```

`tools/omarchy/native.sh` does the work (`-k`, `-S`, `-P`, `-l`, `-d`/`-D`); `tools/m1n1boot -boot SPEC` builds the latest `boot.bin` and `-dtb apple,j316s` extracts this Mac's device tree from Omarchy's `boot.bin`.

**If the latest slot doesn't boot:** when m1n1 can't load the files, it waits on USB-C as its proxy instead of booting, and the screen shows m1n1's text. Hold the power button, pick Omarchy, then `make slot SLOT=stable`. If godeep itself crashes or hangs, the watchdog reboots the default volume. If that's godeep (`DEFAULT=godeep`), the bad latest kernel runs again; the picker is the way out.

**GoBoot** ([`cmd/goboot/README.md`](../../cmd/goboot/README.md)) is m1n1 ported to Go, with the same payload format and `AURALOAD` header. `godeep goboot rebase` swaps it in for m1n1 in any slot's loader, keeping the payloads. All 8 phases are built as far as they can be without the Mac; it is not installed. Try it as stage 2 first (README, step A).

**GoBoot network load:** two GoDeep boot partitions for destation pushes over TCP (port 5650), without USB-C serial: slot **1** = `BOOTGODEEP1:godeep/Image.gz`, slot **2** = `BOOTGODEEP2:godeep/Image.gz`, active pointer `BOOTGODEEP1:godeep/active`. Destation workflow:

```
make godeep-native                         # print + run the exact go build for board/applem1
make deploy ADDR=HOST:5650                 # dry-run of goboot push (inactive slot)
make deploy ADDR=HOST:5650 CONFIRM=1       # push for real; SELECT=0 to skip select-after; SLOT=1|2; REBOOT=1
make deploy MODE=local CONFIRM=1           # gzip + copy onto mounted BOOTGODEEP1|2 (BOOTGODEEP*_MNT=…)
```

Also: `godeep goboot push -addr HOST:5650 [-slot 1|2] IMAGE` or `make goboot-push ADDR=…`. Create slot 2 with `tools/godeep-partition.sh slot2`. GoBoot reuses SMC/PCIe/brcmfmac/netstack (`pkg/goboot/netbringup`); put `BOOTGODEEP1:godeep/wifi.conf` and build GoBoot after `make wififw`. Host-tested plan/FDT/credentials; live join+DHCP needs a GoBoot boot on the Mac (see cmd/goboot README "Network load").

## The dev station

`godeep-hosted` is the same kernel and shell as on the Mac, run as an ordinary program. Two additions make it a dev station:

- **`host:`**: the directory it was started in (or `GODEEP_HOST_DIR`) as a writable volume (`board/hosted/hostfs.go`, an `os.Root`: nothing outside it is reachable). The image `make image BOARD=applem1` built is `host:/bin/godeep-arm64/godeep-applem1.img`.
- **`target`** (shell builtin, `apps/sh/target.go`): drives another godeep over GoOutside. The default is the Mac on the cable (`169.254.15.15:5640`); `-a HOST:PORT` or `TARGET=` picks another.

```
godeep$ target sh lsdev
godeep$ target logs
godeep$ target shot host:/shots/now.jpg
godeep$ target push -reboot           # host:/bin/godeep-arm64/godeep-applem1.img -> latest slot, reboot
godeep$ target put host:/x.txt GODEEPDATA:/x.txt
```

`target` works from any godeep, so the Mac could drive another godeep in the same way. For scripts the same client is part of the hosted program (`godeep-hosted gooutside usb push IMAGE`, `godeep-hosted gooutside usb exec CMD`, `godeep-hosted gooutside usb logs`, `godeep-hosted gooutside usb view`), and `make push` builds the image and pushes it.

**Non-reboot dev workflow:** By default, push without `-reboot` (`godeep gooutside <ip>:5640 push bin/godeep-arm64/godeep-applem1.img`) after backing up `GODEEPDATA:/godeep/latest` to `latest.prev`, so live native sessions are never interrupted unexpectedly. Only pass `-reboot` when the user explicitly requests a reboot (hot `kexec` on `board/applem1` requires parking SMP secondary cores and quiescing RTKit/PCIe bus masters first). GoDeep is also deliberately single-user (often run inside a VM or personal dev machine).

The hosted build's own gooutside service listens on **127.0.0.1** unless `GODEEP_GOOUTSIDE_ADDR` says otherwise. A non-loopback address is refused unless `GODEEP_GOOUTSIDE_KEYS` is an OpenSSH `authorized_keys` file (mTLS). The shell can write `host:` files, so it must not answer the network without those keys. The client key is `GOOUTSIDE_KEY`. On the Mac, an empty address still listens on every interface. That remains acceptable on a point-to-point cable. The sshd key files are not loaded on their own: point the two variables at them before serving Wi-Fi.

## The link: why CDC-NCM over USB-C

- Windows 11 has an inbox CDC-NCM driver (`UsbNcm.sys`) but no CDC-ECM driver. godeep's gadget speaks NCM with the IAD descriptor Windows needs (`drivers/apple/dwc3/ncm.go`). No driver installs, no cables beyond USB-C.
- There's no DHCP on the cable. godeep sits at `169.254.15.15`, and Windows gives itself a 169.254 address after about a minute.
- QUIC (GoOutside) runs over it: one UDP connection carries commands, logs, screen frames and file pushes, and a dropped cable doesn't leave half-open TCP state.
- **Faster later:** USB4/Thunderbolt networking (ACIO is parked: no USB4 device here); a USB-C Ethernet adapter (needs xHCI host mode working).
- **Lower level, later:** m1n1's own USB proxy (CDC-ACM; Windows has `usbser.sys`). When a boot fails, m1n1 already waits there. A Go client for m1n1's proxy protocol in the dev station could load a kernel into RAM over the cable with no disk write at all, and recover from a dead latest slot without Omarchy. Not built.

## What's tested and what isn't

| piece | state |
|---|---|
| `m1n1boot -boot`, `-dtb`, `-info` | host tests (`go test -race -count=50 ./tools/m1n1boot`); run on Omarchy's real `boot.bin`: j316s DTB extracted (103 KB, `fdtget` reads it), latest `boot.bin` built |
| `native.sh` slots | `-l` and `-n` (dry run) run against the real partitions; **an install, a switch and a promote have not run yet** |
| aurora m1n1 `boot=` on this Mac | **not tested**: aurora's own qualification says `hardware_tested: false`. The first boot of the latest slot is the test. godeep's Image passes `boot_image_header`'s checks (text_offset 0xff000, image_size ≥ file, flags) |
| live SSD controller after `boot=` | **not tested**: with `boot=`, m1n1 leaves ANS running for the OS; godeep's ans driver stops and resets it whatever state it's in (as Linux does) |
| GoOutside Put, gooutside `putFile` (write to `.part`, rename) | host tests over real loopback UDP and on `ram:` |
| `host:` volume | host test on a real directory, including `..` and symlink escapes |
| `target` | run end to end on Linux: hosted godeep pushed a 43 MB kernel into its own `GODEEPDATA:/godeep/latest/` over loopback QUIC |
| hosted godeep on Windows 11 | builds for windows/amd64 and windows/arm64; **not run on Windows** |
| USB-C gadget (NCM) to Windows 11 | **not tested against a real host**: NativeMac.md lists the gadget as ◐, never connected to another computer |

## First run, in order

1. On Omarchy: `make native` puts this build in latest and keeps the current boot as stable. Then `make slots` to check.
2. Reboot. If godeep comes up, the latest slot works: aurora's `boot=` and the live ANS hand-off both passed. If m1n1 waits instead, boot Omarchy, run `make slot SLOT=stable`, and read m1n1's screen output.
3. Connect the USB-C cable from the Mac to the Windows PC. On godeep, `ifconfig` should show the gadget; on Windows, Device Manager should show a "UsbNcm Host Device" network adapter, and `ipconfig` its 169.254 address.
4. On Windows: run `godeep-hosted.exe` from the repo directory (`make everywhere64` builds `bin/windows-amd64/` and `bin/windows-arm64/`; or `GOOS=windows go build ./cmd/godeep-hosted`), then `target sh uptime`. Building the Mac kernel on Windows needs the godeep toolchain built there (`goos-godeep-goarch-arm64`, `make.bat`); until then, build on Omarchy or WSL and push from the dev station.
5. `make native DEFAULT=godeep` once, so that `target push -reboot` comes back to godeep.
