package kernel

// What a native boot types into the shell before anything from the
// keyboard: the Mac (board/applem1) always, Parallels under godeep.native
// (board/virt), so both start the same way (docs/ParallelsImitateNative.md).

// NativeAutorun shows, after a few idle seconds, the devices, processes,
// memory, the idle loop's wake-up rate, the watchdog, and how far the
// keyboard and USB drivers got, so a boot that can't type still reports.
// Names a board doesn't have print nothing (lsdev filters by prefix).
const NativeAutorun = "lsdev\rps\rmem\ruptime\rsleep 5\rlsdev idle watchdog hid usb nvme smc rtc kbdlight\r"

// DesktopAutorun follows it unless godeep.nodesktop is in the bootargs:
// what the board left off (`enable`), then terminal windows on the
// framebuffer (programs/sh/desktop.go). Super+Q leaves the desktop.
const DesktopAutorun = "enable\rdesktop\r"
