#!/bin/sh
# wififw.sh [OUT]: copy this Mac's Wi-Fi firmware (BCM4387) from Omarchy
# into drivers/broadcom/brcmfmac/fw/ (gitignored: Apple's firmware is never
# committed), as tools/wififw.sh does from macOS. Asahi's installer put the
# files for this machine's module in /lib/firmware/brcm under the board
# type from the device tree (brcm,board-type, e.g. apple,madagascar); Linux
# loads exactly these. The calibration blob isn't a file: godeep reads it
# from the device tree at boot (brcm,cal-blob).
set -eu
repo=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-$repo/drivers/broadcom/brcmfmac/fw}
src=/lib/firmware/brcm
die() { echo "wififw: $*" >&2; exit 1; }

board=$(find /sys/firmware/devicetree/base -name brcm,board-type -path '*wifi*' 2>/dev/null | head -1)
[ -n "$board" ] || die "no wifi node with brcm,board-type in /sys/firmware/devicetree (not Asahi on a Mac?)"
board=$(tr -d '\0' <"$board")
chip=$(ls "$src" | sed -n "s/^\(brcmfmac4387c[0-9]-pcie\)\.$board\.bin$/\1/p" | head -1)
[ -n "$chip" ] || die "no $src/brcmfmac4387*-pcie.$board.bin"
base=$src/$chip.$board
for f in "$base.bin" "$base.txt" "$base.clm_blob" "$base.txcap_blob"; do
	[ -f "$f" ] || die "missing $f"
done
mkdir -p "$out"
cp -L "$base.bin" "$out/firmware.bin"
cp -L "$base.txt" "$out/nvram.txt"
cp -L "$base.clm_blob" "$out/clm.blob"
cp -L "$base.txcap_blob" "$out/txcap.blob"
ver=$(strings -n 8 "$out/firmware.bin" | grep -m1 -E '^[0-9]+\.[0-9]+\.[0-9]+\.' || echo unknown)
cat >"$out/variant.txt" <<INFO
from Omarchy: $base.* (board-type $board, firmware $ver)
INFO
echo "wififw: $out: $board, firmware $ver"
ls -l "$out"
