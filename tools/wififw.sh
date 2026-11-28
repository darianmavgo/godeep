#!/bin/sh
# wififw.sh: copy this Mac's Wi-Fi firmware (BCM4387) from macOS into
# drivers/broadcom/brcmfmac/fw/ (gitignored: Apple's firmware is never
# committed). The variant comes from what macOS reports for this machine
# (ioreg): the island (module-instance), the antenna SKU, and the module
# (M=, m=, V=) in the Wi-Fi ModuleInfo. Run on the Mac, under macOS.
set -eu
src=/usr/share/firmware/wifi
out=${1:-drivers/broadcom/brcmfmac/fw}
die() { echo "wififw: $*" >&2; exit 1; }

[ "$(uname)" = Darwin ] || die "run this under macOS on the Mac itself"
tree=$(ioreg -l -p IODeviceTree -w0)
island=$(printf '%s\n' "$tree" | sed -n 's/.*"module-instance" = <"\([a-z0-9]*\)">.*/\1/p' | head -1)
skuhex=$(printf '%s\n' "$tree" | sed -n 's/.*"wifi-antenna-sku-info" = <\([0-9a-f]*\)>.*/\1/p' | head -1)
info=$(ioreg -l -w0 | sed -n 's/.*"ModuleInfo" = "chip=.s=\([A-Z0-9]*\). module=.M=\([A-Z0-9]*\) m=\([0-9.]*\) *V=\([a-z]*\)..*/\1 \2 \3 \4/p' | head -1)
[ -n "$island" ] || die "no module-instance in the device tree"
[ -n "$info" ] || die "no Wi-Fi ModuleInfo in ioreg (is Wi-Fi turned on in macOS?)"
set -- $info
chiprev=$1 module=$2 mrev=$3 vendor=$4
# The SKU is two ASCII characters at bytes 8-9 ("X0"); none: the plain island.
sku=$(printf '%s' "$skuhex" | cut -c17-20 | xxd -r -p 2>/dev/null | tr -d '\0' || true)
variant=$island
[ -n "$sku" ] && variant=$island-$sku
dir=$src/C-4387__s-$chiprev
[ -d "$dir" ] || die "no firmware directory $dir (not a BCM4387 $chiprev?)"

fw=$dir/$variant.trx clm=$dir/$variant.clmb txcap=$dir/$variant.txcb
nvram=$dir/P-${variant}_M-${module}_V-${vendor}__m-${mrev}.txt
for f in "$fw" "$clm" "$txcap" "$nvram"; do
	[ -f "$f" ] || die "missing $f"
done
mkdir -p "$out"
cp -L "$fw" "$out/firmware.bin"
cp -L "$clm" "$out/clm.blob"
cp -L "$txcap" "$out/txcap.blob"
cp -L "$nvram" "$out/nvram.txt"
cat > "$out/variant.txt" <<INFO
chip=4387 rev=$chiprev island=$island sku=${sku:-none} module=$module m=$mrev vendor=$vendor
firmware=$(basename "$(readlink -f "$fw")") clm=$(basename "$clm") txcap=$(basename "$txcap") nvram=$(basename "$nvram")
INFO
echo "wififw: $out: $(cat "$out/variant.txt" | head -1)"
ls -l "$out"
