# GoOutside — Master Peer-to-Peer Protocol & GoShare

`pkg/gooutside` is GoDeep's unified peer-to-peer protocol for connecting GoDeep devices (Windows 11 dev station, iOS, macOS, Linux, Parallels VM, and bare-metal Apple Silicon Macs).

## 1. One Protocol, Pluggable Transports (`transport.go`)

Instead of maintaining separate protocols per link, GoOutside separates stream multiplexing (`Session`, `Stream`) from the underlying link (`Transport`) via `Router.DialAuto`:

| Transport | Score / Context | Status |
|---|---|---|
| `usb-quic` | `100` for USB-C CDC-NCM gadget (`169.254.15.15`) | Implemented |
| `tailscale-quic` | `95` for Tailscale peers (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`, `*.ts.net`) | Implemented |
| `lan-quic` | `90` for LAN-discovered peers (`DiscoveryPort = 5645`) and direct IPs | Implemented |
| `https` | `60` — TLS 1.3 over TCP multiplexed fallback when UDP/QUIC is blocked | Implemented |
| `ssh` / `bluetooth` / `raw-wifi` | Future `Transport` implementations plugging into `Router` | Extension points |

## 2. Authentication & Security Boundaries

- **Admin service (`:5640`)**: `exec`, `put`, `push`, `logs`, `frame`, `type`, `key`, and `desktop`. On hosted builds off loopback, requires Ed25519 mTLS client keys (`GODEEP_GOOUTSIDE_KEYS`). The server shows the same Ed25519 key at every start: the device's identity, `goshare.config` key `identity`. It never waits for that: it begins with a temporary key, and keeps it (with a line in the log) if the database can't be opened or the identity is damaged. Clients can pin the key (`ClientConfig.ServerKey`), but don't remember it by themselves yet.
- **Share service (`:5644`)**: Serves `StreamHello` (`9`) and `StreamShare` (`8`) only (never shell or arbitrary VFS paths):
  - Every connection uses TLS 1.3 + Ed25519 certificates (`goshare.config` key `identity`).
  - Remote peers are cross-checked against Tailscale (`tailscale.com/client/local` / `tailscale status --json`) for `OnTailnet` and `SameUser`.
  - Untrusted senders trigger an interactive approval prompt (**Accept & Trust**, **Accept Once**, or **Decline**), optionally auto-accepting verified `SameUser` Tailscale peers (`auto_trust_tailscale`).
  - Filenames are sanitized against path traversal and Windows/FAT32 illegal characters, written atomically via `.part` -> rename, deduplicated (`photo (2).jpg`), and SHA-256 verified per file.

## 3. GoShare & Apple-Screen-Sharing-Grade Desktop (`StreamDesktop = 10`)

- `StreamShare` (`8`): Offer -> Approval/Trust Decision -> streaming file bytes + trailing 32-byte SHA-256 -> Receipt.
- `StreamHello` (`9`): Identity, OS, transport, and capability advertisement.
- `StreamDesktop` (`10`): Persistent bidirectional remote desktop protocol (`desktop.go`) with `DesktopConfig` (HiDPI scale, FPS, codec negotiation), ack-paced `DesktopFrame` delivery (`< 2` frames in flight to eliminate bufferbloat), full `DesktopInput` events, and QUIC datagrams enabled (`EnableDatagrams: true`) for low-latency pointer motion.

## 4. Windows 11 Dev Station <-> GoDeep Native over Tailscale

On bare-metal `GOOS=godeep GOARCH=arm64` (`board/applem1`, `board/virt`), GoDeep embeds `tailscale.com/tsnet` (`net/tailscale`) directly over `net/netstack`:

1. `net/netstack.Stack.Configure` registers `InstallStdNet()` (`net/netstack/stdnet_godeep.go`), wiring Go stdlib's `net.SocketFunc`, `net.SetDefaultNS`, `net.InterfaceTableFunc`, and `net.InterfaceAddrTableFunc`, plus enabling UDP broadcast on `ListenPacket`.
2. Tailscale node state is persisted in `GODEEPDATA:/tailscale/*.state` and node settings (`hostname`, `auth_key`, `control_url`, `auto`) in `GODEEPDATA:/godeep/godeep.db` (`tailscale_config`, `settings.TailscaleConfig`).
3. Both GoOutside admin (`udp :5640`) and GoShare (`udp :5644` + TLS fallback) bind listeners on the active Tailscale `tsnet` stack alongside their LAN listeners (`kernel/gooutside.go`, `pkg/gooutside/share.go`).
4. On Windows 11, `godeep-hosted` (`GoDeep.UI.exe`) automatically uses the host Tailscale daemon and displays Tailscale status, a per-peer **Ping** button (`goshare ping --json`), and one-click file transfers on the **GoShare** page.

### Quick setup (Mac <-> Windows 11)
1. On GoDeep Native (once Wi-Fi/DHCP is up), save credentials to `godeep.db`:
   ```sh
   tailscale save --hostname godeep-mac --authkey tskey-auth-... --auto
   tailscale up
   ```
   Tailscale is not part of the boot (it blocks until the control server answers): it is a startup service (`startup_services` in godeep.db, shell `startup`), which init's startd runs after Wi-Fi once the boot is done.
2. From Windows 11 (host Tailscale running):
   - In `GoDeep.UI.exe` -> **GoShare**, click **Ping** or **Send Files…** on `godeep-mac`.
   - From shell/CLI: `goshare ping godeep-mac`, `goshare send godeep-mac photo.jpg`, or `godeep-hosted gooutside godeep-mac exec dmesg`.

> **Native test status (2026-12-09):** On the Mac at `192.168.4.28` (up 32m30s), `gooutside` (`udp :5640`) and `goshare` (`udp :5644`) answered a Windows 11 dev station over Wi-Fi. `goshare ping` returned `pong via lan-quic` in 25.5 ms, and `hello-from-win11.txt` landed on `GODEEPDATA:/goshare`. `tailscale up --hostname godeep-mac` created `GODEEPDATA:/tailscale/*.state`, resolved DNS, and reached `https://controlplane.tailscale.com/key?v=152`. Login stopped because `runtime.walltime()` was still 1970-01-01, so the control-plane certificate failed, and a `gooutside exec` error path dereferenced a nil TTY. Both are fixed and staged in `GODEEPDATA:/godeep/latest/Image.gz`; finishing `tailscale up` needs a reboot into that slot. USB-C (`usb-quic`) has still not carried a packet.
