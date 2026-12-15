package applem1

import (
	"godeep/drivers/apple/cd321x"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/smc"
	"godeep/drivers/apple/spihid"
	"godeep/drivers/apple/wdt"
	"godeep/kernel/dev"
)

// Safe mode (bootarg godeep.safe, `make native SAFE=1`): the fewest
// drivers that give a terminal on the screen and ssh, for when a normal
// boot hangs or crashes.
//
//   - the screen: the framebuffer m1n1 left set up (simplefb, the console)
//   - the keyboard and trackpad: spihid
//   - ssh over a USB-C port: i2c (the port controllers' bus), cd321x (they
//     say whether a device or a host is plugged in) and dwc3 (the USB
//     controller). A USB Ethernet adapter gets DHCP; a USB-C cable to
//     another computer makes the Mac a USB network adapter for it (CDC
//     NCM, inbox on Windows 11, macOS and Linux): godeep is at
//     169.254.15.15 (dwc3.GadgetAddr), the other computer gives itself a
//     169.254.x.y address a minute after plugging in: ssh root@169.254.15.15
//   - Wi-Fi: pcie (on in safe mode, unlike a normal boot: godeep.nopcie
//     keeps it off), brcmfmac (started by pcie when it finds the BCM4387;
//     the SD reader and Bluetooth on the same bus start with it) and smc
//     (its GPIO powers the Wi-Fi slot; also the power button and power
//     off). Join from the shell: wifi join SSID PASSPHRASE. netd takes the
//     first network device with a link (Wi-Fi joined, or the cable
//     configured), and only that one: use one or the other per boot
//   - the watchdog, so a hang still resets the Mac
//
// Everything else stays off: the SSD (so no GODEEPDATA, godeep.conf or
// godeep/rc), audio, the GPU, the other cores, the desktop.
// `enable` lists what was left off; `enable NAME` starts one (to find the
// driver that breaks a normal boot), `enable all` starts them all.
const safeArg = "godeep.safe"

// safeCompatible reports whether safe mode starts the driver for compat.
func safeCompatible(compat string) bool {
	switch compat {
	case spihid.Compatible, i2c.Compatible, dwc3.Compatible,
		cd321x.Compatible, cd321x.CompatibleTI, cd321x.CompatibleUSBC,
		pcie.Compatible, smc.Compatible:
		return true
	}
	for _, c := range wdt.Compatibles {
		if compat == c {
			return true
		}
	}
	return false
}

// safeSplit divides the device list into what safe mode starts and what it
// leaves off, keeping the order.
func safeSplit(nodes []dev.Node) (keep, off []dev.Node) {
	for _, n := range nodes {
		if safeCompatible(n.Compatible) {
			keep = append(keep, n)
		} else {
			off = append(off, n)
		}
	}
	return keep, off
}

// safeListed reports whether `enable` lists a device safe mode left off
// by name: only devices godeep has a driver for. The rest (about 250 of
// the M1 Pro's ~290: a power-controller per power domain, a DART IOMMU
// and an ASC mailbox per coprocessor, firmware memory regions, pin
// controllers) are hardware the drivers program directly, so turning one
// on alone does nothing; `enable all` still adds them.
func safeListed(n dev.Node) bool { return dev.HasDriver(n.Compatible) }

// safeHelp is the one-line description `enable` shows for a device safe
// mode left off: what it is, then its compatible.
func safeHelp(n dev.Node) string {
	what := map[string]string{
		"apple,t6000-nvme-ans2": "the internal SSD (NVMe behind the ANS coprocessor)",
		"apple,t6000-sart":      "the SSD's DMA address filter (nvme needs it)",
		"apple,t6000-sio":       "SIO coprocessor (DisplayPort audio DMA)",
		"apple,t6000-admac":     "audio DMA controller",
		"apple,t6000-mca":       "audio I2S bus (speakers, headphone jack)",
		"apple,t6000-nco":       "audio bit clock",
		"apple,j316-macaudio":   "speaker card (muted until play)",
		"apple,t6000-dpaudio":   "DisplayPort/HDMI audio",
		"apple,t6000-fpwm":      "keyboard backlight",
		"apple,t6000-spmi":      "SPMI bus to the PMU (battery, RTC)",
		"apple,s5l-uart":        "serial port",
		"godeep,smc-rtc":        "real-time clock (through the SMC)",
		"apple,t6000-avd":       "Apple Video Decoder",
		"apple,t6000-aic":       "interrupt controller",
		"ti,tmp103":             "temperature sensor",
	}[n.Compatible]
	if what == "" {
		return n.Compatible
	}
	return what + " (" + n.Compatible + ")"
}
