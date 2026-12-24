# Multi-Agent Architecture: Concurrent Hardware-Driver & Web-Driver Testing

A key realization unlocks fast, parallel agent progress across the merged codebase:

> **Established web technologies (OAuth 2.0 / OIDC, RFC 6265 `SameSite` cookies, Fetch/CORS, WebCrypto JWK, RFC 6455 WebSockets, WebRTC ICE/DTLS/SRTP, CSS Flexbox/Grid, SVG rasterization) are stateful protocol and rendering drivers—no different from hardware drivers (`drivers/apple/dcp`, `drivers/apple/isp`, `drivers/broadcom/brcmfmac`, `drivers/usb/xhci`).**

Both fail for the exact same reason when tested against mocks or hand-written assumptions (`no-fakes`), and both become fast and deterministic for autonomous agents when paired with **real environments + automated reference-trace diffing + conflict-free resource locks**.

---

## 1. Two Shared Laws Across Hardware & Web Drivers

1. **Strict `no-fakes` Enforcement Everywhere (`go run ./tools/nofakes`):**
   - **Hardware drivers:** Zero fake MMIO registers, fake RTKit mailboxes, RAM-disk stand-ins, or fake framebuffers. Tested on **Parallels (`board/virt`)**, **Omarchy Linux (`tests/omarchy`)**, and **native bare-metal M1 Pro (`board/applem1` / `godev hwloop`)**.
   - **Web-technology drivers:** Zero synthetic camera/mic generators (`media/capture` color bars deleted), zero mock OAuth endpoints encoding an agent's flawed assumptions, and zero silent BOM no-ops pretending a feature works. Tested against **pure-logic WPT specs**, **real local reference servers (real OIDC/OAuth2 provider process, real `pion/webrtc` peer, real Headless Chrome oracle)**, and **live internet targets (`make check-web`, `authprobe`, `meetprobe`)**.
   - Extend `tools/nofakes` to scan `pkg/web/*` and `apps/gomium/*` so no agent can introduce `fakeOAuth`, `mockFetch`, `stubMediaStream`, or `httpmock`.

2. **Differential Reference Oracles Instead of Eyeball Debugging (`linuxref` ↔ `webref`):**
   - Hardware agents don't guess why Apple SMC or DCP firmware stalled—they run **`tools/linuxref rtkitdiff`**, comparing `godeep`'s trace against real Asahi Linux on the same M1 Pro.
   - Web agents shouldn't guess why OAuth redirected to an error page or why a CSS grid overflowed—they run **`tools/webref` (`godev webref diff`)**, comparing `pkg/web`'s trace against **real local Headless Chromium/Chrome** on the exact same page or login flow.

---

## 2. `godev webref`: Automated Differential Oracle for Web Drivers

Build `tools/webref` (invoked via `go run ./cmd/godeep godev webref ...`), extending the Chrome runner already started in `chromiumgo/benchmarks/runner.go` into a three-layer differential debugger via Chrome DevTools Protocol (CDP):

| Subcommand | What It Compares (Real Chrome vs. PureGo `pkg/web`) | Bugs Caught in Seconds (Zero Human Eyeballing) |
|---|---|---|
| **`godev webref netdiff <url\|flow.json>`** | Drives the identical navigation / form-fill / click script in Headless Chrome and PureGo; diffs every HTTP hop: method, URL, status, `Location`, `Content-Type`, `Origin`, `Referer`, `Sec-Fetch-*`, `Set-Cookie`, outbound `Cookie`, and post-hop `sessionStorage`/`localStorage` keys. | Immediately pinpoints OAuth failures: *"Hop 3 (`POST /oauth/token`): Chrome sent `Content-Type: application/x-www-form-urlencoded` + `code_verifier` from `sessionStorage`; PureGo sent empty `Content-Type` and `code_verifier=null`."* |
| **`godev webref boxdiff <url> [--width 1280]`** | Walks matching DOM paths (`html > body > ...`) in Chrome (`getBoundingClientRect` + `getComputedStyle`) vs. PureGo (`Page.Rect` + `Page.ComputedStyle`) and reports only the **root diverging ancestor boxes** (`\|Δx\|, \|Δy\|, \|Δw\|, \|Δh\| > 2px`) with the exact CSS property delta. | Collapses 500 visual symptoms into 1 root cause: *"Node `div.card`: Chrome `w=360px, bg=rgb(24,24,27)` vs PureGo `w=1248px, bg=rgba(0,0,0,0)` (unparsed `oklch`, eager `calc(100% - 32px)`)."* |
| **`godev webref pixdiff <url>`** | Captures `chrome.png` and `purego.png` at identical viewport & scale, writes heatmap `diff.png` + structural mismatch % per CSS stacking box. | Catches invisible `<svg stroke="currentColor">` icons, font fallback tofu, `border-radius` clipping leaks, and wrong `z-index` stacking order. |

---

## 3. Real-Environment Web-Driver Test Suites (Zero Fakes)

Under `godeep/tests/`, add three tagged real-environment web suites alongside `tests/parallels`, `tests/omarchy`, and `tests/native`:

### A. `tests/weboauth` (`make check-oauth` — Real OAuth 2.0 / OIDC Reference Server)
Per `no-fakes`, *"a real database or service process (local, container or staging) running the real software"* is a real environment. Launch an unaltered, RFC-certified OIDC/OAuth2 server binary on `127.0.0.1:0` (e.g., **[Dex](https://github.com/dexidp/dex)**—itself pure Go!—or Keycloak/Hydra in a container) plus a real 50-line client web app serving standard `oidc-client-ts` / PKCE JS bundles, and run 6 automated end-to-end flows:
1. **`TestOAuthAuthCodePKCE`**: Full redirect login storing `state` + `S256` `code_verifier` in `sessionStorage`, `POST /token` with `URLSearchParams`, and authenticated `Bearer` API fetch.
2. **`TestOAuthPopupOpener`**: `window.open` popup login → `window.opener.postMessage({code, state}, origin)` → `window.close()` + `BroadcastChannel` multi-tab sync.
3. **`TestOIDCFormPostAndJWTVerify`**: `response_mode=form_post` (`<body onload="document.forms[0].submit()">`) + client-side `id_token` `RS256` & `ES256` signature verification against `/.well-known/jwks.json` via `crypto.subtle`.
4. **`TestOIDCSilentIframeRenew`**: Hidden `<iframe src=".../authorize?prompt=none">` renewing tokens after initial page settle via bidirectional `postMessage`.
5. **`TestOAuthCrossSiteCookiesAndXHR`**: Cross-origin `XMLHttpRequest` with `withCredentials = true`, verifying `SameSite=Lax` blocks cross-site subrequests while `SameSite=None; Secure` succeeds over local TLS.
6. **`TestLiveAuthProbes` (`-tags web`)**: Live non-destructive smoke probes (`authprobe`, GitHub/Google OAuth discovery & login DOM readiness) using `imroc/req` `uTLS` Chrome fingerprint.

*(Note for Windows 11 agents: bind all local test servers explicitly to `127.0.0.1:0` rather than `:0` / `0.0.0.0` so Windows Defender Firewall never prompts and all 7 previously skipped socket packages run natively on Windows!)*

### B. `tests/wpt` (`make check-wpt` — Vendored Web Platform Tests)
Unify `chromiumgo/blink/wpt` (`testharness.js`) and `godeep`'s `bin/wpt` checkout (`css/CSS2`, `css/css-flexbox`, `css/css-grid`, `dom/`, `fetch/`, `WebCryptoAPI/`, `acid/acid2`) under a single `godev wpt` runner with `expectations.json` so **both regressions and unexpected new passes** are surfaced immediately.

### C. Cross-Stack "Hardware × Web" Guest `selftest` Suites
Because `apps/gomium` and `pkg/web` compile directly into the bare-metal kernel (`GOOS=godeep`), hardware drivers and web drivers test **each other** inside Parallels (`make check-parallels`) and on the physical M1 Pro (`godev hwloop`):
- **`TestWebStackParallels`** (`where: "any"`): Boots bare-metal `godeep`, brings up `virtio-net` + gVisor `netstack` + `virtio-gpu`, renders WPT Flex/Grid + local WebSocket/WebRTC loopback pages onto the real desktop compositor (`pkg/ca` → `gpu.Display`), and verifies pixels via `pdlook`.
- **`TestWebCameraISP`** (`where: "mac"`): Calls JS `navigator.mediaDevices.getUserMedia({video: true})` inside a web page on bare-metal M1 Pro, routing real `drivers/apple/isp` 1080p frames into `<video>` and checking non-zero luma/variance on the painted `<video>` box.
- **`TestWebAudioLoopback`** (`where: "mac"`): Plays a 48 kHz WebAudio / `<audio>` tone through `drivers/apple/macaudio` (6× TAS2764 speakers) and detects the FFT peak via `getUserMedia({audio: true})` backed by `drivers/apple/aop` (3-mic array).
- **`TestWebWiFiTLS`** (`where: "mac"`): Fetches a live HTTPS page and executes JS + SQLite HTTP cache (`st.Hash()` on `drivers/apple/ans` NVMe `GODEEPDATA`) over real `drivers/broadcom/brcmfmac` Wi-Fi + `imroc/req` `uTLS`.

---

## 4. Multi-Agent Concurrency Topology (How Many Agents Work Simultaneously Without Collisions)

The single biggest bottleneck in multi-agent hardware + browser engineering is **resource contention**: two agents rebooting the M1 Pro at once, fighting over one Parallels VM, clobbering `~/.chromiumgo/devtools.sock`, or running `git add -A` over another agent's edits.

Solve this by dividing execution into **four isolated lanes** with explicit lease locks in `cmd/godev`:

```mermaid
flowchart TD
    subgraph Worktrees["Per-Agent Isolated Git Worktrees (../PureGo-wt-agent-task)"]
        A1["Agent 1 (Web Auth / OAuth)"]
        A2["Agent 2 (CSS / Layout / SVG)"]
        A3["Agent 3 (Virtio / Kernel / WM)"]
        A4["Agent 4 (Apple M1 Silicon Driver)"]
    end

    subgraph Lane1["Lane 1: Lock-Free Parallel Host Sandboxes (Unlimited Agents)"]
        W1["make test (nofakes + -race -count=50)"]
        W2["godev webref (netdiff / boxdiff / pixdiff vs Chrome)"]
        W3["make check-oauth (Dex on 127.0.0.1:0 + temp godeep.db)"]
        W4["make check-wpt (vendored WPT + expectations.json)"]
    end

    subgraph Lane2["Lane 2: Parallels Bare-Metal VM Pool (Lease Lock or Linked Clones)"]
        P1["godev lease parallels (GoDeep-slot-1..N)"]
        P2["make check-parallels + pdlook + guest TestWebStack"]
    end

    subgraph Lane3["Lane 3: Physical M1 Pro Hardware Queue (Serialized Lease)"]
        H1["godev lease mac (GODEEPDATA:hwlease.json / GoOutside :5640)"]
        H2["godev hwloop boot <driver> <TestA,TestB> (slot-a <-> slot-b)"]
        H3["make check-native + linuxref rtkitdiff"]
    end

    DB[("docs/progress.db\n(3-way SQLite git merge\ntools/sqlite-merge.sh)")]

    A1 --> Lane1
    A2 --> Lane1
    A3 --> Lane1
    A3 --> Lane2
    A4 --> Lane1
    A4 --> Lane3
    A1 -. "Cross-stack verify" .-> Lane2

    Lane1 --> DB
    Lane2 --> DB
    Lane3 --> DB
```

### Rules That Keep Parallel Agents Out of Each Other's Way

1. **One `git worktree` + Ephemeral Runtime Dir Per Agent:**
   - Each agent works in its own worktree (`git worktree add ../wt-claude-oauth -b agent/claude/oauth`).
   - Every test and headless probe passes an explicit ephemeral runtime/DB directory (`GODEEP_DATA_DIR=$(mktemp -d)`, `GODEEP_CONTROL_SOCKET=$DIR/control.sock`, `127.0.0.1:0` ephemeral ports)—never touching the user's live `$TMPDIR/godeep/daemon.lock` or `~/Library/Application Support/godeep/godeep.db` unless explicitly testing the live desktop UI.

2. **Hardware & VM Lease Locks Built Into `cmd/godev`:**
   - **Parallels VM (`$TMPDIR/godeep/leases/parallels-<vm>.lock`):** `make check-parallels` acquires an `flock` lease with `--agent <name>` and a 10-minute watchdog timeout (or targets a dedicated linked clone `PD_VM=GoDeep-wt2` created via `prlctl clone GoDeep --name GoDeep-wt2 --linked`).
   - **Physical M1 Pro (`$TMPDIR/godeep/leases/applem1.lock` + `GODEEPDATA:godeep/hwlease.json`):** `godev hwloop boot` and `make push` acquire an exclusive M1 lease before writing `slot-a`/`slot-b` or issuing a reboot. If Agent 4 has a 120-second `TestISP` boot in flight, Agent 5 sees `applem1 leased by claude (TestISP, 74s remaining)` and waits cleanly instead of corrupting the boot slot.

3. **Unified SQLite Progress Tracking Across Hardware AND Web Drivers (`docs/progress.db`):**
   - `godeep` already solved multi-agent progress merge conflicts via `.gitattributes` (`*.db diff=sqlite merge=sqlite` → `tools/sqlite-merge.sh` using `sqldiff --primarykey`).
   - Track web drivers in the **exact same `capabilities` table** as hardware drivers (and optionally add a `host_ref` milestone column alongside `started`, `parallels`, `native`):
     ```sh
     # Hardware driver agent:
     go run ./cmd/godeep godev progress set drivers/apple/isp "1080p30 WebRTC capture" \
       --agent claude --native "2026-12-19 15:20" --notes "30fps into <video> via getUserMedia"

     # Web driver agent (in parallel worktree, zero git merge conflict!):
     go run ./cmd/godeep godev progress set pkg/web/oauth "PKCE sessionStorage + form_post" \
       --agent gemini --started now --parallels now \
       --notes "passes check-oauth (Dex) and webref netdiff vs Chrome; native pending"
     ```

4. **Strict Staging & Pre-Commit Gate:**
   - **Ban `git add -A` / `git add .`** (delete `chromiumgo/tools/devloop ship`). Agents stage only the exact files they modified (`git add pkg/web/js/...`) and commit via `godev progress commit`.
   - `tools/githooks/pre-commit` automatically runs `tools/nofakes`, verifies `docs/Progress.md` matches `docs/progress.db`, and ensures `GOOS=godeep GOARCH=arm64` cross-compilation (`make kernel`) still builds cleanly whenever `pkg/web/*` or `apps/gomium/*` changes.
