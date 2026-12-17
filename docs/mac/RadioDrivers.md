# How Linux and macOS run this Mac's Wi-Fi and Bluetooth

The M1 Pro has one Broadcom BCM4387 module and two PCI functions. Wi-Fi is `14e4:4433` (FullMAC: the chip runs 802.11). Bluetooth is `14e4:5f71` (the chip runs the controller; the host speaks HCI). They share the radio, the module power GPIO, and the Apple PCIe port. They do not share a driver.

This is how the working systems manage them. The register-level mismatches in godeep's port are in [`GROK.md`](../../GROK.md) ("Mac bring-up notes"). Bring-up status is [`WiFi.md`](WiFi.md).

Sources for the Linux half: Linux v6.12 `brcmfmac` (`pcie.c`, `core.c`, `msgbuf.c`) and `hci_bcm4377.c`, and this machine's snapshot `testdata/linuxref/20261202-215842-boot/` (`wifi-dmesg.txt`, `iw.txt`, `bluetooth.txt`, `lsmod.txt`, `lspci.txt`). Sources for the macOS half are named below. Open XNU does not contain these drivers, and this repo has no macOS trace of the rings, so the XNU section stops where the public record stops.

Asahi's own site is the platform record, read from the Markdown in [AsahiLinux/docs](https://github.com/AsahiLinux/docs): [SMC](https://asahilinux.org/docs/hw/soc/smc/), [APCIe](https://asahilinux.org/docs/hw/soc/apcie/), [NVRAM](https://asahilinux.org/docs/fw/nvram/), [Open OS interop](https://asahilinux.org/docs/platform/open-os-interop/), [introduction](https://asahilinux.org/docs/platform/introduction/) (firmware table), [kernel config](https://asahilinux.org/docs/sw/kernel-config/) (linux-asahi-6.12.4-1), and [M1 feature support](https://asahilinux.org/docs/platform/feature-support/m1/). That tree has no `brcmfmac` or `hci_bcm4377` listing. The interop page sends firmware naming to Hector Martin's message [`20220104072658.69756-10`](https://lore.kernel.org/all/20220104072658.69756-10-marcan@marcan.st/).

## The module, before either driver

Both functions sit behind `apple,t6000-pcie` (`drivers/pci/controller/pcie-apple.c` on Linux; IOKit's Apple PCIe driver on macOS). On this Mac, m1n1 or iBoot has already brought the link up. The OS driver then:

1. Powers the module. Port 0's power is SMC GPIO 13, key `gP0d`, written `0x01000001` (Linux `gpio-macsmc`). Asahi's SMC page says this key controls the Wi-Fi/BT chips, and that without enabling it the PCI devices do not show up. The SD reader on port 1 is a different GPIO.
2. Maps each function's DMA through that port's DART. Linux maps the DMA window at IOVA `0x10000000`. The Wi-Fi firmware's msgbuf addresses are those IOVAs, not physical RAM.
3. Assigns BARs and enables memory and bus master. On this Mac both functions are 64-bit non-prefetchable: Wi-Fi BAR2 16MB at CPU `0x5c0000000`, Bluetooth BAR2 4MB at `0x5c1000000`, Wi-Fi BAR0 64KB at `0x5c1400000`, Bluetooth BAR0 32KB at `0x5c1410000`. Root-port memory window `0xc0000000`–`0xc14fffff`.
4. Reads the device tree (or, on macOS, the ADT) for the board. This Mac is `apple,madagascar`, antenna SKU from m1n1, local MAC filled in by the bootloader.

Firmware for both functions is ordinary files the OS loads. iBoot does not boot the radio. Asahi's firmware table lists WLAN ~1.4MB and BT ~470KB, stored on the OS filesystem, loaded and started by the OS. macOS ships the Wi-Fi files under `/usr/share/firmware/wifi/C-4387__s-C2/`. The same blobs are what `make firmware-wifi` copies, and what Asahi extracts for Linux (`brcmfmac4387c2-pcie*`, `brcmbt4387c2-apple,madagascar-u.*`).

The 2026-12-02 Linux boot on this Mac loaded Wi-Fi firmware `BCM4387/7 wl0: May 27 2023 01:34:59 version 20.96.31.0.8.7.148 FWID 01-126f2c4c`, plus a TxCap blob and a platform calibration blob. `iw` then showed `wlan0` associated to `patrick-eero` on channel 149, 80 MHz. BlueZ showed `hci0` up, BR/EDR and LE.

## What Asahi's site documents

The docs site describes the machine around the two functions. The driver programs (msgbuf, Converged IPC) stay in the Linux tree. For this Mac's class, the 14- and 16-inch 2021 MacBook Pro (T600x), their feature table says Wi-Fi went upstream in 6.1 and Bluetooth in 6.2. PCIe is 5.16, the T600x DART is 6.1, and the SMC driver is 6.18.

Power, in their words. The SMC page lists `gP0d` as the GPIO that controls the Wi-Fi/BT chips: the PCI devices do not appear until it is enabled, and they suggest that is the rfkill path. The APCIe page, written against `compatible = apcie,t8103`, still leaves the same step as an open question: the device has to be enabled through the SMC before it enumerates, possibly Airplane Mode via a separate ADT `amfm` node, and they hoped the host bridge would then interrupt so the link can be retrained. The register map on that page (ECAM `0x690000000`, Ctrl `0x680000000`, per-port link at `0x681000000` and up) is the T8103 binding. This Mac is T6000, so those CPU addresses are not this machine's. What does transfer is the enable rule, and the note that the host-bridge tunables touch the root port (clear L1 PM substates, Data Link Feature Exchange, and Max Read Request Size; set Gen3/Gen4 transmitter presets and the DesignWare `GEN3_RELATED` / `GEN3_EQ_CONTROL` registers). The kernel-config page's shipped answer, as of linux-asahi-6.12.4-1, is `CONFIG_GPIO_MACSMC`, `CONFIG_PCIE_APPLE`, `CONFIG_BT_HCIBCM4377=m`, and `CONFIG_BRCMFMAC=m` with `CONFIG_BRCMFMAC_PROTO_MSGBUF` and `CONFIG_BRCMFMAC_PCIE`, plus `CONFIG_CFG80211`, `CONFIG_BT`, `CONFIG_BT_BREDR`, `CONFIG_BT_RFCOMM`, `CONFIG_BT_BNEP`, and `CONFIG_BT_LE`. On a native log where `bt0` is already present and BAR0 OTP reads succeed, this enable has already happened. A BAR2 fault after that is past the step Asahi documents.

Firmware packaging, from the current interop page. The installer pulls non-redistributable blobs out of the IPSW and writes `vendorfw/firmware.cpio` on that OS's EFI system partition. The archive is a `/lib/firmware` tree under `vendorfw/`, plus `vendorfw/.vendorfw.manifest` (`FILE` lines with SHA256, `LINK` lines). The packaged set includes Broadcom FullMAC Wi-Fi firmware and Broadcom Bluetooth firmware. The bootloader is supposed to load that cpio as an early initrd; otherwise the OS finds the ESP from the `asahi,efi-system-partition` `/chosen` property and reads `/vendorfw/firmware.cpio`. Linux is asked to search `/lib/firmware/vendor` and to have the firmware in place before udev, because PCI probe can start from the initramfs. An older draft of the same page used a tarball and a root-filesystem update; the current page marks that deprecated. The introduction's firmware table matches: WLAN and BT are Broadcom, not encrypted, stored on the OS filesystem, loaded and started by the OS (~1.4 MB WLAN, ~470 KB BT).

Firmware names, from the message that interop page cites (the v2 Apple T2/M1 `brcmfmac` series; the linked message is the firmware-selection commit). Selection uses seven fields:

| Field | Example in the message | Source |
|---|---|---|
| Chip name | 4378 | Device ID |
| Chip revision | B1 | OTP |
| Platform | shikoku | Device tree on ARM64, ACPI on x86 |
| Module type | RASP | OTP |
| Module vendor | m | OTP |
| Module version | 6.11 | OTP |
| Antenna SKU | X3 | Device tree on ARM64, ACPI on x86 |

macOS stores the NVRAM text as `/usr/share/firmware/wifi/C-4378__s-B1/P-shikoku-X3_M-RASP_V-m__m-6.11.txt`. Linux renames it. NVRAM keeps every field: `brcmfmac<chip><rev>-pcie.apple,<platform>-<mod_type>-<mod_vendor>-<mod_version>-<antenna_sku>.txt`. The firmware binary and the CLM blob keep chip, revision, platform, and antenna SKU only: `brcmfmac<chip><rev>-pcie.apple,<platform>-<antenna_sku>.bin`. The shikoku example in that series then tries shorter names: drop the module version, then the vendor, then the module type, and for the firmware and CLM blob also `brcmfmac4378b1-pcie.apple,shikoku-X3` and `brcmfmac4378b1-pcie.apple,shikoku`. The series cover names BCM4387C2 as one of the chips this scheme covers, next to BCM4378B1 and BCM4377B3. The chip revision in the filename comes from OTP. This Mac's board is `apple,madagascar`, stepping `c2`, module vendor `u`; the 2026-12-02 log settled on `brcm/brcmfmac4387c2-pcie`.

NVRAM, from their NVRAM page, is where macOS keeps the radio's saved state. `bluetoothInternalControllerInfo` and `bluetoothActiveControllerInfo` are `binary`. `preferred-networks` is `binary` (the stored Wi-Fi list), `preferred-count` is an `int` when that list has more than one entry, and `current-network` is `binary` (the last network connected). The page names the keys and the types. It does not decode the blobs.

## Linux Wi-Fi

The chip is FullMAC. The kernel never builds 802.11 frames for the data path. It hands the firmware Ethernet frames, and it asks the firmware to scan, join, and run the WPA supplicant. `mac80211` is not in this path. `cfg80211` is.

```
NetworkManager / wpa_supplicant
        nl80211
cfg80211  (brcmfmac's cfg80211.c: scan, connect, keys)
        firmware ioctls (WLC_*, iovars) over msgbuf
brcmfmac PCIe bus  (firmware download, rings, doorbell)
        DART IOVA
BCM4387 firmware
```

On this machine the modules are `brcmfmac`, `brcmfmac_wcc` (the WCC vendor ops for this chip), `brcmutil`, and `cfg80211`. The kernel journal in the snapshot is kernel-only, so it does not name NetworkManager. Omarchy's userspace for this phy is NetworkManager with wpa_supplicant, speaking nl80211. The captured `iw` output is the result: one managed interface, `wlan0`.

### Probe, in order

`brcmf_pcie_probe` (`pcie.c`), for `14e4:4433`:

1. `brcmf_chip_attach` walks the chip's backplane (BAR0 window) and records cores. If the PCIe2 core revision is 64 or above, mailbox registers are the 64-bit set (`H2D_MAILBOX_0` at `0xA20`). Below 64 they are `0x140` / `0x144`.
2. Builds a `brcmf_bus` with `proto_type = MSGBUF` and calls `brcmf_alloc`, which creates the `wiphy` and the `brcmf_pub`.
3. Reads OTP (chip id, module, vendor, version). Combined with the device-tree board type and antenna SKU, that picks the firmware filename. The log line is `using brcm/brcmfmac4387c2-pcie for chip BCM4387/7`.
4. `brcmf_fw_get_firmwares` asks for four files, asynchronously: `.bin` (required), `.txt` NVRAM, `.clm_blob`, `.txcap_blob` (the last three optional). The callback is `brcmf_pcie_setup`.

`brcmf_pcie_setup`, once the files are in memory:

1. `brcmf_pcie_download_fw_nvram`: halt the chip's ARM, copy firmware and NVRAM into TCM through BAR2, release reset, wait until the firmware publishes its shared-RAM pointer at the top of RAM.
2. `brcmf_pcie_init_ringbuffers`: read shared info (version from `flags & 0xff`, ring-info pointer at shared+48). Write each common ring's 16-byte ringmem. Place write/read indices in host DMA memory if the firmware asked for DMA indices, otherwise in TCM. Five common rings, then flow rings described but not filled yet.
3. `brcmf_pcie_init_scratchbuffers`: 8-byte scratch and 1024-byte ring-update DMA buffers, addresses written back into shared RAM.
4. Request the MSI IRQ.
5. `brcmf_attach` (`core.c`).

`brcmf_attach` then `brcmf_bus_started`:

1. `brcmf_proto_attach` → msgbuf. This posts 8 ioctl-response buffers and 8 event buffers (8192 bytes each) on the H2D control ring, and posts RX buffers. No ioctl is sent before those buffers exist.
2. `brcmf_fweh_attach` registers the firmware-event handler.
3. `brcmf_bus_preinit` → `brcmf_pcie_preinit` → host-ready. If shared flags has `HOSTRDY_DB1` (`0x10000000`), write mailbox 1 = 1. That is the signal that the rings are real. Doorbells after that are mailbox 0 = 1, after the ring's write index is published. Linux does not use the ring-index doorbell at PCIe2 `0x0ec`.
4. `brcmf_c_preinit_dcmds`: the first real ioctls. This is where the log prints the firmware version, loads CLM (`clmload`, ioctl 263, chunked) and TxCap, and applies the platform calibration blob. A failure here is a dongle that is up but not usable.
5. `brcmf_cfg80211_attach` and `brcmf_net_attach` register `wlan0`. Carrier stays off until the firmware reports a link.

### After the interface exists

Scan, join, and keys are cfg80211 ops. They become firmware ioctls and iovars (`escan` for the scan, as godeep's `scan.go` does, `WLC_SET_SSID`, `wsec`, `wpa_auth`, PMK). The WPA handshake for a normal PSK network runs inside the firmware; wpa_supplicant still owns the policy and the passphrase. EAPOL frames that do cross the host are ordinary Ethernet frames of type `ETH_P_PAE`, counted by `pend_8021x_cnt`.

Data frames are Ethernet. Transmit queues a msgbuf TX post on a flow ring (one ring per destination/TID, created on demand, item size 48). Receive completions arrive on the D2H RX-complete ring; the payload is in a posted RX buffer, plus `rx_dataoffset` bytes of metadata. `brcmf_netif_rx` hands the skb to the network stack. ARP and neighbour-discovery offload are iovars (`arpoe`, `ndoe`) pushed when an address is added.

Events (link up, deauth, disassoc) are `WL_EVENT` items. The payload is in the posted event buffer, not inline in the ring slot. cfg80211 turns a link event into carrier on/off. Nothing in the driver runs DHCP; the interface is a normal netdev once carrier is on.

Power: the PCIe bus ops implement suspend and resume. Host-ready is sent again on resume. On this chip a suspend/resume bug in the firmware can leave the interface wedged until `brcmfmac` is reloaded (AsahiLinux/linux#439). That is separate from the bring-up bugs.

## Linux Bluetooth

Bluetooth is a second PCI function and a second driver, `hci_bcm4377` (Asahi, GPL-2.0 OR MIT). It does not speak msgbuf. Sven Peter's cover letter (the series that became this driver) calls the shared-memory protocol Converged IPC. macOS debug strings call it Apple Converged IPC. After the firmware is booted, the payload on those rings is ordinary HCI.

```
bluetoothd / bluetoothctl   (BlueZ)
        HCI sockets
kernel bluetooth.ko   (hci0: L2CAP, SCO, SMP, mgmt)
hci_bcm4377           (Converged IPC rings, firmware boot)
        DART IOVA, window [0, 0xfffffe00)
BCM4387 Bluetooth firmware
```

Loaded modules on this Mac: `hci_bcm4377`, `bluetooth`, `bnep`, `rfcomm`. `bluetooth.txt` in the snapshot is a BlueZ controller: `hci0`, manufacturer 15 (Broadcom), BR/EDR and LE, name `darianmac`.

### Probe, in order

`bcm4377_probe`:

1. Set the DMA mask to `0xfffffe00`. The firmware's window is 32-bit and is aligned down by `0x200`, so the driver simply uses `[0, 0xfffffe00)`.
2. Allocate the Converged IPC context and the ring memory, but do not create the transfer rings yet.
3. Read the board type from the device tree (`apple,madagascar`) or DMI. BCM4387 also needs a BD address property; a placeholder address is rejected later.
4. No ASPM disable on BCM4387. That quirk is BCM4377 only.
5. `pci_reset_function_locked`. A failure is a warning, not a dead probe. Then `msleep(100)`. The comment says about 50 ms is the minimum before any BAR access, and 100 ms is the safety margin. The reset saves and restores the whole PCI config space.
6. Enable the device and bus master. `bcm4377_init_cfg` writes the BAR windows (BAR2 window `0x19000000` at config `0x84`, BAR0 windows, subsystem control `0x88` clear bit 19 / set bit 16).
7. Map BAR0 and BAR2. Parse OTP at BAR0 `0x413c` (stepping, module vendor). BCM4387's `bar2_offset` is 0, so bootstage is BAR2+`0x200454`. BCM4388 is the chip that adds `0x200000`.
8. Allocate one MSI. Legacy INTx is not used; the driver does not know the mask registers and INTx storms.
9. `bcm4377_boot`: read bootstage and RTI status, both must be 0. DMA-map the `.bin` firmware, write its IOVA and size to BAR2, ring BAR0 doorbell `0x140`, wait until bootstage is 2 (5 s).
10. `bcm4377_setup_rti`: write BAR0 RTI control `0x144`, wait until RTI status is 1, then publish the Converged IPC context address.
11. `hci_register_dev`. The HCI device exists. Rings used for traffic are not created yet.

### When BlueZ opens the controller

`bcm4377_hci_open` creates the completion rings and the transfer rings (HCI command/event, ACL, SCO, each direction). `bcm4377_hci_setup` runs during HCI init:

- send the platform calibration blob (BCM4387 has one; BCM4377 does not),
- load `*.ptb` and send it with the chip's PTB command,
- `HCI_Read_BD_ADDR`. A known-bogus address sets `HCI_QUIRK_USE_BDADDR_PROPERTY`, and the device-tree address is programmed with a vendor command.

Quirks set for BCM4387: broken MWS transport config, broken LE Coded PHY, fix up the LE extended-advertising PHY report. Broken extended scan is BCM4377 only.

From here the kernel's `bluetooth.ko` owns the controller. Pairing, L2CAP, GATT, and sockets are BlueZ. The driver is a transport. Suspend calls `hci_suspend_dev`.

Pairing across macOS and Linux is not automatic. macOS stores controller pairing in NVRAM (`bluetoothInternalControllerInfo`, documented by Asahi). `asahi-btsync` copies that into BlueZ. That is userspace, not `hci_bcm4377`.

## The shared radio

There is no third Linux driver for coexistence. Both functions are alive at once (the snapshot probes Bluetooth, resets it, and brings Wi-Fi up in the same second). The firmware inside the module schedules the single radio. When Bluetooth is active, 2.4 GHz Wi-Fi on this chip can drop until Bluetooth is rfkilled (AsahiLinux/linux#486). 5 GHz, which is what this Mac was using (channel 149), does not share that band.

## macOS (XNU and the closed drivers)

Open XNU (`apple-oss-distributions/xnu`) has no BCM4387 driver, no msgbuf, no Converged IPC, and no DART programming for this port. `docs/research/XNUPort.md` treats that tree as a reference for `osfmk` and `pexpert` only. The Wi-Fi and Bluetooth stacks are closed kexts (and, on recent macOS, a DriverKit user-space driver). Nothing in this repo is a trace of those kexts on the wire. The following is the public structure, not a porting guide.

### Wi-Fi

The chip is the same FullMAC part, and the firmware files are the ones in `/usr/share/firmware/wifi/`. The host stack above the chip changed with Apple Silicon:

| Piece | Role | Where this is known from |
|---|---|---|
| `AppleBCMWLANBusInterfacePCIe` / `AppleBCMWLANBusInterfacePCIeMac` | PCI match and bus. Dortania's id list includes `0x4433` (BCM4387, M1 Pro/Max/Ultra) next to `0x4425` (BCM4378, M1) and the older T2 ids | Dortania `pci_data.py`; tonymacx86 logs of `AppleBCMWLANBusInterfacePCIe::start` |
| `AppleBCMWLANCore` (`com.apple.driver.AppleBCMWLANCore`) | Chip manager. Logs identify the interface as `wlan0` and talk about starting PCIe and driver logs | Same tonymacx86 traces (Ventura-era `AppleBCMWLANCoreV3.0`) |
| `IO80211Family` (later `IO80211FamilyV2` / `IO80211SkywalkInterface`) | 802.11 framework the vendor driver plugs into | BCMC's requirement that this kext stay stock; OpenIntelWireless's `IO80211SkywalkInterface` |
| `IOSkywalkFamily` | The packet path. On Sonoma and later this replaced the old BSD `ifnet` attachment for Apple's own Wi-Fi | OCLP / BCMC: restoring legacy cards means downgrading this kext; the native path keeps it |
| `wifiFirmwareLoader` / `com.apple.DriverKit-AppleBCMWLAN.dext` | Recent macOS can run the bus interface as a DriverKit driver instead of a kext. A logged boot says "WLAN Active Driver mode DriverKit" and waits on `AppleBCMWLANCore` | tonymacx86 DriverKit log, 2025 |

Userspace (closed) owns scan policy, the saved-network list, and Continuity/AWDL. The kernel publishes a Skywalk interface; `wifid` and the CoreWLAN APIs sit above it. Older macOS used `airportd` and `IO80211FamilyLegacy` plus `AirPortBrcmNIC` for pre-FullMAC-PCIe cards. Those legacy plugins do not match `14e4:4433`. An M1 Pro does not load them.

What is not known here, and should not be filled in from Linux: Apple's ring layout, doorbell registers, and ioctl encoding. The firmware image is Broadcom's, so the device-side protocol is the same family Linux speaks, but Apple's host driver has not been compared instruction-by-instruction with `msgbuf.c` in this repo. BCMC's description of the native driver is about making Apple's driver accept an older chip, not about the BCM4387 programming sequence.

### Bluetooth

The controller is the same PCI function. After boot, the host sees HCI, same as Linux. The transport is not the old UART `BroadcomBluetoothHostControllerUSBTransport` path used by pre-T2 Macs.

What is public:

- The protocol name. The `hci_bcm4377` cover letter says macOS debug strings call it Apple Converged IPC, and that it is shared-memory rings rather than UART H4 or the old Broadcom patchram download. Firmware is mapped and booted, which matches what Linux does with BAR2.
- The family the rest of the OS uses. `IOBluetoothFamily` is the kernel Bluetooth stack. Userspace is `bluetoothd` and `IOBluetooth.framework` (`IOBluetoothHostController` is the public object for the local controller). Pairing material for the internal controller is also stored in NVRAM (`bluetoothInternalControllerInfo`), which is how a Bluetooth keyboard survives a boot into recoveryOS. Asahi documents that key and copies it into BlueZ; the format of the blob is not re-derived here.
- The kext that binds `14e4:5f71` on an M1 Pro is not named by a file in this repo. It is not in open XNU. Treat any specific class name beyond Apple Converged IPC as unchecked.

### What XNU is not doing

XNU is not a second implementation we can read to resolve the msgbuf offsets or the BAR2 fault. For those, the readable specification is Linux, which runs on this Mac, plus the firmware both OSes load. macOS is evidence that the chip and the firmware image work when the host follows Apple's sequence. It is not a source listing.

## What this means for godeep

godeep's target shape is the Linux one, because that source is readable and already works on this hardware:

- Wi-Fi: PCIe bus, then msgbuf, then firmware ioctls, then a `netdev.NIC`. The role of cfg80211 and wpa_supplicant is `apps/sh` (`wifi join`) plus the firmware supplicant, which is the same split Linux uses for a PSK network.
- Bluetooth: boot the controller, then HCI. The role of BlueZ is `net/bluetooth` and `bluetooth.bonds` in `godeep.db`.

The macOS side confirms three facts and no more: the firmware files are the right ones, the two functions are independent, and a correct host sequence (full config-space restore around the Bluetooth reset, rings published where the firmware's shared struct says) brings both up. The three concrete mismatches are in [`GROK.md`](../../GROK.md).
