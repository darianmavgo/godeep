#!/bin/sh
# native.sh [-n] [-r] [-s] [-t] [-b ARGS]: the native loop without macOS.
# Build godeep for this Mac on Omarchy, put it on godeep's boot partition,
# and make the next boot (only that one) godeep.
#   -n       dry run: build and show what would change, touch nothing
#   -r       reboot when done
#   -s       safe mode (godeep.safe)
#   -t       record RTKit mailbox traffic (godeep.rtkittrace)
#   -b ARGS  more boot arguments
#
# The same as tools/godeep-partition.sh install (which needs macOS):
#   1. make image BOARD=applem1 (the godeep toolchain: make goos-godeep-goarch-arm64)
#   2. builds m1n1/boot.bin from U-Boot's (m1n1/boot.bin.uboot), with godeep
#      in place of U-Boot, as you, before anything is mounted
#   3. mounts godeep's boot partition (label "EFI - GODEE"; refuses
#      Omarchy's), keeps the previous godeep.img as godeep.img.prev, copies
#      the new image and boot.bin, unmounts
#   4. asahi-bless --next: the next boot only is godeep. Which system boots
#      after godeep's own reboot is the default boot volume (shown below).
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
repo=$(cd "$here/../.." && pwd)

DRY=0 REBOOT=0 ARGS=""
while getopts nrstb: o; do
	case $o in
	n) DRY=1 ;;
	r) REBOOT=1 ;;
	s) ARGS="$ARGS godeep.safe" ;;
	t) ARGS="$ARGS godeep.rtkittrace" ;;
	b) ARGS="$ARGS $OPTARG" ;;
	*) die "usage: native.sh [-n] [-r] [-s] [-t] [-b ARGS]" ;;
	esac
done
ARGS=$(echo $ARGS)
[ "$(id -u)" != 0 ] || die "run as yourself (it uses sudo only to mount, copy and bless)"
have asahi-bless || die "no asahi-bless"

img="$repo/bin/godeep-arm64/godeep-applem1.img"
work="$repo/bin/omarchy/native"
mkdir -p "$work"

say "--- build"
make -C "$repo" -s image BOARD=applem1 || die "build failed (toolchain: make goos-godeep-goarch-arm64)"
go build -C "$repo" -o "$work/m1n1boot" ./tools/m1n1boot || die "can't build tools/m1n1boot"

esp=$(sudo blkid -t LABEL="EFI - GODEE" -o device) || die "no partition labelled \"EFI - GODEE\""
[ "$(echo "$esp" | wc -l)" = 1 ] || die "more than one \"EFI - GODEE\": $esp"
omarchy=$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
[ "$esp" != "$omarchy" ] || die "refusing: $esp is Omarchy's boot partition"
findmnt -n "$esp" >/dev/null && die "$esp is mounted; unmount it first"

mnt=$(mktemp -d)
cleanup() { mountpoint -q "$mnt" && sudo umount "$mnt"; rmdir "$mnt" 2>/dev/null; }
trap cleanup EXIT
trap 'exit 1' INT TERM

# Read U-Boot's boot.bin (the base) from a read-only mount first.
sudo mount -o ro "$esp" "$mnt" || die "can't mount $esp"
[ -f "$mnt/m1n1/boot.bin.uboot" ] || die "$esp has no m1n1/boot.bin.uboot: set it up once from macOS (make native)"
what=$("$work/m1n1boot" -info "$mnt/m1n1/boot.bin.uboot") || die "m1n1/boot.bin.uboot isn't in the format m1n1boot knows"
case "$what" in *", U-Boot") ;; *) die "m1n1/boot.bin.uboot's payload isn't U-Boot: $what" ;; esac
cp "$mnt/m1n1/boot.bin.uboot" "$work/boot.bin.uboot"
sudo umount "$mnt"
what=$("$work/m1n1boot" -base "$work/boot.bin.uboot" -kernel "$img" -bootargs "$ARGS" -o "$work/boot.bin") || die "couldn't build m1n1/boot.bin"

say "--- install on $esp (godeep's boot partition)"
say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB, built $(date -r "$img" '+%F %T')"
say "  m1n1/boot.bin: $what"
say "  boot arguments: ${ARGS:-(none)}"
if [ "$DRY" = 1 ]; then
	say "  dry run: would copy godeep.img -> godeep.img.prev, the image -> godeep.img, boot.bin -> m1n1/boot.bin"
	say "  dry run: would run asahi-bless --next --set-boot godeep"
	say "  default boot volume: $(sudo asahi-bless --get-boot 2>&1)"
	exit 0
fi
sudo mount -o rw,sync "$esp" "$mnt" || die "can't mount $esp read-write"
[ -f "$mnt/godeep.img" ] && { sudo cp "$mnt/godeep.img" "$mnt/godeep.img.prev" || die "backup failed"; }
sudo cp "$img" "$mnt/godeep.img" || die "copy failed"
sudo cp "$work/boot.bin" "$mnt/m1n1/boot.bin" || die "copy failed: m1n1/boot.bin may be partial; rerun before rebooting"
cmp -s "$work/boot.bin" "$mnt/m1n1/boot.bin" || die "m1n1/boot.bin doesn't match after copying; rerun before rebooting"
sync
sudo umount "$mnt"
say "  installed"

say "--- next boot"
sudo asahi-bless --next --set-boot godeep --yes || die "asahi-bless failed: choose godeep in the boot picker (hold the power button)"
say "  next boot: $(sudo asahi-bless --get-boot --next 2>&1); after that: $(sudo asahi-bless --get-boot 2>&1)"
if [ "$REBOOT" = 1 ]; then
	say "rebooting into godeep in 5 s (Ctrl-C to stay)"
	sleep 5 && systemctl reboot
else
	say "reboot to run it (or rerun with -r)"
fi
