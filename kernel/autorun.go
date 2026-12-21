package kernel

// NativeAutorun is what a native boot runs alongside the desktop
// (Board.Autorun): the Mac (board/applem1) always, Parallels under
// godeep.native (board/virt), so both start the same way
// (docs/parallels/Parallels.md, "Booting like the Mac").
//
// Each entry is a chain: its lines run in order (one depends on the one
// before it), and the chains run at the same time, so nothing waits on
// work it doesn't need. Init starts the desktop without waiting for any of
// them.
//
// The report chain shows the devices, processes, memory, then, after a few
// idle seconds, the idle loop's wake-up rate, the watchdog, and how far the
// keyboard and USB drivers got, so a boot that can't type still reports.
// Names a board doesn't have print nothing (lsdev filters by prefix).
// selftest then gives one PASS/FAIL/SKIP line per subsystem, with the
// reason under each failure (TestRTKit carries the SMC's and SSD's last
// mailbox messages), into the kernel log too, so one photo, dmesg or
// log.txt covers the boot (docs/mac/NativeMac.md, Phase 0). `enable` lists
// what the board left off. `bt` loads the Bluetooth bonds from the
// settings database on GODEEPDATA; it doesn't need the report.
//
// Wi-Fi and Tailscale aren't part of the boot: they are startup services
// (the startup_services table in godeep.db, shell `startup`), which init's
// startd runs once every chain here has finished: `wifi auto`, then
// `tailscale auto` after it (Tailscale blocks until the control server
// answers, which can take many seconds).
var NativeAutorun = [][]string{
	{"lsdev", "ps", "mem", "uptime", "sleep 5",
		"lsdev idle watchdog hid usb nvme smc rtc kbdlight",
		"selftest", "enable"},
	{"bt"},        // Bluetooth status; loads the saved bonds, so bonded mice reconnect
	{"wifi auto"}, // join saved Wi-Fi as soon as wlan0 is ready instead of waiting for selftest
}

// NativeDesktop is the desktop at a native boot. It starts empty: no
// terminal, app or Gio demo is loaded ahead of time (Super+Return opens a
// terminal, Cmd+D the Gio demo, the menu the rest).
const NativeDesktop = "desktop"
