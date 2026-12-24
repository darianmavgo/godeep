# Onboard speakers (MacBook Pro J316)

Written 2026-12-14, 19:54–20:35 EST, for the request to install the onboard
audio drivers and confirm them by playing a song in godeep. This is the
M1 Pro's own speakers (MCA, NCO, SIO ADMAC, six TI SN012776 amplifiers).
The headphone codec stays probe-only. Microphones, DisplayPort audio and
SIO DMA transfers were left as they were.

The song has been heard. On the 2026-12-15 05:24 boot, `play
/Volumes/GODEEPDATA/Far.mp3` ran to the end (4m58s, 6987 DMA submits
and 6987 reports, six amplifiers unmuted, then shut down). The listener
confirmed the speakers made sound. `Far-2.mp3` started and a reboot cut
it off at about 85 s (`GODEEPDATA:/godeep/console.txt`, saved 05:30).

Register programs follow Asahi Linux (`clk-apple-nco.c`, `macaudio.c`,
`apple-mca.c`, `apple-admac.c`, the TAS2764 / SN012776 speaker machine).
Host tests check the arithmetic and the device-tree reading. They do not
stand in for the hardware.

## Status

| Piece | Where | State at 20:35 |
|---|---|---|
| Bit clock | `drivers/apple/nco` | Host-checked. Channel 1, 12.288 MHz, stays off until `play` |
| I2S / TDM | `drivers/apple/mca` `speaker.go` | Host-checked. Cluster 1, ports 0 and 1, 256-cycle frame, six 32-bit slots |
| DMA | `drivers/apple/admac` | Host-checked. Speaker stream is `tx1a`, channel 4. Both SIO DARTs are read from the tree. Whether the second DART attaches on a cold boot is still unverified |
| Amplifiers | `drivers/apple/audio` `speaker.go` | Host-checked. Programmed at boot, left in shutdown. Unmute is refused until that program finishes |
| Speaker card | `drivers/apple/macaudio` | Host-checked. Muted at boot. `Play` is the only path that turns clocks, DMA and amplifiers on |
| Shell | `apps/sh/play.go` | `play` is Ode to Joy. `play FILE` is a 48 kHz stereo WAV or MP3 |
| Kernel image | `bin/godeep-arm64/godeep-applem1.elf` | Built 20:27, 100,937,888 bytes, link stamp `cfd20ec` (the tree at build time, which already contained this speaker path) |
| Hearing | `GODEEPDATA:/godeep/console.txt` | Heard 2026-12-15 05:29. `play /Volumes/GODEEPDATA/Far.mp3` completed. `Far-2.mp3` was cut off by reboot |

Progress rows for `drivers/apple/nco` (bit clock), `drivers/apple/mca`,
`drivers/apple/admac`, `drivers/apple/audio` and `drivers/apple/macaudio`
(speaker playback, started 2026-12-14 20:29) were first written into
`docs/Progress.md` by `c32c4f23`, a Wi-Fi commit that absorbed the notes
while the source was still unstaged. The commit that adds this file is
the source. Parallels is `n/a`. Native for the heard MP3 is 2026-12-15 05:29.

`docs/mac/NativeMac.md` audio row and Phase 7 record that hearing.
Headphones stay probe-only. The older SIO history in that row is unchanged.

## What this Mac plays

`/sound` is `apple,j316-macaudio` (also `apple,macaudio`), model
"MacBook Pro J316". It has no `reg`, so the board adds a `sound` device
after reading the tree (`board/applem1/devices.go`). The Speakers link
names the MCA, the ports and the six codecs. The headphone link is ignored.

Resolved by `macaudio.ConfigFromFDT` and checked against a synthetic J316
tree in `fdt_test.go`:

| | |
|---|---|
| Frontend | MCA cluster 1 (`mca-pcm-1`), ports 0 and 1 |
| Frame | 256 bit-clocks, 32-bit slots, six channels in use |
| DMA | `dma-controller@39b400000`, name `tx1a`, channel 4 |
| Clock | `clock-controller@28e03c000`, NCO channel 1 |
| Parent clock | 1.068 GHz (`clock-ref-nco`). 48 kHz × 256 = 12.288 MHz |

Slot assignment alternates left and right across the two backends.
`AssignSlots(6, 2)` is `[0, 2, 4, 1, 3, 5]`.

| Codec | Name | Slot | I sense | V sense | High-pass |
|---|---|---|---|---|---|
| `codec@38` | Left Woofer 1 | 0 | 0 | 2 | 2 Hz |
| `codec@3a` | Left Tweeter | 2 | 8 | 10 | 800 Hz |
| `codec@39` | Left Woofer 2 | 4 | 16 | 18 | 2 Hz |
| `codec@3b` | Right Woofer 1 | 1 | 4 | 6 | 2 Hz |
| `codec@3d` | Right Tweeter | 3 | 12 | 14 | 800 Hz |
| `codec@3c` | Right Woofer 2 | 5 | 20 | 22 | 2 Hz |

All six share shutdown GPIO pin `0xb2` on block `0x39b028000`, flags 0
(active high). The driver drives that pin high and waits 2 ms before the
first I2C write. It never drives the shared pin low.

The card's `Needs` are the MCA node, the ADMAC node, the NCO node and
the six codec names, so those drivers reach `Ready` before `sound` runs.
A tree with no `/sound` (or a `/sound` that is not macaudio) adds no
`sound` device and does not touch the amplifiers. Any other failure
reading the card becomes the `sound` device's config, and each
`ti,sn012776` node is given `audio: no speaker card` so it does not NAK
the bus. `ti,tas2764` and the CS42L84 keep their previous paths.

Safe mode still leaves `apple,t6000-admac`, `apple,t6000-mca`,
`apple,t6000-nco` and `apple,j316-macaudio` off. `enable` describes the
last two as "audio bit clock" and "speaker card (muted until play)".
Audio is not in the deferred-driver list (`features.go`).

## Playback

`sound` looks up `*mca.Controller`, `*admac.Controller`,
`*nco.Controller` and the six `*audio.TAS2764`, then `Ready`s the card
and waits. It programs no clocks and no DMA at boot. The amplifiers have
already run their init and are sitting in shutdown.

`Card.Play(ctx, next)` takes one stereo sample at a time. Several
can play at once: `pkg/mixer` adds them up, up to full scale. The lock is not held across I2C or MCA. Sound
has no time limit; 20 minutes of nothing but silence end what plays, so a
sound that never finishes does not keep the amplifiers on, and so does
cancelling `ctx`. `selftest TestPageSound` plays a video in a page next to
a muted one and listens for sound and picture in step.

Order inside `Play`:

1. NCO `SetRate` on channel 1 to 12,288,000 Hz.
2. MCA `PrepareSpeaker`: serdes config, slot masks, DMA adapter, sync
   generator, MCLK divider 1, port clock and TX data select. Serdes stays
   off.
3. ADMAC `ResetChannel` then `ConfigureBus(ch, 32, 4)` (32-bit words, four
   words per DMA beat).
4. One DMA period submitted, then `ArmTX` (serdes reset, must finish
   before DMA starts), then ADMAC `Start`.
5. Prefill until four periods are in flight or the source ends. If a
   submit does not advance, the loop stops (a full ring must not spin).
6. MCA `EnableTX`.
7. Each amplifier `SetActive(true)`. `SetActive` refuses when the
   high-pass and volume program did not finish.
8. Poll completion reports every 2 ms. No report for 500 ms is a stall,
   and the error includes `dart.Fault()` when a DART is faulting.
9. When the source is done and every submitted period has reported, wait
   50 ms for the FIFO to drain.

Stop runs on the way out, including after cancel, with a 2 s budget that
ignores the cancelled context. Amplifiers mute, wait out the ramp, then
shutdown, while the bit clock is still running. Then `QuietSpeaker`,
ADMAC stop and ring reset, then NCO disable. Each step runs only if that
piece was started.

PCM is 48 kHz only. There is no resampler. A period is 2048 frames, six
little-endian int32 channels, 49,152 bytes. The DMA port moves four words
even though a frame is six words, so a short tail is padded to an even
frame count (byte length stays a multiple of 16). The ring is four
periods, allocated through the ADMAC's DART allocator. A nil allocator
is `audio DMA has no buffer`.

`Split.Frame` scales by 0.4, runs a one-pole crossover at 1200 Hz, and
clamps again. Channel order on the wire:

`low L, low R, high L, high R, low L, low R`

so both woofers on a side get the low-passed side and the tweeter gets
the high-passed side. `Mix` adds 50 ms of silence at each end
(2400 frames) so mute and unmute happen during silence. The shell must
not add a second pad.

## Amplifier program

`ti,sn012776` is registered beside the older TAS2764 compatibles.
`SpeakerProgram` is the register list, and it never writes active mode
and never writes a digital-volume register below 40.

| | |
|---|---|
| Power | shutdown `0x9a`, mute `0x99`, active `0x98` (brown-out source bit set; only `[2:0]` change) |
| Analog gain | 15, Linux's J316 limit. CHNL_0 bits `[5:1]`, so the field is `15<<1` = `0x1e`. TLV step is 0.5 dB from +11 dB, so 15 is about +18.5 dB. Reset value `0x28` is gain 20; the program replaces it |
| Digital volume | −20 dB, Asahi's `safe_vol` ceiling. Control = `201 + 2*dB`, register = `201 − control` = `−2*dB`, so −20 dB is register 40. `SetVolume` clamps a speaker to this floor |
| Hardware high-pass | tweeter index 6 (800 Hz), woofer index 1 (2 Hz), register `0x04` bits `[2:0]`, read-modify-write |
| TDM | CFG0 `0x08`, CFG1 `0x03`, CFG2 `0x1e`, CFG3 `(slot<<4)\|slot` |
| Sense | CFG5 voltage slot, CFG6 current slot, when the tree has both |
| Over-current retry | MISC_CFG1 bit 5, read-modify-write, other bits kept |
| Brown-out | the 24 Linux bytes starting at `0x01` and ending at `0xe6` (`sn012776BOP`). The device-tree blob is not used |
| Apple quirks | sequences 0 through 5. Sequence 6 (page 1 register `0x47`, thermal) is absent, and so is the shutdown dance |

`TestSpeakerProgramSafety` checks that the list never writes active power
and never writes a volume louder than register 40.

## Clocks, MCA, DMA

`drivers/apple/nco` is new. Compatible `apple,t6000-nco` / `apple,nco`.
One channel is `0x4000` bytes. `Rate` is the Linux program: integer
divisor `2*parent/rate`, LFSR-encoded into `REG_DIV` (poly `0xa01`,
11 bits, coarse offset 2), plus both accumulator increments. `inc2` is
written even when it wraps, which is what 12.288 MHz from 1.068 GHz does.
`SetRate` enables the channel. `Disable` turns it off. The parent rate
comes from the fixed clock the node's `clocks` property names.

`mca.SpeakerPlan` and `PrepareSpeaker` / `ArmTX` / `EnableTX` /
`QuietSpeaker` are the speaker program on the existing controller.
`J316Speakers()` is cluster 1, ports 0 and 1, ratio 256, six channels,
32-bit slots and samples. Serdes BCLK polarity stays clear (I2S, bit
clock inverted, frame inverted). The DMA adapter window is four words
even though the PCM frame has six. Sync high/low are `ratio/2−1` and
`(ratio+1)/2−1`. `ArmTX` drops the MCA lock across its 50 µs and 100 µs
waits so a stop can run.

`admac` gained the playback path used by the card:

- `DescWriteOff` / `ReportReadOff` — descriptor and report FIFOs sit
  outside the per-channel window. Even and odd channels use separate pages.
- `FIFOControl` — a 4-byte sample is limit `0xc0`, threshold `0x60`.
- `ResetChannel`, `ConfigureBus`, `Submit`, `CanSubmit`, `PollReport`,
  `Start`, `Stop`.
- `Start` clears and unmasks descriptor-done and error (IRQ index 0)
  before the single-bit write-1-to-set on `REG_TX_EN` or `REG_RX_EN`.
  Stop is the matching write-1-to-clear. No read-modify-write of those.
- `Submit` writes address low, address high, length, flags. The notify
  flag is the only flag the hardware carries. Report words do not echo a
  caller-chosen id.
- `ConfigFromFDT` prefers `dma-channels` over `apple,nchannels` and keeps
  every `iommus` entry. This Mac lists two DARTs, both stream 2.
- `Fault()` appends each attached DART's fault text.

## The song

`play` with no arguments synthesizes Ode to Joy: public domain, equal
temperament, A4 = 440, quarter note 0.29 s, 4 ms note fade, 8 ms song
fade, mono (left = right). Thirty notes. The first phrase ends E D D.
The second ends D C C. About 8.7 s before the card's 100 ms of silence.
`TestOdeToJoy` checks the note count, a silent first sample, a mono
signal, a peak above 0.5, and E4's upward zero-crossings in 70–120.

`play FILE` opens a path and decodes it with `macaudio.Open`
(`github.com/hajimehoshi/go-mp3` v0.3.4). WAV is PCM format 1, two
channels, 16-bit, 48000 Hz. Non-`data` chunks such as `LIST` are skipped,
and the data chunk's pad byte is not consumed as a sample. MP3 must
already be 48000 Hz. A seekable MP3 reports its length; a plain reader
plays with duration 0. `go mod tidy` also promoted
`github.com/darianmavgo/banquet` and `github.com/imroc/req/v3` to direct
requires, because `apps/gomium` and `kernel/banquet_view.go` already import
them.

The files named in `NativeMac.md` are `/Volumes/GODEEPDATA/Far.mp3` and
`Far-2.mp3`. No copyrighted audio and no Asahi impulse WAVs were added
to the tree.

`play` looks up the device `sound` (15 s) before it decodes, so a machine
with no card fails immediately. `help` lists `play`. It is not in autorun,
so a boot by itself plays nothing.

## What was run

On the host, after the MP3 frame-count fix:

```
go test -race -count=50 ./drivers/apple/nco ./drivers/apple/mca ./drivers/apple/admac ./drivers/apple/audio ./drivers/apple/macaudio
```

All five packages passed. `macaudio` took 12.9 s because `TestMP3Decode`
shells out to ffmpeg (libmp3lame, 0.1 s 440 Hz tone at 48 kHz, plus a
44100 Hz file that must be rejected). The first run of that test failed:
the tone decoded to 8064 frames and the bounds were tighter than one
1152-sample frame of encoder padding. The bounds are now 4800–12000.

Also:

- `go test -c` of `apps/sh` compiled.
- `go run ./cmd/godeep nofakes` printed `nofakes: no fake hardware`.
- `BOARD=applem1 go run ./cmd/godeep godev kernel` exited 0 and wrote
  `bin/godeep-arm64/godeep-applem1.elf` (100,937,888 bytes, 20:27,
  `-X godeep/kernel.Commit=cfd20ec`).

The tests cover rate and divisor round-trip, J316 speaker register words,
ADMAC offsets and the preferred channel count, gain / high-pass / the
safety of the amplifier list, period alignment, the crossover, the peak
clamp, the lead silence, Ode to Joy, a WAV round trip including a `LIST`
chunk, the J316 tree (frontend, ports, DMA, NCO, slots, sense slots,
tweeter flags, shared shutdown pin), and the MP3 decoder. They do not
touch a register on this Mac.

## Still open

- Hear a WAV, and hear `player` (the function-key transport). MP3 via
  `play` was heard on 2026-12-15.
- The second SIO DART on a cold boot.
- Headphones. CS42L84 was already identified (ID `0x42a84`, rev `0x36`,
  2026-12-13) and stays probe-only.
- DisplayPort audio. (Microphones: `drivers/apple/aop/mic.go`, boosted by
  35 dB as under Linux.)
- A volume control above the −20 dB ceiling. The ceiling is intentional. At
  full volume a song peaks 28 dB below full scale: 20 from the amplifiers'
  register and 8 from `OutputPeak`. Linux goes to 0 dB, but only while
  `speakersafetyd` works out the voice coils' temperature from the
  amplifiers' current and voltage (limits in its `j316.conf`); without it
  the kernel locks the speakers almost to silence. Louder speakers here
  need that same protection first.
