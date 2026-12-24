# PureGo Workspace: `godeep` + `chromiumgo` Unification Docs

This container directory holds two pure-Go (`CGO_ENABLED=0`) projects built for an **Apple Silicon MacBook Pro (M1 Pro `J316sAP`)** and stateless cross-platform native views:

- **[`./godeep`](./godeep)** (~260k+ Go LOC + Swift/WPF/Qt/iOS thin hosts): A single-address-space bare-metal Go kernel (`GOOS=godeep GOARCH=arm64` custom Go 1.27.4 fork), GoBoot Apple Silicon bootloader, 47 hardware driver packages (Apple DCP 120 Hz display, AGX GPU compute, ANS2 NVMe, ISP 1080p camera, 3-mic AOP, 6-speaker TAS2764 audio, AVD/AVE H.264/H.265/VP9 engines, BCM4387 Wi-Fi/BT, DWC3 USB-C), pure-Go codecs (`pkg/{h264,h265,vp9,aac,mp4,yuv}`), desktop compositor, Gomium browser (`apps/gomium`), single-file `godeep.db` persistence, and strict [`one-app`](./godeep/.agents/skills/one-app/SKILL.md) + [`no-fakes`](./godeep/.agents/skills/no-fakes/SKILL.md) enforcement.
- **[`./chromiumgo`](./chromiumgo)** (~49.2k LOC): A pure-Go browser engine structured like Chromium (`blink/{dom,css,layout,paint}`, `skia`, `v8/js` via `modernc.org/quickjs` + `coregex`, `v8/wasm` via `wazero`, `media/webrtc` via `pion/webrtc/v4`, `net/{fetch,cache,ws}`, `store`, and separate `mac-app`/`windows-app`/`ui/x11` shells) targeting modern web apps and Google Meet (`GM1–GM10`).

---

## Documentation Index

1. **[Duplicate Effort Audit (`docs/01-duplicate-effort-audit.md`)](docs/01-duplicate-effort-audit.md)**
   - Side-by-side audit of all **12 duplicated subsystems** across `godeep` and `chromiumgo` (4 HTML/CSS layout engines, 2 JS engines, 2 SQLite stores/HTTP caches/secrets vaults, 5 IPC packages, duplicate macOS & Windows 11 native app shells, duplicate markup builders, and synthetic fake media in `chromiumgo` vs. real M1 silicon & pure-Go codecs in `godeep`).
2. **[Why OAuth Fails & Why Visual Debugging Is Endless (`docs/02-oauth-and-visual-debugging-diagnosis.md`)](docs/02-oauth-and-visual-debugging-diagnosis.md)**
   - Exact `file:line` diagnosis of the **11 bugs breaking OAuth 2.0 / OIDC / PKCE** (tab `sessionStorage` wiped across redirects, `form.submit()` & `g.__activate` no-ops, `window.open() => null`, missing `URLSearchParams` `Content-Type`, `XHR.withCredentials` dropped, symmetric-only `crypto.subtle`, 150 ms transient iframes, unenforced `SameSite`, and Go `net/http` TLS/UA mismatch already solved by `godeep`'s `imroc/req` `uTLS` client) plus the **8 CSS/layout bug multipliers** causing endless visual regressions.
3. **[Unified Merge Blueprint (`docs/03-merge-architecture.md`)](docs/03-merge-architecture.md)**
   - How to fold `chromiumgo`'s engine into `godeep` as `pkg/web/*` + `apps/gomium`, **deleting ~23,500+ LOC of duplicate code** while adhering to `one-app` (one `godeep.db`, one `pkg/hostipc`, one set of thin native hosts), solving `GOOS=godeep` bare-metal constraints (`p.Go`, `modernc.org/quickjs` shim, `cap.Net` + `vfs.NS`), and connecting `pion/webrtc` directly to real M1 Pro ISP camera, AOP microphones, TAS2764 speakers, and AVD/AVE/pure-Go codecs.
4. **[Multi-Agent Hardware & Web-Driver Testing Workflow (`docs/04-multi-agent-testing-workflow.md`)](docs/04-multi-agent-testing-workflow.md)**
   - Treats web technologies (OAuth/OIDC, Cookies/SameSite, WebCrypto, WebRTC, Flex/Grid, SVG) as stateful protocol drivers alongside hardware drivers under `tools/nofakes`. Introduces **`godev webref`** (automated Headless Chrome network/box-tree/pixel differential oracle—the web analogue of `tools/linuxref rtkitdiff`), real local OIDC conformance testing (`tests/weboauth`), cross-stack M1 hardware×web selftests, and a 4-lane worktree + hardware-lease architecture so multiple agents work concurrently without collisions.

---

## High-Level Summary: What Gets Killed vs. Combined

| Layer | Killed (Duplicate / Broken / Fake) | Combined Unified Stack in `godeep` |
|---|---|---|
| **Web Layout & CSS** | `godeep/apps/gomium/engine` (6.7k dead LOC) + `gomium/blocks.go` 4-layer flattener | `chromiumgo/blink/{dom,css,layout,paint}` → `godeep/pkg/web/*` (+ lazy `calc()`, `oklch()`, `inline-flex`, SVG `stroke`) |
| **JS & Wasm** | `godeep/apps/gomium/script.go` (`goja`) | `chromiumgo/v8/js` (`modernc.org/quickjs` ES2023 + `coregex`) + `godeep`'s `wazero v1.12.0` |
| **HTTP, TLS & Auth** | `chromiumgo/net/fetch` stdlib `crypto/tls` + contradictory Safari/Chrome UA | `godeep/apps/gomium/req.go` (`imroc/req/v3` `uTLS` Chrome impersonation + HTTP/3 + `cap.Net`) + `chromiumgo`'s RFC 6265 `cookies.go` (+ `SameSite`) & `net/ws` |
| **Persistence & Secrets** | `chromiumgo/store`, `profiles`, `net/cache`, `chromiumgo.db`, `chromiumgo-secrets` | **One `godeep.db` (`pkg/settings`)**: `st.Hash()` HTTP cache + `chromiumgo`'s AES-256-GCM secret encryption + `web_*` tables |
| **Native UIs & IPC** | `chromiumgo/ipc/{uilink,host,hostipc}`, `ui/markup`, `chromiumgo/mac-app`, `chromiumgo/windows-app` (~9.3k LOC) | **One `godeep/pkg/hostipc`** + `{xaml,swiftui,qml}/template` + `pkg/uitree` incremental diffs + shared RGBA `ViewportSurface` across `godeep`'s 4 native shells & bare-metal `pkg/ca` |
| **Camera, Audio & Codecs** | `chromiumgo/media/capture` (synthetic SMPTE color-bars & 440 Hz sine fake) | `chromiumgo/media/webrtc` (`pion/webrtc/v4`) wired to **real M1 Pro `isp` camera, `aop` mics, `macaudio` speakers, `avd`/`ave` silicon, and `godeep/pkg/{h264,vp9,aac,yuv}`** |
| **Debugging & Multi-Agent** | Eyeball screenshot debugging, Markdown-only trackers, `devloop ship` (`git add -A`) | `tools/nofakes` + `tools/linuxref` (hardware) + **`tools/webref`** (Chrome HAR/box/pixel diff) + real OIDC suite + `godev` lease locks + 3-way SQLite merge on `docs/progress.db` |
