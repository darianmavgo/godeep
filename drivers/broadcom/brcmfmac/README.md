# BCM4387 Wi-Fi (`brcmfmac`)

The M1 Pro's built-in Wi-Fi is a Broadcom BCM4387 (`14e4:4433`, board
`apple,madagascar`) behind the Apple PCIe root complex. This driver is a
FullMAC port of Linux `brcmfmac`: the chip runs the 802.11 stack, and
godeep sends it firmware, ioctls, and Ethernet frames.

`make firmware-wifi` (alias `make wififw`) copies this Mac's firmware, NVRAM, CLM, and TxCap blobs from
macOS into `fw/` (gitignored). The next image embeds them. A build without
that step still compiles; `lsdev` then says there is no firmware.

The radio comes up only after `enable pcie` (or `godeep.pcie`). The PCI
scan names this function `wlan0`. Once firmware has booted, `wlan0`'s
service is a `netdev.NIC`, so `netd` can run DHCP on it. Until
`wifi join`, sends fail with "not associated" and DHCP keeps retrying.
Frames start flowing after the join.

```
wifi
wifi scan
wifi join SSID [PASSPHRASE]
wifi leave
```

A passphrase is WPA2-PSK. The driver derives the PMK (PBKDF2-HMAC-SHA1,
4096 rounds), turns on the firmware supplicant (`sup_wpa`), and sends the
PMK as Linux's 132-byte `brcmf_wsec_pmk_le` (flags 0). The join itself is
the `join` iovar; `WLC_SET_SSID` is only the fallback. An empty passphrase
joins an open network. `wifi leave` clears the saved join, so a later
link-down does not reconnect. A link-down while a join is saved is retried
up to three times. Halt sends `WLC_DOWN` and frees the DMA rings.

## Capabilities

| Capability | Implementation | Status |
|---|---|---|
| PCI identity `14e4:4433`, class `028000` | `Driver` binds `pciclass,028000` and rejects any other vendor | The function is named `wlan0`. Not booted with this protocol |
| Chip ID and AXI core enumeration | BAR0 backplane window, ChipCommon, EROM (`chip.go`) | Firmware upload has succeeded on earlier boots. Not rechecked since the msgbuf port |
| NVRAM packing | `PackNVRAM`: strip comments, NUL-separate, length token (`nvram.go`) | Host-tested layout. Not booted since the port |
| Firmware image | `ParseTRX` plus a raw image, written into BAR2 (`brcmfmac.go`) | Upload succeeded on an earlier boot. Not rechecked since the port |
| Boot | Hold the ARM core, upload firmware and NVRAM, release reset, publish rings from shared RAM (`boot.go`) | Linux v6.12 ringmem, index, scratch, and mailbox doorbell. Host-tested layouts. Not booted |
| MsgBuf rings | H2D control, H2D RX post, D2H control, D2H TX complete, D2H RX complete, then one TX flow ring per destination (`msgbuf.go`) | Host-tested item layouts. Not booted |
| Ioctl / iovar | `Ioctl`, `GetVar`, `SetVar`. Completion type `0x0C`; response bytes in the posted buffer | Host-tested. The 2026-12-04 boot timed out on clmload (ioctl 263) before this layout |
| MAC address | `cur_etheraddr` after boot | Not reached on the chip: the same boot died at CLM |
| Scan | `escan` iovar, results as events (`scan.go`) | Layouts checked against Linux's `fwil_types.h`. Not run on the Mac yet (2026-12-17) |
| Join, open or WPA2-PSK | Station prep, then `wpa_auth` / `auth` / `wsec` / `sup_wpa`, a 132-byte PMK, the `join` iovar, `WLC_SET_SSID` as fallback (`join.go`) | Host-tested payloads. Not tried against an access point |
| PMK | `DerivePMK`, PBKDF2-HMAC-SHA1 | Host-tested against the IEEE 802.11i vector (`password` / `IEEE`) |
| CLM and TxCap | Chunked `clmload` / `txcapload` / `calload`, 1400-byte pieces, begin/end flags (`clm.go`) | Header matches Linux. Not confirmed on this firmware since the ioctl port |
| Ethernet data path | `netdev.NIC` `Send` / `Recv`. `Send` returns not-associated until the join events. Flow ring per destination MAC | Item layouts host-tested. No frames on the air |
| Publish to the network stack | After a successful boot the service is the `Device`, which implements `netdev.NIC`. Without firmware the service is not a NIC, so `netd` does not bind to it | DHCP on a real AP is not done |
| `wifi` command | `apps/sh/wificmd.go`. `wifi auto` reads `wifi.networks` from `godeep.db` | The saved row decodes on the host. The over-the-air join is not booted |
| Link events and reconnect | `WL_EVENT` (`0x0E`): the posted event buffer, Broadcom OUI, big-endian type and status. WPA2 is up on SET_SSID success and PSK_SUP status 6. Link-down retries the saved join up to 3 times (`events.go`) | Decoder host-tested. Not confirmed on BCM4387 |
| Halt | `WLC_DOWN`, then the rings and RX/TX buffers are freed | Code path is in `serve`. Not observed on hardware |
| Firmware in the image | `//go:embed fw` via `LoadFirmware`. Missing files are empty, not a build error | Builds with and without `fw/*.bin` |

## Not done

- Not booted since the 2026-12-05 msgbuf and join port. The 2026-12-04 native log stopped at clmload ioctl 263.
- Nothing here has associated to an AP, completed a 4-way handshake, or received a DHCP lease over the air.
- A first `lsdev wlan0` on the Mac is what will show whether the firmware accepts the rings, the event mask, and the `join` iovar.
- Bluetooth on the same chip is a different driver (`drivers/broadcom/btbcm`). Its BAR2 probe is still the uncoded fix.
