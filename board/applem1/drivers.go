//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	"godeep/drivers/sdhci"
	"godeep/drivers/simplefb"
	"godeep/drivers/xnufb"
	"strings"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/acio"
	"godeep/drivers/apple/admac"
	"godeep/drivers/apple/agx"
	"godeep/drivers/apple/ane"
	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/avd"
	"godeep/drivers/apple/ave"
	"godeep/drivers/apple/cd321x"
	"godeep/drivers/apple/cpufreq"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/dp855"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/fpwm"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/jpeg"
	"godeep/drivers/apple/macaudio"
	"godeep/drivers/apple/mca"
	"godeep/drivers/apple/nco"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/pmp"
	"godeep/drivers/apple/prores"
	"godeep/drivers/apple/scaler"
	"godeep/drivers/apple/sio"
	"godeep/drivers/apple/sleep"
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
	"godeep/kernel/fdt"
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
	// godeep.nowdt (or godeep.smpdebug) leaves the watchdog off: a hang
	// stays on the screen instead of resetting into the default OS
	if !hasEarlyArg(earlyBootargs, "godeep.nowdt") && !hasEarlyArg(earlyBootargs, "godeep.smpdebug") {
		for _, d := range wdt.Drivers(window, WatchdogTimeout, func(w *wdt.Watchdog) { watchdog.Store(w) }) {
			dev.Register(d)
		}
	}
	dev.Register(dev.Driver{Compatible: smpWatchCompatible, Run: runSMPWatch})
	dev.Register(dev.Driver{Compatible: idleCompatible, Run: runIdleStats})
	dev.Register(dev.Driver{Compatible: featuresCompatible, Run: runFeatures})
	dev.Register(spihid.Driver(window))
	dev.Register(simplefb.Driver())
	dev.Register(xnufb.Driver())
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
	dev.Register(smc.RebootDriver())
	dev.Register(aop.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }))
	dev.Register(aop.MicDriver())
	dev.Register(pmp.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }))
	for _, d := range sio.Drivers(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }) {
		dev.Register(d)
	}
	dev.Register(cpufreq.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }))
	dev.Register(spmi.Driver(window))
	dev.Register(fpwm.Driver(window))
	dev.Register(uart.Driver(window))
	for _, d := range admac.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range mca.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range nco.Drivers(window) {
		dev.Register(d)
	}
	for _, d := range macaudio.Drivers() {
		dev.Register(d)
	}
	win64 := func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }
	for _, d := range audio.Drivers(win64) {
		dev.Register(d)
	}
	for _, d := range dp855.Drivers() {
		dev.Register(d)
	}
	for _, d := range acio.Drivers(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }) {
		dev.Register(d)
	}
	for _, d := range isp.Drivers(win64) {
		dev.Register(d)
	}
	dev.Register(ave.Driver(window, func(addr, size uint64) {
		for a := addr &^ 63; a < addr+size; a += 64 {
			dcache_civac(a)
		}
	}))
	dev.Register(prores.Driver(window))
	dev.Register(jpeg.Driver(window))
	dev.Register(scaler.Driver(window))
	dev.Register(avd.Driver(window))
	for _, d := range ane.Drivers(window) {
		dev.Register(d)
	}
	// The internal SSD (ANS2), read-only unless godeep.ssdwrites is set.
	dev.Register(ans.Driver(win64))
	// The GPU (AGX), stage 1-4; on by default since 12-07 (godeep.noagx keeps it off).
	dev.Register(agx.DriverWithTLBI(func(base uint64) mmio.Shared { return mmio.Window{Base: base} }, agxTLBFlush))
	// The Display Coprocessor (DCP); off until godeep.dcp / enable dcp.
	for _, d := range dcp.Drivers(win64) {
		dev.Register(d)
	}
	dev.Register(dcp.HDMIDriver(win64))
	dev.Register(dcp.USBCDPDriver(win64))
	dev.Register(sleep.Driver(win64))
	// Internal PCIe (Asahi's pcie-apple.c): Wi-Fi/BT on port 0, the SD card
	// reader (GL9755, SDHCI) on port 1.
	dev.Register(pcie.Driver(window))
	dev.Register(brcmfmac.DriverWith(window, wifiCalBlob))
	dev.Register(btbcm.Driver(window, btBoard))
	dev.Register(sdhci.Driver(window, sdhci.Compatible))
	dev.Register(sdhci.Driver(window, sdhci.CompatibleDMA))
	// PL011 serial input when present (the Mac has no PL011).
	dev.Register(pl011.Driver(window))
}

// btBoard is the Bluetooth module's device tree node (pci14e4,5f71 under
// the internal PCIe): its board type picks the firmware, its calibration
// blobs and address are sent to the controller.
func btBoard() btbcm.Board {
	var b btbcm.Board
	if bootRoot == nil {
		return b
	}
	bootRoot.Walk(func(n *fdt.Node) {
		if b.Type != "" || len(n.Props["brcm,taurus-cal-blob"]) == 0 {
			return
		}
		b.Type = strings.TrimRight(string(n.Props["brcm,board-type"]), "\x00")
		b.Cal = append([]byte(nil), n.Props["brcm,taurus-cal-blob"]...)
		b.BFCal = append([]byte(nil), n.Props["brcm,taurus-bf-cal-blob"]...)
		if a := n.Props["local-bd-address"]; len(a) == 6 {
			b.Address = append([]byte(nil), a...)
		}
	})
	return b
}

// stopWatchdog keeps the screen as it is: on halt, and on a fault or panic
// (so the message can be read and photographed instead of being wiped by a
// reset 30 s later).
func stopWatchdog() {
	if w := watchdog.Load(); w != nil {
		w.Stop()
	}
}

// wifiCalBlob is the Wi-Fi module's calibration from the device tree
// (brcm,cal-blob on the wifi node behind PCIe port 0; m1n1 copies it from
// Apple's ADT). Linux loads it after CLM and TxCap; without it the radio
// runs uncalibrated. nil if there's none.
func wifiCalBlob() []byte {
	if bootRoot == nil {
		return nil
	}
	var blob []byte
	bootRoot.Walk(func(n *fdt.Node) {
		if b := n.Props["brcm,cal-blob"]; blob == nil && len(b) > 0 {
			blob = append([]byte(nil), b...)
		}
	})
	return blob
}

// hotSpots are the SMC's keys for the hottest place of each core (Linux's
// t6000 thermal sensors: the E cluster and both P clusters).
var hotSpots = []string{"Te02", "Tp02", "Tp06", "Tp0A", "Tp0E", "Tp0I", "Tp0M", "Tp0Q", "Tp0U", "Tp0Y", "Tp0c"}

// coreTemperature is the hottest core's, in °C.
func coreTemperature(ctx context.Context) (float64, error) {
	s := smcDev.Load()
	if s == nil {
		return 0, errors.New("no SMC to read the cores' temperatures")
	}
	var hottest float64
	for _, k := range hotSpots {
		t, err := s.ReadTempC(ctx, k)
		if err != nil {
			return 0, fmt.Errorf("temperature %s: %w", k, err)
		}
		hottest = max(hottest, float64(t))
	}
	if !(hottest > 1 && hottest < 150) {
		return 0, fmt.Errorf("the cores' temperatures make no sense: %.1f °C", hottest)
	}
	return hottest, nil
}

// cpufreqConfig is the clusters and what their governor goes by.
func cpufreqConfig(root *fdt.Node) any {
	cs, err := cpufreq.ClustersFromFDT(root)
	if err != nil {
		return err
	}
	return cpufreq.Config{Clusters: cs, Idle: idleStats{}.CPUIdle, Core: coreIndex, CoreRegs: coreRegsSummary, Efficient: 2,
		Temperature: coreTemperature, Memory: "pmp"}
}
