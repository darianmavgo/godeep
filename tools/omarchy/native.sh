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
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
repo=$(cd "$here/../.." && pwd)

DRY=0 REBOOT=0 OLD=0 ARGS="" KIND=latest SWITCH="" PROMOTE=0 LIST=0 DEFAULT=""
usage="usage: native.sh [-n] [-r] [-s] [-t] [-o] [-b ARGS] [-k stable|latest] [-d|-D] | -S stable|latest | -P | -l"
while getopts nrstob:k:S:PldD o; do
	case $o in
	n) DRY=1 ;;
	r) REBOOT=1 ;;
	s) ARGS="$ARGS godeep.safe" ;;
	t) ARGS="$ARGS godeep.rtkittrace" ;;
	o) OLD=1 ;;
	b) ARGS="$ARGS $OPTARG" ;;
	k) KIND=$OPTARG ;;
	S) SWITCH=$OPTARG ;;
	P) PROMOTE=1 ;;
	l) LIST=1 ;;
	d) DEFAULT=godeep ;;
	D) DEFAULT=omarchy ;;
	*) die "$usage" ;;
	esac
done
case $KIND in stable | latest) ;; *) die "-k: stable or latest, not $KIND" ;; esac
case $SWITCH in "" | stable | latest) ;; *) die "-S: stable or latest, not $SWITCH" ;; esac
ARGS=$(echo $ARGS)
[ "$(id -u)" != 0 ] || die "run as yourself (it uses sudo only to mount, copy and bless)"
have asahi-bless || die "no asahi-bless"

img="$repo/bin/godeep-arm64/godeep-applem1.img"
work="$repo/bin/omarchy/native"
mkdir -p "$work"

go build -C "$repo" -o "$work/m1n1boot" ./tools/m1n1boot || die "can't build tools/m1n1boot"

# godeep's boot partition: BOOTGODEEP1 (the Asahi installer named it "EFI - GODEE")
esp=$(sudo blkid -t LABEL=BOOTGODEEP1 -o device || sudo blkid -t LABEL="EFI - GODEE" -o device) || die "no partition labelled BOOTGODEEP1 (or \"EFI - GODEE\")"
[ "$(echo "$esp" | wc -l)" = 1 ] || die "more than one godeep boot partition: $esp"
omarchy=$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
[ "$esp" != "$omarchy" ] || die "refusing: $esp is Omarchy's boot partition"
findmnt -n "$esp" >/dev/null && die "$esp is mounted; unmount it first"
data=$(sudo blkid -t LABEL=GODEEPDATA -o device) || die "no partition labelled GODEEPDATA"
[ "$(echo "$data" | wc -l)" = 1 ] || die "more than one GODEEPDATA: $data"
datauuid=$(sudo blkid -s PARTUUID -o value "$data") || die "can't read GODEEPDATA's partition UUID"
spec="$datauuid;godeep/latest/Image.gz;godeep/latest/board.dtb;-"

mnt=$(mktemp -d)
dmnt="" # GODEEPDATA, when this script mounted it
cleanup() {
	mountpoint -q "$mnt" && sudo umount "$mnt"
	rmdir "$mnt" 2>/dev/null
	[ -n "$dmnt" ] && mountpoint -q "$dmnt" && sudo umount "$dmnt" && rmdir "$dmnt"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# datadir sets d to where GODEEPDATA is mounted, mounting it if it isn't
# (not in a subshell: cleanup must see dmnt, and die must exit).
datadir() {
	d=$(findmnt -rn -o TARGET -S "$data" | head -n 1)
	if [ -z "$d" ]; then
		dmnt=$(mktemp -d)
		sudo mount -o rw,sync "$data" "$dmnt" || die "can't mount $data"
		d=$dmnt
	fi
}

# active names the slot m1n1/boot.bin is (on the mounted boot partition).
active() {
	for k in stable latest; do
		[ -f "$mnt/godeep/$k.bin" ] && cmp -s "$mnt/godeep/$k.bin" "$mnt/m1n1/boot.bin" && { echo "$k"; return; }
	done
	echo "neither slot (an older install: the next native.sh saves it as stable)"
}

# activate SLOT copies godeep/SLOT.bin to m1n1/boot.bin and checks it.
activate() {
	sudo cp "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "copy failed: m1n1/boot.bin may be partial; rerun before rebooting"
	cmp -s "$mnt/godeep/$1.bin" "$mnt/m1n1/boot.bin" || die "m1n1/boot.bin doesn't match after copying; rerun before rebooting"
	say "  m1n1/boot.bin is now the $1 slot"
}

bless() {
	say "--- next boot"
	case $DEFAULT in
	godeep) sudo asahi-bless --set-boot godeep --yes || die "asahi-bless --set-boot godeep failed" ;;
	omarchy) sudo asahi-bless --set-boot Omarchy --yes || die "asahi-bless --set-boot Omarchy failed" ;;
	esac
	sudo asahi-bless --next --set-boot godeep --yes || die "asahi-bless failed: choose godeep in the boot picker (hold the power button)"
	say "  next boot: $(sudo asahi-bless --get-boot --next 2>&1); after that: $(sudo asahi-bless --get-boot 2>&1)"
	if [ "$REBOOT" = 1 ]; then
		say "rebooting into godeep in 5 s (Ctrl-C to stay)"
		sleep 5 && systemctl reboot
	else
		say "reboot to run it (or rerun with -r)"
	fi
}

if [ "$LIST" = 1 ]; then
	sudo mount -o ro "$esp" "$mnt" || die "can't mount $esp"
	say "boot partition $esp: m1n1/boot.bin is $(active)"
	for k in stable latest; do
		if [ -f "$mnt/godeep/$k.bin" ]; then
			say "  $k: $("$work/m1n1boot" -info "$mnt/godeep/$k.bin" 2>&1 | sed 's/^[^:]*: //')"
		else
			say "  $k: (none)"
		fi
	done
	datadir
	say "GODEEPDATA $data (PARTUUID $datauuid):"
	for k in latest latest.prev; do
		if [ -f "$d/godeep/$k/info.txt" ]; then
			say "  godeep/$k: $(tr '\n' ' ' <"$d/godeep/$k/info.txt")"
		else
			say "  godeep/$k: (none)"
		fi
	done
	exit 0
fi

if [ -n "$SWITCH" ]; then
	say "--- switch to the $SWITCH slot"
	if [ "$SWITCH" = latest ]; then
		datadir
		for f in Image.gz board.dtb; do
			[ -s "$d/godeep/latest/$f" ] || die "GODEEPDATA has no godeep/latest/$f: install a latest first (native.sh)"
		done
	fi
	sudo mount -o rw,sync "$esp" "$mnt" || die "can't mount $esp read-write"
	[ -f "$mnt/godeep/$SWITCH.bin" ] || die "$esp has no godeep/$SWITCH.bin"
	say "  was: $(active)"
	[ "$DRY" = 1 ] && { say "  dry run: would copy godeep/$SWITCH.bin to m1n1/boot.bin"; exit 0; }
	activate "$SWITCH"
	sync
	sudo umount "$mnt"
	bless
	exit 0
fi

# The base: Omarchy's m1n1/boot.bin (m1n1 + the device trees Linux boots
# with + gzipped U-Boot), unless -o; then godeep's partition's copy.
base_ok() { case "$("$work/m1n1boot" -info "$1" 2>/dev/null)" in *", U-Boot") return 0 ;; esac; return 1; }
if [ "$OLD" = 0 ]; then
	ours=$(findmnt -n -o TARGET /boot/efi 2>/dev/null || true)
	[ -n "$ours" ] || die "Omarchy's ESP isn't mounted at /boot/efi (use -o for godeep's own base)"
	sudo cat "$ours/m1n1/boot.bin" >"$work/boot.bin.uboot" || die "can't read $ours/m1n1/boot.bin"
	base_ok "$work/boot.bin.uboot" || die "Omarchy's m1n1/boot.bin doesn't end in a gzipped U-Boot (m1n1 config lines after it?); use -o"
	base_note="Omarchy's m1n1/boot.bin ($(sha256sum "$work/boot.bin.uboot" | cut -c1-12))"
else
	sudo mount -o ro "$esp" "$mnt" || die "can't mount $esp"
	[ -f "$mnt/m1n1/boot.bin.uboot" ] || die "$esp has no m1n1/boot.bin.uboot: set it up once from macOS (make native)"
	cp "$mnt/m1n1/boot.bin.uboot" "$work/boot.bin.uboot"
	sudo umount "$mnt"
	base_ok "$work/boot.bin.uboot" || die "m1n1/boot.bin.uboot's payload isn't U-Boot"
	base_note="godeep's m1n1/boot.bin.uboot (install-time m1n1 and device trees)"
fi
# m1n1 draws the godeep logo, not its built-in one (assets/logo/m1n1.logo: make logo)
logo="$repo/assets/logo/m1n1.logo"
[ -f "$logo" ] || die "no $logo (make logo)"

if [ "$PROMOTE" = 1 ]; then
	say "--- promote: the latest slot's kernel becomes the stable slot's"
	datadir
	[ -s "$d/godeep/latest/Image.gz" ] || die "GODEEPDATA has no godeep/latest/Image.gz"
	gzip -dc "$d/godeep/latest/Image.gz" >"$work/promote.img" || die "can't decompress godeep/latest/Image.gz"
	pargs=$(sed -n 's/^bootargs: //p' "$d/godeep/latest/info.txt" 2>/dev/null)
	what=$("$work/m1n1boot" -base "$work/boot.bin.uboot" -kernel "$work/promote.img" -logo "$logo" -bootargs "$pargs" -o "$work/stable.bin") || die "couldn't build godeep/stable.bin"
	say "  base: $base_note"
	say "  godeep/latest: $(tr '\n' ' ' <"$d/godeep/latest/info.txt" 2>/dev/null)"
	say "  stable.bin: $what"
	[ "$DRY" = 1 ] && { say "  dry run: would write godeep/stable.bin (godeep/stable.prev.bin keeps the old one)"; exit 0; }
	sudo mount -o rw,sync "$esp" "$mnt" || die "can't mount $esp read-write"
	sudo mkdir -p "$mnt/godeep"
	was=$(active)
	[ -f "$mnt/godeep/stable.bin" ] && { sudo cp "$mnt/godeep/stable.bin" "$mnt/godeep/stable.prev.bin" || die "backup failed"; }
	sudo cp "$work/stable.bin" "$mnt/godeep/stable.bin" && cmp -s "$work/stable.bin" "$mnt/godeep/stable.bin" || die "copy failed"
	if [ "$was" = stable ]; then
		activate stable # it booted the stable slot: it still does, the new one
	else
		say "  m1n1/boot.bin is $was, unchanged (native.sh -S stable to switch)"
	fi
	sync
	sudo umount "$mnt"
	say "  promoted"
	exit 0
fi

say "--- build"
make -C "$repo" -s image BOARD=applem1 || die "build failed (toolchain: make goos-godeep-goarch-arm64)"
say "  base: $base_note"
rev=$(git -C "$repo" describe --always --dirty 2>/dev/null || echo unknown)

if [ "$KIND" = stable ]; then
	what=$("$work/m1n1boot" -base "$work/boot.bin.uboot" -kernel "$img" -logo "$logo" -bootargs "$ARGS" -o "$work/boot.bin") || die "couldn't build m1n1/boot.bin"
	say "--- install in the stable slot on $esp (godeep's boot partition)"
	say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB, built $(date -r "$img" '+%F %T'), $rev"
	say "  godeep/stable.bin: $what"
	say "  boot arguments: ${ARGS:-(none)}"
	if [ "$DRY" = 1 ]; then
		say "  dry run: would write godeep/stable.bin (stable.prev.bin keeps the old one) and switch m1n1/boot.bin to it"
		exit 0
	fi
	sudo mount -o rw,sync "$esp" "$mnt" || die "can't mount $esp read-write"
	sudo mkdir -p "$mnt/godeep"
	[ -f "$mnt/godeep/stable.bin" ] && { sudo cp "$mnt/godeep/stable.bin" "$mnt/godeep/stable.prev.bin" || die "backup failed"; }
	sudo cp "$work/boot.bin" "$mnt/godeep/stable.bin" && cmp -s "$work/boot.bin" "$mnt/godeep/stable.bin" || die "copy failed"
	[ -f "$mnt/godeep.img" ] && { sudo cp "$mnt/godeep.img" "$mnt/godeep.img.prev" || die "backup failed"; }
	sudo cp "$img" "$mnt/godeep.img" || die "copy failed"
	activate stable
	sync
	sudo umount "$mnt"
	say "  installed"
	bless
	exit 0
fi

# latest: Image.gz + board.dtb on GODEEPDATA, a boot= boot.bin on the ESP
gzip -9 -c "$img" >"$work/Image.gz" || die "gzip failed"
compat=$(tr '\0' '\n' </proc/device-tree/compatible | head -n 1)
[ -n "$compat" ] || die "can't read this Mac's compatible from /proc/device-tree"
"$work/m1n1boot" -base "$work/boot.bin.uboot" -dtb "$compat" -o "$work/board.dtb" >/dev/null || die "the base has no $compat device tree"
what=$("$work/m1n1boot" -base "$work/boot.bin.uboot" -boot "$spec" -logo "$logo" -bootargs "$ARGS" -o "$work/latest.bin") || die "couldn't build godeep/latest.bin"
{
	echo "built: $(date -r "$img" '+%F %T')"
	echo "rev: $rev"
	echo "bootargs: $ARGS"
	echo "image: $(stat -c %s "$img") bytes, Image.gz $(stat -c %s "$work/Image.gz") bytes"
	echo "dtb: $compat"
} >"$work/info.txt"

say "--- install in the latest slot"
say "  $(basename "$img"): $(($(stat -c %s "$img") / 1024)) KB ($(($(stat -c %s "$work/Image.gz") / 1024)) KB gzipped), built $(date -r "$img" '+%F %T'), $rev"
say "  GODEEPDATA $data: godeep/latest/{Image.gz,board.dtb ($compat),info.txt}"
say "  godeep/latest.bin: $what"
say "  boot arguments: ${ARGS:-(none)}"
if [ "$DRY" = 1 ]; then
	say "  dry run: would copy them, write godeep/latest.bin and switch m1n1/boot.bin to it"
	exit 0
fi
datadir
sudo mkdir -p "$d/godeep/latest" "$d/godeep/latest.prev" || die "can't make godeep/latest on GODEEPDATA"
for f in Image.gz board.dtb info.txt; do
	[ -f "$d/godeep/latest/$f" ] && { sudo cp "$d/godeep/latest/$f" "$d/godeep/latest.prev/$f" || die "backup failed"; }
done
for f in Image.gz board.dtb info.txt; do
	sudo cp "$work/$f" "$d/godeep/latest/$f" && cmp -s "$work/$f" "$d/godeep/latest/$f" || die "copy of $f to GODEEPDATA failed"
done
sync

say "--- boot partition $esp"
sudo mount -o rw,sync "$esp" "$mnt" || die "can't mount $esp read-write"
sudo mkdir -p "$mnt/godeep"
if [ ! -f "$mnt/godeep/stable.bin" ]; then
	# the boot.bin from before slots: if it has a kernel inside, it's the known-good one
	if "$work/m1n1boot" -info "$mnt/m1n1/boot.bin" 2>/dev/null | grep -q ", godeep$"; then
		sudo cp "$mnt/m1n1/boot.bin" "$mnt/godeep/stable.bin" || die "couldn't save the current boot.bin as the stable slot"
		say "  saved the current m1n1/boot.bin as the stable slot (godeep/stable.bin)"
	else
		warn "no stable slot: the current m1n1/boot.bin isn't an embedded godeep (native.sh -k stable makes one)"
	fi
fi
sudo cp "$work/latest.bin" "$mnt/godeep/latest.bin" && cmp -s "$work/latest.bin" "$mnt/godeep/latest.bin" || die "copy of latest.bin failed"
activate latest
sync
sudo umount "$mnt"
say "  installed"
bless
