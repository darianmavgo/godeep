#!/bin/sh
# trace.sh TAG SECONDS [CMD...]: trace every RTKit mailbox message (all
# coprocessors) for SECONDS while CMD runs (or while you do something by
# hand), into GODEEPDATA/omarchy/<date>-trace-<TAG>/ (docs/mac/UseOmarchy.md).
#
#   sh trace.sh idle 10
#   sh trace.sh brightness 8 brightnessctl set 30%
#
# kprobes on apple_mbox_send, apple_rtkit_send_message and apple_rtkit_rx
# give every message raw (lib.sh probes); without them, dynamic debug of rtkit.c gives its event lines. The
# probes this script adds are removed when it ends; boot-time ones
# (setup.sh --boot-trace) are left alone. It records into its own tracefs
# instance, never the top-level buffer: that one holds the boot trace
# (capture.sh boot reads it), so it is never cleared or switched off here.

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
I=""
# cleanup removes our instance, then the probes if we added them (a probe
# can't be removed while an instance has it enabled). Also on ^C, so an
# interrupted trace doesn't leave probes behind.
cleanup() {
	if [ -n "$I" ] && [ -d "$I" ]; then
		echo 0 >"$I/events/godeep/enable" 2>/dev/null
		rmdir "$I" 2>/dev/null || warn "couldn't remove the tracefs instance $I"
	fi
	I=""
	if [ -n "${TRACE_DYNDBG:-}" ] && [ -e "$D/dynamic_debug/control" ]; then
		for m in $TRACE_DYNDBG; do echo "module $m -p" >"$D/dynamic_debug/control" 2>/dev/null; done
	fi
	if [ "$added" = 1 ]; then
		for e in rtkit_tx rtkit_rx mbox_tx; do echo "-:godeep/$e" >>"$T/kprobe_events" 2>/dev/null; done
		added=0
	fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM
if [ -n "$T" ] && [ -e "$T/kprobe_events" ] && [ "$API" != none ]; then
	mode=kprobe
	# Probes left by an older kit (an interrupted trace.sh, or an old
	# --boot-trace) read the device name one load short and record nonsense:
	# replace them. The kernel lists a probe with its fetch arguments, so the
	# current name fetch's text identifies the current definition.
	# Kit 2 adds mbox_tx (its name fetch is three loads); a set without
	# that is an older kit's too.
	want_mbox=0
	probes "$API" | grep -q godeep/mbox_tx && want_mbox=1
	if grep -q 'godeep/rtkit_rx' "$T/kprobe_events" &&
		{ ! grep -q '+0(+0(+16(' "$T/kprobe_events" || { [ "$want_mbox" = 1 ] && ! grep -q 'name=+0(+0(+0(' "$T/kprobe_events"; }; }; then
		warn "replacing godeep probes from an older kit"
		echo 0 >"$T/events/godeep/enable" 2>/dev/null
		for e in rtkit_tx rtkit_rx mbox_tx; do echo "-:godeep/$e" >>"$T/kprobe_events" 2>/dev/null; done
	fi
	if ! grep -q 'godeep/rtkit_rx' "$T/kprobe_events"; then
		probes "$API" >>"$T/kprobe_events" || die "the kernel refused the probes (see dmesg)"
		added=1
	fi
	# A private instance: a fresh, empty buffer whose events are enabled only
	# here, so the boot trace in the top-level buffer stays intact.
	I="$T/instances/godeep-trace-$$"
	mkdir "$I" || { I=""; die "can't make the tracefs instance $T/instances/godeep-trace-$$"; }
	echo 4096 >"$I/buffer_size_kb" 2>/dev/null
	echo 1 >"$I/events/godeep/enable" || die "can't enable the godeep probes in $I"
fi
if [ -e "$D/dynamic_debug/control" ]; then
	for f in $DYNDBG_FILES; do echo "file $f +p" >"$D/dynamic_debug/control" 2>/dev/null; done
	# TRACE_DYNDBG: more modules for this trace only (scenarios.sh), off again at the end
	for m in ${TRACE_DYNDBG:-}; do echo "module $m +p" >"$D/dynamic_debug/control" 2>/dev/null || warn "no dynamic debug for $m"; done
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
mailboxes >"$OUT/mailboxes.tsv"

say "tracing RTKit ($mode) for ${SECS}s${*:+ while: $*}"
if [ $# -gt 0 ]; then
	TRACE_OUT=$OUT "$@" >"$OUT/command.out" 2>&1 &
	cmd=$!
fi
sleep "$SECS"
[ $# -gt 0 ] && { wait "$cmd" 2>/dev/null; echo "exit=$?" >>"$OUT/MANIFEST"; }

if [ "$mode" = kprobe ]; then
	cat "$I/trace" >"$OUT/rtkit.trace"
fi
cleanup
dmesg | tail -n +"$((before + 1))" >"$OUT/dmesg.txt"
n=$(grep -c 'rtkit_\(tx\|rx\):\|mbox_tx:' "$OUT/rtkit.trace" 2>/dev/null || echo 0)
say "done: $n mailbox messages, $(wc -l <"$OUT/dmesg.txt" | tr -d ' ') new kernel log lines in $OUT"
