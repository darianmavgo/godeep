# GUI progress: from framebuffer to GPU

Where godeep's graphics stand, layer by layer, from a CPU writing pixels into memory up to full GPU rendering. Each milestone has a timestamp for when it was reached **on Parallels** and **natively on the Mac** (M1 Pro). The plan and the reasoning behind it are in [`GUI.md`](GUI.md) (the desktop) and [`AGX.md`](../mac/AGX.md) (the Mac's GPU); this file only tracks what works.

## How to read and update this file

- **Status:** ✅ seen working there (on screen, in a screenshot or photo, or by a check that drives the real display); ◐ built, or partly working (built-only items are not tested against real hardware: the host tests used fakes and were deleted 2026-12-02); ⬜ not started.
- **Timestamps** are local time (EST, `YYYY-MM-DD HH:MM`). Where the evidence is a commit, the commit time is used, which is when the work landed, not necessarily the first time it ran. Where it's a photo of the Mac (`screens/IMG_*.JPG`) or a Parallels screenshot (`bin/parallels/look/`, `prlctl capture`), the photo or screenshot time is used.
- A layer counts as reached **on Parallels** when `make parallels` shows it; **natively** when it runs on the Mac booted through m1n1. Native is what matters; Parallels is where it gets developed first.
- **To update:** when a milestone is reached, change its status, add the timestamp and the evidence (photo, screenshot, check). Add new milestones as rows; keep old ones even when superseded.

## The layers

Between a raw framebuffer and full 3D GPU rendering is a stack of layers. Going up, each one moves more pixel work off the CPU: direct memory writes give way to command queues and shared buffers handed from one stage to the next. In a finished system they form a pipeline. An app draws with a 2D or 3D API into an off-screen buffer, the compositor combines the buffers, and a display-controller plane scans out the result.

| # | Layer | Who writes pixels | Mechanism | godeep's piece | Parallels | Native (Mac) |
|---|---|---|---|---|---|---|
| 1 | Raw framebuffer | CPU | direct writes to linear memory | `drivers/simplefb` (UEFI GOP, ramfb, m1n1's framebuffer) | ✅ 2026-11-27 | ✅ 2026-11-25 19:15 |
| 2 | Display controller & planes | scanout hardware | page flips, vsync, overlay and cursor planes | `drivers/virtio/gpu` (Parallels), `drivers/apple/dcp` (Mac) | ◐ scanout, resize, cursor plane; no vsync | ◐ DCP built 2026-11-28, never run; m1n1's fixed framebuffer only |
| 3 | 2D blitter / DMA engine | fixed-function hardware | rectangle copies and fills, color conversion | none in hardware; done by the CPU (`kernel/gpu` `Blit`, `CopyRect`) | ◐ CPU only, 2026-12-01 16:14 | ◐ same code, not run natively |
| 4 | Compositor | CPU (later: display planes, GPU) | combines separate window surfaces into one frame | `kernel/wm`, `pkg/compositor`, `pkg/ca` | ✅ 2026-11-28 23:20 | ✅ 2026-12-01 14:47 |
| 5 | 2D vector / UI engine | CPU (later: GPU shaders) | paths, anti-aliased text, gradients, clipping | `kernel/font`, `kernel/vt`, `kernel/gpu` `draw.go`, `gpu.Bands` | ✅ 2026-12-01 16:14 | ◐ text ✅ 2026-12-01 14:47; vector toolkit not run |
| 6 | Full 3D GPU pipeline | programmable GPU | command buffers, shaders, swapchains | `drivers/apple/agx` | ⬜ Parallels gives no 3D device | ◐ stages 1–2 built, 3–5 scaffolding; crashed in handoff 2026-12-01, off by default |

**Today (2026-12-01):** godeep renders everything on the CPU (layers 1, 3, 4 and 5) and hands finished frames to the simplest display path each machine offers. On Parallels that's virtio-gpu, which adds a hardware cursor and follows the window size. On the Mac it's still the framebuffer m1n1 set up. The next big steps are native: **DCP** (layer 2: vsync, brightness, real planes) and **AGX** (layer 6).

## Layer 1: raw framebuffer

The CPU computes every pixel and writes it into a linear buffer the display already scans out. It needs no driver and works at boot, but it costs CPU time and memory bandwidth, and without a second buffer swapped at vsync the screen can tear.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| Text console on the boot framebuffer (`drivers/simplefb`), boot banner and shell output | ✅ 2026-11-27 (first Parallels boot, GOP) | ✅ 2026-11-25 19:15 (first native boot, 3456x2234) | `screens/IMG_2341.JPG`; [`docs/parallels/Parallels.md`](../parallels/Parallels.md) |
| Keyboard typing into the console | ✅ 2026-11-27 | ✅ 2026-11-26 09:16 (SPI-HID, polled) | `screens/IMG_2342.JPG` |
| 10-bit framebuffer (`x2r10g10b10`) converted on the fly | n/a | ✅ 2026-11-25 | the console runs on it |
| Pointer, select and paste in the console (gpm-style) | ✅ 2026-11-27 | ◐ trackpad in multitouch mode 2026-11-26; pointer not yet checked on screen | `drivers/simplefb/mouse.go` (commit 2026-11-26 12:05) |
| Runtime panics and fault screens on the framebuffer | ✅ | ✅ 2026-11-27 18:42, 2026-12-01 06:12 (goroutine dumps on screen) | `screens/IMG_2351.JPG`, `IMG_2367..2371.JPG` |
| The framebuffer as a `gpu.Display` (the console lends the screen to a compositor) | ✅ 2026-11-28 08:37 | ✅ 2026-12-01 14:47 (the desktop runs on it) | `drivers/simplefb/display.go`; `screens/IMG_2372.JPG` |
| A full-screen program gives the screen back to the previous surface (the desktop) when it ends, not to the console | ✅ 2026-12-01 16:28 (after `gpu demo`) | ◐ same code (simplefb), not run natively | `TestDisplayRestoresPrevious` (deleted 2026-12-02: it used a fake) |
| Tear-free updates (back buffer swapped at vsync) | ⬜ | ⬜ needs DCP (layer 2) | |

## Layer 2: display controller and hardware planes

The display controller is separate from the 3D GPU. It reads buffers from memory at the refresh rate and drives the panel. A page flip changes which buffer it reads instead of copying pixels. Hardware planes (background, cursor, video overlay) are blended during scanout without involving the GPU.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| A `gpu.Display` on a real display device: surfaces, `SET_SCANOUT`, damage flushes | ✅ 2026-11-27 11:37 (virtio-gpu 2D) | ⬜ | `drivers/virtio/gpu`; `kernel/gpu` |
| Switching surfaces on screen (a page flip by another name: `SET_SCANOUT` to another resource) | ✅ 2026-11-27 | ⬜ | `gpu test`, the desktop |
| The display follows the window: resize events, Retina full screen | ✅ 2026-11-29 | n/a | [`docs/parallels/Parallels.md`](../parallels/Parallels.md) "The display follows the window" |
| A background surface (the console) when nothing else is shown | ✅ 2026-11-29 | n/a | `drivers/virtio/gpu/background_test.go` |
| **Hardware cursor plane** (virtio-gpu cursor queue): moving the pointer is one small command instead of a recomposite and upload | ◐ 2026-12-01 16:45: the device accepts the commands (`lsdev gpu0`: "hardware cursor commands"); `prlctl capture` doesn't show cursor planes, so it still needs a look at the Parallels window | ⬜ needs DCP | `TestCursor` (deleted 2026-12-02: it used a fake), `TestHardwareCursor` (deleted 2026-12-02: it used a fake) |
| DCP driver: RTKit display endpoint, `swap_submit` planes, vsync as a channel | n/a | ◐ built 2026-11-28 21:56, fake-tested (tests deleted 2026-12-02), never run (off: `enable dcp`) | `drivers/apple/dcp` |
| Vsync-driven presents (no tearing) | ⬜ (no vsync in virtio-gpu 2D) | ⬜ DCP | |
| Brightness keys, 120 Hz ProMotion modes | n/a | ⬜ DCP | |
| More than one plane per frame (direct scanout of a window) | ⬜ | ⬜ DCP | `pkg/compositor` has a plane planner; the backends offer one plane |
| External display (HDMI through DP855) | n/a | ◐ `drivers/apple/dp855` built 2026-11-29; needs DCP | |

## Layer 3: 2D blitter and fixed-function acceleration

Before shaders, GPUs had dedicated 2D engines for block copies, fills and color conversion. Modern chips do this with DMA or media engines, or with small GPU draws. godeep has no such engine on either machine, so the CPU does it. The closest thing on Parallels is virtio-gpu's `TRANSFER_TO_HOST_2D`, where the host copies the changed rows.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| Fill, alpha blend, blit between surfaces, overlapping `CopyRect` for scrolling (CPU) | ✅ 2026-12-01 16:14 | ◐ same code, not run natively | `kernel/gpu/draw.go`; `gpu bench`: fill 74 µs, scroll copy 73 µs per 1024x768 screen |
| The same work split over every core (`gpu.Bands`) | ✅ 2026-12-01 16:14: alpha blend of a 1024x768 screen in 1.67 ms on 1 core, 0.52 ms on 8 | ⬜ needs `enable smp` to work on the Mac | `gpu bench` |
| Host-side copies of damaged rows (`TRANSFER_TO_HOST_2D`) | ✅ 2026-11-27 (full screen upload about 1 ms) | n/a | `gpu bench` "upload full screen" |
| Hardware 2D or DMA engine | ⬜ | ⬜ (AGX would take this role) | |

## Layer 4: windowing system and compositor

Apps can't safely share one framebuffer, so each draws into its own surface and the compositor combines them. With display planes, a full-screen window can go straight to scanout. Otherwise the compositor draws every window into one frame, on the CPU today and on the GPU later.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| `kernel/wm`: windows as surfaces, damage-based composition, click to focus, drag, events to the focused window | ✅ 2026-11-27 14:48 (`wm` demo on virtio-gpu) | ✅ 2026-12-01 14:47 | commit 01073cb; `screens/IMG_2372.JPG` |
| `desktop`: each terminal is a process with a window, a `kernel/vt` screen, a tty and its own `sh` | ✅ 2026-11-28 08:37 | ✅ 2026-12-01 14:49 | `screens/IMG_2373.JPG` |
| Core Animation-style layer tree and compositor (`pkg/ca`, `pkg/compositor`, display backend interface) | ✅ 2026-11-28 21:56 | ✅ 2026-12-01 14:47 (one flattened plane) | |
| Omarchy-style desktop: tiling, gaps, workspaces 1–10, Super binds with macOS shortcuts kept, top bar (Mavgo) with clock and power | ✅ 2026-11-28 23:20 | ✅ 2026-12-01 14:47 | commit 12a5534; `screens/IMG_2372..2377.JPG` |
| Keybindings cheat sheet (Super+K) and menu (Super+Space) | ✅ 2026-11-28 23:20 | ✅ 2026-12-01 14:47 | `screens/IMG_2372.JPG`, `IMG_2373.JPG` |
| Style sheets (`.gss`, `kernel/style`): the look as data; `desktop -s NAME`; default `godeep` (gopher blue-green on charcoal); Omarchy captured by `tools/omarchystyle` | ◐ 2026-12-02: host tests only, not yet looked at | ◐ not run natively | `StyleSheets.md` |
| Logo in the bar | ✅ 2026-12-01 09:46 | ✅ 2026-12-01 14:47 | commit 3cba8bd |
| Copy and paste with the Mac's clipboard (`clipd`) | ✅ 2026-12-01 04:20 | n/a | commit 4c40804 |
| Visual regression checks on every Parallels boot (`pdlook`: guest frame vs. what Parallels shows, layout findings) | ✅ 2026-11-29 10:28; 9 shots, 0 findings 2026-12-01 16:11 | n/a | `bin/parallels/look/latest/report.md` |
| A tap of Command opens the menu; typing closes the menu or cheat sheet | ✅ 2026-12-01 16:50 (`look key super`, `look key a`) | ◐ same code, not run natively | `TestDesktopSuperTap` (deleted 2026-12-02: it used a fake) |
| Workspaces 2–4 start with `top`, `lsdev`, `dmesg` (`desktop -a 0` skips them) | ✅ 2026-12-01 16:11 | ◐ not run natively | `08-workspace-2-empty.guest.png` (shows `top`) |
| Hardware pointer used by the compositor when the display has one, software arrow otherwise | ◐ 2026-12-01 16:45 (see layer 2) | ✅ software arrow | `kernel/wm` `hwPointer` |
| Direct scanout of a full-screen window to its own plane | ⬜ | ⬜ needs DCP planes | |
| GPU composition (windows as textured quads, blur, shadows) | ⬜ | ⬜ needs AGX stage 5 | |
| A window capability for programs (`godeep:gui`) | ⬜ | ⬜ | `GUI.md` §4 |

## Layer 5: 2D vector and UI rasterization

Apps rarely set individual pixels. They describe shapes, curves, text and transforms to a 2D library (Skia, CoreGraphics, Cairo, Vello). The library rasterizes on the CPU, or turns the same description into GPU work.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| Anti-aliased TrueType text with a glyph cache (Go Mono and Go UI, regular and bold) | ✅ 2026-11-28 08:37 | ✅ 2026-12-01 14:47 | `kernel/font`; `screens/IMG_2373.JPG` |
| Color emoji | ✅ 2026-11-29 00:06 | ◐ not checked natively | `kernel/font/emoji.go` |
| xterm-class terminal emulator (`kernel/vt`): SGR colors, alternate screen, scroll regions, 2000 lines of scrollback | ✅ 2026-11-28 08:37 | ✅ 2026-12-01 14:47 | |
| Typing Unicode in the shell (UTF-8 line editor) | ✅ 2026-12-01 16:11 (`pdlook` unicode shot: é ü ß → and emoji) | ◐ not run natively | `TestUnicodeLine` |
| Vector toolkit: paths with curves, anti-aliased lines, circles, rings, rounded rectangles, gradients, alpha masks (`golang.org/x/image/vector`) | ✅ 2026-12-01 16:14 | ◐ not run natively | `kernel/gpu/draw.go`; `gpu demo` screenshot |
| `gpu demo`: every primitive animated full screen | ✅ 2026-12-01 16:14: 129 fps at 1024x768 on 8 cores (5.8 ms draw, 1.8 ms present per frame) | ◐ not run natively | `gpu demo 3` output |
| Tear-free animation | ⬜ (no vsync; captures can show tearing) | ⬜ DCP | |
| HTML/CSS rendering (GoFar engine on `tdewolff/canvas`) | ◐ 2026-11-30 20:18, full screen | ⬜ | `apps/gofar`, `browse` |
| Immediate-mode widgets (buttons, lists, text input) | ⬜ | ⬜ | `GUI.md` §9 |
| Declarative UI from godeep.db (GDL): the top bar drawn from `bar.gdl` (layout, states, binds, CPU raster), live edits with `ui set` | ◐ 2026-12-07: host tests only, not yet looked at | ◐ not run natively | [`GDL.md`](GDL.md) |
| Text shaping for proportional and complex scripts | ⬜ | ⬜ | |
| Known gaps | a terminal cuts long lines when its window narrows and doesn't restore them when it widens; some characters (✓, 漢字) draw as odd sprites | same | seen 2026-12-01 16:28 |

## Layer 6: full 3D GPU pipeline

At the top, the CPU stops drawing and only records command buffers (state, geometry, textures, shaders) for the GPU to run asynchronously. The GPU renders into a swapchain image and signals when it's done; then the compositor or the display controller puts that image on screen.

| Milestone | Parallels | Native | Evidence |
|---|---|---|---|
| A 3D device to develop against | ⬜ Parallels exposes no virtio-gpu 3D (virgl/Venus) to godeep | n/a | |
| AGX stage 1, bring-up: GPU identity, UAT page tables, firmware handoff | n/a | ◐ built 2026-11-27; the 12-01 boot reset in the handoff (Normal-NC load of m1n1's write-back UAT pages). Those pages are write-back now. Not booted since. Off until then (`enable agx`) | [`docs/mac/AGX.md`](../mac/AGX.md) |
| AGX stage 2, firmware boot: RTKit over UAT, InitData, firmware log | n/a | ◐ built 2026-11-27, tested against a simulated firmware | [`docs/mac/AGX.md`](../mac/AGX.md) |
| AGX stages 3–5: compute jobs, shaders, rendering, a GPU `gpu.Display` | n/a | ◐ scaffolding 2026-11-29 22:36, placeholder shaders | `drivers/apple/agx/display.go` |
| A compute job runs on the GPU and writes a buffer | n/a | ⬜ | |
| A GPU-rendered frame on screen | n/a | ⬜ | |
| The compositor on the GPU | n/a | ⬜ | |

## Next milestones, in order

1. **Native: the CPU desktop at full speed.** Confirm `enable smp` on the Mac (the per-core IRQ stack fix of 2026-12-01). Then run `gpu demo` and `gpu bench` natively at 3456x2234 to measure the real CPU budget (the `fbbench` of `GUI.md` §2).
2. **Parallels: confirm the hardware cursor by eye**, or fall back to the software arrow.
3. **Native layer 2: DCP.** First run of `enable dcp`, then vsync as a channel, page flips without tearing, brightness keys.
4. **Layer 5: widgets** on the vector toolkit, and a window capability for programs (layer 4).
5. **Native layer 6: AGX.** Get the stage 1 handoff through without crashing, then stage 2's firmware boot, then a first compute job.
