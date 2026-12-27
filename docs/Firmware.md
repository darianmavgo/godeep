# Apple M1 Pro (`J316sAP`) Firmware Inventory

Every device with firmware on the target Apple M1 Pro MacBook Pro (`J316sAP`), grouped by how its firmware is loaded:

| Device | Firmware Type / Source | godeep Driver | How It's Loaded |
|---|---|---|---|
| **Wi-Fi (BCM4387)** | Broadcom TCM firmware, CLM, txcap, NVRAM (`firmware.bin`, `clm.blob`, `txcap.blob`, `nvram.txt`) | `drivers/broadcom/brcmfmac` | Embedded via `//go:embed fw` (copied from `godeep-private/wifi/`) or loaded from `GODEEPDATA` |
| **Bluetooth (BCM4387)** | Broadcom BT firmware & PTB (`brcmbt4387c2-apple,madagascar-u.bin`, `.ptb`) | `drivers/broadcom/btbcm` | Embedded via `//go:embed fw` (copied from `godeep-private/bluetooth/`) |
| **Video Decoder (AVD)** | Apple AVD firmware (`avd-fw-v3-t0.bin`) | `drivers/apple/avd` | Embedded via `//go:embed fw/avd-fw-v3-t0.bin` |
| **Always-On Processor (AOP)** | Apple RTKit coprocessor firmware + motion/sensor config (`fw/`) | `drivers/apple/aop` | RTKit firmware loaded by iBoot; sensor data embedded via `//go:embed fw` |
| **Camera (ISP)** | Apple ASC camera firmware + calibration setfile (`fw/`) | `drivers/apple/isp` | ASC firmware loaded by iBoot; setfile embedded via `//go:embed fw` |
| **GPU (AGX)** | Apple ASC / RTKit GPU firmware | `drivers/apple/agx` | Loaded by iBoot into reserved DRAM; handed off via UAT |
| **Display Coprocessor (DCP / DCPEXT)** | Apple RTKit display firmware | `drivers/apple/dcp` | Loaded by iBoot into reserved DRAM; driven over `kernel/rtkit` |
| **NVMe SSD (ANS2)** | Apple RTKit storage controller firmware | `drivers/apple/ans` | Loaded by iBoot into reserved DRAM; driven over `kernel/rtkit` |
| **System Management Controller (SMC)** | Apple RTKit power/thermal/GPIO firmware | `drivers/apple/smc` | Loaded by iBoot; driven over `kernel/rtkit` |
| **Smart I/O (SIO)** | Apple RTKit DMA coprocessor firmware (audio, DP, SPI, UART) | `drivers/apple/sio` | Loaded by iBoot; driven over `kernel/rtkit` |
| **Thunderbolt / USB-C (ACIO & PD)** | Apple ACIO tunnel firmware + CD321x/ACE USB-C PD controller firmware | `drivers/apple/dwc3` (USB) / ACIO (not yet) | Loaded by iBoot / on-chip flash |
| **Neural Engine (ANE)** | Apple ANE coprocessor firmware | None yet | Loaded by iBoot |
| **Secure Enclave (SEP / Touch ID)** | Closed Apple SEP firmware | None (not feasible) | Loaded by iBoot |
| **Trackpad / Keyboard (SPI HID)** | On-device microcontroller firmware | `drivers/apple/spihid` | Built into the peripheral hardware |
| **System / Boot Firmware** | Apple iBoot (`18000.161.10`) + m1n1 / GoBoot | — | Runs before `godeep` boots |
