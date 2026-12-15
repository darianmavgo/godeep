#!/bin/sh
# native.sh [-n] [-r] [-s] [-t] [-b ARGS] [-k stable|latest|a|b|next] [-d|-D]
# native.sh -S stable|latest|a|b | -P | -l
#
# The native loop without macOS: build godeep and GoBoot for this Mac on
# Omarchy, put them in one of godeep's boot slots, and make the next boot
# (only that one) godeep. Zero dependency on m1n1 or Omarchy's /boot/efi.
#
# Slots (docs/mac/DevStation.md). GoBoot stage 1 (in the godeep APFS stub)
# chainloads m1n1/boot.bin from godeep's boot partition (FAT label BOOTGODEEP1,
# GPT name bootgodeep1); m1n1/boot.bin is kept as the on-disk filename so
# existing stage 1 keeps booting without re-running kmutil in 1TR, while its
# contents are 100% GoBoot stage 2:
#   stable  godeep/stable.bin on BOOTGODEEP1: GoBoot with the kernel embedded
#           inside (and its compiled-in apple,j316s DTB and logo)
#   latest  godeep/latest.bin on BOOTGODEEP1: GoBoot with a "boot=" line and
#           no embedded kernel; GoBoot loads godeep/latest/Image.gz from
#           GODEEPDATA and uses its compiled-in apple,j316s DTB
#   slot-a / slot-b: A/B ring slots on GODEEPDATA + BOOTGODEEP1
#
#   (none)   build, install in the latest slot (or opposite A/B ring slot)
#            and switch to it
#   -k SLOT  build and install in SLOT (stable, latest, a, b, next)
#   -S SLOT  switch to SLOT (stable, latest, a, b), no build
#   -P       promote: the latest slot's kernel becomes the stable slot's
#            (no switch)
#   -l       list the slots
#   -d       make godeep the default boot, not only the next one
#   -D       make Omarchy the default boot again
#   -n       dry run: build and show what would change, touch nothing
#   -r       reboot when done
#   -s       safe mode (godeep.safe)
#   -t       record RTKit mailbox traffic (godeep.rtkittrace)
#   -b ARGS  more boot arguments (they go in the slot's boot.bin)
#
# No password: run `sudo tools/omarchy/nosudo.sh` once. It mounts both
# godeep partitions as you through /etc/fstab (/mnt/godeepdata, and
# /mnt/bootgodeep1 on demand) and allows passwordless sudo for asahi-bless.
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
repo=$(cd "$here/../.." && pwd)

DRY=0 REBOOT=0 ARGS="" KIND="${SLOT:-latest}" KIND_SET=0 SWITCH="" PROMOTE=0 LIST=0 DEFAULT=""
usage="usage: native.sh [-n] [-r] [-s] [-t] [-b ARGS] [-k stable|latest|a|b|next] [-d|-D] | -S stable|latest|a|b | -P | -l"
while getopts nrstob:k:S:PldD o; do
	case $o in
	n) DRY=1 ;;
	r) REBOOT=1 ;;
	s) ARGS="$ARGS godeep.safe" ;;
	t) ARGS="$ARGS godeep.rtkittrace" ;;
	o) ;; # legacy flag ignored (GoBoot has no m1n1 base)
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
builtin_dtb="$repo/assets/dtb/j316s.dtb"
work="$repo/bin/omarchy/native"
mkdir -p "$work"

# goboot and wifinet are godeep subcommands (cmd/godeep), not programs of their own
go build -C "$repo" -o "$work/godeep" ./cmd/godeep || die "can't build godeep (for godeep goboot)"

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
spec="$datauuid;godeep/latest/Image.gz;-;-"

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
# m1n1/boot.bin is the chainload path registered in GoBoot stage 1.
active() {
	for k in slot-a slot-b stable latest; do
		[ -f "$mnt/godeep/$k.bin" ] && cmp -s "$mnt/godeep/$k.bin" "$mnt/m1n1/boot.bin" && { echo "$k"; return; }
	done
	echo "neither slot (an older install: the next native.sh saves it as stable)"
}

# activate SLOT copies godeep/SLOT.bin to m1n1/boot.bin and checks it.
activate() {
	mkdir -p "$mnt/m1n1"
	cp "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "copy failed: m1n1/boot.bin may be partial; rerun before rebooting"
	cmp -s "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "m1n1/boot.bin doesn't match after copying; rerun before rebooting"
	say "  stage-2 loader (m1n1/boot.bin) is now the $1 slot"
}

ensure_goboot() {
	if [ -z "${GOBOOT_BIN:-}" ] || [ ! -f "$GOBOOT_BIN" ]; then
		# GOBOOT_LOADER=1: goboot.bin only. The kernel image is built above.
		make -C "$repo" -s goboot GOBOOT_LOADER=1 || die "GoBoot build failed (toolchain: make goos-godeep-goarch-arm64)"
		GOBOOT_BIN="$repo/bin/goboot/goboot.bin"
	fi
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
	say "boot partition $esp: active stage-2 slot is $(active)"
	for k in slot-a slot-b stable latest; do
		if [ -f "$mnt/godeep/$k.bin" ]; then
			say "  $k: $("$work/godeep" goboot info -short "$mnt/godeep/$k.bin" 2>&1 | sed 's/^[^:]*: //')"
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
		[ -s "$d/godeep/$SW_DIR/Image.gz" ] || die "GODEEPDATA has no godeep/$SW_DIR/Image.gz"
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

if [ "$PROMOTE" = 1 ]; then
	say "--- promote: the latest slot's kernel becomes the stable slot's (GoBoot)"
	ensure_goboot
	datadir
	[ -s "$d/godeep/latest/Image.gz" ] || die "GODEEPDATA has no godeep/latest/Image.gz"
	gzip -dc "$d/godeep/latest/Image.gz" >"$work/promote.img" || die "can't decompress godeep/latest/Image.gz"
	pargs=$(sed -n 's/^bootargs: //p' "$d/godeep/latest/info.txt" 2>/dev/null)
	what=$("$work/godeep" goboot pack -goboot "$GOBOOT_BIN" -kernel "$work/promote.img" -bootargs "$pargs" -o "$work/stable.bin") || die "couldn't pack godeep/stable.bin"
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
		say "  active slot is $was, unchanged (native.sh -S stable to switch)"
	fi
	sync
	umount "$mnt"
	say "  promoted"
	exit 0
fi

if [ "${SKIP_IMAGE_BUILD:-0}" != 1 ] || [ ! -f "$img" ]; then
	say "--- build"
	make -C "$repo" -s image BOARD=applem1 || die "build failed (toolchain: make goos-godeep-goarch-arm64)"
fi
ensure_goboot
rev=$(git -C "$repo" describe --always --dirty 2>/dev/null || echo unknown)

if [ "$KIND" = stable ]; then
	what=$("$work/godeep" goboot pack -goboot "$GOBOOT_BIN" -kernel "$img" -bootargs "$ARGS" -o "$work/boot.bin") || die "couldn't pack godeep/stable.bin"
	say "--- install in the stable slot on $esp (GoBoot embedded kernel)"
	say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB, built $(date -r "$img" '+%F %T'), $rev"
	say "  godeep/stable.bin: $what"
	say "  boot arguments: ${ARGS:-(none)}"
	if [ "$DRY" = 1 ]; then
		say "  dry run: would write godeep/stable.bin (stable.prev.bin keeps the old one) and activate it"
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
	spec="$datauuid;godeep/slot-a/Image.gz;-;-"
	SLOT_ARGS=$(echo "$ARGS godeep.slot=a")
	;;
b | slot-b)
	TARGET_DIR="slot-b"
	TARGET_BIN="slot-b"
	spec="$datauuid;godeep/slot-b/Image.gz;-;-"
	SLOT_ARGS=$(echo "$ARGS godeep.slot=b")
	;;
esac

# latest / slot-a / slot-b: Image.gz (+ board.dtb copy) on GODEEPDATA,
# self-contained GoBoot boot= image on BOOTGODEEP1 (uses GoBoot's built-in DTB & logo).
[ -f "$builtin_dtb" ] || die "no $builtin_dtb"
gzip -9 -c "$img" >"$work/Image.gz" || die "gzip failed"
cp "$builtin_dtb" "$work/board.dtb" || die "copy board.dtb failed"
what=$("$work/godeep" goboot pack -goboot "$GOBOOT_BIN" -boot "$spec" -bootargs "$SLOT_ARGS" -o "$work/$TARGET_BIN.bin") || die "couldn't pack godeep/$TARGET_BIN.bin"
{
	echo "built: $(date -r "$img" '+%F %T')"
	echo "rev: $rev"
	echo "bootargs: $SLOT_ARGS"
	echo "image: $(stat -c %s "$img") bytes, Image.gz $(stat -c %s "$work/Image.gz") bytes"
	echo "dtb: apple,j316s (built into GoBoot)"
} >"$work/info.txt"

say "--- install in the $TARGET_BIN slot (GoBoot)"
say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB ($(($(stat -c %s "$work/Image.gz") / 1024)) KB gzipped), built $(date -r "$img" '+%F %T'), $rev"
say "  GODEEPDATA $data: godeep/$TARGET_DIR/{Image.gz,board.dtb,info.txt}"
say "  godeep/$TARGET_BIN.bin: $what"
say "  boot arguments: ${SLOT_ARGS:-(none)}"
if [ "$DRY" = 1 ]; then
	say "  dry run: would copy them, write godeep/$TARGET_BIN.bin and activate it"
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
	if "$work/godeep" goboot info -short "$mnt/m1n1/boot.bin" 2>/dev/null | grep -q "embedded kernel"; then
		cp "$mnt/m1n1/boot.bin" "$mnt/godeep/stable.bin" || die "couldn't save the current boot.bin as the stable slot"
		say "  saved the current boot.bin as the stable slot (godeep/stable.bin)"
	else
		warn "no stable slot: run native.sh -k stable to create one"
	fi
fi
cp "$work/$TARGET_BIN.bin" "$mnt/godeep/$TARGET_BIN.bin" && cmp -s "$work/$TARGET_BIN.bin" "$mnt/godeep/$TARGET_BIN.bin" || die "copy of $TARGET_BIN.bin failed"
activate "$TARGET_BIN"
sync
umount "$mnt"
say "  installed"
bless
