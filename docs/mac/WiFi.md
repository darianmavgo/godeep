# Wi-Fi on the Mac (BCM4387)

Goal: a `wlan0` NIC on the M1 Pro's built-in Wi-Fi that joins a WPA2
network, so `netd` (DHCP), `sshd`, SFTP, 9P and `get` work with nothing
plugged in. Sources: Asahi Linux's kernel tree for both halves, the PCIe
root complex (`drivers/pci/controller/pcie-apple.c`) and brcmfmac (with
Asahi's BCM4387 patches), chosen as the most complete implementations.
Ported files keep their original authors and licences (pcie-apple.c is
GPL-2.0, brcmfmac ISC). How Linux and macOS manage the radio, as opposed
to this bring-up checklist, is [`RadioDrivers.md`](RadioDrivers.md).

| Phase | What | Status |
|---|---|---|
| W0 | survey: the device tree, the firmware for this Mac | **done** (below) |
| W1 | Apple PCIe root complex → `drivers/pci` | **native 2026-12-05 12:43**: `wlan0` and `bt0` enumerated and their BARs worked (`0x5c0000000`, `0x5c1000000`). The deleted host fakes are not the evidence |
| W2 | brcmfmac bus layer: chip, firmware download, msgbuf rings | **native 2026-12-05 12:43**: shared version 7, rings up, host ready, firmware booted, CLM (42461 bytes), TxCap, and calibration loaded. The 2026-12-04 image died at clmload ioctl 263; that image predates this port |
| W3 | control: iovars, events, `wifi scan` | **native 2026-12-05 12:43**: the join completed and `netd` got a lease, so ioctl completion and link-up ran on BCM4387. `wifi scan` was not run on this boot. Decoders were host-tested the same day |
| W4 | join + data path → `netdev.NIC` (`wlan0`), DHCP | **native 2026-12-05 12:43**: joined `patrick-eero`. DHCP `192.168.4.44/22` from `192.168.4.1`, lease 4h, gateway `192.168.4.1`, DNS `192.168.1.1`, MTU 1500. `netd` line: rx 2 / tx 2. Later `lsdev`: rx 23 / tx 8 |
| W5 | WPA2-PSK (firmware supplicant) | **native 2026-12-05 12:43**: one join of the saved network `patrick-eero` (MAC `86:de:4e:e5:35:1a`). No link-down retry on this boot |
| W6b | saved networks | **wired** (2026-12-03): `wifi save SSID PASS` or, from Omarchy, `bin/linux-arm64/wifinet` (`tools/wifinet`: the active NetworkManager connection) write the settings database `GODEEPDATA:godeep/godeep.db`, namespace `wifi.networks` (pkg/settings; passphrases in the clear; the old networks.json is imported once); the Mac's autorun runs `wifi auto`, which joins the strongest saved network in range, waits for the firmware's link-up event (`Device.Associated`) and an address, and ends with one line: `==> Wi-Fi: CONNECTED to SSID (saved in GODEEPDATA:godeep/godeep.db, table wifi_networks), address ...` or `==> Wi-Fi: NOT connected to SSID (...): why`. `make native` saves Omarchy's active network (tools/wifinet; `WIFI=0` skips). Every saved network at once: `wifi export` in godeep-hosted on Omarchy writes NetworkManager's Wi-Fi connections into the Mac's godeep.db (volume `MACDATA` = /mnt/godeepdata; docs/os/Settings.md), and `wifi import VOLUME[:PATH.db]` merges a carried database on the Mac. Host-tested format, choice and the NOT-connected line. The Mac's `godeep.db` decodes one saved network through `settings.Open` (SSID and passphrase length only). Joined on the Mac 2026-12-05 12:43: `wlan0` joined `patrick-eero` and DHCP completed. The log does not contain the `==> Wi-Fi: CONNECTED` line; `netd`'s line is the evidence. The 2026-12-04 boot stopped at the CLM download, ioctl 263, on the previous image |
| W6 | reconnect, `lsdev wlan0`, halt | **partial, 2026-12-05 12:43**: `lsdev` showed `wlan0` connected. The session ended with `godeep: halt` at 355s. The log does not show `WLC_DOWN` or a link-down retry |

## W0: what this Mac has

From Asahi's `t600x-die0.dtsi` / `t600x-j314-j316.dtsi` / `t6000-j316s.dts`
(the tree m1n1 passes) and from macOS's ioreg:

- `pcie@590000000`, `apple,t6000-pcie`:
  - reg-names `config` (ECAM), `rc`, `port0..3`;
  - MSIs on AIC lines 1581+0..31 (doorbell 0xfffff000);
  - one DART per port (`iommu-map`: RID 0x100 → `pcie0_dart_0` SID 1, …);
  - power domain `ps_apcie_gp_sys`, pins `pcie_pins`.
- Port 0, `pci@0,0`, bus 1: **Wi-Fi** `wifi@0,0` (`pci14e4,4433`, board type
  `apple,madagascar`, `local-mac-address` and `apple,antenna-sku` filled by
  m1n1) and Bluetooth (`pci14e4,5f71`).
  - PERST# = `pinctrl_ap` pin 4, active low;
  - **power: SMC GPIO 13** (SMC key `gP0d`, written `0x01000001`, as Linux's
    gpio-macsmc).
- Port 1, `pci@1,0`, bus 2: **SD card reader** (GL9755); power SMC GPIO 26
  (`gP1a`).
- macOS ioreg for this machine:
  - `ModuleInfo` = `chip='s=C2' module='M=TPHN m=4.7 V=u'`;
  - antenna SKU `X0`;
  - firmware `version 20.140.13.0.8.7.224`.
- Firmware: macOS ships it in `/usr/share/firmware/wifi/C-4387__s-C2/`,
  world-readable (no ESP mount needed). For this Mac:

  | File | macOS name | Size |
  |---|---|---|
  | firmware | `madagascar-X0.trx` → `maldives.trx` | 1.76 MB |
  | CLM (regulatory) | `madagascar-X0.clmb` | 42 KB |
  | TxCap | `madagascar-X0.txcb` | 875 B |
  | NVRAM | `P-madagascar-X0_M-TPHN_V-u__m-4.7.txt` | 13 KB |

  `make firmware-wifi` (`tools/wififw.sh`) picks exactly these from ioreg and copies
  them to `drivers/broadcom/brcmfmac/fw/` (gitignored), with `variant.txt`
  recording the choice. W2 embeds them.

## W1: the root complex (`drivers/apple/pcie`)

Port of `pcie-apple.c` for the T8103 family (which includes T6000). As in
Linux, m1n1 has initialized the root complex (tunables). The driver:

1. switches on the power domains and the pin mux;
2. brings each enabled port up, unless m1n1 left its link up: app clock,
   PERST# asserted, pwren through the SMC, the PHY's two refclk handshakes,
   100 ms, PERST# released, port ready, then LTSSM start and a link-up poll
   (500 ms);
3. sets up MSIs (doorbell, 32 vectors) and probes the RID→SID table;
4. maps the whole DMA region in every port's DART at bus 0x10000000;
5. runs `drivers/pci`'s scan on the ECAM window, maps each function's RID
   to its port's stream ID, and publishes the functions with the
   translated DMA allocator and an MSI allocator (`pci.MSI`).

Not ported: INTx and the per-port interrupt domain (link state is polled).

**Off by default.** The device is held back until `enable pcie` (or
`godeep.pcie` in bootargs), like `smp` and `agx`, so a bad first contact
with the hardware can't stop a boot. `lsdev pcie0` reports each port
("link already up (m1n1)" / "link up after N ms" / the failing step), the
functions found, and any DART fault. The SD reader binds the existing
`drivers/sdhci` (GL9755 quirks aren't ported, so it may not work).

**Next native boot:** `enable pcie`, then `lsdev pcie0`. Expected: two
ports up, `14e4:4433` and `14e4:5f71` on bus 1, `17a0:9755` on bus 2.

Host tests (`drivers/apple/pcie`, `-race -count=50`): the device-tree
parse against Asahi's node; port bring-up against a register model
(PERST# order, pwren key and value, refclk handshakes, MSI setup, link
training, a link that never trains, a link already up left alone);
RID→SID slots running out; MSI vector alignment and reuse.

## W2–W5: `drivers/broadcom/brcmfmac` (2026-11-29)

Ported from Linux v6.12 brcmfmac (`pcie.c`, `msgbuf.c`, `fwil.c`,
`cfg80211.c`) with Asahi's BCM4387 handling. The ring, ioctl, event, and
WPA2 join payloads are host-tested as plain bytes (`brcmfmac_test.go`).
Nothing below has run on the chip since that port:

- `chip.go`: backplane access through BAR0, chip ID, EROM core enumeration.
- `nvram.go`: `PackNVRAM` for the `nvram.txt` that `make firmware-wifi` copies.
- `boot.go`: firmware + NVRAM upload into TCM (BAR2), ARM core release,
  the SharedInfo handshake at the top of TCM, ring addresses published.
- `msgbuf.go`: DMA rings, H2D doorbells, IOCTL request/response items.
- `wifi.go` / `join.go`: `Ioctl`, iovars, `ReadMAC`, `Scan`, `Connect`
  (open or WPA2-PSK: `sup_wpa`, the 132-byte PMK, the `join` iovar),
  `Disconnect`, and `netdev.NIC`.

The registered `Driver` (on `pciclass,028000`, which the PCI scan names
`wlan0` for `14e4:4433`) runs that path. Capability-by-capability status
is in `drivers/broadcom/brcmfmac/README.md`. Still true: the join has not
run on the Mac's chip. The image has to contain the `make firmware-wifi` blobs
or `lsdev wlan0` stays at "no firmware".

Bluetooth on the same chip has its own driver, `drivers/broadcom/btbcm`
(port of `hci_bcm4377.c`: HCI command/event/ACL rings), also fake-tested (tests deleted 2026-12-02)
and probe-only; no host stack sits above HCI.
