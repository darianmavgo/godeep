# Testing godeep: real environments only

**Rule (CLAUDE.md, GEMINI.md, GROK.md, "No fake hardware"):** nothing in this repository stands in for hardware: no register models, device or firmware models, simulated coprocessors, buses, NICs, disks, RAM disks, disk images used as disks, displays, framebuffers, fake `/proc` or `/sys` trees, mocking libraries, or replays of recorded traffic. Tests run in real environments:

- **Parallels** (`make check`: the GoDeep VM boots, then `tools/pdcheck` drives it over the serial port and ssh, `selftest` runs inside the guest, and `tools/pdlook` screenshots the desktop). Parallels is a real environment.
- **The Mac** (`make native`, then the boot's autorun and `selftest`, photos or `godeep/log.txt`; `docs/mac/NativeMac.md`).
- **The host OS** for pure logic: parsers, encoders, protocol arithmetic, algorithms on plain data, the shell's language, the process table. Those host tests run 50× under the race detector.

Enforced by `go run ./tools/nofakes` (first step of `make test`, and the pre-commit hook). Software-only doubles of godeep's own software are listed with their reasons in `tools/nofakes/allow.txt`; only the user adds entries. Finding and removing fakes: skill `no-fakes` (`.claude/skills`, `.agents/skills`).

## What changed on 2026-12-02

Every fake was deleted, with every test that used one: 61 test files deleted, 34 trimmed, plus the fake packages (`mmio.Fake`, `drivers/apple/asc/asctest`, `drivers/virtio/mmio/virtiotest`, `drivers/virtio/pci/legacytest`), the RAM disk (`block.Mem`, `mkfs.sqlfs -ram`, guest `selftest SQLFS`) and the Omarchy kit's fake-root test mode. `tools/fakem1n1` had already been removed on 2026-11-28. The ~13,000 deleted lines were tests of code against what its author assumed the hardware does; none of it is evidence that the code works.

## Where each piece is tested now

"Not tested against real X; needs Y" is the honest status of everything without a real environment. ✅ = exercised by a real environment, with how. ◐ = runs in a real environment but the part listed isn't exercised. ✗ = not tested against anything real.

### Parallels (`make check`)

| Package | Status | How / what's missing |
|---|---|---|
| `board/virt`, `kernel/pgtable`, `kernel/irq`, `kernel/mmio` | ✅ | every Parallels boot (MMU, GIC interrupts, all register access); `make check` |
| `drivers/virtio/gpu` | ✅ | the desktop on virtio-gpu (`lsdev gpu`, desktop step, `pdlook`) |
| `drivers/virtio/net`, `net/netstack` | ✅ | DHCP, `ifconfig`, ssh to the VM (`make check`) |
| `drivers/virtio/mmio`, `drivers/virtio/rng` | ◐ | run at every boot; nothing checks the RNG seeding or the mmio transport by itself. Needs a `selftest` step |
| `drivers/simplefb`, `kernel/wm`, `pkg/compositor`, `kernel/gpu` | ✅ | the boot console and the desktop on Parallels (`pdlook`) |
| `drivers/arm/pl011` | ◐ | the serial console `make check` types into; input only |
| `drivers/arm/pl061` (power button) | ✗ | not tested against the VM's power button; needs a `prlctl` power-button step in `make check` |
| `drivers/hda` | ✗ | starts at boot; not tested against real sound output; needs a playback check on Parallels |
| `drivers/nvme`, `kernel/block`, `fs/fat`, `fs/ext4`, `fs/sqlfs`, `pkg/sqlraw` | ✗ | **not tested against a real disk.** The GoDeep VM has no data disk: Parallels refused to attach one (2026-12-01). Needs the NVMe data disk attached in Parallels Desktop's settings (`make parallels-data`), then `selftest` steps that read, write and fsck it. On the Mac they also need the SSD to start (NativeMac Phase 1), and sqlfs needs a write-fence rule |
| `pkg/sqlvfs` | ◐ | `selftest SQLite` on GODEEPDATA in the guest; on Parallels that's RAM (memfs), not a disk |

### The Mac (`make native`)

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

### Host (pure logic)

Still host-tested (run `go test ./...`): the shell language and builtins that need no device, the process table, tty, vt, klog, fonts, the device manager, capabilities, `vfs` with `memfs`, `ninep`'s protocol, SQLite on `memfs` (`pkg/sqlvfs`), `rtkit` trace parsing and matching, `sqlraw`'s layout and superblock encoding, FDT/ADT parsing, `tools/linuxref` parsing and reports, `tools/nofakes`.

## Adding tests

1. Can it run on Parallels? Add a step to `tools/pdcheck/parallels.steps` or a `selftest` test (`apps/sh/selftest*.go`), which runs inside the guest.
2. Mac-only? Add a `selftest` test (the Mac's autorun runs `selftest`), and record the result in `NativeMac.md` and the progress log after the boot.
3. Pure logic? A host test on plain data, run 50× under `-race`.
4. None of these yet? Write it down here and in the status doc as **not tested against real X; needs Y**. Never fake it.
