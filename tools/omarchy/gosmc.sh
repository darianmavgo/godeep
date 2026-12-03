#!/bin/sh
# gosmc.sh [-y] [-k] [gosmc flags, e.g. -listen 20s]: swap Linux's SMC
# driver for godeep's on this boot, test it, and swap back.
#   -y  don't ask before starting
#   -k  keep running if macsmc doesn't come back (default: reboot, since
#       the screen stays black and nothing else brings it back)
#
#   1. builds tools/omarchy/gosmc (as you), then re-runs itself with sudo
#   2. snapshots which driver every platform and PCI device is bound to
#   3. unbinds macsmc and the SMC's apple-mailbox. Linux first unbinds what
#      uses the SMC's GPIOs: the PCIe root ports (Wi-Fi, Bluetooth, SD
#      reader) and the HDMI port's DCP (dcpext). The built-in screen goes
#      BLACK too: both DCPs are components of one appledrm device, so
#      dcpext's unbind tears down the whole DRM device. It comes back only
#      if macsmc binds again (then dcpext, then appledrm); if not, the
#      script reboots (after syncing the log) unless -k. Wi-Fi goes down
#      with the SMC too (its PCIe ports need the SMC's GPIOs), so watching
#      live over ssh needs a USB-C Ethernet adapter.
#   4. runs gosmc: godeep's driver on the real SMC through /dev/mem
#   5. binds the mailbox and macsmc back, then every device that lost its
#      driver to the driver it had, and waits for Wi-Fi
#   6. compares the run's mailbox trace with Linux's SMC boot trace
#      (linuxref rtkitdiff: per endpoint, every message in words, and the
#      firmware's last message before it went quiet)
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
	(cd "$repo" && go build -o "$bin" ./tools/omarchy/gosmc && go build -o "$repo/bin/omarchy/linuxref" ./tools/linuxref) || die "build failed"
	exec sudo -E sh "$0" "$@"
fi
[ -x "$bin" ] || die "no $bin: run gosmc.sh as yourself (it asks for sudo)"

YES=0 KEEP=0
while :; do
	case "${1:-}" in
	-y) YES=1 ;;
	-k) KEEP=1 ;;
	*) break ;;
	esac
	shift
done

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
say "battery status or power button. The screen returns only if macsmc rebinds;"
if [ "$KEEP" = 1 ]; then say "if it doesn't, reboot by hand (-k)."; else say "if it doesn't, this script reboots the Mac (the log is kept; -k to stop that)."; fi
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
ref=$(ls "$repo"/testdata/linuxref/*/rtkit/smc.boot.trace 2>/dev/null | sort | tail -n 1)
if [ -n "$ref" ] && [ -x "$repo/bin/omarchy/linuxref" ]; then
	diff=$("$repo/bin/omarchy/linuxref" rtkitdiff -dev smc "$ref" "$log" 2>&1)
	printf -- '--- compared with Linux (%s)\n%s\n' "${ref#"$repo"/}" "$diff" | tee -a "$log"
else
	warn "no Linux SMC boot trace in testdata/linuxref to compare with"
fi
chown "${SUDO_UID:-0}:${SUDO_GID:-0}" "$log" 2>/dev/null
sync
if [ ! -e "$P/$SMC/driver" ]; then
	if [ "$KEEP" = 1 ]; then
		warn "macsmc didn't come back: the screen stays black until you reboot (log: $log)"
	else
		say "macsmc didn't come back, so the screen stays black: rebooting in 15 s (log: $log; Ctrl-C to stay)" | tee -a "$log"
		sync
		sleep 15 && systemctl reboot
	fi
fi
grep -q '^gosmc: PASS' "$log"
