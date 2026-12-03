#!/bin/sh
# capture.sh [TAG]: snapshot what Linux knows about this Mac's hardware into
# GODEEPDATA/omarchy/<date>-<TAG>/ (docs/mac/UseOmarchy.md). Run once after
# a boot with setup.sh --boot-trace, so the boot's RTKit trace is in it.
# Every step is best effort: a missing tool or file is noted and skipped.
#
# tools/linuxref (on macOS: make linuxref) imports the newest capture.

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
need_root "$@"

TAG=${1:-snapshot}
base=$(godeepdata) || exit 1
OUT="$base/omarchy/$(stamp)-$TAG"
mkdir -p "$OUT" || die "can't write $OUT"
say "capturing into $OUT"

notes="$OUT/MANIFEST"
note() { printf '%s\n' "$*" >>"$notes"; }
# save NAME CMD...: CMD's output in NAME (and why, if it failed)
save() {
	name=$1
	shift
	if ! have "$1"; then
		note "skipped $name: no $1"
		return
	fi
	"$@" >"$OUT/$name" 2>"$OUT/$name.err" || note "failed $name: $*"
	[ -s "$OUT/$name.err" ] || rm -f "$OUT/$name.err"
	[ -s "$OUT/$name" ] || { rm -f "$OUT/$name"; note "empty $name"; }
}
copy() { # copy NAME FILE
	if [ -r "$2" ]; then cat "$2" >"$OUT/$1" 2>/dev/null || note "unreadable $2"; else note "missing $2"; fi
}

{
	echo "kit=$KIT_VERSION"
	echo "tag=$TAG"
	echo "date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "kernel=$(uname -r)"
	echo "cmdline=$(cat "/proc/cmdline" 2>/dev/null)"
	echo "compatible=$(tr '\0' ' ' <"/proc/device-tree/compatible" 2>/dev/null)"
	echo "mailbox_api=$(mailbox_api)"
} >"$notes"

# ---- boot logs and the boot-time trace ----
save dmesg.txt dmesg
save journal-kernel.txt journalctl -k -b --no-pager
if T=$(tracefs); then
	copy rtkit-boot.trace "$T/trace" # kprobe_event= from setup.sh --boot-trace
	copy kprobe_events.txt "$T/kprobe_events"
else
	note "no tracefs"
fi
grep -i 'rtkit\|mailbox\|mbox' "$OUT/dmesg.txt" >"$OUT/rtkit-dmesg.txt" 2>/dev/null
mailboxes >"$OUT/mailboxes.tsv" # which coprocessor each mailbox serves (mbox_tx)

# ---- the device tree m1n1 gave Linux ----
copy fdt.dtb "/sys/firmware/fdt"
if have dtc && [ -d "/sys/firmware/devicetree/base" ]; then
	# -f: Asahi's tree has nodes dtc rejects (an empty name under
	# /reserved-memory); the output is still the whole tree.
	dtc -f -q -I fs -O dts "/sys/firmware/devicetree/base" >"$OUT/devicetree.dts" 2>/dev/null || note "dtc failed"
else
	note "skipped devicetree.dts: no dtc"
fi

# ---- drivers: every platform device, its compatibles (space-separated), its driver ----
{
	printf 'device\tcompatible\tdriver\tof_node\n'
	for d in /sys/bus/platform/devices/*; do
		[ -e "$d" ] || continue
		c=$(tr '\0' ' ' <"$d/of_node/compatible" 2>/dev/null | sed 's/ $//') # compatibles contain commas
		drv=$(basename "$(readlink "$d/driver" 2>/dev/null)" 2>/dev/null)
		of=$(readlink "$d/of_node" 2>/dev/null | sed 's|.*/devicetree/base||')
		printf '%s\t%s\t%s\t%s\n' "$(basename "$d")" "${c:--}" "${drv:--}" "${of:--}"
	done
} >"$OUT/bindings.tsv"
save lsmod.txt lsmod
[ -r "/proc/config.gz" ] && { zcat "/proc/config.gz" >"$OUT/kernel-config.txt" 2>/dev/null || note "config.gz unreadable"; }

# ---- interrupts (twice, 10 s apart: which lines fire, how often) ----
copy interrupts-0.txt "/proc/interrupts"
sleep 10
copy interrupts-1.txt "/proc/interrupts"
copy iomem.txt "/proc/iomem"

# ---- power domains, clocks, regulators (debugfs) ----
D=$(debugfs)
copy pm_genpd_summary.txt "$D/pm_genpd/pm_genpd_summary"
copy clk_summary.txt "$D/clk/clk_summary"
copy regulator_summary.txt "$D/regulator/regulator_summary"
[ -d "$D/dynamic_debug" ] && grep -i 'apple\|rtkit\|smc\|dcp\|mbox' "$D/dynamic_debug/control" >"$OUT/dyndbg-sites.txt" 2>/dev/null

# ---- buses ----
save lspci.txt lspci -nnvvv
save lsusb.txt lsusb -tv
for d in /sys/class/typec/*; do
	[ -d "$d" ] || continue
	for f in "$d"/*; do [ -f "$f" ] && printf '%s: %s\n' "$f" "$(cat "$f" 2>/dev/null)"; done
done >"$OUT/typec.txt" 2>/dev/null
save i2c.txt i2cdetect -l

# ---- sensors, battery, SMC ----
for d in /sys/class/hwmon/* /sys/class/power_supply/*; do
	[ -d "$d" ] || continue
	for f in "$d"/*; do [ -f "$f" ] && printf '%s: %s\n' "$f" "$(cat "$f" 2>/dev/null)"; done
done >"$OUT/sensors.txt" 2>/dev/null

# ---- audio, display, input ----
save alsa-cards.txt aplay -l
save alsa-controls.txt amixer contents
save drm-modes.txt modetest -c
for d in /sys/class/drm/*/; do
	[ -f "$d/status" ] && printf '%s: %s %s\n' "$d" "$(cat "$d/status")" "$(cat "$d/modes" 2>/dev/null | head -n 1)"
done >"$OUT/drm.txt" 2>/dev/null
for d in /sys/class/backlight/*; do
	[ -d "$d" ] && printf '%s: %s / %s\n' "$d" "$(cat "$d/brightness")" "$(cat "$d/max_brightness")"
done >"$OUT/backlight.txt" 2>/dev/null
copy input-devices.txt "/proc/bus/input/devices"

# ---- Wi-Fi, Bluetooth, SSD ----
grep -i 'firmware\|brcmf\|bcm4' "$OUT/dmesg.txt" >"$OUT/wifi-dmesg.txt" 2>/dev/null
save iw.txt iw dev
save bluetooth.txt btmgmt info
save nvme-id-ctrl.txt nvme id-ctrl /dev/nvme0
save nvme-smart.txt nvme smart-log /dev/nvme0

# drop empty files: a missing class leaves nothing behind
find "$OUT" -type f -size 0 -delete 2>/dev/null
note "files=$(ls "$OUT" | wc -l | tr -d ' ')"
say "done: $(ls "$OUT" | wc -l | tr -d ' ') files. Next: sh scenarios.sh, then reboot to macOS and make linuxref"
