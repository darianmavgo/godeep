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

- **Admin service (`:5640`)**: `exec`, `put`, `push`, `logs`, `frame`, `type`, `key`, and `desktop`. On hosted builds off loopback, requires Ed25519 mTLS client keys (`GODEEP_GOOUTSIDE_KEYS`).
- **Share service (`:5644`)**: Serves `StreamHello` (`9`) and `StreamShare` (`8`) only (never shell or arbitrary VFS paths):
  - Every connection uses TLS 1.3 + Ed25519 certificates (`goshare.config` key `identity`).
  - Remote peers are cross-checked against Tailscale (`tailscale.com/client/local` / `tailscale status --json`) for `OnTailnet` and `SameUser`.
  - Untrusted senders trigger an interactive approval prompt (**Accept & Trust**, **Accept Once**, or **Decline**), optionally auto-accepting verified `SameUser` Tailscale peers (`auto_trust_tailscale`).
  - Filenames are sanitized against path traversal and Windows/FAT32 illegal characters, written atomically via `.part` -> rename, deduplicated (`photo (2).jpg`), and SHA-256 verified per file.

## 3. GoShare & Apple-Screen-Sharing-Grade Desktop (`StreamDesktop = 10`)

- `StreamShare` (`8`): Offer -> Approval/Trust Decision -> streaming file bytes + trailing 32-byte SHA-256 -> Receipt.
- `StreamHello` (`9`): Identity, OS, transport, and capability advertisement.
- `StreamDesktop` (`10`): Persistent bidirectional remote desktop protocol (`desktop.go`) with `DesktopConfig` (HiDPI scale, FPS, codec negotiation), ack-paced `DesktopFrame` delivery (`< 2` frames in flight to eliminate bufferbloat), full `DesktopInput` events, and QUIC datagrams enabled (`EnableDatagrams: true`) for low-latency pointer motion.
