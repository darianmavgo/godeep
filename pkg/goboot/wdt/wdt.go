// Package wdt is the SoC watchdog as m1n1 uses it (src/wdt.c): off while
// GoBoot runs, armed for a reboot.
package wdt

import (
	"errors"

	"godeep/kernel/adt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
)

const (
	count = 0x10
	alarm = 0x14
	ctl   = 0x1c
)

// WDT is the primary watchdog and, on wdt-version 2/3, the secondary.
type WDT struct {
	Base, Second uint64
}

// FromADT reads /arm-io/wdt.
func FromADT(root *adt.Node) (*WDT, error) {
	n := root.Find("/arm-io/wdt")
	if n == nil {
		return nil, errors.New("wdt: no /arm-io/wdt")
	}
	b, _, err := adtx.Reg(n, "reg", 0)
	if err != nil {
		return nil, err
	}
	w := &WDT{Base: b}
	if v, ok := adtx.U32(n, "wdt-version"); ok && (v == 2 || v == 3) {
		if s, _, err := adtx.Reg(n, "reg", 2); err == nil {
			w.Second = s
		}
	}
	return w, nil
}

// Disable stops both watchdogs (wdt_disable).
func (w *WDT) Disable(bus mmio.Regs) {
	bus.Write32(w.Base+ctl, 0)
	if w.Second != 0 {
		bus.Write32(w.Second, 0)
	}
}

// Reboot resets the SoC through the watchdog (wdt_reboot).
func (w *WDT) Reboot(bus mmio.Regs) {
	bus.Write32(w.Base+alarm, 0x100000)
	bus.Write32(w.Base+count, 0)
	bus.Write32(w.Base+ctl, 4)
}

// Arm resets the Mac after seconds unless disarmed (24 MHz counter).
func (w *WDT) Arm(bus mmio.Regs, seconds uint32) {
	bus.Write32(w.Base+ctl, 0)
	bus.Write32(w.Base+count, 0)
	bus.Write32(w.Base+alarm, seconds*24000000)
	bus.Write32(w.Base+ctl, 4)
}
