# BCM4387 Wi-Fi (`brcmfmac`)

The M1 Pro's built-in Wi-Fi is a Broadcom BCM4387 (`14e4:4433`, board
`apple,madagascar`) behind the Apple PCIe root complex. This driver is a
FullMAC port of Linux `brcmfmac`: the chip runs the 802.11 stack, and
godeep sends it firmware, ioctls, and Ethernet frames.

`make wififw` copies this Mac's firmware, NVRAM, CLM, and TxCap blobs from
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
4096 rounds) and hands it to the firmware supplicant. An empty passphrase
joins an open network. `wifi leave` clears the saved join, so a later
link-down does not reconnect. A link-down while a join is saved is retried
up to three times. Halt sends `WLC_DOWN` and frees the DMA rings.

## Capabilities

| Capability | Implementation | Status |
|---|---|---|
| PCI identity `14e4:4433`, class `028000` | `Driver` binds `pciclass,028000` and rejects any other vendor | Fake-tested (tests deleted 2026-12-02). The function is named `wlan0` |
| Chip ID and AXI core enumeration | BAR0 backplane window, ChipCommon, EROM (`chip.go`) | Fake-tested (tests deleted 2026-12-02) against a register model |
| NVRAM packing | `PackNVRAM`: strip comments, NUL-separate, length token (`nvram.go`) | Fake-tested (tests deleted 2026-12-02), including a local `fw/nvram.txt` when `make wififw` has been run |
| Firmware image | `ParseTRX` plus a raw image, written into BAR2 (`brcmfmac.go`) | Fake-tested (tests deleted 2026-12-02) |
| Boot | Hold the ARM core, upload firmware and NVRAM, release reset, wait for the SharedInfo pointer at the top of TCM (`boot.go`) | Fake-tested (tests deleted 2026-12-02) against a model that publishes SharedInfo when reset is released. Not run on the chip |
| MsgBuf rings | H2D/D2H control, RX post, RX complete, TX flow, TX complete (`msgbuf.go`) | Fake-tested (tests deleted 2026-12-02) |
| Ioctl / iovar | `Ioctl`, `GetVar`, `SetVar` on the control rings (`wifi.go`) | Fake-tested (tests deleted 2026-12-02) |
| MAC address | `cur_etheraddr` after boot | Fake-tested (tests deleted 2026-12-02) against the model |
| Scan | `WLC_SCAN`, 42-byte BSS records (`wifi.go`) | Fake-tested (tests deleted 2026-12-02) against that record layout. A real firmware scan-result buffer has not been confirmed |
| Join, open or WPA2-PSK | `WLC_UP`, infra, `wsec`, `wpa_auth`, PMK, `WLC_SET_SSID` | Fake-tested (tests deleted 2026-12-02): the model records the SSID and the PMK. Not tried against an access point |
| PMK | `DerivePMK`, PBKDF2-HMAC-SHA1 | Fake-tested (tests deleted 2026-12-02) against the IEEE 802.11i vector (`password` / `IEEE`) |
| CLM and TxCap | Chunked `clmload` / `txcapload` iovars, 1024-byte pieces, begin/end flags, IEEE CRC (`clm.go`) | Fake-tested (tests deleted 2026-12-02) against the ioctl model. The iovar names and chunk header follow Linux `brcmfmac` and have not been confirmed on this firmware |
| Ethernet data path | `netdev.NIC` `Send` / `Recv`, 1500-byte MTU, RX buffers reposted | Fake-tested (tests deleted 2026-12-02) as a loopback through the model |
| Publish to the network stack | After a successful boot the service is the `Device`, which implements `netdev.NIC`. Without firmware the service is not a NIC, so `netd` does not bind to it | Fake-tested (tests deleted 2026-12-02) (the pre-boot service is not a NIC). DHCP on a real AP is not |
| `wifi` command | `apps/sh/wificmd.go` | Fake-tested (tests deleted 2026-12-02) with a stand-in radio |
| Link events and reconnect | D2H `MsgEvent` (`0x0c`): type at byte 8, status at byte 12. Link status 1 is up. Deauth and disassoc drop the link. Link-down retries the saved join up to 3 times (`events.go`) | Fake-tested (tests deleted 2026-12-02) against this record. The BCM4387 msgbuf event layout has not been confirmed on the chip |
| Halt | `WLC_DOWN`, then the rings and RX/TX buffers are freed | Code path is in `serve`. Not observed on hardware |
| Firmware in the image | `//go:embed fw` via `LoadFirmware`. Missing files are empty, not a build error | Builds with and without `fw/*.bin` |

## Not done

- No native boot. The last Mac boots predate this driver, and `enable pcie` itself has not been confirmed on this machine (`docs/mac/WiFi.md`).
- Nothing here has associated to an AP, completed a 4-way handshake outside the model, or received a DHCP lease over the air.
- Scan results, the CLM/TxCap iovars, and the event record are the layouts this driver speaks. A first `lsdev wlan0` on the Mac is what will show which of those the firmware actually uses.
- Bluetooth on the same chip is a different driver (`drivers/broadcom/btbcm`) and is still probe-only.
