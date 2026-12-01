// Package bootpolicy holds board boot-arg policies that are host-testable.
package bootpolicy

// AppleM1NetSSH reports whether a device-tree compatible belongs in a
// godeep.minimal Mac boot: console, keyboard, watchdog, SMC, and the USB-C
// host/gadget path that publishes a NIC for netd/sshd. Everything else stays
// out of the device list until a full boot (or enable NAME / godeep.NAME).
func AppleM1NetSSH(compatible string) bool {
	switch compatible {
	// Console / board services.
	case "godeep,fbcon", "godeep,wfe-idle", "godeep,applem1-features":
		return true
	// Watchdog (SoC reset if scheduling dies).
	case "apple,t6000-wdt", "apple,t8103-wdt", "apple,wdt":
		return true
	// Internal keyboard / trackpad.
	case "apple,spi-hid-transport":
		return true
	// USB-C: I²C to the PD controller, then DWC3 host or gadget Ethernet.
	case "apple,t6000-i2c", "apple,t6000-dwc3":
		return true
	// Power button / halt; RTC offset lives on SPMI behind the SMC.
	case "apple,t6000-smc", "godeep,smc-rtc", "apple,t6000-spmi":
		return true
	// Serial console input on fakem1n1 (the Mac has no PL011).
	case "arm,pl011":
		return true
	}
	return false
}
