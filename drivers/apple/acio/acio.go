// Package acio drives the USB4/Thunderbolt host router of an Apple Silicon
// Type-C port ("apple,t6000-usb4-acio"), after Linux's
// drivers/thunderbolt/apple.c (Sven Peter).
//
// ACIO is a Cortex-M3 coprocessor (RTKit, behind an M3 mailbox) with its
// own blocks: the Native Host Interface (NHI), its DART, the adapters for
// PCIe, USB 3 and DisplayPort tunnels. It may only be powered after the
// port's Type-C PHY is in USB4/Thunderbolt mode, and must be powered off
// before the PHY leaves it; out of order, the SoC takes an SError or
// resets. So, as in Linux, the driver binds at boot and powers nothing:
// the port driver (drivers/apple/dwc3), which owns the PHY and reads the
// CD321x, calls Host.SetCable when a USB4 or Thunderbolt partner is
// plugged in and SetCable(0) before it powers the PHY down.
//
// Bring-up per cable: power domains, CIO reset release, M3 start, RTKit
// boot, firmware ready, tunables, then the NHI: DART, control ring 0,
// root router enumeration, Apple capability, adapters unlocked, cable
// information written (which trains the link). After that the driver
// answers hot-plug events on the control channel. Not done yet: the
// connection manager beyond the root router (enumerating devices behind
// the link, PCIe/USB3/DP tunnels), and interrupts (rings are polled).
package acio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/usb4"
	"godeep/kernel/dev"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// Compatible strings of the host router node.
const (
	Compatible     = "apple,t6000-usb4-acio"
	CompatibleBase = "apple,t8103-usb4-acio"
)

// "rc" registers and timing (apple.c).
const (
	rcM3Ctrl      = 0x0c
	m3CtrlStart   = 1 << 1
	rcM3Stat      = 0xa8
	m3StatState   = 0x7f << 24
	startRetries  = 5
	startRetryGap = 100 * time.Millisecond
	readyTimeout  = 500 * time.Millisecond
	bootTimeout   = 10 * time.Second // APPLE_CIO_NHI_BOOT_TIMEOUT_MS
	resetTimeout  = 100 * time.Millisecond
	pollEvery     = 5 * time.Millisecond

	// IOVABase is where the NHI sees godeep's DMA region through its DART.
	IOVABase = 0x8000_0000
)

// Host is the published service: one host router.
type Host struct {
	req chan cableReq

	mu       sync.Mutex
	state    string
	info     uint32 // the cable information in force (0: off)
	root     rootRouter
	cm       *usb4.CM
	starts   int
	events   []string // the last hot-plug events and notifications
	lastErr  string
	dropped  int
	dartRegs mmio.Regs
}

type cableReq struct {
	info uint32
	done chan error
}

// SetCable is typec_thunderbolt_switch_set: info is the Apple
// cable-information dword (usb4.CableInfo), 0 when the USB4/Thunderbolt
// partner is gone. It returns once the router is up (or failed and was
// powered off again) or down. A change from one cable to another without
// 0 in between is refused and powers the router off, as in Linux.
func (h *Host) SetCable(ctx context.Context, info uint32) error {
	r := cableReq{info: info, done: make(chan error, 1)}
	select {
	case h.req <- r:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Host) set(f func(h *Host)) { h.mu.Lock(); f(h); h.mu.Unlock() }

// Devices reports the router for lsdev.
func (h *Host) Devices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{fmt.Sprintf("USB4/Thunderbolt host router: %s (started %d times)", h.state, h.starts)}
	if h.info != 0 {
		rt := h.root
		out = append(out, fmt.Sprintf("  cable info %#x; router %04x:%04x USB4 v%d, %d adapters (%d were locked)",
			h.info, rt.hdr.Vendor, rt.hdr.Device, rt.hdr.USB4Version(), len(rt.ports), rt.locked))
		for _, p := range rt.ports {
			out = append(out, fmt.Sprintf("    port %d: %v", p.Number, p.Type))
		}
		if h.cm != nil {
			out = append(out, h.cm.Summary()...)
		}
	}
	if h.lastErr != "" {
		out = append(out, "  last error: "+h.lastErr)
	}
	for _, e := range h.events {
		out = append(out, "  event: "+e)
	}
	if h.dropped > 0 {
		out = append(out, fmt.Sprintf("  %d control frames dropped", h.dropped))
	}
	if h.dartRegs != nil && h.info != 0 {
		if f := dart.Fault(h.dartRegs); f != "" {
			out = append(out, "  DART fault: "+f)
		}
	}
	return out
}

// Drivers returns the host router driver for both compatibles.
func Drivers(regs func(base uint64) mmio.Regs64) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		var c Config
		switch x := d.Config.(type) {
		case Config:
			c = x
		case error:
			return x
		default:
			return errors.New("acio: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("acio: the board has no DMA region")
		}
		h := &Host{req: make(chan cableReq), state: "off, waiting for a USB4/Thunderbolt cable"}
		d.Ready(h) // nothing is powered: the port driver asks
		var s *session
		defer func() {
			if s != nil {
				s.stop(context.Background())
			}
		}()
		tick := time.NewTicker(pollEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
				if s != nil {
					s.poll()
				}
			case r := <-h.req:
				var err error
				switch cur := h.current(); {
				case r.info == cur:
				case cur != 0 && r.info != 0:
					err = fmt.Errorf("acio: cable changed from %#x to %#x without going away; powered off", cur, r.info)
					s.stop(ctx)
					s = nil
				case r.info != 0:
					s, err = start(ctx, d, regs, c, h, r.info)
				default:
					s.stop(ctx)
					s = nil
				}
				if err != nil {
					h.set(func(h *Host) { h.lastErr = err.Error() })
					d.Logf("%v", err)
				}
				r.done <- err
			}
		}
	}}
}

func (h *Host) current() uint32 { h.mu.Lock(); defer h.mu.Unlock(); return h.info }

// session is one cable's worth of a running router.
type session struct {
	h       *Host
	regs    func(uint64) mmio.Regs64
	c       Config
	cancel  context.CancelFunc // stops the mailbox and RTKit goroutines
	rk      *rtkit.RTKit
	tables  *dart.Tables
	tx, rx  *ring
	ctl     *ctl
	cm      *usb4.CM
	rxLine  *irq.Line
	powered bool
}

// start is apple_cio_start followed by apple_nhi_probe. On failure it
// undoes what it did, ending with the power off.
func start(ctx context.Context, d *dev.Device, regs func(uint64) mmio.Regs64, c Config, h *Host, info uint32) (s *session, err error) {
	h.set(func(h *Host) { h.state, h.lastErr = "starting", ""; h.starts++ })
	s = &session{h: h, regs: regs, c: c}
	defer func() {
		if err != nil {
			s.stop(ctx)
			h.set(func(h *Host) { h.state = "off (start failed), waiting for a cable" })
			s = nil
		}
	}()
	step := func(what string) { h.set(func(h *Host) { h.state = "starting: " + what }) }

	step("power")
	s.powered = true // from here on, stop powers it off
	for _, p := range c.Power {
		if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
			return s, fmt.Errorf("acio: power domain %s: %w", p.Name, err)
		}
	}
	step("CIO reset")
	var rerr error
	for i := 0; i < startRetries; i++ {
		if rerr = deassertReset(ctx, regs(c.ResetCtl), c.ResetID); rerr == nil {
			break
		}
		if err := sleep(ctx, startRetryGap); err != nil {
			return s, err
		}
	}
	if rerr != nil {
		return s, fmt.Errorf("acio: block failed to start: %w", rerr)
	}

	step("M3 firmware")
	rc := regs(c.RC)
	mmio.Modify(rc, rcM3Ctrl, 0, m3CtrlStart)
	mb := asc.NewM3(regs(c.Mailbox))
	sctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	d.Proc.Go(func(context.Context) { mb.Run(sctx, nil) })
	s.rk = rtkit.New("acio", mb, nil, nil) // buffers live in ACIO's SRAM: the firmware names them
	d.Proc.Go(func(context.Context) { s.rk.Run(sctx) })
	bctx, bcancel := context.WithTimeout(ctx, bootTimeout)
	defer bcancel()
	if err := s.rk.Boot(bctx); err != nil {
		return s, fmt.Errorf("acio: M3 RTKit boot: %w (%s; LSTX %#x, FW state %#x)", err, mb.Diag(), rc.Read32(rcM3Ctrl), rc.Read32(rcM3Stat))
	}
	deadline := time.Now().Add(readyTimeout)
	for rc.Read32(rcM3Stat)&m3StatState == 0 {
		if time.Now().After(deadline) {
			return s, fmt.Errorf("acio: M3 firmware never ready (FW state %#x)", rc.Read32(rcM3Stat))
		}
		if err := sleep(ctx, 100*time.Microsecond); err != nil {
			return s, err
		}
	}
	apply(rc, c.RCTunables)

	// The NHI and its DART are on the bus now.
	step("NHI")
	nhi, pdf := regs(c.NHI), regs(c.PDF)
	apply(nhi, c.NHITunables)
	if hops := int(nhi.Read32(nhiHopCount) & 0x3ff); hops != c.Rings {
		return s, fmt.Errorf("acio: NHI has %d hops, the tree %d ring interrupts", hops, c.Rings)
	}
	base, size := d.DMA.Region()
	if s.tables, err = dart.Build(d.DMA, base, size&^(dart.PageSize-1), IOVABase); err != nil {
		return s, fmt.Errorf("acio: DART tables: %w", err)
	}
	dr := regs(c.DART)
	for _, st := range c.Streams {
		if err := dart.Attach(dr, st, s.tables); err != nil {
			return s, fmt.Errorf("acio: DART stream %d: %w", st, err)
		}
	}
	h.set(func(h *Host) { h.dartRegs = dr })
	alloc := d.DMA.Translated(IOVABase)
	if d.Bridge != nil && len(c.NHIIRQs) > c.Rings && c.NHIIRQs[c.Rings] >= 0 {
		if l, lerr := d.Bridge.Request(c.NHIIRQs[c.Rings], d.Name+"-rx0"); lerr == nil {
			s.rxLine = l
			nhi.Write32(nhiIRQEnable, 1<<uint(c.Rings)) // RX ring 0
		}
	}
	if s.rxLine == nil {
		nhi.Write32(nhiIRQEnable, 0) // polled
	}
	if s.tx, err = newRing(nhi, pdf, alloc, true, 0, usb4.CtlRingFrames); err != nil {
		return s, err
	}
	if s.rx, err = newRing(nhi, pdf, alloc, false, 0, usb4.CtlRingFrames); err != nil {
		return s, err
	}
	s.ctl = &ctl{tx: s.tx, rx: s.rx, nhi: nhi, irq: s.rxLine, events: s.event}

	step("root router")
	rt, err := s.ctl.bringUp(ctx, info)
	if err != nil {
		return s, fmt.Errorf("acio: %w%s", err, s.faults())
	}
	s.cm = usb4.NewCM(s.ctl)
	if _, cmErr := s.cm.Enumerate(ctx, 0); cmErr != nil {
		d.Logf("acio: CM enumerate: %v", cmErr)
	}
	h.set(func(h *Host) {
		h.info, h.root, h.cm = info, rt, s.cm
		h.state = fmt.Sprintf("up, %s", describe(info))
	})
	return s, nil
}

// poll answers what arrived on the control channel since the last tick.
func (s *session) poll() {
	if s.ctl == nil {
		return
	}
	s.ctl.poll(nil)
	s.h.set(func(h *Host) { h.dropped = s.ctl.bad })
}

func (s *session) event(p usb4.Packet) {
	var e string
	switch {
	case p.Type == usb4.PktEvent && p.Plug < 0:
		e = fmt.Sprintf("unplug at router %#x port %d", uint64(p.Route), p.Port)
		if s.cm != nil {
			_ = s.cm.HandleHotplug(context.Background(), p.Route, p.Port, true)
		}
	case p.Type == usb4.PktEvent:
		e = fmt.Sprintf("plug at router %#x port %d", uint64(p.Route), p.Port)
		if s.cm != nil {
			hctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := s.cm.HandleHotplug(hctx, p.Route, p.Port, false); err != nil {
				e += fmt.Sprintf(" (CM: %v)", err)
			}
			cancel()
		}
	case p.Type == usb4.PktXDomainReq:
		e = fmt.Sprintf("XDomain request from %#x (another host; not answered)", uint64(p.Route))
	default:
		e = fmt.Sprintf("%v from router %#x port %d", p.Err, uint64(p.Route), p.Port)
	}
	s.h.set(func(h *Host) {
		h.events = append(h.events, e)
		if len(h.events) > 8 {
			h.events = h.events[1:]
		}
	})
}

func (s *session) faults() string {
	if f := dart.Fault(s.regs(s.c.DART)); f != "" {
		return "; DART fault: " + f
	}
	return ""
}

// stop is apple_cio_stop: rings off, firmware off, power off. The NHI
// and its DART are gone from the bus after this, so nothing may touch
// them.
func (s *session) stop(ctx context.Context) {
	if s == nil {
		return
	}
	if s.cm != nil {
		sctx, cancel := context.WithTimeout(ctx, time.Second)
		s.cm.Close(sctx)
		cancel()
		s.cm = nil
	}
	if s.rxLine != nil {
		s.rxLine.Release()
		s.rxLine = nil
	}
	if s.tx != nil {
		s.tx.stop()
	}
	if s.rx != nil {
		s.rx.stop()
	}
	if s.rk != nil {
		sctx, cancel := context.WithTimeout(ctx, time.Second)
		if err := s.rk.SetAPPower(sctx, rtkit.PwrOff); err == nil {
			s.rk.SetIOPPower(sctx, rtkit.PwrOff)
		}
		cancel()
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.tables != nil {
		s.tables.Free()
	}
	if s.powered {
		for i := len(s.c.Listed) - 1; i >= 0; i-- {
			p := s.c.Listed[i]
			pmgr.Off(ctx, s.regs(p.Addr), p)
		}
	}
	s.h.set(func(h *Host) {
		h.info, h.root, h.cm, h.dartRegs = 0, rootRouter{}, nil, nil
		h.state = "off, waiting for a USB4/Thunderbolt cable"
	})
}

// deassertReset is t6000_cio_deassert: wait for a reconfiguration in
// flight (advisory), request this port's bit, wait for busy to clear.
// The register is shared by every port; writing a request bit sets the
// port's busy bit until the block is up. It can't be asserted again
// except by cutting power.
func deassertReset(ctx context.Context, r mmio.Regs, id int) error {
	busy := uint32(1) << (16 + id)
	waitIdle(ctx, r, busy) // a warning in Linux
	r.Write32(0, 1<<id)
	if !waitIdle(ctx, r, busy) {
		return fmt.Errorf("CIO reset %d still busy (%#x)", id, r.Read32(0))
	}
	return nil
}

func waitIdle(ctx context.Context, r mmio.Regs, busy uint32) bool {
	deadline := time.Now().Add(resetTimeout)
	for r.Read32(0)&busy != 0 {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(100 * time.Microsecond)
	}
	return true
}

func apply(r mmio.Regs, ts []Tunable) {
	for _, t := range ts {
		mmio.Modify(r, uint64(t.Off), t.Mask, t.Val) // apple_tunable_apply
	}
}

func describe(info uint32) string {
	s := "USB4"
	if info&usb4.CableTBT23 != 0 {
		s = "Thunderbolt 3"
	}
	if info&usb4.Cable20Gbps != 0 {
		s += ", 20 Gb/s lanes"
	}
	if info&usb4.CableActive != 0 {
		s += ", active cable"
	}
	if info&usb4.CableReversed != 0 {
		s += ", plug flipped"
	}
	return s
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
