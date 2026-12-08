#!/bin/sh
# dcptrace.sh [SECONDS]: record Linux's DCP display protocol on this Mac
# (appledrm's "dcp" tracepoints: IOMFB calls and callbacks by tag, swaps,
# EPIC/AFK on the system endpoint) while the internal panel is switched off
# and on with Hyprland's DPMS, into GODEEPDATA/omarchy/<date>-dcp-iomfb/.
# godeep's DCP driver follows what this firmware asks for
# (drivers/apple/dcp, docs/mac/NativeMac.md "Display coprocessor").
#
#   sh tools/omarchy/dcptrace.sh        # 12 s: idle, panel off, panel on
#
# Records into its own tracefs instance, so the top-level buffer (the boot
# trace) is left alone. The screen goes dark for about 3 s.

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
need_root "$@"

SECS=${1:-12}
T=$(tracefs) || die "no tracefs"
[ -d "$T/events/dcp" ] || die "no dcp tracepoints in $T/events (is appledrm loaded? lsmod | grep appledrm)"
base=$(godeepdata) || exit 1
OUT="$base/omarchy/$(date +%Y%m%d-%H%M%S)-dcp-iomfb"
mkdir -p "$OUT" || die "can't write $OUT"

I="$T/instances/godeep-dcp"
rmdir "$I" 2>/dev/null
mkdir "$I" || die "can't make tracefs instance $I"
cleanup() { echo 0 >"$I/tracing_on" 2>/dev/null; rmdir "$I" 2>/dev/null; }
trap cleanup EXIT INT TERM
echo 16384 >"$I/buffer_size_kb"
ls "$T/events/dcp" >"$OUT/events.txt"
echo 1 >"$I/events/dcp/enable" || die "can't enable dcp events"
echo 1 >"$I/tracing_on"

say "dcptrace: recording $SECS s into $OUT"
hypr() {
	# Hyprland runs as the desktop user; its socket is in their runtime dir
	u=${SUDO_USER:-$(id -un)}
	sudo -u "$u" XDG_RUNTIME_DIR="/run/user/$(id -u "$u")" HYPRLAND_INSTANCE_SIGNATURE="${HYPRLAND_INSTANCE_SIGNATURE:-}" hyprctl "$@" >/dev/null 2>&1
}
sleep 3
say "dcptrace: panel off"
hypr dispatch dpms off || warn "hyprctl dpms off failed: switch the panel off and on yourself (lid, or the power key)"
sleep 3
say "dcptrace: panel on"
hypr dispatch dpms on
sleep $((SECS > 6 ? SECS - 6 : 1))
echo 0 >"$I/tracing_on"
cat "$I/trace" >"$OUT/dcp.trace"
uname -r >"$OUT/kernel.txt"
modinfo appledrm 2>/dev/null | head -5 >>"$OUT/kernel.txt"
say "dcptrace: $(grep -vc '^#' "$OUT/dcp.trace") events in $OUT/dcp.trace"
