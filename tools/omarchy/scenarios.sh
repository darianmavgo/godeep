#!/bin/sh
# scenarios.sh [NAME...]: trace the RTKit coprocessors while they do real
# work, one scenario at a time (docs/mac/UseOmarchy.md). With no names it
# runs them all, asking before each; a scenario that needs a hand (the lid,
# a cable) says what to do while it traces.
#
#   sh scenarios.sh                 all, in order
#   sh scenarios.sh brightness audio
#
# Never unbinds NVMe (Omarchy runs from it) or the SMC.

set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"
need_root "$@"

ALL="idle brightness audio lid power-button usb-c thunderbolt wifi camera suspend"

trace() { sh "$here/trace.sh" "$@"; }

ask() { # ask PROMPT: 0 to run, 1 to skip
	[ "${SCENARIOS_YES:-0}" = 1 ] && return 0
	printf '%s [Enter: run, s: skip] ' "$1"
	read -r a </dev/tty || return 1
	[ "$a" != s ]
}

wifidev() { iw dev 2>/dev/null | awk '/Interface/ {print $2; exit}'; }

run_one() {
	case "$1" in
	idle)
		ask "idle: 10 s of background coprocessor traffic (SMC polling, keepalives)" && trace idle 10 ;;
	brightness)
		have brightnessctl || { warn "no brightnessctl"; return; }
		ask "brightness: the display coprocessor (DCP) changes the backlight" &&
			trace brightness 8 sh -c 'brightnessctl set 20%; sleep 2; brightnessctl set 80%; sleep 2; brightnessctl set 50%' ;;
	audio)
		have speaker-test || { warn "no speaker-test (alsa-utils)"; return; }
		ask "audio: a 2 s tone through the speakers (AOP, SIO, MCA, ADMAC)" &&
			trace audio 6 speaker-test -t sine -f 440 -l 1 -p 2 ;;
	lid)
		ask "lid: close the lid for 3 s, then open it (SMC notifications)" && trace lid 15 ;;
	power-button)
		ask "power button: tap the power button once, briefly (SMC). Don't hold it" && trace power-button 10 ;;
	usb-c)
		ask "USB-C: plug a USB device into a USB-C port, wait, unplug it (CD321x, ATC PHY, DWC3)" && trace usb-c 25 ;;
	thunderbolt)
		# ACIO only runs while a USB4/Thunderbolt partner is plugged in:
		# its RTKit boot, the NHI and the root router are all here. The
		# thunderbolt module's own debug lines give the connection manager's
		# steps (tb.c, switch.c, tunnel.c, ctl.c); tbt.sh dumps the routers'
		# configuration space from debugfs while it is up.
		ask "thunderbolt: plug a USB4/Thunderbolt device in when asked, unplug it when asked (ACIO, NHI, CD321x, ATC PHY)" &&
			TRACE_DYNDBG="thunderbolt thunderbolt_apple tps6598x_core tps6598x phy_apple_atc" \
				trace thunderbolt 5 sh "$here/tbt.sh" wait ;;
	wifi)
		w=$(wifidev)
		[ -n "$w" ] || { warn "no Wi-Fi interface"; return; }
		ask "wifi: drop and rejoin the network on $w (brcmfmac over PCIe)" &&
			trace wifi 20 sh -c "rfkill block wlan; sleep 3; rfkill unblock wlan; sleep 12" ;;
	camera)
		# The camera isn't always video0: on the M1 Pro, video0 is the AVD
		# video decoder, which never delivers a frame to a plain stream.
		cam=""
		for v in /sys/class/video4linux/video*; do
			[ "$(cat "$v/name" 2>/dev/null)" = apple-isp ] && { cam=/dev/${v##*/}; break; }
		done
		[ -n "$cam" ] || { warn "no camera device (no video4linux node named apple-isp)"; return; }
		have v4l2-ctl || { warn "no v4l2-ctl (v4l-utils)"; return; }
		ask "camera: 30 frames from the FaceTime camera (ISP, $cam)" &&
			trace camera 10 v4l2-ctl -d "$cam" --stream-mmap --stream-count=30 ;;
	suspend)
		ask "suspend: the Mac sleeps; wake it with a key or the lid (every RTKit coprocessor's sleep and wake handshake)" &&
			trace suspend 45 systemctl suspend ;;
	*) warn "no scenario $1 (scenarios: $ALL)" ;;
	esac
}

for s in ${*:-$ALL}; do run_one "$s"; done
say "done. Reboot to macOS and run: make linuxref"
