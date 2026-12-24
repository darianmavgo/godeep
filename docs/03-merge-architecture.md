# Unified Merge Architecture: Folding `chromiumgo` into `godeep`

To eliminate all duplicate work without losing [`chromiumgo`](../chromiumgo)'s rapid progress on CSS Flex/Grid, QuickJS DOM/BOM, DevTools, and Pion WebRTC, **do not maintain two repositories, two daemons, two SQLite databases, or two sets of native macOS/Windows app wrappers**.

Instead, merge `chromiumgo`'s engine packages directly into [`godeep`](../godeep) as **`pkg/web/*`** (pure-Go, host-buildable, zero `board/*` or `kernel/*` imports) wired into **`apps/gomium`**, under `godeep`'s existing **`one-app`**, **`no-fakes`**, and **`CGO_ENABLED=0`** rules.

> **Module path recommendation:** Rename `module godeep` in `godeep/go.mod` to `module github.com/darianmavgo/godeep` (a mechanical import-prefix rewrite). That eliminates the original reason `chromiumgo` could not import `godeep` packages (`chromiumgo/README.md:90`) while keeping everything in one single-source-of-truth monorepo.

---

## 1. Target Unified Architecture

```
┌─────────────────────────────────────────────────────────────────────────────────┐
│                       Single Pure-Go Codebase (godeep)                          │
│                  CGO_ENABLED=0 · No Fakes · One godeep.db                       │
│                                                                                 │
│  ┌───────────────────────────────────────────────────────────────────────────┐  │
│  │ apps/gomium (Unified Browser & Banquet SQLite Viewer — "one-app")          │  │
│  │   • Multi-tab Session, Omnibox, History, Bookmarks, Downloads, Autofill   │  │
│  │   • Banquet URLs (db.sqlite/table/col[0:100]) + godeep:// internal pages  │  │
│  │   • DevTools Service (Console/REPL, Network HAR, DOM/Box Inspector)       │  │
│  └──────────────┬─────────────────────────────────────────┬──────────────────┘  │
│                 │                                         │                     │
│                 ▼                                         ▼                     │
│  ┌──────────────────────────────────────┐  ┌─────────────────────────────────┐  │
│  │ pkg/web/* (Portable Browser Engine)  │  │ OS, Storage & UI Capabilities   │  │
│  │  • dom, css, layout, paint           │  │  • pkg/settings (ONE godeep.db) │  │
│  │  • raster + svg (+ kernel/gpu strips)│  │    + AES-256-GCM secrets vault  │  │
│  │  • js (quickjs + coregex) & wasm     │  │    + st.Hash() FNV-1a HTTP cache│  │
│  │  • fetch (imroc/req uTLS + cap.Net)  │  │  • pkg/hostipc (ONE Proto3 mux) │  │
│  │  • cookies (RFC 6265 + SameSite)     │  │  • {xaml,swiftui,qml}/template  │  │
│  │  • ws (RFC 6455) & webrtc (pion/v4)  │  │    + pkg/uitree + pkg/uiview    │  │
│  └──────────────┬───────────────────────┘  └──────────────┬──────────────────┘  │
│                 │                                         │                     │
│                 ▼                                         ▼                     │
│  ┌───────────────────────────────────────────────────────────────────────────┐  │
│  │                Platform Boards & Stateless Native Views                   │  │
│  │                                                                           │  │
│  │  Bare Metal: board/applem1 (M1 Pro)    Bare Metal: board/virt (Parallels) │  │
│  │   • Display: pkg/ca → Apple DCP 120Hz   • Display: pkg/ca → virtio-gpu    │  │
│  │   • Net: BCM4387 Wi-Fi / USB-C NCM      • Net: virtio-net → gVisor        │  │
│  │   • Camera/Mic: Apple ISP + 3-mic AOP   • Audio/Input: HDA + virtio/xhci  │  │
│  │   • Audio/Video: TAS2764 + AVD/AVE                                        │  │
│  │                                                                           │  │
│  │  Hosted (!godeep): board/hosted (`godeep --tray`)                         │  │
│  │   • mac-app (Swift 6) · windows-app (WPF) · linux-app (Qt/QML) · ios-app  │  │
│  │   • Renders `gomium.{swiftui,xaml,qml}` + blits shared RGBA ViewportSurface│  │
│  └───────────────────────────────────────────────────────────────────────────┘  │
└─────────────────────────────────────────────────────────────────────────────────┘
```

---

## 2. Package-by-Package Disposition Ledger (Keep / Port / Delete)

Merging deletes **~23,500+ lines of duplicate code** across both repositories while strictly upgrading capabilities on every platform:

### A. Code Deleted Immediately (~23,500+ LOC Removed)

| Repo & Path | LOC | Why It Is Deleted |
|---|---:|---|
| `godeep/apps/gomium/engine/*` | 6,734 | Unfinished CSS 2.1 engine that cannot paint and has run 0 WPT tests; superseded by `chromiumgo/blink/*`. |
| `godeep/apps/gomium/script.go` (+ `_test.go`) | 1,500 | `dop251/goja` DOM wrapper (4.8× slower than QuickJS, no ES2023/ESM/`fetch`/events); superseded by `chromiumgo/v8/js`. |
| `godeep/apps/gomium/blocks.go` & HTML line flattener in `gomium.go`/`render.go` | ~1,800 | 4-layer text-box approximation; superseded by `chromiumgo/blink/layout` + `paint`. |
| `chromiumgo/ipc/uilink/*` | 738 | Duplicate of `godeep/pkg/uilink`. |
| `chromiumgo/ipc/host/*` | 1,631 | Legacy JSON IPC host superseded by `godeep/pkg/hostipc`. |
| `chromiumgo/ipc/hostipc/*` | 1,661 | Forked subset of `godeep/pkg/hostipc` with hand-rolled 764-line `pb.go` wire codec. |
| `chromiumgo/ui/markup/*` | 352 | Raw `fmt.Fprintf` XAML/SwiftUI builders without AST escaping or tree diffing; superseded by `godeep/{xaml,swiftui,qml}/template` + `pkg/uitree`. |
| `chromiumgo/mac-app/*` | 3,915 | Second macOS Swift 6 wrapper; superseded by `godeep/mac-app` (`GoDeep.app`). |
| `chromiumgo/windows-app/*` | 1,055 | Second Windows 11 WPF wrapper; superseded by `godeep/windows-app` (`GoDeep.UI`). |
| `chromiumgo/store/store.go`, `profiles/*`, `net/cache/*`, `cmd/chromiumgo-secrets` | 1,613 | Second SQLite database (`chromiumgo.db`), duplicate settings table, duplicate HTTP cache (re-ported from `gomium/httpcache.go`), duplicate secrets CLI. |
| `chromiumgo/media/capture/*` | 405 | **Banned by `no-fakes`**: synthetic SMPTE color-bars & 440 Hz sine-wave stand-in pretending to be a camera/mic in production. |
| `chromiumgo/tools/{devloop,devloop.ps1,hot-reload-*}` + `.air*.toml` | 389 | Duplicate build/air scripts (`devloop ship` also runs unsafe `git add -A`); superseded by `godeep/cmd/godev`. |
| `chromiumgo/-DesktopShortcut/` | — | Accidental untracked Windows build output folder committed/left in workspace root. |

### B. Code Ported from `chromiumgo` into `godeep`

| `chromiumgo` Source | Target in `godeep` | Integration Modifications |
|---|---|---|
| `blink/dom` (1,038 LOC) | `pkg/web/dom` | Pure-Go zero-OS-dep package; compiles on `GOOS=godeep` unchanged. |
| `blink/css` (4,408 LOC) | `pkg/web/css` | Fix lazy `calc()`/`vw`/`vh` AST retention, `@media` viewport re-evaluation, `oklch()`/`hsl()` colors, and full `font-family` fallback lists. |
| `blink/layout` (3,358 LOC) | `pkg/web/layout` | Fix `inline-block`/`inline-flex` atomic boxes, `position: fixed` viewport containing block, `position: absolute` positioned ancestor lookup, and column-flex `flex-grow`. |
| `blink/paint` + `skia` (2,481 LOC) | `pkg/web/paint` + `pkg/web/raster` | Combine `skia`'s SDF rounded rects & `svg.go` (+ `stroke` support) with `godeep/kernel/gpu.ParallelStrips` multi-core tile painting, `go-text/typesetting`, and `kernel/font/emoji.go`. Emit `pkg/ca` layers for fixed/sticky/video surfaces on bare metal. |
| `v8/js` + `v8/js/prelude` + `v8/wasm` (6,529 LOC) | `pkg/web/js` + `pkg/web/wasm` | Upgrade to `godeep`'s `wazero v1.12.0`; expand `crypto.go` with stdlib RSA/ECDSA/Ed25519/HKDF/PBKDF2; pass `Spawner` (`p.Go`) instead of bare `go`; add `GOOS=godeep` shim for `modernc.org/quickjs` (see §3). |
| `content` (3,751 LOC) | `pkg/web/content` | Replace `os.ReadFile` with `vfs.NS`, wire persistent live child `iframe` pages + two-way `postMessage`, binary-safe `fetch` buffers, and `form.submit()` / `g.__activate`. |
| `net/fetch/cookies.go` + `adblock.go` + `net/ws` (1,177 LOC) | `pkg/web/cookies` + `pkg/web/ws` | Back `CookieJar` onto `godeep.db` (`pkg/settings`), enforce `SameSite`, and run HTTP/HTTPS/H2/H3 requests through `godeep/apps/gomium/req.go` (`imroc/req/v3` + `uTLS` + `cap.Net` + `st.Hash()`). |
| `media/webrtc` + `media/playback` (699 LOC) | `pkg/web/webrtc` | Connect `pion/webrtc/v4` RTP tracks to `godeep`'s `pkg/{h264,vp9,aac,yuv}` software codecs and real `drivers/apple/{isp,aop,macaudio,avd,ave}` / hosted media capabilities. |
| `store/{secrets,idb,autofill,bookmarks,downloads}.go` (929 LOC) | `pkg/settings` (Migration 24) | Add `web_*` tables to `godeep.db` and upgrade `pkg/settings/secrets.go` with PBKDF2 + AES-256-GCM encryption-at-rest. |
| `browser/*` + `cmd/chromiumgo-uictl` + `benchmarks` + `blink/wpt` | `apps/gomium` + `cmd/godev` + `tests/wpt` | Merge tab session (`+` tab-scoped `sessionStorage` & `window.open` child-tab `opener`), omnibox, autofill, DevTools inspector, Banquet SQLite URLs, and Chrome benchmark runner. |

---

## 3. Solving the Four Hard `GOOS=godeep` Bare-Metal Constraints

Because `godeep` compiles the exact same `apps/*` and `pkg/*` code for bare-metal Apple Silicon (`GOOS=godeep GOARCH=arm64`) and hosted OSes (`!godeep`), four concrete adaptations must be made during the port:

### 1. Eliminating Bare `go` Statements & Enforcing Cooperative `ctx.Done()`
- **Problem:** `chromiumgo/content/js.go` uses bare `go func()` in 6 places (external `<script>` fetch, JS `fetch()`, `wsSendText`, `wsSendBin`, `wsClose`, and `<iframe>` load). Under `godeep`, bare `go` escapes PID accounting and an uncaught panic crashes the kernel instead of killing only the browser `Proc`.
- **Solution:** Inject `Spawn func(fn func())` into `content.Options` (defaulting to `p.Go` inside `apps/gomium` and a `sync.WaitGroup`-tracked helper in standalone unit tests), and bind `ctx.Done()` to QuickJS's interrupt callback (`VM.SetInterruptHandler`) + `wazero`'s `WithCloseOnContextDone(true)` so `kill <gomium-pid>` or closing a tab aborts runaway JS/Wasm loops within milliseconds.

### 2. `modernc.org/quickjs` (`modernc.org/libc`) on `GOOS=godeep`
- **Problem:** `modernc.org/quickjs` is C-to-Go transpiled QuickJS calling `modernc.org/libc`, which currently has OS files for `darwin`, `linux`, `windows`, `freebsd`, etc., not `GOOS=godeep` (which is why `godeep` uses `ncruces/go-sqlite3` via `wasm2go` in `pkg/sqlvfs` on bare metal and `modernc.org/sqlite` only in `!godeep` tools).
- **Two clean pure-Go solutions (no CGo):**
  1. **Preferred — `tools/godeep-overlay` `libc` shim (~250 LOC):** QuickJS uses only `malloc`/`realloc`/`free` (heap), `clock_gettime` (`time.Now`), `gettimeofday`, and math functions—no filesystem or socket syscalls. Adding `libc_godeep_arm64.go` via `godeep`'s existing `tools/godeep-overlay` (or a `replace` in `third_party/`) gives native compiled Go speed on all 10 M1 Pro cores.
  2. **Zero-libc fallback — QuickJS-NG `.wasm` on `wazero v1.12.0` behind `pkg/web/js.Engine`:** Runs immediately on `GOOS=godeep` in `wazero`'s pure-Go interpreter if `libc` ever changes upstream.

### 3. Capability-Based Networking (`cap.Net`) & VFS (`vfs.NS`)
- **Problem:** `chromiumgo/net/fetch` calls `os.ReadFile` directly and dials via `http.DefaultTransport`; `pion/webrtc` dials UDP directly via `net.ListenUDP`.
- **Solution:**
  - `pkg/web/fetch` takes `(net cap.Net, ns *vfs.NS)`—routing HTTP/1.1, HTTP/2, and `uTLS` Chrome impersonation (`imroc/req/v3`) through `net.DialContext`, and resolving local paths (`ram:index.html`, `Documents:report.html`, Banquet `GODEEPDATA:godeep/godeep.db/...`) through `ns` while strictly blocking `http(s):` origins from accessing any `vfs.NS` volume.
  - On `GOOS=godeep`, `net/netstack/stdnet_godeep.go` already hooks Go's `net` socket table into gVisor (`gonet`), so `pion/webrtc/v4` UDP ICE/DTLS/SRTP and `net/ws` work over bare-metal BCM4387 Wi-Fi (`drivers/broadcom/brcmfmac`), USB-C CDC-NCM (`drivers/apple/dwc3`), and Parallels `virtio-net`!

### 4. One Native UI View Architecture (`pkg/hostipc` + Templates + Shared RGBA Surface)
- **Browser Chrome (`kernel/views/gomium.{xaml,swiftui,qml}`):** Written once using `godeep`'s contextually escaped `{xaml,swiftui,qml}/template` packages, diffed by `pkg/uitree.Diff`, and streamed as in-place `set`/`replace` component patches over `pkg/hostipc` (`ui.view` / `ui.input`) to `GoDeep.app` (macOS), `GoDeep.UI` (Windows 11), `godeep-ui` (Linux/Omarchy Qt), and `GoDeepiOS`.
- **High-FPS Retina Web Viewport (`ViewportSurface`):** Promote `chromiumgo`'s double-buffered raw RGBA8 shared-file notice (`FrameNotice{path, width, height, scale, dirty_rect}`) into `godeep/pkg/hostipc/hostipc.proto` so **all four** native shells blit 60–120 Hz web viewports (and bare-metal Gio/camera previews) with zero PNG encoding overhead.
- **Bare-Metal Desktop Integration:** Inside `godeep`'s own tiling/floating desktop (`kernel/wm`), `gomium` paints directly into `kernel/gpu.Surface` / `pkg/ca.Layer` buffers scanned out at 120 Hz by `drivers/apple/dcp` (and `drivers/virtio/gpu` on Parallels), replacing `gomiumgio`'s 4-layer view with the full Blink+QuickJS engine.

---

## 4. Six-Phase Execution Sequence (Zero Downtime)

1. **Phase 1 — Database & Network Unification (`pkg/settings` + `pkg/web/{cookies,ws,fetch}`):** Add Migration 24 (`web_*` tables + AES-256-GCM encrypted secrets) to `godeep.db`, port `cookies.go` (+ `SameSite` enforcement) and `net/ws`, and layer them over `imroc/req/v3` (`uTLS` Chrome fingerprint + `st.Hash()` cache + `cap.Net`).
2. **Phase 2 — Portable Render & Script Core (`pkg/web/{dom,css,layout,paint,raster,js,wasm,content}`):** Move `blink/*`, `skia/*`, `v8/*`, and `content/*` into `godeep/pkg/web/*` with `p.Go` spawner injection, `vfs.NS` isolation, multi-core `gpu.ParallelStrips` + `go-text/typesetting` + `emoji.go`, and the `GOOS=godeep` QuickJS test build.
3. **Phase 3 — Fix the 11 OAuth Bugs & 8 Systemic Layout Multipliers:** Land tab-scoped `sessionStorage`, `form.submit()`/`g.__activate`, `window.open` child tabs + `BroadcastChannel`, `URLSearchParams`/`FormData` `Content-Type`, RSA/ECDSA `crypto.subtle`, persistent `iframe` `postMessage`, lazy `calc()`/`vw`/`vh`, `oklch()`/`hsl()`, `inline-flex` boxes, and SVG `stroke`—verified by `godev webref` and a real local OIDC server.
4. **Phase 4 — Wire Real Hardware & Pure-Go Codecs to WebRTC (`pkg/web/webrtc`):** Delete `media/capture`'s synthetic color-bar fake; bind `getUserMedia`, `<video>`, and `pion/webrtc` to `drivers/apple/{isp,aop,macaudio,avd,ave}` on bare metal and real host OS capture streams over `pkg/hostipc` on hosted builds, backed by `godeep/pkg/{h264,vp9,aac,yuv}`.
5. **Phase 5 — Unify Native App Shells & Delete `gomium/engine` + `goja`:** Add `gomium.{xaml,swiftui,qml}`, `ViewportSurface`, and `devtools.*` panel views to `godeep`'s `mac-app`, `windows-app`, and `linux-app`; swap `apps/gomium` over to `pkg/web` (preserving Banquet SQLite URLs); delete `apps/gomium/engine` and `script.go`.
6. **Phase 6 — Archive `chromiumgo`:** Import any user bookmarks/autofill/secrets from `~/.chromiumgo/chromiumgo.db` via `Store.ImportFile` into `godeep.db`, verify `make test`, `make check-parallels`, `make check-web`, and `make check-native`, and archive the standalone `chromiumgo/` directory.
