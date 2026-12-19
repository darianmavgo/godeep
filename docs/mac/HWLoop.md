# HWLoop: unattended native driver tests

`godev hwloop` lets an agent (Antigravity `agy` or Claude Code `claude`) test drivers on this Mac without a person at each boot. It runs on Omarchy.

```
godev hwloop boot aic TestAIC,TestSMP
   make native (host tests, build, install in the latest slot, one-shot boot of godeep)
   └─ reboot → godeep: selftest TestAIC TestSMP, save the log, reboot     kernel/hwtest.go
        └─ Omarchy: disk unlocks, desktop logs in, godeep-hwloop.service
             └─ godev hwloop resume: grade godeep/log.txt, save the result,
                open the same agent session in a terminal with it        cmd/godev/hwloop.go
```

(`godev` is `go run ./cmd/godeep godev`.)

## Turning it on and off

| Step | Command | Who |
|---|---|---|
| Unlock the disk without a passphrase | `omarchy-setup-security-passwordless-login always` | the user |
| Install the resume service | `godev hwloop install` | agent |
| Start; remembers the `agy` or `claude` session | `godev hwloop start` | agent |
| Go on from another agent session; boots and failures keep counting | `godev hwloop session` | agent |
| Stop: the next boot resumes nothing | `godev hwloop stop` | anyone |
| Ask for the passphrase again | `omarchy-setup-security-passwordless-login --disable` | the user |

**While passwordless login is on, anyone with the Mac can read the disk**: its key is in the boot image on the unencrypted EFI partition. `--disable` removes the key from LUKS, so leftover copies of the image no longer unlock this disk. Someone who copied both the key and the LUKS header while it was on could still decrypt it.

Omarchy boots a Limine unified image from the EFI partition. There the kernel command line of `/etc/default/limine` overrides the one the command above sets, so the encrypted system still asked for its passphrase (2026-12-15).

**The loop now runs from a second, unencrypted Omarchy** that asks for no password at all: `tools/omarchy/open-omarchy.sh` copies the running system to its own 50 GB partition (`install`), then copies `/home` again and makes it the default (`switch`). The encrypted one stays in the boot menu. They don't share `/home`. `hwloop move` before the restart reopens the session on the other side.

The latest slot keeps the last test's boot arguments: after the loop, run `make native` once, or a godeep picked by hand only runs that test and reboots.

## What stops a bad boot

| Failure | What ends it |
|---|---|
| A test or driver is stuck | `godeep.hwtest.limit` (120 s by default), in its own chain |
| The log disk is stuck | `reboot` waits 10 s for the save, then resets |
| The kernel stops scheduling | the 30 s watchdog |
| A hang before the watchdog driver starts | the watchdog the first instructions arm (60 s; `entry_arm64.s`, not seen to bite yet) |
| A hang in the boot loader | **nothing: hold the power button** |
| A program eats all the memory in Omarchy | `earlyoom` kills it at 10% free; `OOMPolicy=continue` on the desktop's service keeps the session (both set up by hand 2026-12-16, after a wallpaper script ended the session and the loop with it) |
| Same result 3 times for a device | `hwloop boot` refuses it |
| 30 boots since `start` | `hwloop boot` refuses until a person says go on |

Results: `PASS`, `FAIL`, `HUNG` (a test left no result), `NOLOG` (no log from that boot). Only a `PASS` line for every test asked for is a pass; a skip isn't.

## Looking and listening afterwards

Self-tests leave pictures in godeep.db's `screenshots` and sound in `audio_shots`, named `selftest ...`, the last run's only. From Omarchy:

```
DB="file:/mnt/godeepdata/godeep/godeep.db?mode=ro&immutable=1"
sqlite3 "$DB" "SELECT id, name, ms, peak_db, rms_db FROM audio_shot_list"
sqlite3 "$DB" "SELECT writefile('/tmp/' || replace(name, ' ', '-'), wav) FROM audio_shots"
```

An audio shot records the room for a few seconds, people in it too, with the microphone turned on even if Settings mutes it; the choice is put back.

## The queue

A guest selftest that measures the device is the pass condition. Never mark a row native on "the driver says ready".

| Order | Device | Passes when | Needs |
|---|---|---|---|
| 1 | AIC2 IRQ/FIQ, WFI idle | interrupts arrive as exceptions; timer latency and idle wake-ups measured | |
| 2 | AOP | RTKit up, endpoints listed | |
| 3 | Microphones | a tone played on the speakers is found in the recording | AOP; a quiet room |
| 4 | Light, lid angle, motion sensors | plausible live values (gravity about 1 g) | AOP |
| 5 | Headphone codec | a pattern sent through the codec comes back unchanged (TestHeadphones); **sound and plug detection: a person** | nothing |
| 6 | External display | TestHDMI: a mode set and frames completing at its rate. **Passed 2026-12-16**; **picture: a person** | HDMI display in |
| 7 | HDMI audio | TestHDMISound: two seconds of soft tones, every byte reported sent, at 48 kHz; **sound: a person** | a monitor with sound (in since 2026-12-16 13:55) |
| 8 | PMP | firmware up, its reports change | |
| 9 | Thunderbolt PCIe tunnel | the device behind the tunnel enumerates | a Thunderbolt PCIe device |
| 10 | ProRes | TestProRes: decodes match the software decoder (`pkg/prores`), encodes decode back close to the source, jobs finish by interrupt. **Passed 2026-12-16** | nothing |
| 11 | USB headset | TestUSBHeadset: packets both ways at the right rate, live microphone samples; **sound: a person** | a USB headset, boom arm down |
| 12 | USB-C network link | TestUSBLink: the computer sets the adapter up and answers ARP. **Passed 2026-12-16** | a computer on a USB-C data cable; `LIMIT` 180 (Windows takes up to a minute to pick an address) |
| 13 | Display coprocessor at boot | TestDCP: IOMFB up, no callback answered late, a swap completes. **Passed 2026-12-16** | nothing |
| 14 | Camera | TestCamera: two frames with light and detail in them, not identical (only numbers are logged, no picture is kept). **Passed 2026-12-16** | lid open, some light |
| 15 | Desktop features and the extended desktop | TestDesktop: files, trash, search, screenshots, notices, overview, dragging, night color, zoom, narrator and second monitor, each used with keys and the pointer; pictures in godeep.db `screenshots` | a monitor; `LIMIT` 200 |
| 16 | Radios and the settings window | TestWiFi (scan, join, address, internet, off and on, name servers, a wrong password), TestBluetooth (scan, off and on), TestSettings (battery, charge limit, power modes, microphone level and mute, text size, every pane, dimming and sleep). **Passed 2026-12-17**; **menu clicks, lid, waking by a key: a person**; pictures named `selftest settings ...` | a saved network in range, lid open; `LIMIT` 330 |
