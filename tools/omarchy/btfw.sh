#!/bin/sh
# btfw.sh [OUT]: copy this Mac's Bluetooth firmware (BCM4387) from Omarchy
# into drivers/broadcom/btbcm/fw/ (gitignored: Apple's firmware is never
# committed). Asahi's installer put the files for this machine's module in
# /lib/firmware/brcm as brcmbt4387<stepping>-<board-type>[-<vendor>].{bin,ptb};
# btbcm picks among them at boot by the stepping and vendor in the chip's
# OTP, as Linux does. The calibration blobs and the address aren't files:
# godeep reads them from the device tree (brcm,taurus-*cal-blob,
# local-bd-address).
set -eu
repo=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-$repo/drivers/broadcom/btbcm/fw}
src=/lib/firmware/brcm
die() { echo "btfw: $*" >&2; exit 1; }

board=$(find /sys/firmware/devicetree/base -name brcm,board-type -path '*bluetooth*' 2>/dev/null | head -1)
[ -n "$board" ] || die "no bluetooth node with brcm,board-type in /sys/firmware/devicetree (not Asahi on a Mac?)"
board=$(tr -d '\0' <"$board")
found=0
mkdir -p "$out"
for f in "$src"/brcmbt4387*-"$board".bin "$src"/brcmbt4387*-"$board".ptb "$src"/brcmbt4387*-"$board"-*.bin "$src"/brcmbt4387*-"$board"-*.ptb; do
	[ -f "$f" ] || continue
	cp -L "$f" "$out/"
	found=$((found + 1))
done
[ "$found" -gt 0 ] || die "no $src/brcmbt4387*-$board*.{bin,ptb}"
echo "btfw: $out: $found files for $board"
ls -l "$out"
