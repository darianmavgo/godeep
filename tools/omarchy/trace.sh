#!/bin/sh
# trace.sh TAG SECONDS [CMD...]: trace every RTKit mailbox message (all
# coprocessors) for SECONDS while CMD runs (or while you do something by
# hand), into GODEEPDATA/omarchy/<date>-trace-<TAG>/ (docs/mac/UseOmarchy.md).
#
#   sh trace.sh idle 10
#   sh trace.sh brightness 8 brightnessctl set 30%
#
# kprobes on apple_rtkit_send_message and apple_rtkit_rx give every message
# raw; without them, dynamic debug of rtkit.c gives its event lines. The
# probes this script adds are removed when it ends; boot-time ones
# (setup.sh --boot-trace) are left alone.

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
need_root "$@"

[ $# -ge 2 ] || die "usage: sh trace.sh TAG SECONDS [CMD...]"
TAG=$1 SECS=$2
shift 2
base=$(godeepdata) || exit 1
OUT="$base/omarchy/$(stamp)-trace-$TAG"
mkdir -p "$OUT" || die "can't write $OUT"

API=$(mailbox_api)
T=$(tracefs) || T=""
D=$(debugfs)
added=0
mode=dyndbg
if [ -n "$T" ] && [ -e "$T/kprobe_events" ] && [ "$API" != none ]; then
	mode=kprobe
	# Probes left by an older kit (an interrupted trace.sh, or an old
	# --boot-trace) read the device name one load short and record nonsense:
	# replace them. The kernel lists a probe with its fetch arguments, so the
	# current name fetch's text identifies the current definition.
	if grep -q 'godeep/rtkit_rx' "$T/kprobe_events" && ! grep -q '+0(+0(+16(' "$T/kprobe_events"; then
		warn "replacing godeep probes from an older kit"
		echo 0 >"$T/events/godeep/enable" 2>/dev/null
		echo '-:godeep/rtkit_tx' >>"$T/kprobe_events" 2>/dev/null
		echo '-:godeep/rtkit_rx' >>"$T/kprobe_events" 2>/dev/null
	fi
	if ! grep -q 'godeep/rtkit_rx' "$T/kprobe_events"; then
		probes "$API" >>"$T/kprobe_events" || die "the kernel refused the probes (see dmesg)"
		added=1
	fi
	echo 1 >"$T/events/godeep/enable"
	: >"$T/trace" # clear
fi
if [ -e "$D/dynamic_debug/control" ]; then
	for f in $DYNDBG_FILES; do echo "file $f +p" >"$D/dynamic_debug/control" 2>/dev/null; done
fi
before=$(dmesg | wc -l)

{
	echo "kit=$KIT_VERSION"
	echo "tag=$TAG"
	echo "date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "kernel=$(uname -r)"
	echo "mailbox_api=$API"
	echo "mode=$mode"
	echo "command=$*"
} >"$OUT/MANIFEST"

say "tracing RTKit ($mode) for ${SECS}s${*:+ while: $*}"
if [ $# -gt 0 ]; then
	"$@" >"$OUT/command.out" 2>&1 &
	cmd=$!
fi
sleep "$SECS"
[ $# -gt 0 ] && { wait "$cmd" 2>/dev/null; echo "exit=$?" >>"$OUT/MANIFEST"; }

if [ "$mode" = kprobe ]; then
	cat "$T/trace" >"$OUT/rtkit.trace"
	echo 0 >"$T/events/godeep/enable"
	if [ "$added" = 1 ]; then
		echo '-:godeep/rtkit_tx' >>"$T/kprobe_events" 2>/dev/null
		echo '-:godeep/rtkit_rx' >>"$T/kprobe_events" 2>/dev/null
	fi
fi
dmesg | tail -n +"$((before + 1))" >"$OUT/dmesg.txt"
n=$(grep -c 'godeep_rtkit\|rtkit_\(tx\|rx\):' "$OUT/rtkit.trace" 2>/dev/null || echo 0)
say "done: $n mailbox messages, $(wc -l <"$OUT/dmesg.txt" | tr -d ' ') new kernel log lines in $OUT"
