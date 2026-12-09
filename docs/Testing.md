# Testing godeep

Every test starts with `go test`. Which machine it needs is in the path and the build tag, so a test never runs somewhere it can't mean anything:

| Target | Where it runs | Command | Make | What it is |
|---|---|---|---|---|
| **Host** | macOS (any Go host) | `go test ./...` | `make test` | pure logic only: parsers, encoders, the shell's language, the process table, protocol arithmetic. Runs 50× under `-race` for new code. `make test` first runs `tools/nofakes` |
| **Parallels** | macOS, with the GoDeep VM | `go test -tags parallels -v ./tests/parallels/` | `make check` | boots godeep in the VM and drives it over the serial console and ssh |
| **Omarchy** | Omarchy (Asahi Linux) on this Mac | `sudo -E go test -tags omarchy -v ./tests/omarchy/` | `make check-omarchy` | the capture kit and the Linux reference, on the real hardware |
| **godeep native** | macOS, after a native boot | `go test -tags native -v ./tests/native/` | `make check-native` | reads what the native boot left: its `selftest` report, driver failures, RTKit traces vs Linux |
| **focus (this computer)** | macOS, Linux or Windows, live | `go test -tags focus -v -count=1 ./tests/focus/` | `make check-focus` | is the site block in force now: real godeep.db policy, the real hosts file, names resolved by the system resolver (`netdns=cgo`), port 443 refused, allow-list exceptions still resolve |
| **remote UI (ssh forward)** | Parallels now; native from the Windows dev station (not yet run) | `go test -run 'IPC|Forward' ./apps/sshd`, `go test -run HostIPC ./kernel` (host); then `make parallels PD_VIEW=headless LOOK=0`, `ssh -N -L /tmp/gd-remote.sock:localhost:5643 root@VM`, `GODEEP_CONTROL_SOCKET=/tmp/gd-remote.sock GoDeep --shots DIR` | — | the native UI apps driving a bare-metal godeep through sshd's forward to its IPC service |

Test names say the target too (`TestParallels…`, `TestOmarchy…`, `TestNative…`), so a `-v` log reads on its own. Each target's `TestMain` refuses to run on the wrong machine and says why. The shared pieces (the serial console, ssh with a time limit, Parallels, reading a `selftest` report) are in `tests/target`.

## No fake hardware

Nothing in this repository stands in for hardware: no register models, device or firmware models, simulated coprocessors, buses, NICs, disks, RAM disks, disk images used as disks, displays, framebuffers, fake `/proc` or `/sys` trees, mocking libraries, or replays of recorded traffic (CLAUDE.md, GEMINI.md, GROK.md). **Parallels is a real environment**, as are the Mac, Omarchy on the Mac, and the host OS for pure logic. Code that no real environment can run yet has no test, and its docs say **"not tested against real X; needs Y"**.

Enforced by `go run ./tools/nofakes`: the first step of `make test`, and the pre-commit hook. Software-only doubles of godeep's own software are listed with their reasons in `tools/nofakes/allow.txt`; only the user adds entries. Finding and removing fakes in any project: skill `no-fakes` (`.claude/skills`, `.agents/skills`, and the user-level copies).

On 2026-12-02 every fake was deleted, with every test that used one: 61 test files deleted, 34 trimmed, plus `mmio.Fake`, `drivers/apple/asc/asctest`, `drivers/virtio/mmio/virtiotest`, `drivers/virtio/pci/legacytest`, the RAM disk (`block.Mem`, `mkfs.sqlfs -ram`, guest `selftest SQLFS`) and the Omarchy kit's fake-root mode. `tools/fakem1n1` had already been removed on 2026-11-28.

## Parallels: `tests/parallels`

On the macOS host, with Parallels Desktop and the GoDeep VM (`make parallels-setup` once).

- `make check` builds the image and boots it (`make parallels LOOK=0 BOOTARGS=godeep.nodesktop`: the console shell on the serial port), then runs, in order:
  - `TestParallelsBoot`: the version shows every core
  - `Cores`
  - `Load`: `burn` keeps that many host cores busy, measured with `ps`
  - `Profile`: `pprof`
  - `Memory`
  - `Display`: `lsdev fbcon`, `lsdev gpu`
  - `Network`: DHCP, the NIC, ssh from the host
  - `Features`: `enable`
  - `Selftest`: the in-guest suite over ssh, **one subtest per guest test**
  - `Desktop`: two terminals; `bin/parallels/desktop.png`
  - `Help`
  - `Look`: the `tools/pdlook` desktop scenario, with visual findings as failures
  - `NativeMode`: a reboot with `godeep.native`; the autorun's `selftest` must reach `dmesg`, on one core
- `make check REUSE=1` uses the running VM. `LOOK=0` skips the visual scenario. To run one test: `go test -tags parallels -run 'Selftest/TestSQLite' ./tests/parallels/ -args -reuse`. Other flags after `-args`: `-native=false`, `-vm NAME`.
- Every ssh command has a 2-minute limit (`tests/target`), so a guest that stops answering fails the run instead of hanging it.
- `make parallels` still runs `tools/pdlook` after each boot for a quick visual check; it's the same scenario runner (`tools/pdlook/look`) `TestParallelsLook` uses.

## Omarchy: `tests/omarchy`

On Omarchy, from a clone of this repository, with Go installed (`sudo pacman -S go git`), as root.

- `make check-omarchy` runs:
  - `TestOmarchyMachine`: this is the J316s / t6000
  - `SetupDryRun`: `setup.sh --dry-run` knows the bootloader
  - `Capture`: `capture.sh` into a temporary directory; the files godeep needs are there, `macsmc` is bound to `apple,t6000-smc`, and `linuxref import` takes it
  - `Trace`: `trace.sh` for 5 s; every line parses and `mbox_tx` events are there, or it's skipped when the kernel can't be probed
  - `BootTrace`: with `setup.sh --boot-trace` in effect (kit 2: `godeep.capture=4`), the SMC's and SSD's boot traces have the firmware's HELLO and Linux's HELLO reply (the AP's side, which only the `mbox_tx` probe sees)
- Captures go to temporary directories. The real captures for godeep's work go to GODEEPDATA with the kit itself (`docs/mac/UseOmarchy.md`).
- First run on Omarchy 2026-12-02 (kernel 7.2.11): `Machine`, `SetupDryRun`, `Capture` and `Trace` pass (`Trace` saw 911 mailbox messages in 5 s: AOP, DCP, GPU). **Not run yet:** `BootTrace`, which skips until `setup.sh --boot-trace` and a reboot.

## godeep native: `tests/native`

godeep runs alone on the Mac, so a host test can't drive it live. `make native`, boot godeep, let the autorun finish (it ends with `selftest`), then bring its kernel log back to macOS and run `make check-native`:

- the default log is `/Volumes/GODEEPDATA/godeep/log.txt`, written by `logd` to a writable FAT32 partition labelled GODEEPDATA. That's the SSD's once it starts, or a USB stick formatted FAT32 with that label until then;
- beside it, `godeep/console.txt` is **everything the console printed** this boot (autorun output included), as plain UTF-8 with escapes stripped: `klog.Tape`, up to 32 MB in memory, written by `logd` as soon as it finds the disk (it looks every 0.5 s until then, then saves every 5 s); `console.prev.txt` is the boot before. On the Mac the screen shows the boot screen instead of this text (`godeep.verbose` on the boot line shows the text);
- `make check-native LOG=FILE` reads any saved log: `dmesg` copied over ssh when there's a network, `rtkit -o` output, a log from the stick.

It runs:
- `TestNativeBootReport`: the autorun's `selftest`, one subtest per guest test
- `TestNativeDrivers`: every driver the device manager gave up on (`NAME: failed: …`) is a failure; restarts are logged
- `TestNativeRTKit`: with `godeep.rtkittrace` in the boot args, each traced coprocessor compared message by message with Linux's boot trace from Omarchy (`testdata/linuxref/*/rtkit/*.boot.trace`)

**Not run yet:** no native boot has produced a log this can read (the SSD doesn't start, and no USB stick has been used). With no log it fails and says where it looked.

## Inside godeep: `selftest`

The guest suite (`apps/sh/selftest.go`) runs inside godeep wherever it boots: from `TestParallelsSelftest`, from the Mac's autorun (`kernel/autorun.go`), or by hand. Its output is go test's format, and its results also go to the kernel log, which is how `tests/native` reads a Mac boot's. Each guest test says where it can mean something; elsewhere it's skipped with that reason. `selftest -list` shows them:

| Guest test | Runs on |
|---|---|
| `TestCores`, `TestHeap`, `TestSpawn`, `TestKill`, `TestPing`, `TestRAM`, `TestDevices`, `TestNet`, `TestDisplay`, `TestSMP`, `TestSQLite` | any |
| `TestRTKit` (the SMC's and SSD's coprocessors) | mac |

## Where each piece is tested now

"Not tested against real X; needs Y" is the honest status of everything without a real environment. ✅ = exercised by a real environment, with how. ◐ = runs in a real environment but the part listed isn't exercised. ✗ = not tested against anything real.

### On Parallels (`make check`)

| Package | Status | How / what's missing |
|---|---|---|
| `board/virt`, `kernel/pgtable`, `kernel/irq`, `kernel/mmio` | ✅ | every Parallels boot (MMU, GIC interrupts, all register access); `make check` |
| `drivers/virtio/gpu` | ✅ | the desktop on virtio-gpu (`lsdev gpu`, desktop step, `pdlook`) |
| `drivers/virtio/net`, `net/netstack` | ✅ | DHCP, `ifconfig`, ssh to the VM (`make check`) |
| `drivers/virtio/mmio`, `drivers/virtio/rng` | ◐ | run at every boot; nothing checks the RNG seeding or the mmio transport by itself. Needs a guest `selftest` test |
| `drivers/simplefb`, `kernel/wm`, `pkg/compositor`, `kernel/gpu` | ✅ | the boot console and the desktop on Parallels (`pdlook`) |
| `drivers/arm/pl011` | ◐ | the serial console `make check` types into; input only |
| `drivers/arm/pl061` (power button) | ✗ | not tested against the VM's power button; needs a `prlctl` power-button test in `tests/parallels` |
| `drivers/hda` | ✗ | starts at boot; not tested against real sound output; needs a playback check on Parallels |
| `drivers/nvme`, `kernel/block`, `fs/fat`, `fs/ext4`, `fs/sqlfs`, `pkg/sqlraw` | ✗ | **not tested against a real disk.** The GoDeep VM has no data disk: Parallels refused to attach one (2026-12-01). Needs the NVMe data disk attached in Parallels Desktop's settings (`make parallels-data`), then `selftest` steps that read, write and fsck it. On the Mac they also need the SSD to start (NativeMac Phase 1), and sqlfs needs a write-fence rule |
| `pkg/sqlvfs` | ◐ | `selftest SQLite` on GODEEPDATA in the guest; on Parallels that's RAM (memfs), not a disk |

### On the Mac (`make native`, checked with `make check-native`)

Status from `docs/mac/NativeMac.md` (photos and logs of real boots). Every row without ✅ is **not tested against real hardware**.

| Package | Status | Evidence / what's missing |
|---|---|---|
| `board/applem1`, `drivers/simplefb`, `drivers/apple/{spi,spihid,gpio,pmgr,wdt}` | ✅ | native boots 2026-11-25/26, 2026-12-01 |
| `drivers/apple/{spmi,fpwm}` | ◐ | "ready" on the Mac (2026-11-26); not exercised |
| `drivers/apple/aic` | ◐ | runs polled; no interrupt tested |
| `drivers/apple/{asc,smc,ans,sart}` | ✗ | **fail on the Mac** (RTKit handshake); compare with Linux: `docs/mac/UseOmarchy.md` |
| `drivers/apple/{dart,i2c,cd321x,dwc3,uart}`, `drivers/usb/xhci` on the Mac | ✗ | never run with a device plugged in |
| `drivers/apple/{pcie,dcp,agx,isp,ane,acio,sio,audio,mca,admac,media,tmp103,dp855}`, `drivers/broadcom/{brcmfmac,btbcm}`, `drivers/sdhci` | ✗ | never run on the Mac (several held back until `enable`) |
| `tools/m1n1boot` | ✅ | `make native` rebuilds the real `m1n1/boot.bin` on the godeep ESP at every install |

### On the host (pure logic, `make test`)

Still host-tested (run `go test ./...`): the shell language and builtins that need no device, the process table, tty, vt, klog, fonts, the device manager, capabilities, `vfs` with `memfs`, `ninep`'s protocol, SQLite on `memfs` (`pkg/sqlvfs`), `rtkit` trace parsing and matching, `sqlraw`'s layout and superblock encoding, FDT/ADT parsing, `tools/linuxref` parsing and reports, `tools/nofakes`.

## Adding a test

1. **Pure logic** (no device behind it, plain data in and out)? A host test next to the code, run 50× under `-race`.
2. **Something Parallels has** (the kernel, virtio devices, the desktop, the network)? A `TestParallels…` in `tests/parallels`, or a guest test in `apps/sh/selftest*.go` (`where: "any"` or `"parallels"`), which `TestParallelsSelftest` runs.
3. **Mac hardware?** A guest test with `where: "mac"`. The Mac's autorun runs it; `tests/native` reads the result. Record it in `docs/mac/NativeMac.md` and the progress table (`godev progress set ... --native`).
4. **Linux's behaviour on this Mac** (the reference)? A `TestOmarchy…` in `tests/omarchy`.
5. **None of these yet?** No test. Write it down in the tables above and in the status doc: **not tested against real X; needs Y**. Never fake it.
