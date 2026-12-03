#!/bin/sh
# tbt.sh [wait|snapshot]: what Linux knows about USB4/Thunderbolt on this
# Mac, for godeep's drivers/apple/acio (docs/mac/UseOmarchy.md).
#
#   snapshot   print the state now: Type-C ports and partners (alternate
#              modes), every router and its attributes, and from debugfs
#              each router's and adapter's configuration space (the real
#              values godeep's root-router bring-up reads and writes)
#   wait       for scenarios.sh: ask for a device to be plugged in, wait
#              for the router, write the snapshot to $TRACE_OUT/tbt-plugged.txt,
#              ask for it to be unplugged, wait until the router is gone
#
# Read-only: debugfs is read-only on Omarchy's kernel (no
# CONFIG_USB4_DEBUGFS_WRITE).

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
need_root "$@"

D=$(debugfs)
TB=/sys/bus/thunderbolt/devices

tell() { printf '\n>>> %s\n' "$*" >/dev/tty 2>/dev/null || printf '>>> %s\n' "$*"; }

dump() { # dump FILE: its contents, labelled
	[ -f "$1" ] && [ -r "$1" ] || return 0
	printf '%s: ' "$1"
	v=$(head -c 65536 "$1" 2>&1 | tr -d '\000')
	case "$v" in *"
"*) printf '\n%s\n' "$v" ;; *) printf '%s\n' "$v" ;; esac
}

snapshot() {
	echo "# tbt.sh snapshot $(date -u +%Y-%m-%dT%H:%M:%SZ), kernel $(uname -r)"
	echo "## ACIO bindings"
	for d in /sys/bus/platform/devices/*.cio; do
		[ -e "$d" ] && echo "${d##*/} -> $(basename "$(readlink "$d/driver" 2>/dev/null)" 2>/dev/null)"
	done
	echo "## Type-C"
	for p in /sys/class/typec/port*; do
		[ -d "$p" ] || continue
		echo "### ${p##*/}"
		for f in "$p"/*; do dump "$f"; done
		for a in "$p"/port*.*; do [ -d "$a" ] && for f in "$a"/*; do dump "$f"; done; done
	done
	echo "## /sys/bus/thunderbolt"
	for r in "$TB"/*; do
		[ -e "$r" ] || continue
		echo "### ${r##*/}"
		for f in "$r"/*; do
			case "${f##*/}" in nvm_authenticate*|authorized|boot|uevent) continue ;; esac
			dump "$f"
		done
	done
	echo "## debugfs thunderbolt (configuration space)"
	if [ -n "$D" ] && [ -d "$D/thunderbolt" ]; then
		find "$D/thunderbolt" -type f | sort | while read -r f; do dump "$f"; done
	else
		echo "(no $D/thunderbolt: no domain, or debugfs not mounted)"
	fi
}

routers() { ls "$TB" 2>/dev/null | grep -c -E '^[0-9]+-[0-9a-f]+$'; }

case "${1:-snapshot}" in
snapshot) snapshot ;;
wait)
	out=${TRACE_OUT:-.}
	n0=$(routers)
	tell "Plug a USB4 or Thunderbolt device (a dock, a Thunderbolt SSD or display) into a USB-C port now (60 s)."
	i=0
	while [ "$(routers)" -le "$n0" ] && [ $i -lt 60 ]; do sleep 1; i=$((i + 1)); done
	if [ "$(routers)" -le "$n0" ]; then
		tell "No Thunderbolt router appeared. Was it a plain USB-C device? Snapshot taken anyway."
	else
		tell "Router up; letting Linux enumerate and set up tunnels (10 s)."
		sleep 10
	fi
	snapshot >"$out/tbt-plugged.txt" 2>&1
	tell "Snapshot saved. Unplug the device now (30 s)."
	i=0
	while [ "$(routers)" -gt "$n0" ] && [ $i -lt 30 ]; do sleep 1; i=$((i + 1)); done
	sleep 3
	snapshot >"$out/tbt-unplugged.txt" 2>&1
	;;
*) die "usage: sh tbt.sh [snapshot|wait]" ;;
esac
