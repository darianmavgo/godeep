# The driver dev loop: findings and changes (night of 2026-12-02)

Written overnight after gosmc run 1 (`bin/omarchy/gosmc-20261202-195744.log`) failed and blacked out the screen. The question: is there enough working to make troubleshooting godeep's Go drivers faster and more certain? Yes. Below is what I found, what I changed, and what needs your hands or your decision. **Nothing touched hardware tonight**: no gosmc run, no boot-config change, no tracefs (no root). Tonight's changes are uncommitted; last night's IOReport echo is in your commit `9a91da3`.

## In two minutes

1. **Run 1's cause can now be read from its own log.** `rtkitdiff` takes the log and Linux's SMC boot trace and ends with: *the firmware went quiet after 7 of Linux's 572 firmware messages; its last to godeep was "IOReport 0x8 (the AP must echo it)"; godeep sent only buffer replies after it.* That's the bug fixed last night (`kernel/rtkit` now echoes IOReport types 8 and 0xc), found by a tool rather than by reading.
2. **Linux's reference traces had a blind spot.** They contain none of the AP's messages on endpoints 0x00–0x04, for any coprocessor: the handshake replies, the buffer replies and the IOReport echo were exactly what we needed to see. Cause: those sends were inlined, so the kprobe never fired. Fixed in the kit (a probe on `apple_mbox_send`). **It needs one re-capture by you** (below).
3. **gosmc no longer leaves you at a black screen.** If macsmc can't be rebound, it syncs the log and reboots after 15 s (`-k` to stay). On a failed start it now asks the SMC to quiesce, which may let macsmc take it back with no reboot at all. Every run ends with the Linux comparison appended to its log.
4. **One correction to last night:** "run it over ssh" was wrong. Wi-Fi goes down with the SMC (its PCIe root ports use the SMC's GPIOs), so ssh during a run needs a USB-C Ethernet adapter.

## Morning, in order

```
sudo sh tools/omarchy/setup.sh --undo           # drop kit 1's boot arguments (godeep.capture=3)
sudo sh tools/omarchy/setup.sh --boot-trace     # kit 2's (godeep.capture=4, adds the mbox_tx probe); next boot
sh tools/omarchy/gosmc.sh                       # run 2: tests the IOReport echo. Screen goes black while it runs
#   it ends with "--- compared with Linux": read that first (tail bin/omarchy/gosmc-*.log)
#   if macsmc doesn't come back it reboots by itself, which is the reboot the next step needs
reboot                                          # if gosmc didn't
sudo sh tools/omarchy/capture.sh boot           # the first boot trace with Linux's side of every handshake
make omarchy-ref && make check-omarchy             # BootTrace now also checks for Linux's HELLO reply
```

Then `go run ./tools/linuxref rtkitdiff -dev smc testdata/linuxref/<new>/rtkit/smc.boot.trace bin/omarchy/gosmc-<run 2>.log` compares both directions, with nothing skipped.

What run 2 can show:
- **PASS**: the handshake, `#KEY` (2052 keys, per Linux's trace), the devices, NTAP, events during `-listen`, then the hand-back. macsmc rebinds and the screen returns.
- **A new stall**: the comparison's last lines name the firmware's last message and what godeep sent after it. With a kit-2 trace, it also shows what Linux sent at that point.

## What I found

### 1. Linux's SMC boot confirms the IOReport diagnosis

In the 2026-12-02 boot trace (`testdata/linuxref/20261202-194653-boottrace/rtkit/smc.boot.trace`), the SMC sends one IOReport 0xc and then **twelve** IOReport 0x8 messages before its IOP power ack (`< ep 0x00 0x0070000000000020`). godeep got one 0x8 and then nothing. A firmware that sends the next message only after each echo would produce exactly that. This is strong evidence, but not yet proof; run 2 is the proof.

### 2. The reference traces were blind to the AP's system-endpoint messages

| boot trace | AP → firmware messages | of them on endpoints 0x00–0x04 |
|---|---|---|
| smc | 544 | 0 |
| dcp | 1068 | 0 |
| gpu | 830 | 0 |
| aop | 76 | 0 |
| sio | 17 | 0 |
| nvme | **0** | 0 |

`apple_rtkit_management_send` and `apple_rtkit_ioreport_rx` aren't in `/proc/kallsyms`: they were inlined, and so were their calls to `apple_rtkit_send_message`. Only drivers calling it from outside rtkit.c (macsmc on 0x20) reached the probe. The SSD's driver never does, so the SSD's trace has no AP side at all. `apple_mbox_send` is a global function in another file (`drivers/soc/apple/mailbox.c`), and the kernel (clang 18) is built with no LTO, so every send passes through it. Its arguments come from `include/linux/soc/apple/mailbox.h` in the installed headers: `struct apple_mbox` starts with its `struct device *`, and the 16-byte message is passed by value in x1/x2.

### 3. rtkitdiff's answer for run 1 was misleading

The old comparison walked both traces in one strict order. Its first difference was godeep's IOP power-on, which Linux also sent but didn't record (finding 2). It now compares endpoint by endpoint, skips (and says so) what a pre-kit-2 trace can't show, describes every message, and ends at the firmware's last message:

```
ep 0x04 (ioreport): godeep stopped after 3 of Linux's 14 messages; Linux went on with:
    1  same    < ep 0x04 0x0010100291e68000  buffer request: 0x1000 bytes at 0x291e68000
    2  same    < ep 0x04 0x00c0000000000000  IOReport 0xc (the AP must echo it: Linux apple_rtkit_ioreport_rx)
    3  same    < ep 0x04 0x0080000000000000  IOReport 0x8 (the AP must echo it: Linux apple_rtkit_ioreport_rx)
    4  Linux   < ep 0x04 0x0080000000000000  IOReport 0x8 (the AP must echo it: Linux apple_rtkit_ioreport_rx)
...
the firmware went quiet after 7 of Linux's 572 firmware messages. Its last to godeep (message 15 of godeep's):
   15  fw      < ep 0x04 0x0080000000000000  IOReport 0x8 (the AP must echo it: Linux apple_rtkit_ioreport_rx)
godeep sent after it:
   16  godeep  > ep 0x01 0x0010400291e60000  buffer reply: 0x4000 bytes at 0x291e60000
   17  godeep  > ep 0x04 0x0010100291e68000  buffer reply: 0x1000 bytes at 0x291e68000
```

SMC messages are decoded too: `> ep 0x20 0x234b455900041010` reads as `read key '#KEY', 4 bytes (id 1)`, and its reply `0x0408000000041000` as `bytes 00 00 08 04`, which is 2052 keys. That agrees with Linux's last key-by-index request, index 2051.

### 4. Why Linux couldn't take the SMC back

When macsmc is unbound, the SMC goes to AP and IOP power 0x20 → 0x10 (quiesced). gosmc woke it, and the firmware stopped mid-boot waiting for the echo. On rebind, macsmc waits for a HELLO that a half-booted firmware never sends again: `endpoint discovery failed: -62`, three times. From then on, only a reboot helps. gosmc used to skip its hand-back when the start failed; it now always asks for quiesce. Whether the firmware honours that mid-boot is unknown.

### 5. What depends on the SMC (sysfs device links)

`macsmc-gpio` → PCIe root ports `0000:00:00.0` and `0000:00:01.0` (Wi-Fi/BT, SD reader) and `289c00000.dcp` (dcpext0, HDMI). The internal panel's DCP (`38bc00000`) doesn't depend on the SMC. It goes dark only because both DCPs are components of one appledrm device.

### 6. The SMC is the only coprocessor userspace can drive with /dev/mem alone

At boot each firmware asks for its crashlog, syslog and IOReport buffers. Only the SMC's requests carry an address: its SRAM, `0x291e6…`. AOP, SIO, the SSD, DCP and the GPU send IOVA 0, meaning "AP, allocate this and map it in my DART". From userspace that needs VFIO. The kernel has `CONFIG_VFIO_PLATFORM=m` and `CONFIG_APPLE_DART=y`, so it's a route for later, not tonight. It also means godeep's buffer allocation and DART mapping are exercised only natively, and they sit under the SSD's failure.

### 7. Smaller things

- **The PMP is an unused RTKit coprocessor.** Mailbox `28ec08000.mbox` has no consumer: it belongs to `pmp@28e700000`, `status = "disabled"` in Linux's tree. In principle, it's a handshake target that needs nothing unbound. It's also a power-management processor, and I wouldn't touch it without your decision.
- **`dcp.boot.trace` mixes three DCPs.** `38bc00000.dcp`, `289c00000.dcp` and `28cc00000.dcp` all end in `.dcp`, and the importer names devices by that suffix. Not fixed; it matters when DCP work starts.
- macsmc is a module, but it loads from the initramfs, and the kernel command line is inside the UKI (`ENABLE_UKI=yes`). Both affect the proposal in the next section.

## Proposals, ranked (not built: each needs your decision or your hands)

1. **A USB-C Ethernet adapter.** It's the single biggest loop improvement. Omarchy runs become watchable and drivable over ssh while Wi-Fi is down. Native godeep gets a network without Wi-Fi (NativeMac Phase 0.3: `tools/logrecv`, ssh, then kexec). The same adapter serves both.
2. **An SMC-free Omarchy boot** (Linux never loads macsmc). There's no unbind cascade: no Wi-Fi in that boot either, but the panel should stay lit on m1n1's framebuffer, since `CONFIG_DRM_SIMPLEDRM=y` and appledrm never binds without dcpext0. The SMC would also be in the state iBoot left it, which is what native godeep gets; the unbind approach hands it over quiesced by Linux. gosmc can run again and again in that boot. The cost: no battery or power button, and power-off won't work (reboot does, through the watchdog). How: macsmc loads from the initramfs and the command line is in the UKI, so this needs either a second boot entry with `module_blacklist=macsmc` or an initramfs without macsmc. Making a second entry with Omarchy's Limine tooling is the open question. A persistent change to the only entry is too risky: LUKS root, so macOS can't repair it. **Every effect here is a prediction, not tested.**
3. **VFIO-platform for one DART coprocessor (AOP or SIO)**, to run the buffer-allocating half of RTKit from userspace. Unbinding AOP costs the ambient-light and lid-angle sensors and the mics; SIO costs speaker DMA. Neither has a display cascade. It's research: whether VFIO type1 works over Apple's DART is unknown.
4. **Native Phase 0** stays the bottleneck for what Omarchy can't test (cold boot, AIC, SMP, the SSD): logs on a USB stick (0.2), then the adapter from 1 (0.3), then kexec (0.4).

## What changed tonight

| File | Change | Checked |
|---|---|---|
| `kernel/rtkit/describe.go` (new) | `Describe`, `DescribeTrace`, `EndpointName`, `AppDescriber`: messages in words | host tests, `-race -count=50` |
| `kernel/rtkit/trace.go` | `CompareTraces(linux, godeep, newApp)`: per endpoint, blind-endpoint aware, firmware-went-quiet summary | host tests (run 1's exchange as data), `-race -count=50` |
| `drivers/apple/smc/describe.go` (new) | `NewDescriber`: SMC commands and replies (keys, key-by-index swab, INIT reply) | host test with Linux's trace messages, `-race -count=50` |
| `tools/linuxref` | `rtkitdiff` uses the SMC describer; importer parses `mbox_tx`, reads `mailboxes.tsv`, keeps each send once | host tests, `-race -count=50` |
| `tests/native` | `TestNativeRTKit` uses the new comparison | `go vet -tags native` |
| `tests/omarchy` | `BootTrace` wants `godeep.capture=4` and Linux's HELLO reply; `Trace` wants `mbox_tx` events | `go vet -tags omarchy`; **not run** (needs root) |
| `tools/omarchy/lib.sh`, `trace.sh`, `capture.sh`, `setup.sh` | kit 2: `mbox_tx` probe, `mailboxes()` → `mailboxes.tsv`, MARK `godeep.capture=4` | live on 2026-12-02 21:13 (`trace.sh`): fires, names the mailbox (after fixing a one-load-short name fetch), the importer keeps each send once; `make check-omarchy` passes. **Not yet seen: a system-endpoint send** (idle and brightness have none); the next boot trace is the test |
| `tools/omarchy/gosmc/main.go` | quiesce on a failed start too (`handBack`) | `go vet`, build; **not tested against the real SMC** |
| `tools/omarchy/gosmc.sh` | `-k`; reboot when macsmc doesn't come back; rtkitdiff appended to every log; ssh note corrected | `sh -n`; **not run** |
| `docs/mac/UseOmarchy.md`, `docs/Testing.md` | the probe gap, kit 2, the new comparison | |

`make test` steps all pass on Omarchy: `nofakes`, `go vet ./...`, `go test ./...`. **The `GOOS=godeep` build isn't checked:** the bare-metal toolchain isn't built on this machine (`goos-godeep-goarch-arm64/bin` is empty). The new kernel code uses only `fmt`, `strings` and `math/bits`. `make native` on macOS will show.
