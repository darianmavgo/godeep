# IPv6-only godeep (branch `ipv6only`)

An experiment (2026-12-08): godeep with IPv4 turned off everywhere, to see what breaks.

## What changed

| Where | IPv4 (main) | ipv6only |
|---|---|---|
| `net/netstack` (bare metal) | ipv4 + ARP, DHCPv4 (`dhcp.go`), 169.254 fallback | ipv6 only: NDP, SLAAC, MLD, RDNSS name servers (`ndp.go`); `dhcp.go` deleted |
| link-local | 169.254.x.y from a MAC hash, only when DHCP fails | `fe80::` EUI-64 from the MAC, always, at once |
| `kernel/net.go` netd | DHCP 8 s, then link-local, DHCP retried every 30 s, renewals | waits up to 8 s for a router advertisement; link-local works meanwhile |
| DNS (`LookupHost`) | A records | AAAA records |
| ping | ICMPv4 | ICMPv6 echo |
| USB-C gadget (`dwc3.GadgetAddr`, `gooutside.USBAddr`) | `169.254.15.15` | `fe80::15:15` (`ssh root@fe80::15:15%IFACE`) |
| Wi-Fi (`brcmfmac`) | multicast filtered | `allmulti` on (NDP and RAs are multicast) |
| `net/hostnet` (hosted) | `127.0.0.1`, any network | `::1`; `tcp6`/`udp6` only, IPv4 literals and `tcp4`/`udp4` return `hostnet.ErrIPv4`, AAAA lookups |
| `godeep.conf` `net =` | IPv4 prefix | IPv6 prefix (an IPv4 one is rejected) |
| `tailscale ping` | `tailscale ip -4` | `tailscale ip -6` |

## What broke

Seen on the hosted build on Omarchy (`patrick-eero` Wi-Fi: link-local and ULA IPv6, **no global IPv6**), 2026-12-08:

- **The internet.** `curl https://www.google.com`: AAAA found, `network is unreachable` (the eero hands out no global prefix). Expected on any network without IPv6 upstream.
- **GitHub.** `curl https://github.com`: `no suitable address found`. github.com has no AAAA record, so it is unreachable from an IPv6-only host even with working IPv6 (needs NAT64/DNS64 on the network).
- **Anything that names `127.0.0.1`**: `nc 127.0.0.1 …` and every test that used it (fixed in the tests: `[::1]`). Users' habits and scripts will hit this.
- **`godeep.conf` files with `net = 192.168…`** are rejected.
- **Zones in URLs.** `curl http://[fe80::…%wlan0]/` is refused by Go's URL parser; it must be written `%25wlan0`. Link-local is awkward to type.
- **Parallels host services** (not changed, so broken on bare metal): clipd `10.211.55.2:5641` (`kernel/clip.go`, `apps/sh/clip.go`), debugd `10.211.55.2:5642` (`board/virt/board.go`, override with `godeep.debug=`), `mount9p 10.0.2.2:5640`. They need the Parallels host's IPv6 address on its shared network.
- **Host-side dev tools** are still IPv4 and were left alone: `tools/clipd` (`0.0.0.0:5641`), `tools/logrecv`, `tools/ninepd`, `cmd/gofar --gui` (`127.0.0.1:8088`). `make ssh` was moved to `[::1]` and works.
- **`target` / `gooutside` from a Linux or macOS host to the Mac over USB-C**: `[fe80::15:15]:5640` has no zone, and a host OS can't send to a link-local address without one. Inside godeep (one NIC) it's fine.

## What worked

- `make test` (after the tests moved from `127.0.0.1` to `[::1]`), both bare-metal kernels build (`virt`, `applem1`).
- Hosted godeep: sshd on `[::1]:2222`, gooutside on `[::1]:5640`, `make ssh`.
- LAN over IPv6 from hosted godeep: `nc` to this machine's ULA address and `curl` to the eero's `fe80::` address reached them (connection refused: reached, nothing listening).

## Not tested

- **Bare metal: not tested against real hardware or Parallels.** The gVisor IPv6 stack, SLAAC, RDNSS and ICMPv6 ping in `net/netstack` have only been built. Needs `make parallels` (Parallels' shared network must send router advertisements) and a native Mac boot (Wi-Fi `allmulti`, USB-C `fe80::15:15`).
