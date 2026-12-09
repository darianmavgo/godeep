# checkup: how this boot's hardware is doing, in one screen. Type: checkup
# Read-only: it changes nothing and never touches the display.
echo "=== devices ==="
lsdev nvme0 smc dcp0 gpu0 wlan0 bt0 hid usb
echo "=== the last lines from the display, GPU and radios ==="
dmesg -n 4 dcp0
dmesg -n 4 gpu0
dmesg -n 4 wlan0
dmesg -n 4 bt0
echo "=== memory and uptime ==="
mem
uptime
