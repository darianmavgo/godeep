# GROK.md: godeep

Instructions for Grok working in this repository. The full project rules, build commands and constraints are in [`CLAUDE.md`](CLAUDE.md) (identical in substance to [`GEMINI.md`](GEMINI.md)); read it first and follow it as if it were written here. The rules below are repeated because they are the ones most often broken.

## No fake hardware

No fake hardware. Never write, keep or use anything that stands in for hardware: register models (no `mmio.Fake`, it's deleted), device or firmware models, simulated coprocessors, mailboxes, buses, NICs, disks, RAM disks, disk images or in-memory/generated disks used as disks (e.g. `fat.Format`, `block.MakeGPT`, in-memory `io.ReaderAt`/`io.WriterAt` disk builders), invented IOMMU/DART address-translation callbacks (`DARTLookup`), displays, framebuffers, physical memory, fake `/proc` or `/sys` trees, test-only roots, mocking libraries, replays of recorded traffic standing in for the other side, or tests that replay saved hardware/boot-status databases (`hardware.db` / `StatusConfirmed`) as passing tests instead of checking a real boot log. Real environments are the test environments: **Parallels counts as real** (`make parallels`, `make check-parallels`), so does the Mac (`make native`) and the host OS. Code that no real environment can run yet is written without a stand-in, and its untested state is said plainly in its status doc (`docs/mac/NativeMac.md` for the Mac) and the progress table's notes (`godev progress set`): "not tested against real X; needs Y". Never call fake-backed results "tested". Pure logic (parsers, encoders, protocol arithmetic, algorithms on plain data) may have host tests, which still run 50× under the race detector. Enforced: `go run ./cmd/godeep nofakes` runs first in `make test` and in the pre-commit hook; a software-only double of godeep's own software goes in `tools/nofakes/allow.txt` with its reason, and only the user adds entries. The procedure for finding and removing fakes: skill `no-fakes`.

## The rest, in brief

- Every kernel API takes `context.Context` first and returns promptly when it's cancelled.
- No bare `go` statements in kernel or program code: `p.Go(fn)`.
- Platform code only in `board/*`; `kernel/*` never imports `board/*`.
- **One app, one name, one database.** Every app is a godeep program with the same name on every target; there are no hosted apps. All app logic and state live in godeep and godeep.db; the native UIs (`mac-app`, `windows-app`, `linux-app`, `ios-app`) keep no state and no logic of their own (no SQLite, UserDefaults, QSettings, registry or files) and know only what godeep publishes to their components and what the user sends back. Skill `one-app` (`.claude/skills/one-app`, `.agents/skills/one-app`).
- Progress goes in the progress table (`docs/progress.db`, below), not the frozen `docs/TargetMyMacProgress.log`.
- At the end of a dev cycle, commit with `godev progress commit`, push `main`, and deploy the Mac. Skill `ship-main`. Do not ask.
- When the user is not watching, keep working and arm the wake loop before the turn ends. Skill `keep-working` (`.claude/skills/keep-working`, `.agents/skills/keep-working`, `.cursor/skills/keep-working`).
- Kill wait times. No waiting for shell or terminal. Execute steps with double time backoff do 3 rounds and then declare failure if the step still has not succeeded. Skill `kill-wait` (`.claude/skills/kill-wait`, `.agents/skills/kill-wait`, `.cursor/skills/kill-wait`).
- Tests start with `go test`, one directory and build tag per target (`docs/Testing.md`): `make test` (host, pure logic), `make check-parallels` (Parallels, `tests/parallels`), `make check-omarchy` (Omarchy on this Mac), `make check-native` (a native boot's log). `make check` lists those targets.
- Native Mac status and plan: `docs/mac/NativeMac.md`. Package tour: `docs/os/Layout.md`.

## Progress table: update it and commit after every dev cycle

Progress is kept as rows in **`docs/progress.db`** (SQLite, in git): one row per driver or subsystem (`drivers/apple/dcp`, `kernel/wm`) and capability (`brightness`), with three milestones: **started**, **parallels** (first seen working on Parallels) and **native** (confirmed by a native boot of the Mac). `docs/Progress.md` is generated from it; never edit that file by hand. The old `docs/TargetMyMacProgress.log` is frozen history (still guarded by the pre-commit hook; `godev progress "entry"` now refuses).

A dev cycle is one piece of work that builds and passes its tests. At the end of **every** one:

1. Update the rows it touched, as `grok`:
   ```
   go run ./cmd/godeep godev progress set DRIVER "CAPABILITY" --agent grok [--started now] [--parallels now|DATE|n/a] [--native "YYYY-MM-DD HH:MM"|n/a] --notes "evidence; what's left"
   ```
   A new capability is a new row. `--parallels` only when you saw it work on Parallels; `--native` only from a native boot's evidence (log, photo, ssh), with that boot's time. Built-but-not-run is said in `--notes` ("not tested against real X; needs Y"), never as a date. `godev progress ls [DRIVER]` shows rows.
2. Stage the files of this cycle by name (`git add PATH...`; never `git add -A`, never secrets), then commit with the message the table makes:
   ```
   go run ./cmd/godeep godev progress message                      # preview
   go run ./cmd/godeep godev progress commit --trailer "Co-Authored-By: Grok <noreply@x.ai>"
   ```
   `progress commit` stages `docs/progress.db` and `docs/Progress.md`, writes the subject from the changed rows (milestones first, then the notes' first sentence) and a body per row, and commits what is staged. If the commit fails, the changes stay pending.

This is standing permission to commit, push, and deploy at the end of each dev cycle, and only then: **always push `main` (`git push origin main`) and deploy + reboot GoDeep without asking**. On this Windows PC the Mac is on Wi-Fi: build `godev image BOARD=applem1`, `gooutside 192.168.4.200:5640 push` the image into **latest** (the boot menu defaults there), `slot switch latest`, reboot, and confirm the menu bar shows the new commit. Skill `ship-main` (`.claude/skills/ship-main`, `.agents/skills/ship-main`). Never commit someone else's unstaged work.

## Mac bring-up notes (2026-12-05)

How Linux and macOS manage these two functions, end to end, is [`docs/mac/RadioDrivers.md`](docs/mac/RadioDrivers.md). Open XNU has neither driver. The register-level mismatches below were diagnosed against Linux v6.12 (`brcmfmac/msgbuf.c`, `brcmfmac/pcie.c`, `hci_bcm4377.c`; copies were fetched to `/tmp`, not kept in the repo) and an earlier native log (`/mnt/godeepdata/godeep/log.txt` around 23:10 on 2026-12-04, `GOMAXPROCS=1`). That image died at clmload ioctl 263, and its Bluetooth probe faulted every BAR2 read. On 2026-12-05 the note was: do not reboot into godeep until asked, because `make native` with `REBOOT=1` left Omarchy. That hold is over; skill `ship-main` reboots after a deploy.

The 2026-12-05 12:37 boot is the current result (progress log 2026-12-05 16:39; banner `godeep 0.1.0`, no git revision). `wlan0` loaded CLM, TxCap, and calibration, joined `patrick-eero`, and DHCP gave `192.168.4.44/22`. `bt0` read BAR2 at `0x5c1000000`, booted its firmware, and connected an encrypted HID mouse. SMP was 10 of 10 and `smp: stable`. Items 1 and 2 below ran on the chip at least that far. Item 3's fault loop did not happen on this boot. Still unshown: a remote SSH or GoOutside client, and pointer motion.

Framebuffer is done. Commit `4ed329e` was confirmed faster on the panel (wide fills, one paint per multi-line write, write-back map, clean only the bytes just written). The old ~160 ms/line was not remeasured.

The 2026-12-05 note "Do not reboot into godeep until asked" is historical. Current deploys reboot the Mac; see skill `ship-main`.

### SMP: cores are max procs

`board/applem1/smppolicy.go` starts every core by default (`start=true`, `limit=0`). `finishSMP` in `smp.go` sets `runtime.GOMAXPROCS` to the number of cores that come up. Still off when:

- `godeep.nosmp`
- `godeep.smp=N` with `N < 2` (a bad value stays off and says why; `N > 1` caps the total, boot core included)
- the previous boot log contains `smp: releasing` and never `smp: stable` (crash-loop guard). `godeep.smp` or `godeep.smp=N` forces a start anyway. `godeep.smp.hold` still releases cores and runs no Go on them.

The 12-04 21:44 boot that worked was still opt-in (`godeep.smp`): 10 of 10, `smp: stable`, one 268 ms sched outlier. The 12-05 12:37 boot also reached `smp: stable` with `GOMAXPROCS=10` on the first line. Its boot arguments are not in the log. `pstore` had no previous boot, so the crash-loop guard would not have forced one core. `godeep.nosmp` is the way back to one core.

### Wi-Fi and Bluetooth on the 12:43 boot

This Mac: Wi-Fi PCI `14e4:4433` (`wlan0`, `drivers/broadcom/brcmfmac`), Bluetooth `14e4:5f71` (`bt0`, `drivers/broadcom/btbcm`, board `apple,madagascar`, stepping c2, vendor u). Linux `brcmfmac4387c2-pcie` and `hci_bcm4377` work here (firmware BCM4387/7 `20.96.31.0.8.7.148`). Largest-first BAR placement already matches Linux: Wi-Fi BAR2 CPU `0x5c0000000` / 16MB, BT BAR2 `0x5c1000000` / 4MB, Wi-Fi BAR0 `0x5c1400000` / 64KB, BT BAR0 `0x5c1410000` / 32KB. DMA goes through the function's translated allocator (Apple PCIe IOVA base `0x10000000`).

Items 1 and 2 below are what the 12:43 boot ran: CLM loaded, the join completed, DHCP completed. They were also host-tested as byte layouts (`go test -race` on `drivers/broadcom/brcmfmac`). The 2026-12-04 clmload timeout is the previous image. `wifi auto` reads `wifi.networks` from `GODEEPDATA:godeep/godeep.db`; on this machine that is one row, SSID `patrick-eero`. Item 3 is the old BAR2 fault. The 12:43 boot read boot stage `0x0` at Linux's BAR2 address and loaded the firmware; it does not by itself prove which probe change did that.

**1. Shared info, rings, indices, scratch, host-ready — ran on the 12:43 boot (shared version 7, host ready, CLM loaded).** `ParseSharedInfo` accepts versions 5..7. It reads `max_rxbufpost` at +34, the rx data offset at +36, and the ring-info pointer at +48. Five common ringmems are published (16 bytes each: item count and size at +4, DMA address at +8). When `DMA_INDEX` is set, one index buffer is allocated and its four IOVAs are written at ringinfo+20. An 8-byte scratch buffer and a 1024-byte ring-update buffer are published. Eight ioctl-response buffers and eight event buffers are posted, then mailbox 1 is written 1 when `HOSTRDY_DB1` is set. The doorbell is mailbox 0 = 1 at `0x140`, or `0xA20` when the PCIe2 core revision is 64 or above. The host publishes indices; the firmware is the D2H producer.

**2. Msgbuf types, ioctl completions, events, flow-ring TX, and the WPA2 join — ran on the 12:43 boot (join and DHCP).** Types match Linux v6.12: `IOCTL_CMPLT` `0x0C`, `WL_EVENT` `0x0E`, `TX_POST` `0x0F`, `TX_STATUS` `0x10`, `RXBUF_POST` `0x11`, `RX_CMPLT` `0x12`. The ioctl request id is `0xFFFE`; the response bytes come from the posted buffer named by the completion. `Connect` follows `brcmf_cfg80211_connect` for PSK on bsscfg 0: iovars `wpa_auth` (`0xC0`, then `0x80`), `auth` 0, `wsec` 4, `sup_wpa` 1, then `WLC_SET_WSEC_PMK` as a 132-byte `brcmf_wsec_pmk_le` (key_len 32, flags 0), then the `join` iovar (68 bytes, broadcast BSSID, scan times -1). `WLC_SET_SSID` (36-byte SSID, no channel) is the fallback. `prepareStation` runs once after the MAC read: `WLC_UP` 0, infra 1, power save off, scan dwells, fake-frag, `mpc` 1, the default join preference, and a 27-byte WCC `event_msgs` mask. WPA2 is up only after SET_SSID success and PSK_SUP status 6. `Send` returns not-associated until then. Bring-up stages are `d.Logf`'d.

**3. Bluetooth BAR2 faults after an incomplete function-level reset (2026-12-04 image).** The 12:43 boot did not fault: boot stage `0x0`, firmware loaded, HCI up, encrypted mouse. The 23:10 log, for the previous image: OTP via BAR0 works (`BAR0 0x5c1410000+0x8000`, `BAR2 0x5c1000000+0x400000`), then every BAR2 read faults (`0x0`, `0x1000`, `0x100000`, `0x200000`, bootstage `0x200454`, RTI `0x20045c`), with and without a second FLR, three restarts, `failed: btbcm: BAR2 faults`. The fault string is Go's sigpanic for any data abort. Wrong CPU address is disproven (this is Linux's address). `bar2_offset` is 0 on BCM4387 (only BCM4388 uses `0x200000`). Unmapped page is disproven (BAR0 in the same block works). Bridge memory-window math for `0xc0000000`–`0xc14fffff` is `0xc140c000` and is correct if that write runs. Apple's PCIe driver does not program an extra aperture. Config windows already match Linux for BCM4387: BAR0 window1 `0x18002000` at cfg `0x80`, window2 `0x18109000` at `0x70`, core2 window2 `0x18106000` at `0x78`, BAR2 window `0x19000000` at `0x84`, subsystem ctrl `0x88` clears bit 19 and sets bit 16. ASPM disable is BCM4377 only. Linux's probe does `pci_reset_function` (saves and restores the whole config space; a failure is a warning), waits 100 ms, enables the device and bus master, writes the windows, maps BAR0 and BAR2, parses OTP, then reads bootstage `0x200454`. It never reads BAR2 offset 0. Godeep's FLR saves and restores 16 dwords and the first probe always resets before any BAR2 read; the no-FLR retry happens only after that. The change to try: no FLR on the first try, write the same windows, read them back, and read only bootstage `0x200454`. Log the raw BAR0/BAR2 config dwords, cfg `0x84` readback (`0x19000000`), and the root-port `PCI_MEMORY_BASE`, so a boot can tell a bad BAR value from a device abort. Do not keep the multi-offset, multi-FLR loop as the fix. A data abort's FAR/ESR, if the fault path can expose them, distinguishes a translation fault from an external abort. Host stack above the controller is `net/bluetooth`; bonds are `bluetooth.bonds` in `godeep.db`.
