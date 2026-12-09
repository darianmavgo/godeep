package kernel

// NativeAutorun is what a native boot runs before the desktop
// (Board.Autorun, run by init one line at a time): the Mac (board/applem1)
// always, Parallels under godeep.native (board/virt), so both start the
// same way (docs/parallels/Parallels.md, "Booting like the Mac").
//
// It shows, after a few idle seconds, the devices, processes, memory, the
// idle loop's wake-up rate, the watchdog, and how far the keyboard and USB
// drivers got, so a boot that can't type still reports. Names a board
// doesn't have print nothing (lsdev filters by prefix). selftest then gives
// one PASS/FAIL/SKIP line per subsystem, with the reason under each failure
// (TestRTKit carries the SMC's and SSD's last mailbox messages), into the
// kernel log too, so one photo, dmesg or log.txt covers the boot
// (docs/mac/NativeMac.md, Phase 0). `enable` lists what the board left off;
// `bt` loads the Bluetooth bonds and `wifi auto` joins a
// saved Wi-Fi network, both from the settings database on GODEEPDATA.
// Init then starts the desktop unless godeep.nodesktop is in the bootargs.
// NativeDesktop is the desktop at a native boot: it opens the Gio demo
// (apps are Gio: pkg/gioapp) on top once the terminals are up. Esc in it
// closes it; Cmd+D opens it again.
const NativeDesktop = "desktop -g 1"

var NativeAutorun = []string{
	"lsdev", "ps", "mem", "uptime", "sleep 5",
	"lsdev idle watchdog hid usb nvme smc rtc kbdlight",
	"selftest", "enable",
	"bt",        // Bluetooth status; loads the saved bonds, so bonded mice reconnect
	"wifi auto", // joins a saved network from godeep.db (wifi_networks); its last line, "==> Wi-Fi: CONNECTED to ..." or "NOT connected", says how it went
	"tailscale auto",
}
