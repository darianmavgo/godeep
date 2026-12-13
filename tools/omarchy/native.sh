#!/bin/sh
# native.sh [-n] [-r] [-s] [-t] [-o] [-b ARGS] [-k stable|latest]
# native.sh -S stable|latest | -P | -l
#
# The native loop without macOS: build godeep for this Mac on Omarchy, put
# it in one of godeep's two boot slots, and make the next boot (only that
# one) godeep.
#
# Slots (docs/mac/DevStation.md). m1n1/boot.bin on godeep's boot partition
# (FAT label BOOTGODEEP1, GPT name bootgodeep1; "EFI - GODEE" before
# 2026-12-03) is one of two files kept beside it:
#   stable  godeep/stable.bin on the boot partition: m1n1 with the kernel
#           inside (the way every boot worked before 2026-12-03)
#   latest  godeep/latest.bin on the boot partition: m1n1 with a "boot="
#           line and no kernel; m1n1 loads godeep/latest/Image.gz and
#           godeep/latest/board.dtb from GODEEPDATA (Omarchy's m1n1,
#           src/boot_storage.c). A new latest is files on GODEEPDATA only,
#           which godeep can write itself (the dev station pushes them).
#           If m1n1 can't load them it waits on USB-C (its proxy) instead
#           of booting: hold the power button, boot Omarchy, native.sh -S stable.
#
#   (none)   build, install in the latest slot and switch to it (the first
#            time, the embedded boot.bin there becomes the stable slot)
#   -k stable build and install in the stable slot instead, and switch to it
#   -S SLOT  switch to SLOT (stable or latest), no build
#   -P       promote: the latest slot's kernel becomes the stable slot's
#            (no switch)
#   -l       list the slots
#   -d       make godeep the default boot, not only the next one, so
#            godeep's own reboot (after the dev station pushes a kernel)
#            comes back to godeep. The boot picker (hold the power button)
#            still reaches Omarchy; -D makes Omarchy the default again.
#   -n       dry run: build and show what would change, touch nothing
#   -r       reboot when done
#   -s       safe mode (godeep.safe)
#   -t       record RTKit mailbox traffic (godeep.rtkittrace)
#   -o       old base: build boot.bin from godeep's own m1n1/boot.bin.uboot
#            (the m1n1 and device trees from install time) instead of
#            Omarchy's
#   -b ARGS  more boot arguments (they go in the slot's boot.bin)
#
# Steps:
#   1. make image BOARD=applem1 (the godeep toolchain: make goos-godeep-goarch-arm64)
#   2. builds the slot's boot.bin from the one Omarchy boots with (its
#      ESP's m1n1/boot.bin: the same m1n1 and the current kernel's device
#      trees, so godeep sees the devices Linux sees), with godeep (stable)
#      or a boot= line (latest) in place of U-Boot. -o uses godeep's
#      partition's m1n1/boot.bin.uboot instead.
#   3. latest: copies Image.gz, board.dtb and info.txt to GODEEPDATA
#      godeep/latest/ (the previous ones to godeep/latest.prev/)
#   4. mounts godeep's boot partition (refuses Omarchy's), writes the
#      slot's file and m1n1/boot.bin, unmounts
#   5. asahi-bless --next: the next boot only is godeep. Which system boots
#      after godeep's own reboot is the default boot volume (shown below).
#
# No password: run `sudo tools/omarchy/nosudo.sh` once. It mounts both
# godeep partitions as you through /etc/fstab (/mnt/godeepdata, and
# /mnt/bootgodeep1 on demand) and allows passwordless sudo for only
# asahi-bless and reading Omarchy's /boot/efi/m1n1/boot.bin.
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
repo=$(cd "$here/../.." && pwd)

DRY=0 REBOOT=0 OLD=0 ARGS="" KIND="${SLOT:-latest}" KIND_SET=0 SWITCH="" PROMOTE=0 LIST=0 DEFAULT=""
usage="usage: native.sh [-n] [-r] [-s] [-t] [-o] [-b ARGS] [-k stable|latest|a|b|next] [-d|-D] | -S stable|latest|a|b | -P | -l"
while getopts nrstob:k:S:PldD o; do
	case $o in
	n) DRY=1 ;;
	r) REBOOT=1 ;;
	s) ARGS="$ARGS godeep.safe" ;;
	t) ARGS="$ARGS godeep.rtkittrace" ;;
	o) OLD=1 ;;
	b) ARGS="$ARGS $OPTARG" ;;
	k) KIND=$OPTARG; KIND_SET=1 ;;
	S) SWITCH=$OPTARG ;;
	P) PROMOTE=1 ;;
	l) LIST=1 ;;
	d) DEFAULT=godeep ;;
	D) DEFAULT=omarchy ;;
	*) die "$usage" ;;
	esac
done
case $KIND in stable | latest | a | b | slot-a | slot-b | next) ;; *) die "-k: stable, latest, a, b, or next, not $KIND" ;; esac
case $SWITCH in "" | stable | latest | a | b | slot-a | slot-b) ;; *) die "-S: stable, latest, a, or b, not $SWITCH" ;; esac
ARGS=$(echo $ARGS)
[ "$(id -u)" != 0 ] || die "run as yourself, not root"
have asahi-bless || die "no asahi-bless"
mnt=/mnt/bootgodeep1   # godeep's boot partition (fstab: noauto, user)
dataroot=/mnt/godeepdata # GODEEPDATA (fstab: user, owned by you)
grep -q '^[^#]*[[:space:]]/mnt/bootgodeep1[[:space:]]' /etc/fstab && sudo -n -l /usr/bin/asahi-bless >/dev/null 2>&1 ||
	die "one-time setup needed (then no password): sudo tools/omarchy/nosudo.sh"

img="$repo/bin/godeep-arm64/godeep-applem1.img"
work="$repo/bin/omarchy/native"
mkdir -p "$work"

# m1n1boot and wifinet are godeep subcommands (cmd/godeep), not programs of their own
go build -C "$repo" -o "$work/godeep" ./cmd/godeep || die "can't build godeep (for godeep m1n1boot)"

# godeep's boot partition: BOOTGODEEP1 (the Asahi installer named it "EFI - GODEE")
[ -e /dev/disk/by-label/BOOTGODEEP1 ] || die "no partition labelled BOOTGODEEP1"
esp=$(readlink -f /dev/disk/by-label/BOOTGODEEP1)
omarchy=$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
[ "$esp" != "$omarchy" ] || die "refusing: $esp is Omarchy's boot partition"
if findmnt -n "$esp" >/dev/null; then
	[ "$(findmnt -n -o TARGET "$esp")" = "$mnt" ] && umount "$mnt" || die "$esp is mounted; unmount it first"
fi
[ -e /dev/disk/by-label/GODEEPDATA ] || die "no partition labelled GODEEPDATA"
data=$(readlink -f /dev/disk/by-label/GODEEPDATA)
datauuid=$(lsblk -dno PARTUUID "$data") && [ -n "$datauuid" ] || die "can't read GODEEPDATA's partition UUID"
spec="$datauuid;godeep/latest/Image.gz;godeep/latest/board.dtb;-"

dmnt="" # GODEEPDATA, when this script mounted it
cleanup() {
	mountpoint -q "$mnt" && umount "$mnt"
	[ -n "$dmnt" ] && mountpoint -q "$dmnt" && umount "$dmnt"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# datadir sets d to where GODEEPDATA is mounted, mounting it if it isn't
# (not in a subshell: cleanup must see dmnt, and die must exit).
datadir() {
	d=$dataroot
	if ! mountpoint -q "$d"; then
		mount "$d" || die "can't mount GODEEPDATA at $d"
		dmnt=$d
	fi
	[ -w "$d" ] || die "$d isn't writable by you: rerun sudo tools/omarchy/nosudo.sh"
}

# active names the slot m1n1/boot.bin is (on the mounted boot partition).
active() {
	for k in slot-a slot-b stable latest; do
		[ -f "$mnt/godeep/$k.bin" ] && cmp -s "$mnt/godeep/$k.bin" "$mnt/m1n1/boot.bin" && { echo "$k"; return; }
	done
	echo "neither slot (an older install: the next native.sh saves it as stable)"
}

# activate SLOT copies godeep/SLOT.bin to m1n1/boot.bin and checks it.
activate() {
	cp "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "copy failed: m1n1/boot.bin may be partial; rerun before rebooting"
	cmp -s "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "m1n1/boot.bin doesn't match after copying; rerun before rebooting"
	say "  m1n1/boot.bin is now the $1 slot"
}

bless() {
	say "--- next boot"
	case $DEFAULT in
	godeep) sudo -n asahi-bless --set-boot godeep --yes || die "asahi-bless --set-boot godeep failed" ;;
	omarchy) sudo -n asahi-bless --set-boot Omarchy --yes || die "asahi-bless --set-boot Omarchy failed" ;;
	esac
	sudo -n asahi-bless --next --set-boot godeep --yes || die "asahi-bless failed: choose godeep in the boot picker (hold the power button)"
	say "  next boot: $(sudo -n asahi-bless --get-boot --next 2>&1); after that: $(sudo -n asahi-bless --get-boot 2>&1)"
	if [ "$REBOOT" = 1 ]; then
		say "rebooting into godeep in 5 s (Ctrl-C to stay)"
		sleep 5 && systemctl reboot
	else
		say "reboot to run it (or rerun with -r)"
	fi
}

if [ "$LIST" = 1 ]; then
	mount "$mnt" || die "can't mount $esp at $mnt"
	say "boot partition $esp: m1n1/boot.bin is $(active)"
	for k in slot-a slot-b stable latest; do
		if [ -f "$mnt/godeep/$k.bin" ]; then
			say "  $k: $("$work/godeep" m1n1boot -info "$mnt/godeep/$k.bin" 2>&1 | sed 's/^[^:]*: //')"
		else
			say "  $k: (none)"
		fi
	done
	datadir
	say "GODEEPDATA $data (PARTUUID $datauuid):"
	for k in slot-a slot-b latest latest.prev; do
		if [ -f "$d/godeep/$k/info.txt" ]; then
			say "  godeep/$k: $(tr '\n' ' ' <"$d/godeep/$k/info.txt")"
		else
			say "  godeep/$k: (none)"
		fi
	done
	exit 0
fi

if [ -n "$SWITCH" ]; then
	case $SWITCH in
	a | slot-a)
		SW_BIN="slot-a"
		SW_DIR="slot-a"
		;;
	b | slot-b)
		SW_BIN="slot-b"
		SW_DIR="slot-b"
		;;
	*)
		SW_BIN="$SWITCH"
		SW_DIR="$SWITCH"
		;;
	esac
	say "--- switch to the $SW_BIN slot"
	if [ "$SW_BIN" = latest ] || [ "$SW_BIN" = slot-a ] || [ "$SW_BIN" = slot-b ]; then
		datadir
		for f in Image.gz board.dtb; do
			[ -s "$d/godeep/$SW_DIR/$f" ] || die "GODEEPDATA has no godeep/$SW_DIR/$f"
		done
	fi
	mount "$mnt" || die "can't mount $esp at $mnt"
	[ -f "$mnt/godeep/$SW_BIN.bin" ] || die "$esp has no godeep/$SW_BIN.bin"
	say "  was: $(active)"
	[ "$DRY" = 1 ] && { say "  dry run: would copy godeep/$SW_BIN.bin to m1n1/boot.bin"; exit 0; }
	activate "$SW_BIN"
	sync
	umount "$mnt"
	bless
	exit 0
fi

# The base: Omarchy's m1n1/boot.bin (m1n1 + the device trees Linux boots
# with + gzipped U-Boot), unless -o; then godeep's partition's copy.
base_ok() { case "$("$work/godeep" m1n1boot -info "$1" 2>/dev/null)" in *", U-Boot") return 0 ;; esac; return 1; }
if [ "$OLD" = 0 ]; then
	ours=$(findmnt -n -o TARGET /boot/efi 2>/dev/null || true)
	[ -n "$ours" ] || die "Omarchy's ESP isn't mounted at /boot/efi (use -o for godeep's own base)"
	[ "$ours" = /boot/efi ] || die "Omarchy's ESP is at $ours, not /boot/efi (the sudo rule names /boot/efi)"
	sudo -n cat /boot/efi/m1n1/boot.bin >"$work/boot.bin.uboot" || die "can't read /boot/efi/m1n1/boot.bin (sudo tools/omarchy/nosudo.sh)"
	base_ok "$work/boot.bin.uboot" || die "Omarchy's m1n1/boot.bin doesn't end in a gzipped U-Boot (m1n1 config lines after it?); use -o"
	base_note="Omarchy's m1n1/boot.bin ($(sha256sum "$work/boot.bin.uboot" | cut -c1-12))"
else
	mount "$mnt" || die "can't mount $esp at $mnt"
	[ -f "$mnt/m1n1/boot.bin.uboot" ] || die "$esp has no m1n1/boot.bin.uboot: set it up once from macOS (make native)"
	cp "$mnt/m1n1/boot.bin.uboot" "$work/boot.bin.uboot"
	umount "$mnt"
	base_ok "$work/boot.bin.uboot" || die "m1n1/boot.bin.uboot's payload isn't U-Boot"
	base_note="godeep's m1n1/boot.bin.uboot (install-time m1n1 and device trees)"
fi
# m1n1 draws the godeep logo, not its built-in one (make logo). The logo says
# which slot booted: the plain gopher on stable (the godeep that booted
# before), the gopher in a lab coat on the dev slots (latest, slot-a,
# slot-b: the build under test).
logo="$repo/assets/logo/m1n1.logo"
devlogo="$repo/assets/logo/m1n1-dev.logo"
gobootlogo="$repo/assets/logo/goboot.logo"
[ -f "$logo" ] || die "no $logo (make logo)"
[ -f "$devlogo" ] || die "no $devlogo (make logo)"

if [ "$PROMOTE" = 1 ]; then
	say "--- promote: the latest slot's kernel becomes the stable slot's"
	datadir
	[ -s "$d/godeep/latest/Image.gz" ] || die "GODEEPDATA has no godeep/latest/Image.gz"
	gzip -dc "$d/godeep/latest/Image.gz" >"$work/promote.img" || die "can't decompress godeep/latest/Image.gz"
	pargs=$(sed -n 's/^bootargs: //p' "$d/godeep/latest/info.txt" 2>/dev/null)
	what=$("$work/godeep" m1n1boot -base "$work/boot.bin.uboot" -kernel "$work/promote.img" -logo "$logo" -bootargs "$pargs" -o "$work/stable.bin") || die "couldn't build godeep/stable.bin"
	say "  base: $base_note"
	say "  godeep/latest: $(tr '\n' ' ' <"$d/godeep/latest/info.txt" 2>/dev/null)"
	say "  stable.bin: $what"
	[ "$DRY" = 1 ] && { say "  dry run: would write godeep/stable.bin (godeep/stable.prev.bin keeps the old one)"; exit 0; }
	mount "$mnt" || die "can't mount $esp at $mnt"
	mkdir -p "$mnt/godeep"
	was=$(active)
	[ -f "$mnt/godeep/stable.bin" ] && { cp "$mnt/godeep/stable.bin" "$mnt/godeep/stable.prev.bin" || die "backup failed"; }
	cp "$work/stable.bin" "$mnt/godeep/stable.bin" && cmp -s "$work/stable.bin" "$mnt/godeep/stable.bin" || die "copy failed"
	if [ "$was" = stable ]; then
		activate stable # it booted the stable slot: it still does, the new one
	else
		say "  m1n1/boot.bin is $was, unchanged (native.sh -S stable to switch)"
	fi
	sync
	umount "$mnt"
	say "  promoted"
	exit 0
fi

say "--- build"
make -C "$repo" -s image BOARD=applem1 || die "build failed (toolchain: make goos-godeep-goarch-arm64)"
say "  base: $base_note"
rev=$(git -C "$repo" describe --always --dirty 2>/dev/null || echo unknown)

if [ "$KIND" = stable ]; then
	what=$("$work/godeep" m1n1boot -base "$work/boot.bin.uboot" -kernel "$img" -logo "$logo" -bootargs "$ARGS" -o "$work/boot.bin") || die "couldn't build m1n1/boot.bin"
	say "--- install in the stable slot on $esp (godeep's boot partition)"
	say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB, built $(date -r "$img" '+%F %T'), $rev"
	say "  godeep/stable.bin: $what"
	say "  boot arguments: ${ARGS:-(none)}"
	if [ "$DRY" = 1 ]; then
		say "  dry run: would write godeep/stable.bin (stable.prev.bin keeps the old one) and switch m1n1/boot.bin to it"
		exit 0
	fi
	mount "$mnt" || die "can't mount $esp at $mnt"
	mkdir -p "$mnt/godeep"
	[ -f "$mnt/godeep/stable.bin" ] && { cp "$mnt/godeep/stable.bin" "$mnt/godeep/stable.prev.bin" || die "backup failed"; }
	cp "$work/boot.bin" "$mnt/godeep/stable.bin" && cmp -s "$work/boot.bin" "$mnt/godeep/stable.bin" || die "copy failed"
	[ -f "$mnt/godeep.img" ] && { cp "$mnt/godeep.img" "$mnt/godeep.img.prev" || die "backup failed"; }
	cp "$img" "$mnt/godeep.img" || die "copy failed"
	activate stable
	sync
	umount "$mnt"
	say "  installed"
	bless
	exit 0
fi

if [ "$KIND_SET" = 0 ] && [ -z "${SLOT:-}" ]; then
	mount "$mnt" || die "can't mount $esp at $mnt"
	cur_active=$(active)
	umount "$mnt"
	case $cur_active in
	slot-a) KIND=b ;;
	slot-b) KIND=a ;;
	esac
fi
if [ "$KIND" = next ]; then
	mount "$mnt" || die "can't mount $esp at $mnt"
	cur_active=$(active)
	umount "$mnt"
	if [ "$cur_active" = slot-a ]; then
		KIND=b
	else
		KIND=a
	fi
fi

# Resolve slot-a / slot-b ring targets (or default latest).
TARGET_DIR="latest"
TARGET_BIN="latest"
SLOT_ARGS="$ARGS"
case $KIND in
a | slot-a)
	TARGET_DIR="slot-a"
	TARGET_BIN="slot-a"
	spec="$datauuid;godeep/slot-a/Image.gz;godeep/slot-a/board.dtb;-"
	SLOT_ARGS=$(echo "$ARGS godeep.slot=a")
	;;
b | slot-b)
	TARGET_DIR="slot-b"
	TARGET_BIN="slot-b"
	spec="$datauuid;godeep/slot-b/Image.gz;godeep/slot-b/board.dtb;-"
	SLOT_ARGS=$(echo "$ARGS godeep.slot=b")
	;;
esac

# latest / slot-a / slot-b: Image.gz + board.dtb on GODEEPDATA, boot= boot.bin on ESP
gzip -9 -c "$img" >"$work/Image.gz" || die "gzip failed"
compat=$(tr '\0' '\n' </proc/device-tree/compatible | head -n 1)
[ -n "$compat" ] || die "can't read this Mac's compatible from /proc/device-tree"
"$work/godeep" m1n1boot -base "$work/boot.bin.uboot" -dtb "$compat" -o "$work/board.dtb" >/dev/null || die "the base has no $compat device tree"
slotlogo="$devlogo"
if [ -n "${GOBOOT_BIN:-}" ]; then
	[ -f "$gobootlogo" ] || die "no $gobootlogo (make logo)"
	slotlogo="$gobootlogo"
fi
what=$("$work/godeep" m1n1boot -base "$work/boot.bin.uboot" -boot "$spec" -logo "$slotlogo" -bootargs "$SLOT_ARGS" -o "$work/$TARGET_BIN.bin") || die "couldn't build godeep/$TARGET_BIN.bin"
if [ -n "${GOBOOT_BIN:-}" ]; then
	# make install goboot: GoBoot in m1n1's place, the same payloads
	# (cmd/goboot/README.md, step A). The stable slot stays m1n1.
	"$work/godeep" goboot rebase -goboot "$GOBOOT_BIN" -o "$work/$TARGET_BIN.goboot.bin" "$work/$TARGET_BIN.bin" || die "couldn't put GoBoot in godeep/$TARGET_BIN.bin"
	mv "$work/$TARGET_BIN.goboot.bin" "$work/$TARGET_BIN.bin"
	what="GoBoot in m1n1's place; $what"
fi
{
	echo "built: $(date -r "$img" '+%F %T')"
	echo "rev: $rev"
	echo "bootargs: $SLOT_ARGS"
	echo "image: $(stat -c %s "$img") bytes, Image.gz $(stat -c %s "$work/Image.gz") bytes"
	echo "dtb: $compat"
} >"$work/info.txt"

say "--- install in the $TARGET_BIN slot"
say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB ($(($(stat -c %s "$work/Image.gz") / 1024)) KB gzipped), built $(date -r "$img" '+%F %T'), $rev"
say "  GODEEPDATA $data: godeep/$TARGET_DIR/{Image.gz,board.dtb ($compat),info.txt}"
say "  godeep/$TARGET_BIN.bin: $what"
say "  boot arguments: ${SLOT_ARGS:-(none)}"
if [ "$DRY" = 1 ]; then
	say "  dry run: would copy them, write godeep/$TARGET_BIN.bin and switch m1n1/boot.bin to it"
	exit 0
fi
datadir
mkdir -p "$d/godeep/$TARGET_DIR" "$d/godeep/latest.prev" || die "can't make godeep/$TARGET_DIR on GODEEPDATA"
if [ "$TARGET_DIR" = latest ]; then
	for f in Image.gz board.dtb info.txt; do
		[ -f "$d/godeep/latest/$f" ] && { cp "$d/godeep/latest/$f" "$d/godeep/latest.prev/$f" || die "backup failed"; }
	done
fi
for f in Image.gz board.dtb info.txt; do
	cp "$work/$f" "$d/godeep/$TARGET_DIR/$f" && cmp -s "$work/$f" "$d/godeep/$TARGET_DIR/$f" || die "copy of $f to GODEEPDATA failed"
done
# the Wi-Fi network Omarchy is on goes into godeep.db (wifi_networks), so
# the next boot's `wifi auto` joins it (WIFI=0 skips)
if [ "${WIFI:-1}" = 1 ]; then
	if "$work/godeep" wifinet -data "$d"; then
		say "  Wi-Fi: saved in $d/godeep/godeep.db (wifi_networks); godeep joins it at boot"
	else
		warn "Wi-Fi network not saved in godeep.db (tools/wifinet failed): godeep won't join Wi-Fi at boot"
	fi
fi
sync

say "--- boot partition $esp"
mount "$mnt" || die "can't mount $esp at $mnt"
mkdir -p "$mnt/godeep"
if [ ! -f "$mnt/godeep/stable.bin" ]; then
	# the boot.bin from before slots: if it has a kernel inside, it's the known-good one
	if "$work/godeep" m1n1boot -info "$mnt/m1n1/boot.bin" 2>/dev/null | grep -q ", godeep$"; then
		cp "$mnt/m1n1/boot.bin" "$mnt/godeep/stable.bin" || die "couldn't save the current boot.bin as the stable slot"
		say "  saved the current m1n1/boot.bin as the stable slot (godeep/stable.bin)"
	else
		warn "no stable slot: the current m1n1/boot.bin isn't an embedded godeep (native.sh -k stable makes one)"
	fi
fi
cp "$work/$TARGET_BIN.bin" "$mnt/godeep/$TARGET_BIN.bin" && cmp -s "$work/$TARGET_BIN.bin" "$mnt/godeep/$TARGET_BIN.bin" || die "copy of $TARGET_BIN.bin failed"
activate "$TARGET_BIN"
sync
umount "$mnt"
say "  installed"
bless
