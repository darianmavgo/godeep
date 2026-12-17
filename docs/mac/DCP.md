# DCP: the display coprocessor, from RTKit to a bar beside the notch

Plan written 2026-12-07. Status: RTKit boots on the Mac (`dcp0`, 12-07 20:24). **2026-12-08 09:32 boot: steps 1–3 work on the Mac**: IOMFB ready in 587 ms, 6 modes, swaps of iBoot's buffer complete in 8.2 ms (`nextboot-6-iomfb.txt`); the ruler photo (`screens/IMG_2433.JPG`) puts the notch over x 1536–1920. **2026-12-08 11:47:** the desktop drew through `dcp0` (43 swaps, all complete, 12 ms each). **2026-12-08 22:14:** IOMFB comes up at boot (720 ms) and the desktop stays on it (392 frames, swaps complete). **2026-12-16 14:55:** vsync-paced presents and the hardware pointer work (TestDCP; again 2026-12-17 09:31, 120 frames 8.33 ms apart), and the user reported that day that the brightness keys work. The notes below on what wasn't confirmed are from 2026-12-08. The bar in the 74 rows beside the notch, as its own DCP surface, is still the part that has not been seen.

## What we know about this Mac's DCP

| Fact | Source |
|---|---|
| The panel is 3456x2234 at 120 Hz (preferred), with 60/59.94/50/48/47.95 Hz modes | `testdata/linuxref/20261202-215842-boot/drm-modes.txt` |
| `apple,notch-height = <0x4a>`: 74 rows. m1n1's framebuffer is 3456x2160, below them | `devicetree.dts` (dcp@38bc00000); godeep's boot banner |
| DCP firmware 13.5 (`apple,firmware-version = <0x0d 0x05 0x00>`) under Asahi's stub. **To check under godeep**: the firmware is the stub's, so log it from godeep's own tree first | `devicetree.dts` |
| Backlight 175 of 500 (`apple-panel-bl`), set through DCP on this laptop | `backlight.txt` |
| Endpoints 0x00–0x04 (RTKit), 0x20–0x2b and 0x37 | `rtkit/dcp.events` |
| Linux's boot traffic: 34 messages on 0x20 (AFK/EPIC system services) | `rtkit/dcp.boot.trace` |
| The same boot on 0x37 (IOMFB): **SET_SHMEM** (`0x0000fbe000000040`), then **calls** (godeep→DCP, context 2, 127 at boot), **callbacks** (DCP→AP, context 0, 482), **async** messages (context 3, 127), each acknowledged with type 2 + the ACK bit (`…42`) | `rtkit/dcp.boot.trace` |
| Mailbox word for 0x37: type in bits 3:0 (0 SET_SHMEM, 1 init, 2 message), ACK bit 6, context in bits 11:8, offset in 31:16, length in 63:32. This matches Asahi's `dcp-internal.h`, and every message in the trace decodes with it | the trace, decoded |
| The trace has **no shared-memory contents**: the tags and payloads have to come from Asahi's source (`drivers/gpu/drm/apple/`: `iomfb.c`, `iomfb_template.c`, `iomfb_v13_3.h` for 13.x, `parser.c`, `afk.c`, `systemep.c`) | |
| This Omarchy kernel's appledrm also has an `iomfb_v26_6` path (`dyndbg-sites.txt`). Newer stubs bring newer firmware; godeep starts with 13.5 only and refuses any other version | |

## Written 12-08 (IOMFB start and desktop swaps ran the same day)

IOMFB start, mode listing and the desktop's swaps ran on the Mac on 2026-12-08 (11:47 and 22:14). The notch-row ruler and brightness were not part of those checks.

Read from Asahi's `drivers/gpu/drm/apple` at commit 201be96d (sparse checkout in `~/Work/asahi/linux`, outside the repo; ported by reading).

- `drivers/apple/dcp/iomfb`: the mailbox words, contexts and areas, packet headers and tags (`wire.go`); the 13.5 calls and callback answers (`v13.go`); the `swap_submit` request, 6276 bytes, offsets checked by a test against the field sizes (`swap.go`); the firmware's serialized dictionaries and TimingElements → modes (`dict.go`, fuzzed); `Conn`, one goroutine owning endpoint 0x37, calls answered synchronously with nested callbacks on a per-context stack (`conn.go`). An unknown callback is acked with zeroes and logged once.
- `drivers/apple/dcp/display.go`: Asahi's 13.x start sequence (start_signal with the D120 boot calls inside it, color remap, power savings off, first client open, is_main_display, set_display_device, set_power_state 1). map_reg and map_physical map the display register blocks (disp-0..3 and the bw-scratch page, from the device tree) into the DCP's DART from bus 0x40000000 up; allocate_buffer comes from the DMA window; map_piodma attaches the display DART (0x38b304000) streams 0 and 4 to godeep's tables, keeping iBoot's framebuffer, region94, region157 and region95 mapped. The system endpoint 0x20 (AFK/EPIC) is **not** started: Linux uses it only for logging and powerlog. If IOMFB stalls without it, that's the next thing to add.
- **The notch rows need no DCP at all, maybe.** iBoot's framebuffer region (0x103de2fc000, bus 0x1744000) starts exactly 74 rows (0xf9c00 = 74 × 0x3600) before m1n1's simplefb. `dcp notch ruler` paints those rows directly: if the panel scans out the whole region, coloured bands appear beside the notch with no IOMFB. `dcp swap` then swaps that whole 3456x2234 buffer in as surface 0 (format L10R) at its own bus address, so nothing new is mapped for the first swap.
- Shell: `dcp`, `dcp up`, `dcp modes`, `dcp mode N`, `dcp swap`, `dcp notch [bar|off|ruler|RRGGBB]`. `godeep.iomfb` brings IOMFB up at boot. nextboot step 6/7 runs notch → up → modes → swap → notch, saving `GODEEPDATA:godeep/nextboot-6-iomfb.txt`.
- No modeset is done automatically: `dcp mode 0` is a separate step (Linux always modesets; on this laptop iBoot already set the mode).

## Step 4, written 12-08 (desktop swaps ran; the notch bar and brightness have not)

The desktop presenting through `dcp.Display` ran on 2026-12-08 (43 swaps at 11:47, 392 frames at 22:14). The bar split around the notch, and brightness through the swap's backlight value, have not been confirmed on the panel.

- `drivers/apple/dcp/screen.go`: once IOMFB is up, dcp0's service becomes `dcp.Display` (the Status plus a `gpu.Display` of the whole 3456x2234 panel). Surfaces live in cached memory; Present copies the damaged rows (plus what that buffer missed) into the back one of two BGRA scanout buffers from the DMA window and swaps it in as surface 0. When the last surface ends, iBoot's buffer is swapped back and the console is the screen again.
- `gpu.Notch` (`NotchRect`: x 1528–1928, rows 0–74: the measured notch plus 8 px each side) and `gpu.Vsync` (swap_complete times). `findDisplay` prefers a display with Vsync.
- `kernel/wm`: with a notch, the bar is exactly the notch's height and the GDL bar is laid out in two halves around it (`splitAtNotch`).
- Check: nextboot 7/8 runs `desktop -t 30 -a 0` on dcp0 and saves `nextboot-7-dcpdisplay.txt` (frames, last swap time).

## Steps

Each step ends with a check on the real Mac, or (pure logic only) host tests 50x under the race detector.

### 0. Facts from godeep's own boot (small)
- `dcp0` in `lsdev`: the firmware version (`apple,firmware-version`), the notch height, and the panel size (`apple,panel-*` / the mode m1n1 left).
- Refuse anything but 13.5 with a clear message (godeep.nodcp stays as the off switch).
- Sparse-check out Asahi's `drivers/gpu/drm/apple` at the Omarchy kernel's tag, **outside the repo** (it is GPL; port by reading, don't copy files in).

### 1. The IOMFB transport (`drivers/apple/dcp/iomfb`)
- **Pure logic, host-tested:**
  - the mailbox word encoding
  - the shared-buffer layout (per-context call and callback areas: CB, CMD, async, and the out-of-band ones)
  - the call header: a 4-character tag stored reversed, in length, out length
  - a decoder that turns `dcp.boot.trace` into a readable sequence: context, offset, length per message
- **Driver side:** one goroutine owns endpoint 0x37 (the driver model). Calls are made from a channel; callbacks are answered from a table keyed by tag. An unknown callback is answered with zeroed output and logged once, so the firmware never stalls waiting for us. Every exchange is cancellable (kernel rule).
- **System endpoint 0x20** (AFK/EPIC): only what Linux's 34 messages show. That is the ring setup (`0x0080…`, `0x00a1…` with a DART address, `0x00a3…`), and its services are accepted and ignored. It goes before 0x37, in the same order as the trace.

### 2. Boot to "display ready" (no pixels yet)
- Asahi's 13.x start sequence, ported call by call: start signal, the boot callbacks, late init signal, video limits, notify clients, power on.
- Callbacks needing real answers (property reads, memory requests: map a buffer through the DART at a bus address) get them. The rest are acknowledged.
- **Check (Mac, `godeep.rtkittrace`):** godeep's 0x37 sequence (context, length per message) matches Linux's trace up to the first swap. This extends `TestNativeRTKit`; the screen still shows m1n1's framebuffer.
- **Opt-in:** behind `godeep.iomfb` until a boot passes, like `godeep.agx` was. A failure leaves m1n1's framebuffer on screen, because we haven't swapped yet.

### 3. First swap: the notch strip (first visible result)
- Two surfaces in one swap (`swap_start` then `swap_submit`):
  - surface 0: a buffer of 3456x2160 at y = 74. Its first contents are a copy of the boot framebuffer, so nothing visibly changes.
  - surface 1: a 3456x74 buffer at y = 0, filled with the bar's colour.
- Buffers come from godeep's DMA window, which the DART already maps linearly (`dma.Bus`). The format is 32-bit BGRA first; the panel's 10-bit format comes later.
- **Check:** a photo shows a coloured strip beside the notch, where the screen has been black since the first boot.

### 4. The desktop on DCP (`gpu.Display` + `compositor.DisplayBackend`)
- `dcp0` offers a `gpu.Display` of 3456x2234 and the notch's rectangle (a new `gpu.Notch` interface). `findDisplay` prefers it over simplefb when it is ready.
- `kernel/wm` puts the bar in the notch rows when the display has a notch. `bar.gdl` gets a `notch` spacer (`var(--notch-width)`), and the clock moves right of it.
  - The notch's width isn't in the tree. Measure it once on the screen (a ruler drawn in the strip, then a photo) and put the number in the board's data, with its source.
- **Check:** `desktop` on the Mac shows the bar beside the notch and the windows below it.

### 5. Vsync, brightness, planes
- The swap-complete callback becomes `Vsync()` (a channel of timestamps). `pkg/ca` paces animation on it.
- Brightness comes with each swap: the brightness fields of Asahi's swap record. Brightness keys go to a `brightness` signal (the bar can show it) and fade over 150 ms.
- Planes: `compositor.BackendCaps.MaxPlanes` set to what the firmware accepts per swap. GDL `layer: own` nodes (the bar, the launcher, the pointer) are promoted to planes. Moving one is a swap with new coordinates.
- **Check:** `gpu demo` shows no tearing; the plane stats in the log show the pointer moving with no recomposite; the brightness keys work.

Written 2026-12-16 (`TestDCP` checks the timing; what it looks like takes a person):
- Presents already waited for swap_complete and used two buffers. A present cancelled while its swap was on the way forgot that swap, and the next one drew in the buffer on the panel; now it stays pending until the firmware answers.
- The pointer is surface 1 (`pointer.go`, `gpu.Cursor`), the only other one this Mac's `apple,iomfb-surfaces` allows. It is always 64x64 and whole on the screen: a smaller or clipped blended surface crashes the firmware. A frame takes the pointer along; with no frame it gets a swap of its own after 2 ms.
- The HDMI monitor gets the pointer too, shrunk with the picture. It still reads the panel's own buffers, so fast motion can tear there.

### 6. Later
- ProMotion: switch modes, and drop to a low rate when idle.
- The colour matrix: Night Shift and warmth as a `.gss` property.
- Hardware scaling on battery.
- XDR highlights (unexplored).
- External displays (`dcpext0/1`, `drivers/apple/dp855`).

## Rules for this driver

- Nothing stands in for DCP: no recorded traffic replayed as the firmware. Host tests cover encoders and decoders on plain data. Comparing godeep's live sequence with Linux's trace is a check of the real thing against the reference.
- Until a step passes on the Mac, its state goes in `NativeMac.md` and the progress log as "not tested against real DCP".
- The boot framebuffer stays mapped in DCP's DART at all times (already done), so a failed init leaves a readable screen and `log.txt` on GODEEPDATA explains it.
