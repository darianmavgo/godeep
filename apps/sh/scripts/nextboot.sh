# nextboot: the checklist for a native boot on the Mac, built into the
# image (runs even if the SSD doesn't). Type: nextboot
# With Wi-Fi: nextboot "NETWORK NAME" PASSPHRASE
# Ends in silicon, the live chip map (^C stops it).
# Everything shows on screen; a copy goes to GODEEPDATA:godeep/nextboot-*.txt
# when the SSD works. Photograph the screen when it says PHOTO.
echo "=== nextboot 1/6: SSD, SIO, SMC ==="
lsdev nvme0 sio smc
lsdev nvme0 sio smc > GODEEPDATA:godeep/nextboot-1-devices.txt && echo "saved to GODEEPDATA (the SSD writes)" || echo "could not write to GODEEPDATA: the SSD isn't writable"
echo "=== nextboot 2/6: an SSD write ==="
write GODEEPDATA:hello.txt hello from godeep && cat GODEEPDATA:hello.txt
echo "PHOTO now (20 s)"
sleep 20
echo "=== nextboot 3/6: Wi-Fi (power through the SMC, then firmware) ==="
enable pcie
sleep 15
lsdev
lsdev > GODEEPDATA:godeep/nextboot-3-wifi.txt
test -n "$1" && echo "joining $1" && wifi join "$1" "$2"
test -n "$1" && sleep 15 && ifconfig
dmesg > GODEEPDATA:godeep/nextboot-dmesg-before-dcp.txt
echo "PHOTO now (20 s). Next: the display coprocessor, which may black out the screen"
sleep 20
echo "=== nextboot 4/6: display coprocessor (DCP) ==="
enable dcp
sleep 15
lsdev > GODEEPDATA:godeep/nextboot-4-dcp.txt
dmesg > GODEEPDATA:godeep/nextboot-dmesg.txt
echo "=== nextboot 5/6: saved. PHOTO now (10 s) ==="
echo "(if the screen is black: wait 30 s, then hold the power button)"
sleep 10
echo "--- the first 5 dcp log lines ---"
dmesg | grep dcp | head -5
sleep 10
echo "=== nextboot 6/6: silicon, the live chip map (^C stops, then type: halt) ==="
silicon
