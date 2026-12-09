# nextboot: the checklist for a native boot on the Mac, built into the
# image (runs even if the SSD doesn't). Type: nextboot
# With Wi-Fi: nextboot "NETWORK NAME" PASSPHRASE
# Ends in silicon, the live chip map (^C stops it).
# Everything shows on screen; a copy goes to GODEEPDATA:godeep/nextboot-*.txt
# when the SSD works. Photograph the screen when it says PHOTO.
echo "=== nextboot 1/8: SSD, SIO, SMC ==="
lsdev nvme0 sio smc
lsdev nvme0 sio smc > GODEEPDATA:godeep/nextboot-1-devices.txt && echo "saved to GODEEPDATA (the SSD writes)" || echo "could not write to GODEEPDATA: the SSD isn't writable"
echo "=== nextboot 2/8: an SSD write ==="
write GODEEPDATA:hello.txt hello from godeep && cat GODEEPDATA:hello.txt
echo "PHOTO now (20 s)"
sleep 20
echo "=== nextboot 3/8: Wi-Fi (power through the SMC, then firmware) ==="
enable pcie
sleep 15
lsdev
lsdev > GODEEPDATA:godeep/nextboot-3-wifi.txt
test -n "$1" && echo "joining $1" && wifi join "$1" "$2"
test -n "$1" && sleep 15 && ifconfig
dmesg > GODEEPDATA:godeep/nextboot-dmesg-before-dcp.txt
echo "PHOTO now (20 s). Next: the display coprocessor, which may black out the screen"
sleep 20
echo "=== nextboot 4/8: display coprocessor (DCP) ==="
enable dcp
sleep 15
lsdev > GODEEPDATA:godeep/nextboot-4-dcp.txt
dmesg > GODEEPDATA:godeep/nextboot-dmesg.txt
echo "=== nextboot 5/8: saved. PHOTO now (10 s) ==="
echo "(if the screen is black: wait 30 s, then hold the power button)"
sleep 10
echo "--- the first 5 dcp log lines ---"
dmesg -n 5 dcp
echo "pipes: $(echo one two | wc) (want: 1 2 8)"
echo "--- GPU (AGX): the firmware's power loop and the calibration comparison ---"
lsdev gpu0
lsdev gpu0 > GODEEPDATA:godeep/nextboot-5-agx.txt
dmesg gpu0 >> GODEEPDATA:godeep/nextboot-5-agx.txt
dmesg -n 8 gpu0
sleep 10
echo "=== nextboot 6/8: IOMFB (the display protocol) ==="
echo "notch ruler: coloured bands beside the notch if the panel scans out iBoot's rows above m1n1's framebuffer"
dcp notch ruler
echo "PHOTO now (15 s): is there a strip of coloured bands at the very top?"
sleep 15
echo "dcp up: the DCP start sequence (already up since boot unless godeep.noiomfb; the log still saves)"
dcp up > GODEEPDATA:godeep/nextboot-6-iomfb.txt
dcp up
dcp modes
dcp modes >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
dcp swap
dcp swap >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
dcp >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
dmesg iomfb >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
dcp notch ruler
echo "PHOTO now (15 s): after the swap, the ruler strip beside the notch?"
sleep 15
echo "brightness (F1/F2 do this in the desktop): dim to 40 nits for 5 s, bright to 400 for 5 s, then back"
dcp brightness >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
dcp brightness 40
dcp brightness 40 >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
sleep 5
dcp brightness 400
sleep 5
dcp brightness 140
dcp >> GODEEPDATA:godeep/nextboot-6-iomfb.txt
echo "=== nextboot 7/8: godeep draws through DCP (its own buffers, swapped in) ==="
echo "a second desktop on dcp0 for 30 s: the bar should sit beside the notch, windows below it"
gpu
desktop -t 30 -a 0
lsdev dcp0
lsdev dcp0 > GODEEPDATA:godeep/nextboot-7-dcpdisplay.txt
dmesg iomfb >> GODEEPDATA:godeep/nextboot-7-dcpdisplay.txt
echo "PHOTO now (10 s): back on the console? lsdev dcp0 says frames and the last swap time"
sleep 10
echo "=== nextboot 8/8: silicon, the live chip map, on DCP (^C stops, then type: halt) ==="
silicon
