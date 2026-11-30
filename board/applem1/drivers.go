//go:build godeep && arm64 && applem1

package applem1

import (
	"godeep/drivers/sdhci"
	"godeep/drivers/simplefb"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/acio"
	"godeep/drivers/apple/admac"
	"godeep/drivers/apple/agx"
	"godeep/drivers/apple/ane"
	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/cd321x"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/dp855"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/fpwm"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/mca"
	"godeep/drivers/apple/media"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/sio"
	"godeep/drivers/apple/smc"
	"godeep/drivers/apple/spihid"
	"godeep/drivers/apple/spmi"
	"godeep/drivers/apple/tmp103"
	"godeep/drivers/apple/uart"
	"godeep/drivers/apple/wdt"
	"godeep/drivers/arm/pl011"
	"godeep/drivers/broadcom/brcmfmac"
	"godeep/drivers/broadcom/btbcm"
	"godeep/drivers/usb/xhci"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
)

// WatchdogTimeout: if the kernel stops scheduling for this long, the
// watchdog resets the Mac.
const WatchdogTimeout = 30 * time.Second

// smcDev is set once the SMC answers: halt powers off through it.
var smcDev atomic.Pointer[smc.SMC]

// watchdog is set once the driver has armed it.
var watchdog atomic.Pointer[wdt.Watchdog]

func init() {
	window := func(base uint64) mmio.Regs { return mmio.Window{Base: base} }
	for _, d := range wdt.Drivers(window, WatchdogTimeout, func(w *wdt.Watchdog) { watchdog.Store(w) }) {
		dev.Register(d)
	}
	dev.Register(dev.Driver{Compatible: idleCompatible, Run: runIdleStats})
	dev.Register(dev.Driver{Compatible: featuresCompatible, Run: runFeatures})
	dev.Register(spihid.Driver(window))
	dev.Register(simplefb.Driver())
	// USB-C ports (USB 2 host): port controllers on I2C, DWC3 + xHCI, and
	// what gets plugged in.
	dev.Register(i2c.Driver(window))
	for _, d := range cd321x.Drivers() {
		dev.Register(d)
	}
	for _, d := range tmp103.Drivers() {
		dev.Register(d)
	}
	dev.Register(dwc3.Driver(window))
	dev.Register(dwc3.GadgetDriver())
	dev.Register(xhci.DiskDriver())
	dev.Register(xhci.NICDriver())
	dev.Register(smc.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }, func(s *smc.SMC) { smcDev.Store(s) }))
	dev.Register(smc.RTCDriver())
	for _, d := range sio.Drivers(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }) {
		dev.Register(d)
	}
	dev.Register(spmi.Driver(window))
	dev.Register(fpwm.Driver(window))
	dev.Register(uart.Driver(window))
	for _, d := range admac.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range mca.Drivers(window) {
		dev.Register(d)
	}
	win64 := func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }
	for _, d := range audio.Drivers(win64) {
		dev.Register(d)
	}
	for _, d := range dp855.Drivers() {
		dev.Register(d)
	}
	for _, d := range acio.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range isp.Drivers(win64) {
		dev.Register(d)
	}
	for _, d := range media.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range ane.Drivers(window) {
		dev.Register(d)
	}
	// The internal SSD (ANS2), read-only unless godeep.ssdwrites is set.
	dev.Register(ans.Driver(win64))
	// The GPU (AGX), stage 1-5; opt-in with godeep.agx / enable agx.
	dev.Register(agx.Driver(func(base uint64) mmio.Shared { return mmio.Window{Base: base} }))
	// The Display Coprocessor (DCP); opt-in with godeep.dcp / enable dcp.
	for _, d := range dcp.Drivers(win64) {
		dev.Register(d)
	}
	// Internal PCIe (Asahi's pcie-apple.c): Wi-Fi/BT on port 0, the SD card
	// reader (GL9755, SDHCI) on port 1.
	dev.Register(pcie.Driver(window))
	dev.Register(brcmfmac.Driver(window))
	dev.Register(btbcm.Driver(window))
	dev.Register(sdhci.Driver(window, sdhci.Compatible))
	dev.Register(sdhci.Driver(window, sdhci.CompatibleDMA))
	// QEMU only (tools/fakem1n1): typing in the terminal. The Mac has no PL011.
	dev.Register(pl011.Driver(window))
}

// stopWatchdog keeps the screen as it is: on halt, and on a fault or panic
// (so the message can be read and photographed instead of being wiped by a
// reset 30 s later).
func stopWatchdog() {
	if w := watchdog.Load(); w != nil {
		w.Stop()
	}
}
