# BCM4387 Bluetooth firmware

`tools/omarchy/btfw.sh` copies this Mac's Bluetooth firmware here from
Omarchy's `/lib/firmware/brcm` (`brcmbt4387<stepping>-<board-type>[-<vendor>].bin`
and `.ptb`). Apple's firmware is never committed: everything here except this
README is gitignored. Without it, `btbcm` stops with "no firmware".
