# Milestones: From Current GoDeep to Viewing the WebGL 3D Capability Model

This document maps every technical milestone between **GoDeep's state on 2026-12-09** and running [`godeep_capability_3d.html`](godeep_capability_3d.html) interactively inside GoDeep itself (on Hosted, Parallels `board/virt`, and Native Apple Silicon `board/applem1`), including Node Inspector search, 40+ PNG/SVG tech logos, 2D overlays, WebGL ES 2.0 3D rendering, and click-to-center 2× zoom.

---

## 1. Two Finish Lines

1. **Finish Line 1 — Interactive Software WebGL ES 2.0 in Gomium (`M0`–`M7`)**:
   GoDeep's pure-Go browser (`apps/gomium`) opens `GODEEPDATA:/godeep_capability_3d.html` (or `http://.../`) inside a `kernel/wm` window, executes its JavaScript, renders the Tailwind-styled Inspector and controls, draws both `<canvas>` layers (`glCanvas` + `overlayCanvas` + `compassCanvas`), and handles mouse drag/wheel/click-to-2×-zoom smoothly across **Hosted**, **Parallels (8 cores)**, and **Native Mac (10 cores)** using a pure-Go WebGL rasterizer parallelized with `gpu.Bands`.
   - Includes an earlier **M6 Checkpoint** where the page already loads and responds using its built-in `2D Projected Fallback` (`overlayCanvas` + `compassCanvas` + Inspector + logos + 2× zoom, without 3D depth-buffered WebGL octahedra/wireframes).
2. **Finish Line 2 — Hardware-Accelerated WebGL on M1 Pro (`M8`–`M10`)**:
   The same WebGL 1.0 calls execute on Apple Silicon's 16-core **AGX G13S** GPU (`drivers/apple/agx` Stages 3–5) and scan out tear-free at 60/120 Hz via **DCP IOMFB** (`drivers/apple/dcp` vsync + `pkg/compositor` planes).

---

## 2. Dependency Graph

```mermaid
flowchart TD
    Now["Current State (2026-12-09): Gomium text/line viewer + CPU 2D toolkit + AGX Stage 2a"] --> M0["M0: Gomium Windowed Mode, Pointer/Wheel Input & Offline Static CSS"]
    M0 --> M1["M1: Complete Gomium CSS 2.1 Layout & Painting Engine (WPT)"]
    M1 --> M2["M2: CSS Variables, Flexbox, Grid & Interactive Form Controls"]
    M0 --> M3["M3: Pure-Go ES6+ JS VM with ctx.Done() Cooperative Preemption"]
    M2 --> M4["M4: Live Mutable DOM, Layout Metrics & Event Dispatch Loop"]
    M3 --> M4
    M1 --> M5["M5: Data-URI PNG & Pure-Go SVG Image Pipeline"]
    M4 --> M6["M6: HTML5 Canvas 2D Context (CHECKPOINT: 2D Projected Fallback)"]
    M5 --> M6
    M6 --> M7["M7: Pure-Go WebGL 1.0 Software Rasterizer (FINISH LINE 1: Host/Parallels/Mac)"]

    Now --> M8["M8: AGX Stage 3-4 (User UAT VMs, TLBI, Work Queues, Real Shaders)"]
    M8 --> M9["M9: AGX Stage 5 (Tiler, Fragment/Render Jobs, AGX WebGL Backend)"]
    M7 --> M9
    M9 --> M10["M10: DCP Vsync 60/120 Hz + Compositor Direct Plane Scanout (FINISH LINE 2)"]
```

---

## 3. Current State Snapshot (as of 2026-12-09)

| Layer | What Works Today | Verified Evidence | What Is Missing for the 3D WebGL Model |
|---|---|---|---|
| **Kernel, SMP & Storage** | 10-core SMP (`board/applem1`), SPI-HID keyboard/trackpad, SSD (`drivers/apple/ans`), `GODEEPDATA:` FAT32 read/write, pure-Go SQLite (`github.com/ncruces/go-sqlite3`) | Native Mac boots `2026-12-05` (`10 of 10 cores`, `TestSQLite` pass) | None for local HTML/SQLite file loading (`GODEEPDATA:/...`) |
| **Networking** | Wi-Fi BCM4387 + DHCP, `net/netstack` (gVisor TCP/IP), HTTP/HTTPS + embedded CA roots (`x509roots/fallback`) | Native Mac Wi-Fi + DHCP `2026-12-05`; Parallels HTTP fetches | Browser `fetch()` JS API wired to Gomium HTTP client (`cap.Net` / `httpcache.go`) |
| **Display & Compositor** | `drivers/simplefb`, `drivers/virtio/gpu` (Parallels 2D), `kernel/wm`, `pkg/ca`, `pkg/compositor`, `drivers/apple/dcp` IOMFB desktop swaps | DCP IOMFB: `2026-12-08` (720 ms boot, 392 frames, 12 ms/swap) | DCP vsync channel (`vsync-paced presents`); multi-plane scanout promotion |
| **2D / UI Toolkits** | `kernel/gpu` (`gpu demo`: 129 fps at 1024×768 on 8 cores in Parallels), `kernel/font` (Go Mono/UI + emoji), `pkg/gioapp` + `third_party/gioui` `cpurender` | Parallels `2026-12-01` (`gpu demo`); `pkg/gioapp` host-tested `2026-12-09` | HTML5 `<canvas>` 2D API binding (`CanvasRenderingContext2D`) |
| **3D GPU (`drivers/apple/agx`)** | Stage 1 + 2a: UAT handoff lock, slot 0 kernel tables, InitData, RTKit up, calibration match, `"firmware initialized"` | Native Mac `2026-12-07 20:24` & `2026-12-08 11:47` | Stage 3 (user UAT VMs 1–63, broadcast `TLBI`, compute queues), Stage 4 (real AGX shader binaries), Stage 5 (tiler & vertex/fragment rendering); Parallels has no 3D `virtio-gpu` |
| **Browser (`apps/gomium`)** | `gomium.go` / `render.go` flattens HTML into `[]Line` text/tables/images via `golang.org/x/net/html`; `RenderDisplayInteractive` takes full screen; `engine/` has CSS tokenizer, selectors, cascade, DOM, fonts, box tree, block layout | `go test ./apps/gomium/...` passes selector & text-line UI tests | Inline layout (`layout_types.go` stubs), tables/abspos, painter, public `Render` API (**0 WPT CSS2 tests run**), CSS Grid/Flex/Vars, SVG decoder, JS VM, mutable DOM, WebGL |

---

## 4. Exact Feature Inventory Used by `godeep_capability_3d.html`

Inspecting [`tools/capability3d/webgl.go`](../../tools/capability3d/webgl.go) shows the exact minimum surface Gomium must support to run this page without modification (aside from the Tailwind CDN pitfall below):

- **Styling & Layout**: CSS custom properties (`--background`, `--foreground`, `--card`, `--muted-foreground`, `--border`, `--primary`, `--primary-foreground`, `--placeholder`), `getComputedStyle(document.documentElement)`, Flexbox, CSS Grid (`grid-cols-1`, `md:grid-cols-3`, `lg:grid-cols-[1fr_390px]`, `grid-cols-4`, `grid-cols-3`), `position: relative`/`absolute`, `inset: 0`, `z-index`, `overflow-y: auto`/`overflow-x: auto`, `border-radius`, `backdrop-blur-sm` (optional/graceful degradation), `:hover`/`:active`/`:focus`, `cursor: grab/grabbing/pointer`.
- **HTML Elements & Data URIs**: `<button>`, `<input type="text">`, `<input type="checkbox">`, `<select>`/`<option>`, `<pre>`, and `<img>` decoding both `data:image/png;base64,...` (`godeep` logo) and 40+ `data:image/svg+xml;base64,...` tech logos.
- **Critical Pitfall — Client-Side Tailwind JIT Script**: Line 97 of [`tools/capability3d/webgl.go`](../../tools/capability3d/webgl.go) loads `<script src="https://www.gstatic.com/antigravity/web/dev/tailwindcss.min.js"></script>`. That script is a full in-browser CSS compiler relying on `MutationObserver`, regex/AST scanning of the live DOM, and dynamic `<style>` injection—which fails completely when offline on bare metal and balloons Gomium's required DOM API surface. Fixing this upfront in `M0` via static CSS export avoids needing `MutationObserver` just to style the UI.
- **JavaScript ES6+**: `const`/`let`, arrow functions, destructuring, `for...of`, default parameters, `Set`, `Float32Array`, `Math.{hypot,sin,cos,tan,pow,min,max,round,floor}`, `JSON.parse`, `async`/`await`, `Promise`, `fetch('/api/model')`, `performance.now()`, `requestAnimationFrame`/`cancelAnimationFrame`, `setInterval`/`clearInterval`.
- **DOM & Events**: `document.getElementById`, `querySelectorAll`, `document.activeElement`, `innerHTML` (the Inspector, Milestone list, Axis cards, and Excluded tab rebuild DOM via `innerHTML`), `textContent`, `classList.{add,remove,toggle,contains}`, `dataset.*`, `style.*`, `clientWidth`/`clientHeight`, `getBoundingClientRect()`, `window.devicePixelRatio`; events `mousedown`, `mouseup`, `mousemove`, `mouseleave`, `dblclick`, `wheel`, `contextmenu`, `keydown`, `click`, `change`, `input`, `resize` (+ touch equivalents).
- **HTML5 `<canvas>` 2D (`overlayCanvas` & `compassCanvas`)**: `getContext('2d')`, `save`, `restore`, `setTransform`, `clearRect`, `fillRect`, `beginPath`, `moveTo`, `lineTo`, `quadraticCurveTo`, `arc`, `closePath`, `fill`, `stroke`, `clip`, `drawImage` (with `new Image()` + `.onload`), `fillText`, `measureText`, `lineWidth`, `font`, `textAlign`, `textBaseline`, `fillStyle`/`strokeStyle` (`#hex` and `rgba(...)`).
- **WebGL 1.0 / OpenGL ES 2.0 (`glCanvas`)**: `getContext('webgl', { antialias: true, alpha: true })` (plus `experimental-webgl`), `createShader`, `shaderSource`, `compileShader`, `getShaderParameter`, `getShaderInfoLog`, `createProgram`, `attachShader`, `linkProgram`, `getProgramParameter`, `getProgramInfoLog`, `useProgram`, `getAttribLocation`, `getUniformLocation`, `createBuffer`, `bindBuffer(ARRAY_BUFFER)`, `bufferData(STATIC_DRAW|DYNAMIC_DRAW)`, `enableVertexAttribArray`, `vertexAttribPointer` (both stride-28 interleaved `[x,y,z,r,g,b,a]` and packed `vec3`), `uniformMatrix4fv`, `uniform4f`, `viewport`, `clearColor`, `clear(COLOR_BUFFER_BIT | DEPTH_BUFFER_BIT)`, `enable(DEPTH_TEST | BLEND)`, `blendFunc(SRC_ALPHA, ONE_MINUS_SRC_ALPHA)`, `depthMask`, `drawArrays(LINES | TRIANGLES)`.
- **GLSL ES 1.00 Shader Subset**: Only two simple programs are compiled (`progSolid` and `progLine`): `attribute vec3`, `attribute vec4`, `uniform mat4`, `uniform vec4`, `varying vec3`, `varying vec4`, matrix-vector multiply `uMVP * vec4(aPos, 1.0)`, `normalize()`, `dot()`, `max()`, and assigning `gl_Position` and `gl_FragColor`.

---

## 5. Detailed Milestones (`M0`–`M10`)

Every GoDeep milestone below must uphold GoDeep's core constraints: `CGO_ENABLED=0` for `GOOS=godeep GOARCH=arm64`, cooperative cancellation via `context.Context` (`ctx.Done()`), goroutines launched via `p.Go` (never bare `go`), strict platform separation (`board/*` never imported by `kernel/*` or `apps/*`), and **no fake hardware** (`docs/Testing.md` — real tests on Host pure-logic, Parallels VM, or Native Mac).

### M0 — Gomium Windowed Integration, Pointer/Wheel Input & Offline CSS Mode
- **Goal**: Run Gomium cleanly inside a resizable `kernel/wm` / `pkg/ca` window with full mouse/wheel events, and remove Gomium's runtime dependency on external Tailwind JIT JS.
- **Packages & Files**: `apps/gomium/gomium.go`, `apps/sh/browse.go`, `kernel/wm/`, `kernel/input/`, `tools/capability3d/webgl.go`.
- **Key Deliverables**:
  - Host Gomium inside a `kernel/wm` window (`ca.Layer` / `gpu.Surface`) alongside its existing full-screen `RenderDisplayInteractive` mode, forwarding pointer motion, left/right button state, modifiers (`Shift`), scroll wheel (`input.Wheel`), resize events, and UTF-8 key events (`<-chan byte` + `input.Event`).
  - Pass `vfs.NS` so `gomium /GODEEPDATA/godeep_capability_3d.html` or `GODEEPDATA:/godeep_capability_3d.html` opens local HTML directly without external servers.
  - Add an offline/static-CSS mode to `tools/capability3d` (e.g., `-inline-css` precompiling only the used utility rules into `<style>` and removing `<script src=".../tailwindcss.min.js">` for offline HTML export, plus default `:root` dark theme tokens matching GoDeep's Tokyo Night / Omarchy palette).
- **Exit Criteria**: Shell command `gomium GODEEPDATA:/godeep_capability_3d.html` opens inside a `kernel/wm` window in Parallels (`make check-parallels`) and Native Mac (`make native`), receiving pointer/wheel/resize events without panics and closing cleanly on `ctx.Done()`.

### M1 — Complete Gomium CSS 2.1 Layout & Painting Engine (WPT Gate)
- **Goal**: Finish [`apps/gomium/engine/`](../../apps/gomium/engine/box.go) so GoDeep has a spec-compliant static HTML/CSS renderer verified against WPT.
- **Packages & Files**: `apps/gomium/engine/{layout_types.go,layout.go,dom.go,fonts.go}`, new painter + public `Render` API, new `tools/wptrun`.
- **Key Deliverables**:
  - Implement inline formatting contexts, line breaking, `vertical-align`, `text-align`, and inline box geometry (replacing the placeholder stubs in `apps/gomium/engine/layout_types.go`).
  - Implement CSS tables, shrink-to-fit intrinsic widths, `position: relative` / `position: absolute`, `z-index` stacking contexts, and `overflow` clipping/scrolling.
  - Build the pure-Go painter emitting primitives (`gpu.Fill`, `kernel/font` text, borders, clipping) onto a `gpu.Surface` / `pkg/ca` `Layer`, and expose `engine.Render(...)`.
  - Build `tools/wptrun` to execute the 5,968 script-free reftests in `bin/wpt/css/CSS2` + `acid2`.
- **Exit Criteria**: ≥ 90% pass on core CSS 2.1 chapters in `tools/wptrun`, Acid2 renders cleanly on host, and `go test -race -count=50 ./apps/gomium/...` passes.

### M2 — Modern CSS Layout & Interactive Form Controls
- **Goal**: Support the layout primitives and HTML widgets that turn `godeep_capability_3d.html` from static text into a two-pane application shell.
- **Packages & Files**: `apps/gomium/engine/{values.go,style.go,layout.go}`, new `apps/gomium/widgets/` (or `pkg/gioapp` widget reuse).
- **Key Deliverables**:
  - CSS Custom Properties (`--*` definitions, `var(--token, fallback)` resolution, and JS-readable `getComputedStyle`).
  - CSS Flexbox (`flex-wrap`, `justify-between`, `items-center`, `gap`, `shrink-0`, `min-w-0`) and CSS Grid (`grid-cols-1`, fixed + `1fr` tracks such as `lg:grid-cols-[1fr_390px]`, `gap`).
  - Viewport `@media (max-width: ...)` re-evaluation on window resize, rounded borders (`border-radius`), `:hover`/`:active`/`:focus` pseudo-classes, `cursor` switching (`grab` / `grabbing` / `pointer`), and `pointer-events: none` hit-test pass-through (`#overlayCanvas` sits directly over `#glCanvas`).
  - Interactive pure-Go form controls backed by `kernel/gpu` + `kernel/font`: `<button>`, `<input type="text">` (search box), `<input type="checkbox">` (edge/zone toggles), `<select>`/`<option>` (label density dropdown), and scrollable containers (`#milestoneList`).
- **Exit Criteria**: Opening the exported capability HTML renders the header KPI strip, the 2-column viewport/sidebar grid, and interactive form widgets cleanly in Parallels (`make parallels` + `pdlook` visual check).

### M3 — Pure-Go JavaScript VM with Cooperative Cancellation
- **Goal**: Execute `godeep_capability_3d.html`'s inline ES6+ `<script>` inside a `proc.Proc` without blocking the OS or violating `CGO_ENABLED=0`.
- **Packages & Files**: `go.mod`, new `apps/gomium/js/`.
- **Key Deliverables**:
  - Integrate a pure-Go ES6+ interpreter compiling cleanly for `GOOS=godeep GOARCH=arm64` (per `docs/os/gomium.md`, `github.com/dop251/goja`; verify no unsupported POSIX syscalls or `unsafe` violations).
  - Bind an event-loop runtime per tab `Proc`: microtask queue (`Promise`, `async`/`await`), `performance.now()`, `setInterval`/`clearInterval`, `requestAnimationFrame`/`cancelAnimationFrame`, `JSON.parse`/`stringify`, `Set`, and typed `Float32Array` backing contiguous memory (zero-copy `byte` view for WebGL `bufferData`).
  - Wire `fetch(url)` (`'/api/model'`) over Gomium's `cap.Net` / `httpcache.go` when browsing over `http://` (`go run ./tools/capability3d -serve :8080`).
  - **Mandatory kernel safety**: Hook the VM's interrupt handler to `ctx.Done()` (plus an instruction/frame slice budget) so closing a Gomium window immediately aborts runaway scripts (`vm.Interrupt("cancelled")`).
- **Exit Criteria**: Unit tests (`go test -race -count=50 ./apps/gomium/js/...`) execute `SQLITE_MODEL` JSON parsing, `Float32Array` matrix math (`mat4Perspective`, `mat4LookAt`, `quadBezier3D`), `flyTo` `requestAnimationFrame` easing, and prompt cancellation on `ctx.Done()`.

### M4 — Live Mutable DOM & Full Event Dispatch Loop
- **Goal**: Connect the JS VM to Gomium's live DOM/layout tree so user clicks, drags, searches, tab switches, and `innerHTML` rewrites update the pixels interactively.
- **Packages & Files**: `apps/gomium/dom/`, `apps/gomium/engine/`.
- **Key Deliverables**:
  - JS DOM bridge implementing `document.getElementById`, `querySelectorAll`, `document.activeElement`, `innerHTML` setter (re-tokenizes HTML fragments with `x/net/html`, rebuilds subtrees, triggers incremental relayout + repaint), `textContent`, `classList`, `dataset`, and `style`.
  - Layout metrics APIs: `element.clientWidth`, `element.clientHeight`, `element.getBoundingClientRect()`, and `window.devicePixelRatio`.
  - Event propagation mapping GoDeep `kernel/input` + `kernel/wm` events to DOM/window listeners: `mousedown`, `mouseup`, `mousemove`, `mouseleave`, `dblclick`, `wheel`, `contextmenu` (preventing default right-click menu for pan drag), `keydown` (`r`, `+`/`-`, WASD, arrows, Space), `click`, `change`, `input`, and `resize`.
- **Exit Criteria**: Clicking the `Node Inspector` / `Excluded Protocols (8)` / `SQLite Model` tabs, typing into `#searchBox`, clicking `Auto-Orbit`, and clicking rows in `#milestoneList` dynamically update the Inspector, KPI cards, and URL/selection state in Parallels.

### M5 — Data URI PNG & Pure-Go SVG Image Pipeline
- **Goal**: Render the `GoDeep` header PNG logo and all 40+ inline SVG technology badges (`apple`, `sqlite`, `quic`, `bluetooth`, `s3`, `gmeet`, `wasm`, `tls`, etc.).
- **Packages & Files**: `apps/gomium/engine/images.go`, `go.mod` (`github.com/srwiley/oksvg`, `github.com/srwiley/rasterx`).
- **Key Deliverables**:
  - Data URI parser supporting `data:image/png;base64,...` and `data:image/svg+xml;base64,...`.
  - Pure-Go SVG rasterizer (`oksvg` + `rasterx`) rendering crisp anti-aliased RGBA `*image.NRGBA` bitmaps at requested display sizes (no `cgo`, no external `librsvg`).
  - JS `new Image()` constructor supporting `.src = lg.dataUri`, `.complete`, `.naturalWidth`, and firing `.onload` back on the tab's event loop so circular node badges redraw automatically as logos decode.
- **Exit Criteria**: `<img>` header logo, Inspector tech badges, and milestone list icons display crisply in Gomium (`go test ./apps/gomium/...` verifies real PNG and SVG logo decoding from exported SQLite `tech_logos` data URIs).

### M6 — HTML5 `<canvas>` 2D Context (*Checkpoint: 2D Projected Fallback Works!*)
- **Goal**: Implement the HTML5 2D Canvas API (`overlayCanvas` and `compassCanvas`), unlocking a usable projected view of the capability model before WebGL exists.
- **Packages & Files**: new `apps/gomium/canvas2d/`, using `kernel/gpu`, `golang.org/x/image/vector`, and `kernel/font`.
- **Key Deliverables**:
  - `<canvas>` element backing buffer sized cleanly at `width`/`height` attributes (supporting HiDPI `dpr` scaling via `setTransform(dpr, 0, 0, dpr, 0, 0)`).
  - `CanvasRenderingContext2D` methods used by [`tools/capability3d/webgl.go`](../../tools/capability3d/webgl.go): `save`, `restore`, `setTransform`, `clearRect`, `fillRect`, `beginPath`, `moveTo`, `lineTo`, `quadraticCurveTo`, `arc`, `closePath`, `fill`, `stroke`, `clip` (critical for circular icon clipping before `drawImage`), `drawImage` (from M5 decoded images), `fillText`, `measureText`, plus CSS color parsing (`#rgb`, `#rrggbb`, `rgba(...)`) and font strings (`700 10px ...`, `600 11.5px ...`).
  - Note: By default in `webgl.go`, `getContext('webgl') == null` falls into `2D Projected Fallback`, drawing arrowheads, circular logo badges, collision-avoided pill labels, the 3D axis compass gizmo, tooltips, and click-to-center 2× zoom. (Adding a `<canvas>` 2D fallback draw path for grid/cube/Bézier curves in `webgl.go` optionally makes M6 render the full graph lines too.)
- **Exit Criteria**: Opening `godeep_capability_3d.html` in Gomium on Host, Parallels, and Native Mac displays all 66 circular logo badges, pill labels, compass gizmo, arrowheads, hover tooltips, camera buttons, and smooth click-to-center 2× zoom.

### M7 — Pure-Go WebGL 1.0 (OpenGL ES 2.0) Software Renderer (*Finish Line 1!*)
- **Goal**: Render the real `progSolid` (shaded 3D octahedra + translucent verified frontier volume) and `progLine` (floor grid, outer cube, RGB/XYZ axes, excluded `Y=-14` line, 76 curved 3D Bézier edges) WebGL ES 2.0 pipeline cleanly on CPU using multiple cores, composited behind `overlayCanvas`.
- **Packages & Files**: new `apps/gomium/webgl/`, `kernel/gpu/parallel.go` (`gpu.Bands`), `pkg/ca/`.
- **Key Deliverables**:
  - **WebGL 1.0 Context & State Machine**: `createShader`, `shaderSource`, `compileShader`, `createProgram`, `attachShader`, `linkProgram`, `useProgram`, `getAttribLocation`, `getUniformLocation`, `createBuffer`, `bindBuffer`, `bufferData` (zero-copy slice from JS `Float32Array`), `enableVertexAttribArray`, `vertexAttribPointer` (interleaved `stride=28` & tight `stride=0`), `uniformMatrix4fv`, `uniform4f`, `viewport`, `clearColor`, `clear` (RGBA color + 32-bit float Z-buffer), `enable`/`disable` (`DEPTH_TEST`, `BLEND`), `blendFunc(SRC_ALPHA, ONE_MINUS_SRC_ALPHA)`, `depthMask(false/true)`, `drawArrays(LINES | TRIANGLES)`.
  - **GLSL ES 1.00 Compiler/Interpreter**: Pure-Go GLSL ES 1.00 lexer/AST/evaluator (or specialized fast-path JIT/bytecode evaluator over vertex & fragment structs with GLSL validation) supporting `vec3`, `vec4`, `mat4`, `normalize`, `dot`, `max`, vertex attributes, uniforms, and varying interpolation (`vNorm`, `vCol`).
  - **Parallel Multi-Core Rasterizer**: Tile-binned or scanline-banded edge-equation rasterizer with perspective-correct attribute interpolation, early-Z test/write, anti-aliased/Bresenham 3D depth-tested line rasterizer (`gl.LINES`), and alpha blending (`depthMask(false)` for the frontier box), dispatched across all 8 Parallels / 10 Mac cores via `gpu.Bands`.
  - **Compositing Layering**: Attach `glCanvas` and `overlayCanvas` as sibling `ca.Layer` surfaces in `pkg/ca` so `overlayCanvas` composites cleanly with premultiplied/straight alpha over `glCanvas`.
- **Exit Criteria**:
  - All 66 octahedra, curved 3D Bézier dependency arcs, translucent frontier volume, compass gizmo, tech logos, pill labels, search, filters, and click-to-center 2× zoom render interactively inside Gomium via **WebGL (OpenGL ES 2.0)** (`#glBadge` no longer shows `2D Projected Fallback`) on **Host**, **Parallels (`make parallels`)**, and **Native Mac (`make native`)**.
  - `go test -count=50 ./apps/gomium/webgl/...` verifies perspective projection, depth buffering, blending, and GLSL shader evaluation against reference golden buffers.

---

### Hardware Acceleration Path on Native Apple Silicon (`M8`–`M10`)

Parallels Desktop exposes only a 2D `virtio-gpu` device (`virgl`/`Venus` is absent), so Parallels stays on **M7 (8-core CPU WebGL)**. The Mac (`board/applem1`) already has AGX Stage 1 + 2a verified natively (`docs/mac/AGX.md`) and can advance WebGL to real GPU hardware:

### M8 — Apple Silicon AGX Compute & Shader Pipeline (`drivers/apple/agx` Stages 3–4)
- **Goal**: Advance `drivers/apple/agx` beyond firmware initialization so real user GPU contexts and compiled AGX shaders execute on the 16-core G13S GPU.
- **Packages & Files**: `drivers/apple/agx/{vm.go,work.go,agx.go}`, `board/applem1/` (`TLBI` helper), Mesa precompiled shaders (`mesa_clc` / `asahi_clc`).
- **Key Deliverables**:
  - Implement broadcast CPU `TLBI` helper in `board/applem1` behind an IOMMU interface so GPU user VMs (UAT slots 1–63) can safely unmap/reuse GPU virtual memory.
  - Complete `VMManager`, work queues, event-doorbell stamp completion tracking (`StampTracker`), and real RTKit kick/completion interrupts (removing placeholder stop/ret kernels).
  - Compile initial AGX shaders using Omarchy's Mesa toolchain (`mesa_clc` + `asahi_clc` per `docs/mac/AGX.md`), convert to `.bin`, embed via `//go:embed`, and verify compute output in GPU memory on the Mac.
- **Exit Criteria**: Native boot (`make native` + `make check-native`) logs `"firmware initialized"` plus a verified AGX compute job writing expected output bytes to a UAT-mapped buffer (`lsdev gpu0` + `selftest`).

### M9 — Apple Silicon AGX 3D Render Pipeline & Hardware WebGL Backend (`drivers/apple/agx` Stage 5)
- **Goal**: Implement vertex, tiler, and fragment submission on AGX and expose a `webgl.Backend` used automatically by Gomium when `agx` is present.
- **Packages & Files**: `drivers/apple/agx/{work.go,display.go}`, `kernel/gpu/`, `apps/gomium/webgl/`.
- **Key Deliverables**:
  - Implement AGX tiler & parameter-buffer manager (`BufferManager`), depth/stencil + RGBA16F/BGRA8 render targets mapped into UAT and 16 KB-aligned (`dma.Alloc(..., 16384)`).
  - Support vertex/fragment shader pipelines corresponding to WebGL `TRIANGLES` and `LINES`, Z-buffering, and alpha blending (`gl.BLEND`).
  - Wire an `agx`-backed `webgl.Backend` beneath `apps/gomium/webgl` (keeping M7 CPU WebGL as automatic fallback on Parallels and Hosted).
- **Exit Criteria**: Opening `godeep_capability_3d.html` natively on the M1 Pro renders its WebGL canvas via AGX vertex/fragment jobs (`gpu0` active job/stamp counters incrementing, zero GPU faults).

### M10 — DCP Vsync-Paced 60/120 Hz & Hardware Plane Composition
- **Goal**: Present the hardware-rendered WebGL surface and 2D UI overlay without tearing at ProMotion refresh rates.
- **Packages & Files**: `drivers/apple/dcp/`, `pkg/compositor/`, `kernel/wm/`.
- **Key Deliverables**:
  - Wire DCP IOMFB vsync interrupt/event delivery to a kernel channel (`docs/os/GUIProgress.md` Layer 2) so `requestAnimationFrame` in Gomium paces `flyTo` 2× zoom animations cleanly to 60/120 Hz vblank boundaries.
  - Enable multi-plane scanout in `pkg/compositor` for DCP so Gomium's WebGL render target (`glCanvas` backing surface) and 2D overlay (`overlayCanvas`) compose directly in DCP display pipes without extra CPU copies.
- **Exit Criteria**: Smooth, tear-free 60/120 Hz orbit and 2× node zoom animations natively on the M1 Pro (`3456×2234`) verified by native boot logs/captures.

---

## 6. Summary Matrix & Shortcut Note

| Milestone | Scope | Status Today (2026-12-09) | Runs On | Experience Opening `godeep_capability_3d.html` |
|---|---|---|---|---|
| **M0** | Gomium window + pointer/wheel + static CSS | Not started | Host, Parallels, Mac | Opens HTML without Tailwind JIT crash; scrolls static content |
| **M1** | CSS 2.1 layout & painter (WPT) | `engine/` partially written (0 WPT) | Host, Parallels, Mac | Legible HTML layout, borders, backgrounds, text blocks |
| **M2** | CSS Vars, Grid/Flex, form controls | Not started | Host, Parallels, Mac | Full two-column dashboard UI, buttons, inputs, tabs, search bar |
| **M3** | Pure-Go ES6+ JS VM + `ctx.Done()` | Not started | Host, Parallels, Mac | JS parses `SQLITE_MODEL`, fetches `/api/model`, drives animation loop |
| **M4** | Mutable DOM & full input events | Not started | Host, Parallels, Mac | Sidebar search, filters, Inspector, drag/wheel/click events live |
| **M5** | Base64 PNG + SVG (`oksvg`) logos | PNG/JPEG/WebP only | Host, Parallels, Mac | All 40+ tech logos render in header, badges, and Inspector |
| **M6** | HTML5 `<canvas>` 2D | Not started | Host, Parallels, Mac | **Checkpoint**: `2D Projected Fallback` works with badges, labels, 2× zoom |
| **M7** | Software WebGL ES 2.0 (`gpu.Bands`) | Not started | Host, Parallels, Mac | **Finish Line 1**: Full interactive 3D WebGL model in Gomium |
| **M8** | AGX Stages 3–4 (Compute + Shaders) | Stage 2a native (`12-08`); 3–4 stub | Native Mac only | AGX runs real GPU compute & shaders on M1 Pro |
| **M9** | AGX Stage 5 (Tiler + 3D Render) | Scaffolding only | Native Mac only | Hardware-accelerated WebGL draw calls on M1 Pro |
| **M10** | DCP Vsync + Hardware Planes | IOMFB swaps (`12-08`); vsync TBD | Native Mac only | **Finish Line 2**: Tear-free 60/120 Hz hardware WebGL in Gomium |

> **Parallel Fast-Path (Outside Browser Scope)**: Notice that GoDeep *already* compiles pure-Go SQLite (`github.com/ncruces/go-sqlite3`), `kernel/gpu`, and `pkg/gioapp` (`2026-12-09`). A dedicated native Go program (e.g. `apps/capability3d`) reading `GODEEPDATA:/godeep_capability_3d.sqlite` directly with `LoadFromSQLite` + software 3D projection into `gpu.Surface` (similar to [`tools/capability3d/opengl_windows.go`](../../tools/capability3d/opengl_windows.go)) can view the exact same SQLite model on Parallels and Mac **immediately** without waiting for HTML/CSS/JS/DOM/WebGL (`M1`–`M7`). Milestones `M0`–`M10` are the path for viewing the **WebGL HTML version itself** through GoDeep's browser.
