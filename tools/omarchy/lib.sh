# lib.sh: shared by the godeep Omarchy kit (setup.sh, capture.sh,
# trace.sh, scenarios.sh). POSIX sh. Sourced, not run.
#
# The kit runs on Omarchy (Asahi Linux) on the Mac godeep targets and writes
# only to the GODEEPDATA partition (FAT32, shared with macOS and godeep),
# except setup.sh --boot-trace (boot config, backed up, --undo).
# docs/mac/UseOmarchy.md explains the whole loop.
#
# GODEEPDATA_DIR, if set, is used instead of the mounted partition. There
# is no way to run the kit against a stand-in machine: it's tested by
# running it on Omarchy (CLAUDE.md, "No fake hardware").

KIT_VERSION=2

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

# need_root re-runs the script with sudo unless already root.
need_root() {
	[ "$(id -u)" = 0 ] && return 0
	have sudo || die "run as root"
	exec sudo -E sh "$0" "$@"
}

# godeepdata prints where GODEEPDATA is mounted, mounting it at
# /mnt/godeepdata if it isn't.
godeepdata() {
	if [ -n "${GODEEPDATA_DIR:-}" ]; then
		mkdir -p "$GODEEPDATA_DIR" && printf '%s\n' "$GODEEPDATA_DIR"
		return
	fi
	mp=$(findmnt -rn -o TARGET -S LABEL=GODEEPDATA 2>/dev/null | head -n 1)
	if [ -z "$mp" ]; then
		dev=$(blkid -L GODEEPDATA 2>/dev/null) || die "no partition labelled GODEEPDATA (lsblk -f)"
		mp=/mnt/godeepdata
		mkdir -p "$mp"
		mount -t vfat -o uid=0,gid=0,umask=022 "$dev" "$mp" || die "can't mount $dev at $mp"
	fi
	printf '%s\n' "$mp"
}

# tracefs prints the tracing directory, mounting tracefs if needed.
tracefs() {
	for d in /sys/kernel/tracing /sys/kernel/debug/tracing; do
		[ -e "$d/trace" ] && { printf '%s\n' "$d"; return 0; }
	done
	mount -t tracefs nodev /sys/kernel/tracing 2>/dev/null && [ -e /sys/kernel/tracing/trace ] &&
		{ printf '%s\n' /sys/kernel/tracing; return 0; }
	return 1
}

debugfs() {
	d=/sys/kernel/debug
	if ! [ -e "$d/dynamic_debug" ] && ! [ -e "$d/clk" ]; then
		mount -t debugfs none /sys/kernel/debug 2>/dev/null
	fi
	printf '%s\n' "$d"
}

ksym() { grep -q " $1\$" "/proc/kallsyms" 2>/dev/null; }

# mailbox_api prints "soc" (drivers/soc/apple/mailbox.c: apple_rtkit_rx gets
# the message by value: msg0 in x1, msg1 in x2, the rtkit in x3), "mbox"
# (drivers/mailbox/apple-mailbox.c: a pointer to the message in x1), or
# "none" when neither rtkit function can be probed.
mailbox_api() {
	ksym apple_rtkit_rx || { echo none; return; }
	if ksym apple_mbox_send; then echo soc
	elif ksym apple_mbox_hw_send || ksym apple_mbox_chan_send_data; then echo mbox
	else echo soc
	fi
}

# probes prints the kprobe definitions for the API, one per line, in
# kprobe_events syntax. The device name is struct device's kobject name,
# the first field of the device, so it takes two loads after finding the
# device: rtk->dev, then dev->kobj.name. The dev pointer is fetched two
# ways (struct apple_rtkit's dev at +8 or +16, which differs between
# kernels); a wrong guess reads "(fault)" or nonsense, and tools/linuxref
# keeps whichever reads as a device name. On 7.2.11 (Asahi, Omarchy
# 2026-12-02) it is +16 and reads "290400000.smc".
#
# rtkit_tx alone misses most of what the AP sends: rtkit.c's own sends
# (the whole management handshake, buffer replies, the IOReport echo) call
# apple_rtkit_send_message from inside rtkit.c, where the compiler inlined
# it, so the probe on the exported symbol never fires for them (7.2.11:
# apple_rtkit_management_send and apple_rtkit_ioreport_rx aren't even in
# /proc/kallsyms; the 2026-12-02 boot trace has no AP message on endpoints
# 0-4 for any coprocessor). mbox_tx probes apple_mbox_send in
# drivers/soc/apple/mailbox.c, another file with no LTO, so every send
# passes it: x0 is struct apple_mbox (its first field the mailbox's struct
# device, include/linux/soc/apple/mailbox.h; three loads: mbox->dev,
# dev->kobj.name, the characters), x1/x2 the 16-byte
# apple_mbox_msg by value (msg0, then msg1 = the endpoint).
probes() {
	mtx='p:godeep/mbox_tx apple_mbox_send mbox=%x0 msg=%x1:x64 ep=%x2:u8 name=+0(+0(+0(%x0))):string'
	tx='p:godeep/rtkit_tx apple_rtkit_send_message rtk=%x0 ep=%x1:u8 msg=%x2:x64 n8=+0(+0(+8(%x0))):string n16=+0(+0(+16(%x0))):string'
	case "$1" in
	soc) rx='p:godeep/rtkit_rx apple_rtkit_rx rtk=%x3 msg=%x1:x64 ep=%x2:u8 n8=+0(+0(+8(%x3))):string n16=+0(+0(+16(%x3))):string' ;;
	mbox) rx='p:godeep/rtkit_rx apple_rtkit_rx cl=%x0 msg=+0(%x1):x64 ep=+8(%x1):u8' ;;
	*) return 1 ;;
	esac
	ksym apple_rtkit_send_message && printf '%s\n' "$tx"
	printf '%s\n' "$rx"
	[ "$1" = soc ] && ksym apple_mbox_send && printf '%s\n' "$mtx"
	return 0
}

# mailboxes prints "MAILBOX<tab>CONSUMER" for every device that uses an
# Apple mailbox, from sysfs's device links ("290408000.mbox 290400000.smc",
# "38f408000.mbox 393cc0000.nvme"): mbox_tx names the mailbox, and
# tools/linuxref uses this to file each message under its coprocessor.
mailboxes() {
	for l in /sys/bus/platform/devices/*/supplier:platform:*.mbox; do
		[ -e "$l" ] || continue
		printf '%s\t%s\n' "${l##*supplier:platform:}" "$(basename "$(dirname "$l")")"
	done
}

# drivers_of_interest are the Linux modules whose dev_dbg lines say what
# RTKit and the mailbox are doing (dynamic debug).
DYNDBG_FILES="rtkit.c mailbox.c apple-mailbox.c macsmc.c smc_core.c smc_rtkit.c apple.c"

# DYNDBG_MODULES are the same drivers by module name, for the boot command
# line: "<module>.dyndbg=+p" has no spaces (it works for built-in code too),
# whereas dyndbg="file x +p;..." does, and Omarchy's command-line tools
# split and de-duplicate by word.
DYNDBG_MODULES="apple_rtkit apple_mailbox nvme_apple macsmc"

stamp() { date +%Y%m%d-%H%M%S; }
