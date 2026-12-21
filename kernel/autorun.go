package kernel

// NativeAutorun is what a normal native boot runs alongside the desktop
// (Board.Autorun): fast, quiet daily-driver startup with Bluetooth bonds
// and saved Wi-Fi only. The full hardware selftest & feature showcase no
// longer runs at boot by default; launch it on demand with `demo` (or
// `demo record` to capture an MP4), or pass the `godeep.selftest` bootarg
// for an automated boot-time report.
var NativeAutorun = [][]string{
	{"bt"},        // Bluetooth status; loads the saved bonds, so bonded mice reconnect
	{"wifi auto"}, // join saved Wi-Fi as soon as wlan0 is ready
}

// NativeSelftestAutorun is the opt-in boot report + selftest autorun
// (enabled by the `godeep.selftest` bootarg).
var NativeSelftestAutorun = [][]string{
	{"lsdev", "ps", "mem", "uptime", "sleep 5",
		"lsdev idle watchdog hid usb nvme smc rtc kbdlight",
		"selftest", "enable"},
	{"bt"},
	{"wifi auto"},
}

// NativeDesktop is the desktop at a native boot. It starts empty: no
// terminal, app or Gio demo is loaded ahead of time (Super+Return opens a
// terminal, Cmd+D the Gio demo, the menu the rest).
const NativeDesktop = "desktop"
