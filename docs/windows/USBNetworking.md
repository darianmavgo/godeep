# USB networking: what was tried and failed

2026-12-03. Windows 11 PC (`patrick-gaming`) cabled to the M1 Pro MacBook Pro. The Mac was booted into godeep and presenting a CDC-NCM gadget (`VID_1209` `PID_0002`, “godeep USB Ethernet”) so this PC could reach GoOutside at `169.254.15.15:5640`. The design is `docs/mac/DevStation.md`.

No attempt moved a packet. Windows packet counters stayed at 0 bytes in and 0 bytes out whenever the adapter existed. `ssh root@169.254.15.15` and `godeep-hosted gooutside usb` both failed. The port ended the day as **Unknown USB Device (Device Descriptor Request Failed)**.

Two sessions: the Antigravity chat “USB cable connection”, then this Cursor session the same afternoon.

## Antigravity, 2026-11-26 (m1n1 proxy, before the NCM gadget)

The goal that day was m1n1’s USB proxy (`1209:316d`), not CDC-NCM.

- `tools/setup-windows.ps1` could not elevate. `Start-Process -Verb RunAs` returned “Access is denied”, then “The request is not supported”.
- With `$ErrorActionPreference = "Stop"`, PowerShell 5.1 treated `wsl.exe` stderr as a terminating error, so the script died on `wsl --status` before it could install anything. That check was later wrapped so stderr would not abort the script. The install still needed an Administrator window and was not finished in the chat.
- No `1209:316d` device was on the bus. godeep had no USB device mode yet, so a Mac already booted into godeep had nothing for the PC to bind.
- After a reboot, Ubuntu under WSL2 was running and `usbipd-win` was still not installed. The chat stopped there.

## Antigravity, 2026-12-03 (CDC-NCM gadget)

The Mac was booted into godeep with the cable already in USB 2 root-hub port 3 (usbipd bus `1-3`).

- Windows enumerated `USB\VID_1209&PID_0002`, matched `USB\Class_02&SubClass_0d&Prot_00`, and loaded inbox `UsbNcm.sys`. About 11 seconds later the adapter failed to start: Code 10 (`CM_PROB_FAILED_START`, `0xC0000001`). `Ethernet 2` was Not Present and had no `169.254` address.
- A Mac screenshot showed `usbgadget` at **configured, data interface off**, `rx 0`, `tx 0`. That is `SET_INTERFACE` alternate 0. Windows had not selected the data interface (alternate 1). The read of that screen was that `UsbNcm.sys` stalled on `SET_NTB_INPUT_SIZE`.
- Gadget changes for that stall shipped. The next `tools/usb-connect-windows.ps1` run saw the composite device and the net device both `OK` (Code 10 was gone) and then **Ethernet 2 Disconnected, link speed 0**. One run also reported the old devnodes as `CM_PROB_PHANTOM` until a replug; after the replug the device was `OK` again and the link was still down. Waiting was cut from 70 s to 10 s. The link did not come up in either window.
- Windows then had MAC `02-60-0D-EE-35-29` and tentative `169.254.248.57/16`, status Disconnected, media Unknown, 0 bps. The Mac’s `eth0` was up at `169.254.15.15/16`. Unplugging and replugging did not change `eth0`, and did not give Windows a carrier.
- `screens/dec3.jpg`: **link up**, `rx 0`, `tx 0` on the gadget line, `intr sent 1 done 0 nrdy 0`, and `eth0` had transmitted 65 frames. EP0 had completed `SET_INTERFACE` alternate 1. Interrupt IN, bulk IN, and bulk OUT had zero completions. Further DWC3 changes (device-mode `SUSPHY` left off, FIFO numbers matched to m1n1) were put in the tree.
- After that kernel was loaded, `usb-connect-windows.ps1` still reported Ethernet 2 Disconnected at 0 bps.
- `screens/412.jpg`: `dal=0x3b` (EP0, interrupt IN `0x81`, bulk OUT `0x02`, bulk IN `0x82` enabled), `dsts=0x122a8` (high speed, link U0), `hwo=i1/bi1/bo1`, no `DEPCMD` errors. The three transfer descriptors were armed. Windows still did not complete them.
- `ssh root@169.254.15.15` and `bin\godeep-hosted.exe gooutside usb exec uptime` failed immediately with an unreachable network. The disconnected adapter installs no `169.254.0.0/16` route.
- Windows `sudo` was off. `sudo config` failed until it was enabled in Developer Settings. After that, `sudo config --enable normal` reported Inline mode, and `sudo usbipd bind --busid 1-3` reported the device already shared.
- `usbipd attach --wsl --busid 1-3` failed twice: “There is no WSL 2 distribution running.” Ubuntu was installed and stopped. The chat ended waiting on an open Ubuntu window, then `dmesg` and `ip a`. Linux `cdc_ncm` was never attached to this gadget.

## This session, 2026-12-03 16:36–16:53

Started from the same Disconnected adapter. Goal: send or receive anything, on the theory that the stall was on the Windows side.

Checked, and none of it was the cause of the missing carrier:

- The USB device was in D0 (fully on), problem code 0. Selective suspend was not holding it.
- Driver stack was `\Driver\UsbNcm`, `\Driver\usbccgp`, `\Driver\USBHUB3`. No filter driver.
- `usbipd` listed `1-3` as Shared, with no client attached. WSL Ubuntu was Stopped.
- The NDIS bridge binding was enabled on the adapter. No bridge interface existed.
- Ping of `169.254.15.15` failed with `PING: transmit failed. General failure.` A UDP bind to `169.254.248.57` failed with “The requested address is not valid in its context” because that address was still Tentative.
- `Restart-NetAdapter` and disable/enable returned Access denied until a later elevated window.
- PnP history already had surprise-removals of this device through the afternoon, including one “reported to be failing” at 14:33 that showed up as `USB\VID_0000&PID_0002`.

Then the elevated attempts, which made the port worse:

- `pnputil /restart-device` on `USB\VID_1209&PID_0002\…` reported success. For the next 25 seconds there was no godeep adapter. The port came back as **Unknown USB Device (Device Descriptor Request Failed)**, instance `USB\VID_0000&PID_0002\5&30741CDD&0&3`, problem 43, driver problem “A request for the USB device descriptor failed.” `usbipd attach` then failed with “Device is not shared.” The follow-up WSL script exited 127 because attach had not happened and the script path passed to `wsl` was a Windows path.
- Restarting that failed node, removing it, and scanning for hardware changes all left the same descriptor failure.
- The first port power-cycle never ran. `CreateFile` was called with access `0xC0000000`, which PowerShell turned into a negative Int32 and refused to pass as a UInt32. A scan after that still showed the descriptor failure.
- The second cycle used a signed access mask. `CreateFile` got a hub handle and `IOCTL_USB_HUB_CYCLE_PORT` on port 3 returned success (`USBD` status 0). Twenty polls over the next 20 seconds still showed the descriptor failure. Log line: `STILL NO 1209 AFTER REAL CYCLE`.

The device descriptor was compared with what Windows 11 `UsbNcm.sys` requires. The 18-byte device descriptor in `drivers/apple/dwc3/ncm.go` (`bcdUSB 0x0200`, class `EF/02/01`, vendor `1209`, product `0002`) is the composite/IAD shape that driver binds, and Windows had already bound it earlier in the day. The descriptor is not what left the link down, and it is not what the port was answering after the reset. After the reset the gadget stopped answering `GET_DESCRIPTOR` at all.

Booting the Mac into Omarchy to compare with a known-good CDC-NCM gadget was discussed and not done.

## Still open

The gadget can enumerate, reach `link up`, and arm interrupt and bulk transfers. Windows `UsbNcm.sys` never completes those transfers, so NDIS stays at media disconnected and GoOutside has no route. A bus reset from this PC (`pnputil /restart-device`, then a successful hub port cycle) leaves the Mac not answering the device descriptor until the Mac reboots or the cable is replugged. Linux `cdc_ncm` via `usbipd` is still untested: attach never ran while the device was still `1209:0002`.
