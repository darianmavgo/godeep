#!/bin/sh
# GoBoot as stage 1 (cmd/goboot/README.md, step B). Written to
# GODEEPDATA:goboot/ by `make goboot-stage1`; run it in the godeep stub's
# recoveryOS (1TR), from the folder it is in:
#
#   sh /Volumes/GODEEPDATA/goboot/stage1.sh        # register GoBoot
#   sh /Volumes/GODEEPDATA/goboot/stage1.sh undo   # Asahi's m1n1 stage 1 again
#
# It runs the command the Asahi installer's step2.sh runs, with GoBoot's
# file in place of m1n1's. kmutil asks for the Mac owner's password.

set -e
cd "$(dirname "$0")"

STUB=/Volumes/godeep
RES="$STUB/Finish Installation.app/Contents/Resources"

case "$1" in
"")
	FILE="$PWD/goboot-stage1.bin"
	WHAT="GoBoot"
	;;
undo)
	FILE="$PWD/asahi-stage1.bin"
	[ -f "$FILE" ] || FILE="$RES/boot.bin"
	WHAT="Asahi's m1n1"
	;;
*)
	echo "usage: sh stage1.sh [undo]" >&2
	exit 2
	;;
esac

if [ ! -f "$RES/step2.sh" ]; then
	diskutil mount godeep || true
fi
if [ ! -f "$RES/step2.sh" ]; then
	echo "$STUB isn't mounted (no $RES/step2.sh): run 'diskutil mount godeep' first" >&2
	exit 1
fi
if [ ! -f "$FILE" ]; then
	echo "$FILE is missing: run 'make goboot-stage1' on macOS or Omarchy" >&2
	exit 1
fi
VGID=$(sed -n 's/^VGID="\(.*\)"$/\1/p' "$RES/step2.sh")
PREBOOT=$(sed -n 's/^PREBOOT="\(.*\)"$/\1/p' "$RES/step2.sh")

bputil -d -v "$VGID" >/tmp/bp.txt
if ! grep -q ': Paired' /tmp/bp.txt || ! grep -q 'one true recoveryOS' /tmp/bp.txt; then
	echo "This isn't the godeep stub's recoveryOS in 1TR mode, so kmutil would refuse."
	echo "Run the stub's own step 2 script once; it fixes that and shuts down:"
	echo "  sh '$RES/step2.sh'"
	echo "Then hold the power button from off until 'Loading startup options', pick godeep, Options, and run this again."
	exit 1
fi

if [ -e "/System/Volumes/iSCPreboot/$VGID/boot" ]; then
	# step2.sh's workaround for kmutil on an external volume.
	diskutil mount "$PREBOOT"
	preboot="$(diskutil info "$PREBOOT" | grep "Mount Point" | sed 's, *Mount Point: *,,')"
	cp -R "$preboot/$VGID/var" "/System/Volumes/iSCPreboot/$VGID/"
fi

echo "Registering $WHAT as the godeep entry's stage 1:"
echo "  $FILE"
echo "Do not accept full security if asked: that removes the custom boot object."
while ! kmutil configure-boot -c "$FILE" --raw --entry-point 2048 --lowest-virtual-address 0 -v "$STUB"; do
	echo
	echo "kmutil failed. Did you mistype your password? Press enter to try again (^C to stop)."
	read _
done

echo
echo "$WHAT is stage 1. Press enter to reboot."
read _
reboot
