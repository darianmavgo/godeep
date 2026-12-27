# Testing godeep

Every test starts with `go test`. Which machine it needs is in the path and the build tag, so a test never runs somewhere it can't mean anything:

| Target | Where it runs | Command | Make | What it is |
|---|---|---|---|---|
| **Host** | macOS (any Go host) | `go test ./...` | `make test` | pure logic only: parsers, encoders, the shell's language, the process table, protocol arithmetic. Runs 50× under `-race` for new code. `make test` first runs `tools/nofakes` |
| **Parallels** | macOS, with the GoDeep VM | `go test -tags parallels -v ./tests/parallels/` | `make check-parallels` | boots godeep in the VM and drives it over the serial console and ssh |
| **Omarchy** | Omarchy (Asahi Linux) on this Mac | `sudo -E go test -tags omarchy -v ./tests/omarchy/` | `make check-omarchy` | the capture kit and the Linux reference, on the real hardware |
| **godeep native** | macOS, after a native boot | `go test -tags native -v ./tests/native/` | `make check-native` | reads what the native boot left: its `selftest` report, driver failures, RTKit traces vs Linux |
| **godeep native, unattended** | Omarchy on this Mac | `godev hwloop boot DEVICE TestA,TestB` | — | boots godeep for those selftests only, comes back, grades its log and resumes Claude (`docs/mac/HWLoop.md`) |
| **native link** | this computer, Mac running native godeep | `go test -tags gooutside -v -count=1 -timeout 2m -run TestNativeConnectivity ./tests/gooutside/` | `make check-native-link` | GoOutside to the Mac: verifies `proc:/version` says `godeep/arm64`, plus `NPU` (`selftest TestANE`), `Tailscale` (`selftest TestTailscale`), and `GomiumTelemetry` (`proc:/meminfo` + `ps`). `GOOUTSIDE_TARGET=HOST:5640` or a LAN beacon |
| **focus (this computer)** | macOS, Linux or Windows, live | `go test -tags focus -v -count=1 ./tests/focus/` | `make check-focus` | is the site block in force now: real godeep.db policy, the real hosts file, names resolved by the system resolver (`netdns=cgo`), port 443 refused, allow-list exceptions still resolve |
| **web (this computer, live internet)** | macOS, Linux or Windows, online | `go test -tags web -v -count=1 ./tests/web/` (`GOMIUM_SHOTS=DIR` keeps the PNGs) | `make check-web` | Gomium against mavgo.com, darianhickman.com and google.com/gmail on a temporary godeep.db: page, goja, images, ≤ 4 layers, a second visit cheaper through the hash cache, each window and a 3-tab window drawn by cpurender. Page requests to localhost are refused and flagged. `TestWebLocalhostListeners` fails with a `REVIEW:` line for every service listening on localhost (Linux: /proc/net; macOS lsof and Windows netstat written but not yet run) |
| **video session (this computer)** | Windows (any host Gomium runs on), with a Chromium checkout | `go run ./tools/videosession -chromium DIR -in gomium`, then `-in chrome`, and compare | — | a page with a small player of its own treats `<video>` as a long YouTube session does: quality changes, jumps, speeds, 30 minutes with old parts removed, a full buffer, slow and broken connections. For H.264 and AAC on the Mac: serve with `-addr IP:PORT` and open `http://IP:PORT/?kind=mp4&agent=mac` in Gomium there |
| **signing in and security** | this computer (Windows, macOS, Linux), before an install | `go test -run 'TestSignIn\|TestSecurity\|TestPageBehind' ./apps/gomium/gomiumgio` | `make check-signin` | Gomium's window against sites served on this computer: passwords, approval on a phone, "Sign in with…" by pop-up and redirect, sliding forms, cookies, CORS, frames, sandboxes, CSP, certificates. No real site or account. About 40 s, in five parts side by side. What it leaves out: "Signing in and security" below |
| **remote UI (ssh forward)** | Parallels now; native from the Windows dev station (not yet run) | `go test -run 'IPC|Forward' ./apps/sshd`, `go test -run HostIPC ./kernel` (host); then `make parallels PD_VIEW=headless LOOK=0`, `ssh -N -L /tmp/gd-remote.sock:localhost:5643 root@VM`, `GODEEP_CONTROL_SOCKET=/tmp/gd-remote.sock GoDeep --shots DIR` | — | the native UI apps driving a bare-metal godeep through sshd's forward to its IPC service |
| **signing in on real sites** | this computer, live internet, with the Chromium 162 build | `go test -tags signin -v -count=1 -run TestSignInLive ./tools/modecheck` | `make check-login` | Chromium 162 and Gomium as chromium162 sign in on three practice sites with a form. All traffic is recorded and compared: "Signing in on real sites" below |

Test names say the target too (`TestParallels…`, `TestOmarchy…`, `TestNative…`), so a `-v` log reads on its own. Each target's `TestMain` refuses to run on the wrong machine and says why. The shared pieces (the serial console, ssh with a time limit, Parallels, reading a `selftest` report) are in `tests/target`. `make check` prints this list and does not boot anything.

## Signing in and security

`make check-signin` runs these against web sites that the test serves on this computer, with made-up accounts. They run on the PC's own network stack and graphics, so they say nothing of the Mac's drivers.

Covered: password forms, approval on another device, "Sign in with…" through a pop-up and through redirects, forms that slide in; which cookies are kept and sent where; the referrer; forms, storage and leading the tab away in frames and sandboxes; X-Frame-Options and `frame-ancestors`; CORS; Content-Security-Policy; http inside https; wrong certificates; HSTS; canvases with other sites' pictures.

Not covered, for they need a real site or account: whether Google, Facebook, YouTube or a bank lets Gomium in, bot checks, passkeys and security keys.

Known differences from Chrome, not fixed yet:

- `top.postMessage` from a frame in a frame reaches its parent, not the top, and such a frame can't see `parent.location`.
- A page can't reach into the document of a pop-up of its own site; frames don't have `opener.location`.
- A host's own cookie and one for its whole domain, with the same name and path, replace each other.
- Content-Security-Policy: style attributes aren't checked, nothing is reported to the site, no Trusted Types, scripts may fetch `data:` and `blob:` addresses, a policy in a meta element that a script adds doesn't count, blank pop-ups don't take over their opener's, and a refused `eval` fires no event.

## Signing in on real sites

`make check-login` has the plain Chromium 162.0.8227.0 and then Gomium in mode `chromium162` open the same sign-in page, type a name and a password, click the button and, where the site has one, open a second page. It passes if both are signed in on each. The sites are made for this and take a name and password that anyone may use (the-internet.herokuapp.com, quotes.toscrape.com, practicetestautomation.com). Never put an account of a person there. `LOOK=only` opens the pages and types nothing. `go test -tags signin -run TestSignInHere ./tools/modecheck` does the same with a site that the test serves on this computer.

A site where an account is needed is a second part, that a person starts: `go run ./tools/modecheck -account https://github.com` asks for the name and the password at the terminal and keeps them in godeep.db (`web_secrets`, the password encrypted), and `go test -tags signin -v -count=1 -timeout 20m -run TestSignInGitHub ./tools/modecheck -args -github` signs in with them, once with each browser. If the site wants a code or anything else, the test leaves that to the person, in the window that is open for it. Its captures hold the password; what it prints has neither that nor the name. Use an account made for it.

The captures go to a new folder in `../godeep-private/captures` (`-args -save DIR` for another): for each site `differences.txt`, and for each browser the pictures, `traffic.json` (connections, requests and answers in order, with headers as sent), `bodies/`, `raw/` (each connection's bytes as they went), `keys.log` (what they were encrypted with) and the browser's own log. `tools/wiretap` records and reads them. It passes the bytes on as they are, so a site sees each browser's own TLS and HTTP/2.

To know when reading the differences: Chromium runs without a window and says so (`HeadlessChrome` in its name, which the comparison leaves out), and some sites answer that with 403. HTTP/3 is off in both. Gomium runs as `webterm` does: the window's engine and network code, without the window.

### Forms

`go test -tags signin -v -count=1 -run TestFormsHere ./tools/modecheck` serves 32 forms on this computer, with every kind of field, and has Chromium 162 and Gomium as chromium162 fill them in with single keys and clicks and send them. What arrives is compared, field by field and byte by byte. It fails as long as anything differs, and lists it; `-args -save DIR` keeps the pictures and `result.txt`. `TestFormsLive` does the same once with two public pages made for trying forms, httpbin.org and selenium.dev, and keeps the traffic as above. The dates are typed in the order year, month, day, as this computer has them. `-args -form NAME` tries one form only. The colour and drop-down pop-ups are not opened, and a file is given to both without a dialog (Windows' own is tried by `TestDialog` in `cmd/gomium`, on a desktop that nobody sees).

## No fake hardware

Nothing in this repository stands in for hardware: no register models, device or firmware models, simulated coprocessors, buses, NICs, disks, RAM disks, disk images or in-memory/generated disks used as disks (`fat.Format`, `block.MakeGPT`, in-memory `io.ReaderAt`/`io.WriterAt` disk builders), invented IOMMU/DART address-translation callbacks (`DARTLookup`), displays, framebuffers, fake `/proc` or `/sys` trees, mocking libraries, replays of recorded traffic, or tests that replay saved hardware-status databases (`hardware.db` / `StatusConfirmed`) instead of checking a real boot log (CLAUDE.md, GEMINI.md, GROK.md). **Parallels is a real environment**, as are the Mac, Omarchy on the Mac, and the host OS for pure logic. Code that no real environment can run yet has no test, and its docs say **"not tested against real X; needs Y"**.

Enforced by `go run ./tools/nofakes`: the first step of `make test`, and the pre-commit hook. Software-only doubles of godeep's own software are listed with their reasons in `tools/nofakes/allow.txt`; only the user adds entries. Finding and removing fakes in any project: skill `no-fakes` (`.claude/skills`, `.agents/skills`, and the user-level copies).

On 2026-12-02 every fake was deleted, with every test that used one: 61 test files deleted, 34 trimmed, plus `mmio.Fake`, `drivers/apple/asc/asctest`, `drivers/virtio/mmio/virtiotest`, `drivers/virtio/pci/legacytest`, the RAM disk (`block.Mem`, `mkfs.sqlfs -ram`, guest `selftest SQLFS`) and the Omarchy kit's fake-root mode. `tools/fakem1n1` had already been removed on 2026-11-28.

## Parallels: `tests/parallels`

On the macOS host, with Parallels Desktop and the GoDeep VM (`make parallels-setup` once).

- `make check-parallels` builds the image and boots it (`make parallels LOOK=0 BOOTARGS=godeep.nodesktop`: the console shell on the serial port), then runs, in order:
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
- `make check-parallels REUSE=1` uses the running VM. `LOOK=0` skips the visual scenario. To run one test: `go test -tags parallels -run 'Selftest/TestSQLite' ./tests/parallels/ -args -reuse`. Other flags after `-args`: `-native=false`, `-vm NAME`.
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

- the default log is `/Volumes/GODEEPDATA/godeep/log.txt`, written by `logd` to the SSD's FAT32 partition labelled GODEEPDATA (mounted on the 2026-12-05 and 2026-12-09 boots). A USB stick with that label is the fallback when the SSD is not up;
- beside it, `godeep/console.txt` is **everything the console printed** this boot (autorun output included), as plain UTF-8 with escapes stripped: `klog.Tape`, up to 32 MB in memory, written by `logd` as soon as it finds the disk (it looks every 0.5 s until then, then saves every 5 s); `console.prev.txt` is the boot before. On the Mac the screen shows the boot screen instead of this text (`godeep.verbose` on the boot line shows the text);
- `make check-native LOG=FILE` reads any saved log: `dmesg` copied over ssh when there's a network, `rtkit -o` output, a log from the stick.

It runs:
- `TestNativeBootReport`: the autorun's `selftest`, one subtest per guest test
- `TestNativeDrivers`: every driver the device manager gave up on (`NAME: failed: …`) is a failure; restarts are logged
- `TestNativeRTKit`: with `godeep.rtkittrace` in the boot args, each traced coprocessor compared message by message with Linux's boot trace from Omarchy (`testdata/linuxref/*/rtkit/*.boot.trace`)

The 2026-12-05 boot wrote `GODEEPDATA:/godeep/log.txt` (SQLite passed, Wi-Fi joined, 10 cores). Whether `make check-native` has been pointed at that file is a separate step: with no log it fails and says where it looked. `godeep/console.txt` (the console tape) is written by the same `logd` path; it has not been read back from a boot yet.

## Inside godeep: `selftest`

The guest suite (`apps/sh/selftest.go`) runs inside godeep wherever it boots: from `TestParallelsSelftest`, from the Mac's autorun (`kernel/autorun.go`), or by hand. Its output is go test's format, and its results also go to the kernel log, which is how `tests/native` reads a Mac boot's. Each guest test says where it can mean something; elsewhere it's skipped with that reason. `selftest -list` shows them:

| Guest test | Runs on |
|---|---|
| `TestCores`, `TestHeap`, `TestSpawn`, `TestKill`, `TestPing`, `TestRAM`, `TestDevices`, `TestNet`, `TestDisplay`, `TestDesktop` (uses the desktop with keys and the pointer, and leaves pictures named `selftest ...` in `screenshots`), `TestSMP`, `TestFiles` (random changes to files on `GODEEPDATA`, each read back), `TestSQLite` | any |
| `TestSound` (plays tones, a voice and music on the speakers and listens with the microphones; leaves audio shots named `selftest ...` in `audio_shots`; `TestVideo`, `TestRecord` and the narrator in `TestDesktop` leave theirs too) | mac |
| `TestRTKit` (the SMC's and SSD's coprocessors) | mac |

## Where each piece is tested now

"Not tested against real X; needs Y" is the honest status of everything without a real environment. ✅ = exercised by a real environment, with how. ◐ = runs in a real environment but the part listed isn't exercised. ✗ = not tested against anything real.

### On Parallels (`make check-parallels`)

| Package | Status | How / what's missing |
|---|---|---|
| `board/virt`, `kernel/pgtable`, `kernel/irq`, `kernel/mmio` | ✅ | every Parallels boot (MMU, GIC interrupts, all register access); `make check-parallels` |
| `drivers/virtio/gpu` | ✅ | the desktop on virtio-gpu (`lsdev gpu`, desktop step, `pdlook`) |
| `drivers/virtio/net`, `net/netstack` | ✅ | DHCP, `ifconfig`, ssh to the VM (`make check-parallels`) |
| `drivers/virtio/mmio`, `drivers/virtio/rng` | ◐ | run at every boot; nothing checks the RNG seeding or the mmio transport by itself. Needs a guest `selftest` test |
| `drivers/simplefb`, `kernel/wm`, `pkg/compositor`, `kernel/gpu` | ✅ | the boot console and the desktop on Parallels (`pdlook`) |
| `drivers/arm/pl011` | ◐ | the serial console `make check-parallels` types into; input only |
| `drivers/arm/pl061` (power button) | ✗ | not tested against the VM's power button; needs a `prlctl` power-button test in `tests/parallels` |
| `drivers/hda` | ✗ | starts at boot; not tested against real sound output; needs a playback check on Parallels |
| `drivers/nvme`, `kernel/block`, `fs/fat`, `fs/ext4`, `fs/sqlfs`, `pkg/sqlraw` | ✗ on Parallels | **not tested against a Parallels disk.** The GoDeep VM has no data disk: Parallels refused to attach one (2026-12-01). Needs the NVMe data disk attached (`make parallels-data`), then `selftest` steps that read, write and fsck it. On the Mac, NVMe and FAT on GODEEPDATA are ✅ (2026-12-05, below). `sqlfs` still needs a raw partition and a write fence |
| `pkg/sqlvfs` | ◐ | `selftest SQLite` on GODEEPDATA in the guest. On Parallels that volume is RAM (memfs). On the Mac it is the SSD (2026-12-05, `TestSQLite` pass) |

### On the Mac (`make native`, checked with `make check-native`)

Status from `docs/mac/NativeMac.md` (photos and logs of real boots). Every row without ✅ is **not tested against real hardware**.

| Package | Status | Evidence / what's missing |
|---|---|---|
| `board/applem1`, `drivers/simplefb`, `drivers/apple/{spi,spihid,gpio,pmgr,wdt}` | ✅ | native boots 2026-11-25/26, 2026-12-01. SMP: 10 of 10, stable, 2026-12-04 and 2026-12-05 |
| `drivers/apple/{spmi,fpwm}` | ◐ | "ready" on the Mac (2026-11-26); `kbdlight` not exercised |
| `drivers/apple/aic` | ◐ | events polled every 1 ms; no IRQ/FIQ exception tested |
| `drivers/apple/{asc,smc,ans,sart}`, `drivers/nvme`, `pkg/sqlvfs` on GODEEPDATA | ✅ | 2026-12-05 12:37: `smc` and `nvme0` ready, `nvme0p5` mounted, `TestSQLite` pass, `godeep/log.txt` written. `halt` powering the machine off is not a separate line in that log. `BOOTGODEEP1` fence (2026-12-09) is built and not booted |
| `drivers/apple/{dart,sio}` | ✅ RTKit path | 2026-12-07 20:24: `dma.Bus` let `sio` and `dcp0` finish RTKit boot. SIO DMA transfers and audio are not shown working |
| `drivers/apple/dcp` | ◐ | 2026-12-08: IOMFB at boot, desktop swaps through `dcp0` (392 frames). Brightness and vsync pacing not run |
| `drivers/apple/agx` | ◐ | 2026-12-07 20:24: UAT handoff and RTKit up, ~54 s, no fault. No compute job |
| `drivers/apple/pcie`, `drivers/broadcom/{brcmfmac,btbcm}` | ✅ | 2026-12-05 12:37: Wi-Fi joined and DHCP; Bluetooth firmware up and an encrypted HID mouse connected. No pointer motion and no SSH client in that log |
| `drivers/apple/{i2c,cd321x,dwc3}`, `drivers/usb/xhci` on the Mac | ◐ | ports reach "waiting for a cable" (2026-11-26); nothing has been plugged in |
| `drivers/apple/{isp,ane,acio,audio,mca,admac,tmp103,dp855,uart}`, `drivers/sdhci` | ✗ | not exercised on the Mac (SD slot empty, `mmc0` CMD55 failed on 2026-12-05; ACIO needs a USB4 cable) |
| `pkg/gooutside` on the Mac | ✅ LAN | 2026-12-09: `gooutside` and `goshare` answered Windows 11 over Wi-Fi. Tailscale reached the control plane and did not finish login (`docs/os/GoOutside.md`) |
| `tools/m1n1boot` | ✅ | `make native` rebuilds the real `m1n1/boot.bin`. 2026-12-09: the `latest` slot booted; `slot-a` / `slot-b` are unit-tested and not booted |
| `fs/btrfs`, `tools/anylinuxfs` | ✗ | not tested against a real Btrfs/FAT32/GPT disk or Linux partition (only pure-logic checksum/decompression/plist/alignment unit tests on host); needs a real Omarchy Btrfs partition or macOS `diskutil` device run |
| `pkg/goboot/kboot` full driver handoff | ✗ | DART/carveout driver handoff not tested with a real Mac DART translation table on host; needs a real native Mac boot via GoBoot |

### On the host (pure logic, `make test`)

Still host-tested (run `go test ./...`): the shell language and builtins that need no device, the process table, tty, vt, klog (including the console tape), fonts, the device manager, capabilities, `vfs` with `memfs` (including `Documents:` as a subvolume), `ninep`'s protocol, SQLite on `memfs` (`pkg/sqlvfs`), `pkg/settings` through schema 17, `pkg/ai` request encoding, `pkg/gioapp` and Gio `cpurender`, `pkg/bootslot`, `pkg/gooutside` discovery on one host, `rtkit` trace parsing and matching, `sqlraw`'s layout and superblock encoding, FDT/ADT parsing, `tools/linuxref` parsing and reports, `tools/nofakes`. Host tests do not stand in for a Parallels window or a native boot.

## Adding a test

1. **Pure logic** (no device behind it, plain data in and out)? A host test next to the code, run 50× under `-race`.
2. **Something Parallels has** (the kernel, virtio devices, the desktop, the network)? A `TestParallels…` in `tests/parallels`, or a guest test in `apps/sh/selftest*.go` (`where: "any"` or `"parallels"`), which `TestParallelsSelftest` runs.
3. **Mac hardware?** A guest test with `where: "mac"`. The Mac's autorun runs it; `tests/native` reads the result. Record it in `docs/mac/NativeMac.md` and the progress table (`godev progress set ... --native`).
4. **Linux's behaviour on this Mac** (the reference)? A `TestOmarchy…` in `tests/omarchy`.
5. **None of these yet?** No test. Write it down in the tables above and in the status doc: **not tested against real X; needs Y**. Never fake it.

## The guard of main

GitHub tests every push to main (`.github/workflows/main-guard.yml`, `tools/mainguard`): the packages with changed files and
those that import them, on Windows in four parts. What fails twice is run on the commit before the push too, so that the
summary of a red run names the tests that this push broke and its commits. `go run ./tools/mainguard -before origin/main`
does the same here.
