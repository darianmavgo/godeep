#!/bin/sh
# gosmc.sh [-y] [gosmc flags, e.g. -listen 20s]: swap Linux's SMC driver
# for godeep's on this boot, test it, and swap back.
#
#   1. builds tools/omarchy/gosmc (as you), then re-runs itself with sudo
#   2. snapshots which driver every platform and PCI device is bound to
#   3. unbinds macsmc and the SMC's apple-mailbox. Linux first unbinds what
#      uses the SMC's GPIOs: the PCIe root ports (Wi-Fi, Bluetooth, SD
#      reader) and the HDMI port's DCP (dcpext). The built-in screen goes
#      BLACK too: both DCPs are components of one appledrm device, so
#      dcpext's unbind tears down the whole DRM device. It comes back only
#      if macsmc binds again (then dcpext, then appledrm); if not, reboot.
#      Run it over ssh (make ssh from another machine) to watch it live.
#   4. runs gosmc: godeep's driver on the real SMC through /dev/mem
#   5. binds the mailbox and macsmc back, then every device that lost its
#      driver to the driver it had, and waits for Wi-Fi
#
# Output and the kernel log from the run go to bin/omarchy/gosmc-<date>.log.
# If the SMC firmware crashes the Mac reboots by itself (Linux: "SMC
# crashed! Your system will reboot"); the log is synced to disk first.
# If Wi-Fi doesn't come back, reboot.
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
repo=$(cd "$here/../.." && pwd)
bin="$repo/bin/omarchy/gosmc"

if [ "$(id -u)" != 0 ]; then
	mkdir -p "$repo/bin/omarchy"
	(cd "$repo" && go build -o "$bin" ./tools/omarchy/gosmc) || die "build failed"
	exec sudo -E sh "$0" "$@"
fi
[ -x "$bin" ] || die "no $bin: run gosmc.sh as yourself (it asks for sudo)"

YES=0
if [ "${1:-}" = -y ]; then YES=1; shift; fi

P=/sys/bus/platform/devices
SMC=
for d in "$P"/*; do
	if grep -qa 'apple,t6000-smc' "$d/of_node/compatible" 2>/dev/null; then SMC=$(basename "$d"); break; fi
done
[ -n "$SMC" ] || die "no apple,t6000-smc device"
MBOX=$(ls -d "$P/$SMC"/supplier:platform:* 2>/dev/null | sed 's/.*supplier:platform://' | head -n 1)
[ -n "$MBOX" ] || die "no mailbox supplier for $SMC"
[ -e "$P/$SMC/driver" ] || die "$SMC has no driver bound: already swapped? reboot to start clean"

log="$repo/bin/omarchy/gosmc-$(stamp).log"
before=$(mktemp)
for d in "$P"/* /sys/bus/pci/devices/*; do
	[ -e "$d/driver" ] && printf '%s %s\n' "$d" "$(basename "$(readlink -f "$d/driver")")"
done | sort >"$before"
klog0=$(dmesg | wc -l)

say "godeep SMC driver test: $SMC (mailbox $MBOX); log $log"
say "While it runs: BLACK SCREEN (built-in and HDMI), no Wi-Fi, Bluetooth, SD reader,"
say "battery status or power button. The screen returns only if macsmc rebinds; else reboot."
if [ "$YES" != 1 ]; then
	printf 'Save your work, then press Enter to start (Ctrl-C cancels): '
	read -r _
fi

restored=0
restore() {
	[ "$restored" = 1 ] && return
	restored=1
	say "--- restoring Linux's drivers"
	echo "$MBOX" >/sys/bus/platform/drivers/apple-mailbox/bind 2>/dev/null || warn "bind $MBOX failed"
	echo "$SMC" >/sys/bus/platform/drivers/macsmc/bind 2>/dev/null || warn "bind $SMC failed (see the kernel log below)"
	sleep 2
	# platform devices first, then PCI in address order (ports before what's behind them)
	while read -r d drv; do
		[ -e "$d" ] || continue
		[ -e "$d/driver" ] && continue
		bus=platform
		case "$d" in /sys/bus/pci/*) bus=pci ;; esac
		if echo "$(basename "$d")" >"/sys/bus/$bus/drivers/$drv/bind" 2>/dev/null; then
			say "rebound $(basename "$d") to $drv"
		else
			warn "could not rebind $(basename "$d") to $drv"
		fi
	done <"$before"
	missing=0
	while read -r d drv; do
		[ -e "$d" ] && [ ! -e "$d/driver" ] && { warn "still unbound: $(basename "$d") (was $drv)"; missing=1; }
	done <"$before"
	i=0
	while [ $i -lt 30 ] && ! ip -br link 2>/dev/null | grep -q '^wl.* UP '; do sleep 1; i=$((i + 1)); done
	ip -br link | grep '^wl' || warn "no Wi-Fi interface: reboot to get it back"
	[ "$missing" = 0 ] && say "every device has its driver back"
	say "--- kernel log during the run"
	dmesg | tail -n +"$((klog0 + 1))"
	rm -f "$before"
}

{
	trap 'restore; exit 1' INT TERM
	trap restore EXIT
	say "--- unbinding Linux's macsmc and mailbox"
	echo "$SMC" >/sys/bus/platform/drivers/macsmc/unbind || exit 1
	echo "$MBOX" >/sys/bus/platform/drivers/apple-mailbox/unbind || exit 1
	sync
	say "--- godeep's SMC driver"
	timeout 120 "$bin" "$@"
	echo "gosmc exit status $?"
	sync
} 2>&1 | tee "$log"
chown "${SUDO_UID:-0}:${SUDO_GID:-0}" "$log" 2>/dev/null
grep -q '^gosmc: PASS' "$log"
