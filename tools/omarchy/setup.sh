#!/bin/sh
# setup.sh: prepare Omarchy (Asahi Linux) to capture what godeep needs
# from it (docs/mac/UseOmarchy.md). Idempotent.
#
#   sh setup.sh               check the machine, install the capture tools,
#                             mount GODEEPDATA, report what the kernel lets
#                             us trace
#   sh setup.sh --boot-trace  also add boot-time RTKit tracing to the kernel
#                             command line (SMC and SSD handshakes happen
#                             before userspace); takes effect next boot
#   sh setup.sh --undo        put the boot configuration back
#   --dry-run                 say what would change, change nothing
#
# Only the boot configuration (backed up first) and /etc/fstab (one
# GODEEPDATA line, nofail) are changed; captures go to GODEEPDATA.

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"

DRY=0 BOOT=0 UNDO=0
for a in "$@"; do
	case "$a" in
	--dry-run) DRY=1 ;;
	--boot-trace) BOOT=1 ;;
	--undo) UNDO=1 ;;
	*) die "unknown argument $a (see the top of $0)" ;;
	esac
done
[ "$DRY" = 1 ] || need_root "$@"

run() { if [ "$DRY" = 1 ]; then say "would run: $*"; else "$@"; fi; }
STATE=${OMARCHY_STATE:-/var/lib/godeep-omarchy}
# MARK is in every argument set we add. Its number changes whenever the
# arguments do (2: the double-load name probes and <module>.dyndbg=+p;
# 3: trace_options=nooverwrite; 4: the mbox_tx probe), so an older kit's set
# is recognised and not mistaken for the current one.
MARK=godeep.capture=4

# ---- the machine ----
compat=$(tr '\0' ' ' <"/proc/device-tree/compatible" 2>/dev/null)
case "$compat" in
*apple,t6000*) say "ok: $compat" ;;
*apple,*) warn "an Apple Silicon Mac, but not the M1 Pro godeep targets ($compat); continuing" ;;
*) die "not Asahi on Apple Silicon (compatible: ${compat:-none})" ;;
esac
say "kernel: $(uname -r)"

bootloader() {
	# Omarchy on a Mac boots Limine, but rebuilds Limine's KERNEL_CMDLINE from
	# /etc/default/grub before every boot-image rebuild
	# (omarchy-mac-limine-cmdline), so an edit to /etc/default/limine is lost.
	if [ -f "/etc/default/limine" ] && [ -f "/etc/default/grub" ] && have omarchy-mac-limine-cmdline; then echo omarchy-mac
	elif [ -f "/etc/default/limine" ]; then echo limine
	elif [ -f "/etc/default/grub" ]; then echo grub
	elif ls /boot/loader/entries/*.conf >/dev/null 2>&1; then echo systemd-boot
	elif [ -f "/boot/extlinux/extlinux.conf" ]; then echo extlinux
	else echo unknown
	fi
}
BL=$(bootloader)
say "bootloader: $BL"

# the boot configuration file each bootloader keeps its command line in
blfile() {
	case "$1" in
	limine) echo "/etc/default/limine" ;;
	grub | omarchy-mac) echo "/etc/default/grub" ;;
	extlinux) echo "/boot/extlinux/extlinux.conf" ;;
	systemd-boot) ls /boot/loader/entries/*.conf ;;
	esac
}

regen() { # rebuild the generated boot menu after editing its source
	case "$BL" in
	grub) for c in "/boot/grub/grub.cfg" "/boot/grub2/grub.cfg"; do
		[ -f "$c" ] && run grub-mkconfig -o "$c" && return
	done ;;
	limine | omarchy-mac)
		# Omarchy's boot hooks normally copy grub's line into Limine's, but
		# limine-update doesn't run them itself (limine-entry-tool does), so
		# copy it here; it is idempotent.
		[ "$BL" = omarchy-mac ] && run omarchy-mac-limine-cmdline
		if have limine-update; then run limine-update
		elif have limine-mkinitcpio; then run limine-mkinitcpio
		else warn "edit applied to $(blfile "$BL"); regenerate limine.conf the way Omarchy does"; fi ;;
	esac
}

# ---- --undo ----
if [ "$UNDO" = 1 ]; then
	[ -d "$STATE/backup" ] || die "nothing to undo ($STATE/backup missing)"
	for f in "$STATE"/backup/*; do
		[ -f "$f" ] || continue
		orig=$(cat "$f.path" 2>/dev/null) || continue
		case "$f" in *.path) continue ;; esac
		say "restoring $orig"
		run cp "$f" "$orig"
	done
	regen
	say "done: the next boot has no godeep tracing"
	exit 0
fi

# ---- packages ----
PKGS="dtc pciutils usbutils i2c-tools nvme-cli alsa-utils iw bluez-utils libdrm trace-cmd brightnessctl v4l-utils"
if have pacman; then
	missing=""
	for p in $PKGS; do pacman -Q "$p" >/dev/null 2>&1 || missing="$missing $p"; done
	if [ -n "$missing" ]; then
		say "installing:$missing"
		# shellcheck disable=SC2086
		run pacman -S --needed --noconfirm $missing || warn "some packages didn't install: captures skip what's missing"
	else
		say "ok: capture tools installed"
	fi
else
	warn "no pacman: install by hand:$PKGS"
fi

# ---- GODEEPDATA ----
if [ "$DRY" = 0 ]; then
	out=$(godeepdata) && say "ok: GODEEPDATA at $out"
	if [ -z "${GODEEPDATA_DIR:-}" ] && ! grep -q 'LABEL=GODEEPDATA' "/etc/fstab" 2>/dev/null; then
		echo 'LABEL=GODEEPDATA /mnt/godeepdata vfat nofail,uid=0,gid=0,umask=022 0 0' >>"/etc/fstab"
		say "ok: added GODEEPDATA to /etc/fstab (nofail)"
	fi
fi

# ---- what the kernel lets us see ----
API=$(mailbox_api)
T=$(tracefs) && say "ok: tracefs at $T" || warn "no tracefs: no kprobe traces"
D=$(debugfs)
[ -e "$D/dynamic_debug/control" ] && say "ok: dynamic debug" || warn "no dynamic debug"
[ -n "$T" ] && [ -e "$T/kprobe_events" ] && say "ok: kprobe events" || warn "no kprobe events"
case "$API" in
soc) say "ok: RTKit probes: apple_mbox_send + apple_rtkit_send_message + apple_rtkit_rx (soc mailbox, message by value)" ;;
mbox) say "ok: RTKit probes: apple_rtkit_send_message + apple_rtkit_rx (mailbox framework, message by pointer)" ;;
none) warn "apple_rtkit_rx isn't in /proc/kallsyms (inlined, or rtkit is a module not loaded): RTKit traces fall back to dynamic debug, which logs events, not raw messages" ;;
esac
mkdir -p "$STATE" 2>/dev/null
{
	echo "kit=$KIT_VERSION"
	echo "kernel=$(uname -r)"
	echo "bootloader=$BL"
	echo "mailbox_api=$API"
} >"$STATE/features" 2>/dev/null

[ "$BOOT" = 1 ] || { say "done. For boot-time traces: sh $0 --boot-trace"; exit 0; }

# ---- --boot-trace: the kernel command line ----
# nooverwrite: when the buffer fills, keep the oldest events (the boot's
# handshakes) rather than the newest; the GPU and DCP send hundreds of
# messages a second and would push them out before capture.sh boot runs.
args="$MARK trace_buf_size=8M trace_options=nooverwrite"
for m in $DYNDBG_MODULES; do args="$args $m.dyndbg=+p"; done
if [ "$API" != none ]; then
	# kprobe_event=: the same definitions, spaces as commas, ';' between them;
	# events defined there are enabled at boot (Documentation/trace/kprobetrace.rst).
	kp=$(probes "$API" | tr ' ' ',' | paste -sd ';' -)
	args="$args kprobe_event=$kp"
fi
say "kernel arguments to add: $args"

case "$BL" in
unknown) die "don't know this bootloader: add the arguments above to the kernel command line by hand" ;;
esac
files=$(blfile "$BL")
mkdir -p "$STATE/backup"
for f in $files; do
	grep -q "$MARK" "$f" && { say "ok: $f already has them (--undo first to change them)"; continue; }
	grep -q "godeep.capture=" "$f" && die "$f has an older kit's arguments: sh $0 --undo, then --boot-trace again"
	b="$STATE/backup/$(echo "$f" | tr '/' '_')"
	[ -f "$b" ] || { run cp "$f" "$b"; [ "$DRY" = 1 ] || echo "$f" >"$b.path"; }
	q=$args
	case "$BL" in # their command line is a double-quoted shell string
	grub | limine | omarchy-mac) q=$(printf '%s' "$args" | sed 's/"/\\"/g') ;;
	esac
	esc=$(printf '%s' "$q" | sed 's/[&|\\]/\\&/g')
	case "$BL" in
	grub | omarchy-mac) expr="s|^GRUB_CMDLINE_LINUX_DEFAULT=\"|&$esc |" ;;
	limine) expr="s|^KERNEL_CMDLINE\[default\]+*=\"|&$esc |" ;;
	extlinux) expr="s|^\([[:space:]]*append[[:space:]]\)|\1$esc |" ;;
	systemd-boot) expr="s|^options[[:space:]]|&$esc |" ;;
	esac
	if [ "$DRY" = 1 ]; then
		say "would edit $f: $expr"
	else # portable in-place edit (GNU and BSD sed differ on -i)
		sed "$expr" "$f" >"$f.godeep-tmp" && cat "$f.godeep-tmp" >"$f" && rm -f "$f.godeep-tmp"
	fi
	grep -q "$MARK" "$f" 2>/dev/null || [ "$DRY" = 1 ] || warn "$f: the edit didn't apply: add the arguments by hand"
done
regen
say "done: reboot into Omarchy, then sh capture.sh boot"
