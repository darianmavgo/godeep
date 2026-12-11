//go:build godeep

package main

import (
	"fmt"
	"io"
	"time"

	"godeep/board/goboot"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/proxy"
)

// target is the proxy's view of the Mac (m1n1 proxy.c, the calls GoBoot
// answers): register reads and writes, memory, boot_args, base, chip ID,
// delays, reboot. P_CALL, the EL0/EL1 calls, SMP calls, kboot and the
// hypervisor calls answer S_BADCMD for now.
type target struct {
	pl   *platform
	base uint64
}

func (t *target) Call(c proxy.Call) (int64, uint64, bool) {
	a := c.Args
	w := mmio.Window{}
	switch c.Op {
	case proxy.PNop:
	case proxy.PExit:
		return proxy.SOK, 0, true
	case proxy.PGetBootArgs:
		return proxy.SOK, goboot.LoadInfo().BootArgs, false
	case proxy.PGetBase:
		return proxy.SOK, t.base, false
	case proxy.PGetChipID:
		return proxy.SOK, 0x6000, false
	case proxy.PUDelay:
		time.Sleep(time.Duration(a[0]) * time.Microsecond)
	case proxy.PReboot:
		t.pl.wdt.Reboot(w)
	case proxy.PWrite64:
		w.Write64(a[0], a[1])
	case proxy.PWrite32:
		w.Write32(a[0], uint32(a[1]))
	case proxy.PRead64:
		return proxy.SOK, w.Read64(a[0]), false
	case proxy.PRead32:
		return proxy.SOK, uint64(w.Read32(a[0])), false
	default:
		return proxy.SBadCmd, 0, false
	}
	return proxy.SOK, 0, false
}

// Mem allows RAM as boot_args gives it, except GoBoot's own region.
func (t *target) Mem(addr, n uint64) ([]byte, error) {
	ba := t.pl.ba
	if addr < ba.PhysBase || addr+n > ba.End() || addr+n < addr {
		return nil, fmt.Errorf("%#x+%#x outside RAM", addr, n)
	}
	if addr < goboot.RAM_END && addr+n > goboot.RAM_START {
		return nil, fmt.Errorf("%#x+%#x overlaps GoBoot", addr, n)
	}
	return goboot.Phys(addr, n), nil
}

// serveProxy runs m1n1's proxy on a stream. GoBoot has no stream for it
// yet: the USB CDC-ACM gadget (m1n1 usb_dwc3.c, usb_cdc.c) isn't ported,
// and this Mac has no exposed UART. See README "Proxy".
func serveProxy(pl *platform, base uint64, rw io.ReadWriter) error {
	s := &proxy.Server{RW: rw, Target: &target{pl: pl, base: base}}
	if err := s.Hello(); err != nil {
		return err
	}
	return s.Serve()
}

var _ = serveProxy
