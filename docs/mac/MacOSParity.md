# GoDeep vs. macOS — Daily-Driver Feature Parity

**Target machine:** Apple MacBook Pro 16" (M1 Pro, `J316sAP` / `t6000`)  
**Last updated:** 2026-12-21  
**Status legend:**  
- **✅ Native Parity** — Confirmed working on bare-metal Apple Silicon (`board/applem1`)  
- **🟡 Partial** — Working natively, with noted gaps vs. macOS  
- **⬜ Not Yet Built** — Planned or in progress  
- **🔒 Won't Build** — Deliberately excluded for safety or architecture  

---

## 1. Boot, Silicon & Hardware Parity

| Capability | macOS | GoDeep (M1 Pro) | Status | Notes |
|---|---|---|---|---|
| Bootloader & A/B recovery | iBoot + RecoveryOS | Pure **GoBoot Stage 1 + Stage 2** with `slot-a` / `slot-b` A/B ring + `try_once` auto-fallback | ✅ Native Parity | Zero m1n1, zero Omarchy; clean SMC `MBSE` reboot clears PMU `boot_error_count` |
| CPU & SMP | 10 cores (8P + 2E) | 10/10 cores, **EL2 VHE Host Mode** default (`HCR_EL2.E2H=1, TGE=1`), 16 KB L3 pages | ✅ Native Parity | P-core copy **39.6 GB/s** (40.5 peak), read **56.2 GB/s**, 10-core **135.5 GB/s**; max GC STW **98 µs** |
| Internal Display (ProMotion) | 3456×2234 @ 120 Hz + notch | `dcp0` IOMFB 3456×2234 @ 120 Hz, notch-aware menu bar, hardware backlight control | 🟡 Partial | Occasional cold-boot `dcp0` RTKit `no HELLO` retry bug; multi-plane DCP composition WIP |
| External Display (HDMI) | Hotplug + extend/mirror | `hdmi0` (`godeep,dcpext-hdmi`), `displays extend/mirror/side/rotate/mode` | ✅ Native Parity | Hotplug + HDMI audio supported |
| GPU (Apple AGX G13S) | Metal 3D + Compute | Compute shaders (`agx test`, `agx demo`); Stage 5 3D TA/3D render pipeline (`agx test3d`) | 🟡 Partial | Compute native-verified; Stage 5 3D built & host-verified, live `agx test3d` & desktop/WebGL compositing pending |
| Wi-Fi (BCM4387) | Auto-join saved SSIDs | `wlan0` PCIe + CLM/TxCap/cal + early-boot `wifi auto` + static IP / DHCP | ✅ Native Parity | Connects in ~8s from boot; static IP `192.168.4.200/22` persists in `godeep.db` |
| Bluetooth (BCM4387) | HID mice, keyboards, audio | `bt0` + `bt` Gio pairing UI + persistent bonds (`godeep.db`) | 🟡 Partial | MX Master 3S HID mouse & battery % native-verified; Bluetooth A2DP audio not yet built |
| Audio (6-speaker + mic + jack) | CoreAudio + volume OSD | `macaudio` (6× SN012776), `aop` mic, headphone jack, F10/F11/F12 volume/mute + fullscreen OSD | ✅ Native Parity | Built-in speakers, mic, headphones, and USB headsets native-verified |
| Camera & Hardware Media | FaceTime HD + VideoToolbox | `isp0` camera, `ave0` H.264 encode (`camera`, `screenrecord`, `demo record`), `avd0` H.264/HEVC decode, `prores0`, `jpeg`, `scaler` | ✅ Native Parity | 1080p60 YouTube HW decode + 1664×1080 HW H.264 screen recording native-verified |
| Storage (NVMe SSD) | APFS full disk | `nvme0` read/write fenced strictly to `GODEEPDATA` FAT32 partition + SQLite `godeep.db` | ✅ Native Parity | Safety fence prevents touching macOS APFS/Recovery partitions |
| Keyboard & Trackpad | SPI HID + gestures + backlight | `hid-transport@0` keyboard + multitouch trackpad (tap-to-click, right-click, two-finger scroll) + `kbdlight` | ✅ Native Parity | Pinch-to-zoom & 3-finger Mission Control swipe not yet mapped |
| Power, Battery & Sleep | Charge limit, idle screen off, lid sleep | `smc` battery %, 80%/100% charge limit, `battery screen`, `caffeinate`, lid sleep | 🟡 Partial | Deep S2Idle / suspend-to-RAM not implemented (uses light screen-off + low-power CPU mode) |
| USB-C / Thunderbolt / SDXC | USB4, PD, SD card | `usb-pd`, `xhci` (HID, mass storage, CDC-ECM/NCM), `mmc0` SDXC | 🟡 Partial | USB-C networking (`gooutside`), HID, and storage work; Thunderbolt PCIe tunneling not built |
| Touch ID / Secure Enclave (SEP) | Biometric auth + Keychain | — | 🔒 Won't Build | Deliberately excluded to avoid risking macOS FileVault/Keychain anti-replay counters |

---

## 2. Desktop & Window Manager Parity

| Capability | macOS | GoDeep | Status | Notes |
|---|---|---|---|---|
| Window management | Floating windows, traffic-light buttons, snap | macOS floating mode (default) **plus** Omarchy tiling mode (`mode`) | ✅ Native Parity | Drag, resize, minimize/close, fullscreen, workspaces |
| Top menu bar & notch | App menus, tray status, clock around notch | GDL menu bar with notch splitting, live CPU/mem/Wi-Fi/BT/battery/volume/media/clock pills | ✅ Native Parity | Compact macOS-proportioned chrome font (`ChromeFontSize`) |
| Appearance & Display settings | Dark/Light, accent, wallpaper, font scaling | Settings → Appearance: Dark/Light, style sheets, accent colors, wallpapers, corners/borders/shadows/gaps, **Text size & Title bar font** | ✅ Native Parity | Persisted in `godeep.db`, live preview & instant restyle |
| Context menus & shortcuts | Right-click menus, Cmd+C/V/Q/W/Space | Right-click desktop/window menus, `keybind` profiles, Spotlight-style Search (`Cmd+Space`) | ✅ Native Parity | |
| Screenshots & Screen Recording | `Shift+Cmd+3/4/5` | `screenshot` (screen/region/window, saved in `godeep.db`), **`screenrecord`** & **`demo record`** (HW H.264 MP4) | ✅ Native Parity | Saved directly to `/Volumes/GODEEPDATA/Movies/` |
| Files & Finder | Finder + Trash | `files` Gio app (volumes, folders, search, trash) | 🟡 Partial | QuickLook preview & drag-and-drop between apps WIP |
| Notifications & Do Not Disturb | Notification Center + Focus | Toast notifications, DND tray pill, `focus` site blocker | ✅ Native Parity | |
| Dictation | Press F5 / Mic dictation | F5 Speech-to-Text dictation | ✅ Native Parity | |
| Clipboard | System pasteboard | `pbcopy`/`pbpaste`, `Cmd+C`/`Cmd+V`, `clipd` bridge | ✅ Native Parity | |

---

## 3. Web Browsing Parity (`Gomium` vs. Safari / Chromium)

| Capability | Safari / Chromium | Gomium (`apps/gomium` + `pkg/web`) | Status | Notes |
|---|---|---|---|---|
| HTML / CSS rendering | Blink / WebKit | Pure-Go HTML5 + CSS3 (Grid, Flexbox, floats, media L4, dark mode, Blink `html.css` UA parity, logical properties) | 🟡 Partial | Measured vs. local Chromium (`1280×720`): **HN `9.24%`**, **GitHub `16.36%`**, **Wikipedia `18.37%`** pixdiff |
| JavaScript & DOM / CSSOM | V8 / JSC | Pure-Go `pkg/web/v8` + **758 Chromium-matched `element.style` properties**, `WebSocket`, `IndexedDB`, `ServiceWorker`, `Canvas 2D` + `OffscreenCanvas`, `WebCodecs`, `AudioWorklet`, `BroadcastChannel`, `SharedArrayBuffer`, `Screen Wake Lock`, `IdleDetector`, `Pointer Lock`, `Keyboard Lock`, `Window Management` (`getScreenDetails`), **210/437** Chromium 162 mode settings ratcheted by `TestParityRatchet` | 🟡 Partial | Host 50× `-race` verified; remaining Web API gaps include `getDisplayMedia`, Document Picture-in-Picture, WebRTC Insertable Streams, WebGPU, WebUSB, and WebHID |
| Progressive loading & UX | Streaming paint, tabs, zoom, find, DevTools | Streaming images (<300 ms first paint), interactive scrollbar, form typing feedback, 60 fps cached resize, `+` tabs, `Cmd+D` bookmarks, `Cmd+Y` history, `Cmd+F` find, `F12` DevTools, downloads to `GODEEPDATA:/Downloads/`, `chrome://settings/content/*` site permissions | ✅ Native Parity | All state persisted in `godeep.db`; newly added site permission pages host-verified, pending native Mac deploy |
| YouTube & Video | Native HTML5 `<video>` + MSE | Real YouTube browse/search hydration + PO-token-free InnerTube + **1080p60 HW decode** + cinema fullscreen + volume OSD + WebM/fMP4 + video Picture-in-Picture | 🟡 Partial | Widevine/FairPlay DRM (Netflix/Spotify web) not supported |
| WebRTC (Video Calls) | Native `RTCPeerConnection` | `pkg/web/webrtc` + live `MediaBridge` (`isp0` camera, `aop` mic, `macaudio`) + `Screen Wake Lock`, `automatic-fullscreen`, `auto-picture-in-picture`, `speaker-selection`, `window-placement` | 🟡 Partial | Core media bridge and Meet permissions wired (host-verified); `getDisplayMedia`, Document PiP, Insertable Streams, and full Meet web UI compatibility still in progress |
| OAuth / Google & GitHub Sign-In | Seamless `accounts.google.com` & `github.com/login` | **Not working live yet** (fake loopback `tests/weboauth` deleted per `no-fakes` rule) | ⬜ Not Yet Working | `accounts.google.com` Wiz JS bundle fails to initialize (`jsa=undefined`), so clicking Next does nothing; `github.com/login` untested live |
| Browser Extensions | Chrome Web Store / Safari | — | ⬜ Not Yet Built | |

---

## 4. Software Development Parity

| Capability | macOS | GoDeep | Status | Notes |
|---|---|---|---|---|
| Native Go toolchain | `go build` / `go test` | Built-in `go` (`apps/gocmd`) targeting `GODEEPDATA` & `ram:` | ✅ Native Parity | `TestGoBuild` ~3.29s on SSD, 291 ms on `ram:` |
| Git & GitHub | `git` CLI | Pure-Go `git` (`clone`, `status`, `diff`, `log`, `commit`, `push` over HTTPS) | ✅ Native Parity | Native HTTPS `git clone`/`log` verified |
| Code Editor / IDE | VS Code / Zed / Xcode | `apps/edit` Gio IDE (tabs, undo/redo, find, `gofmt` on save, `Cmd+P` fuzzy open, `Cmd+B` tree, `Cmd+Shift+F` grep, `.git/HEAD` branch, `Cmd+Shift+B` Go diagnostics) | 🟡 Partial | No LSP / gopls autocomplete or integrated debugger UI yet |
| Terminal & Shell | Terminal.app / Ghostty + zsh | `apps/sh` (`mvdan.cc/sh/v3` POSIX/Bash) + `kernel/vt` reflow + mirrored SSH sessions | ✅ Native Parity | |
| Remote Access & Dev Loop | `ssh`, `scp`, Tailscale | `sshd` + SFTP v3, `gooutside` (USB-C & LAN push/exec/shot), `godev hwloop remote`, `tailscale` (`tsnet`) | ✅ Native Parity | `tailscale` stack verified; needs one-time `tailscale up` approval on tailnet |
| AI Coding Agents | Antigravity, Claude, Grok | Built-in `agy` / `agy-ui` sidecar, `claude`, `grok` commands | ✅ Native Parity | |

---

## 5. Highest-Leverage Remaining Gaps to Full Daily-Driver Parity

1. **Gomium Web Compatibility (using local Chromium oracle)**:
   - Drive GitHub (`16.36%`) and Wikipedia (`18.37%`) below `10%` pixdiff.
   - Differential `accounts.google.com` / Google OAuth sign-in pass against local Chromium.
   - Google Meet call completion: `getDisplayMedia` screen sharing, Document Picture-in-Picture, WebRTC Insertable Streams (`MediaStreamTrackProcessor`/`Generator`), and Meet Service Worker transport debugging.
2. **AGX 3D Hardware Acceleration**:
   - Live M1 Pro `agx test3d` bring-up → GPU-accelerated desktop compositing & WebGL.
3. **`dcp0` Cold-Boot Reliability**:
   - Eliminate the intermittent `dcp0: no HELLO from the firmware` race on cold boot so the panel never comes up dark.
4. **Bluetooth Audio (A2DP) & Trackpad Multitouch Gestures**:
   - AirPods / BT headphones playback + 3-finger workspace swipe / pinch zoom.
5. **Editor LSP / Go Completion**:
   - In-process Go typechecker (`go/types`) hover & go-to-definition inside `apps/edit`.
