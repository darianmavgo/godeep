// Package ane drives the Apple Neural Engine on apple,t6000-ane.
//
// Bring-up follows Linux Aurora's ane_tm_enable (drivers/accel/ane, Eileen
// Yoon). The five device-tree power domains are raised first. The first
// engine access is a read of TM_TQ_EN at engine+0x2000c. Bit 12 is then
// set on that readback, the eight queue priorities are written, and the
// two IRQ enables are written. TM_STATUS and the three error latches are
// read and logged.
//
// The SET power-state block is not mapped. Aurora's compiled address for
// this compatible, 0x28e08c000, is verified on the M1 Max; the M1 Pro is
// untested there, and a read of a SET address that does not decode
// hard-resets the machine. Power state comes from the pmgr registers the
// device tree names.
//
// No task is submitted. A job needs a real task descriptor and the
// firmware path this driver does not have. ane,t8020 is a different
// engine and is left untouched.
package ane

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible strings for Apple Neural Engine.
const (
	Compatible     = "apple,t6000-ane"
	CompatibleBase = "ane,t8020"

	// IOVABase is the DART bus address of the DMA window, the same base
	// the other Apple DMA drivers on this SoC use.
	IOVABase = 0x1000_0000
)

// Config holds board-resolved DART and power domain resources.
type Config struct {
	DART       uint64
	DARTStream int
	Power      []pmgr.Domain
}

// ConfigFromFDT resolves an apple,t6000-ane / ane,t8020 node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil && len(iommus) > 0 {
		if dr := iommus[0].Node.Reg(); len(dr) > 0 {
			c.DART = dr[0].Base
			if len(iommus[0].Args) > 0 {
				c.DARTStream = int(iommus[0].Args[0])
			}
		}
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// Engine is the Neural Engine after its task manager has been enabled.
type Engine struct {
	mu          sync.Mutex
	regs        mmio.Regs
	regBase     uint64
	dartAddr    uint64
	dartStream  int
	dmaSize     uint64
	alloc       *dma.Allocator
	powerNames  []string
	tqEnBefore  uint32
	tqEnAfter   uint32
	status      uint32
	err1        uint32
	err2        uint32
	err3        uint32
	dartRegs    mmio.Regs
	submitted   uint64
	completed   uint64
	aborts      uint64
	lastTMST    uint32
	wedged      bool
	wedgeReason string
}

// QueueSnap holds live register readbacks for one hardware ANE task queue.
type QueueSnap struct {
	ID       int
	Status   uint32
	Priority uint32
	Vacant   uint32
	Info     uint32
}

// Snapshot holds a live point-in-time MMIO readback of the ANE Task Manager,
// all 8 hardware task queues, and DART IOMMU state.
type Snapshot struct {
	RegBase      uint64
	DARTAddr     uint64
	DARTStream   int
	IOVABase     uint64
	DMASize      uint64
	PowerDomains []string
	TQEn         uint32
	Status       uint32
	Committed    uint32
	Error1       uint32
	Error2       uint32
	Error3       uint32
	Fine         bool
	Idle         bool
	DispatchOn   bool
	DARTAttached bool
	DARTFault    string
	Queues       [tqCount]QueueSnap
	ProbeDur     time.Duration
}

// Snapshot reads all live Task Manager, Task Queue, and DART registers.
func (e *Engine) Snapshot() Snapshot {
	t0 := time.Now()
	s := Snapshot{
		RegBase:      e.regBase,
		DARTAddr:     e.dartAddr,
		DARTStream:   e.dartStream,
		IOVABase:     IOVABase,
		DMASize:      e.dmaSize,
		PowerDomains: append([]string(nil), e.powerNames...),
		DARTAttached: e.dartRegs != nil,
	}
	if e.regs != nil {
		s.TQEn = e.regs.Read32(tmBase + tmTQEn)
		s.Status = e.regs.Read32(tmBase + tmStatus)
		s.Committed = e.regs.Read32(tmBase + tmCommitted)
		s.Error1 = e.regs.Read32(tmBase + tmError1)
		s.Error2 = e.regs.Read32(tmBase + tmError2)
		s.Error3 = e.regs.Read32(tmBase + tmError3)
		s.DispatchOn = s.TQEn&tqEnEnable != 0
		s.Idle = s.Status&tmIdle != 0
		s.Fine = errorLatchesFine(s.Error1, s.Error2, s.Error3)
		for q := 0; q < tqCount; q++ {
			base := uint64(tqBase + q*tqStride)
			s.Queues[q] = QueueSnap{
				ID:       q,
				Status:   e.regs.Read32(base + tqStatus),
				Priority: e.regs.Read32(base + tqPrty),
				Vacant:   e.regs.Read32(base + tqVacant),
				Info:     e.regs.Read32(base + tqInfo),
			}
		}
	}
	if e.dartRegs != nil {
		s.DARTFault = dart.Fault(e.dartRegs)
	}
	s.ProbeDur = time.Since(t0)
	return s
}

// SelfTest re-reads the live task manager registers and DART fault state
// to confirm ane0 is powered, enabled, error-free, and DART-attached.
func (e *Engine) SelfTest(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if e.regs == nil {
		return "", errors.New("ane: no MMIO window")
	}
	tqEn := e.regs.Read32(tmBase + tmTQEn)
	status := e.regs.Read32(tmBase + tmStatus)
	err1 := e.regs.Read32(tmBase + tmError1)
	err2 := e.regs.Read32(tmBase + tmError2)
	err3 := e.regs.Read32(tmBase + tmError3)
	dartFault := ""
	if e.dartRegs != nil {
		dartFault = dart.Fault(e.dartRegs)
	}
	return checkTaskManager(tqEn, status, err1, err2, err3, e.dartRegs != nil, dartFault)
}

// Devices reports the registers the enable path actually read and submission stats.
func (e *Engine) Devices() []string {
	e.mu.Lock()
	sub, comp, aborts, tmst := e.submitted, e.completed, e.aborts, e.lastTMST
	wedged, reason := e.wedged, e.wedgeReason
	e.mu.Unlock()
	bit := "bit 12 set"
	if e.tqEnAfter&tqEnEnable == 0 {
		bit = "bit 12 clear after the write"
	}
	idle := ""
	if e.status&tmIdle != 0 {
		idle = " idle"
	}
	state := fmt.Sprintf("submitted %d, completed %d, aborts %d", sub, comp, aborts)
	if tmst != 0 {
		state += fmt.Sprintf(", lastTMST %#x", tmst)
	}
	if wedged {
		state += "; WEDGED: " + reason
	}
	out := []string{fmt.Sprintf(
		"Apple Neural Engine: TM_TQ_EN %#x -> %#x (%s), TM_STATUS %#x%s, TM_ERROR %#x %#x %#x; %s",
		e.tqEnBefore, e.tqEnAfter, bit, e.status, idle, e.err1, e.err2, e.err3, state)}
	if e.dartRegs != nil {
		if f := dart.Fault(e.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns device drivers for Apple Neural Engine compatible strings.
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if compat != Compatible {
			return errors.New("ane: no register map for " + compat + "; engine left untouched")
		}
		if len(d.Reg) == 0 {
			return errors.New("ane: no registers")
		}
		if d.Reg[0].Size < engineWindow {
			return fmt.Errorf("ane: engine window is %#x bytes; the task manager needs %#x", d.Reg[0].Size, uint64(engineWindow))
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case error:
			return c
		case nil:
		default:
			return fmt.Errorf("ane: unexpected config %T", d.Config)
		}
		// A read through a gated engine external-aborts and hard-resets
		// the machine. The FDT domains have to read ACTIVE before any
		// engine access. There is no SET-block probe on this M1 Pro.
		if len(cfg.Power) == 0 {
			return errors.New("ane: no power domains; engine MMIO stays untouched")
		}
		for _, p := range cfg.Power {
			d.Logf("power %s at %#x", p.Name, p.Addr)
			switched, err := pmgr.On(ctx, regs(p.Addr))
			if err != nil {
				return fmt.Errorf("ane: power domain %s: %w", p.Name, err)
			}
			if switched {
				d.Logf("power %s is ACTIVE", p.Name)
			} else {
				d.Logf("power %s was already ACTIVE", p.Name)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		r := regs(d.Reg[0].Base)
		d.Logf("first engine access: read TM_TQ_EN at +%#x", uint64(tmBase+tmTQEn))
		before := r.Read32(tmBase + tmTQEn)
		d.Logf("TM_TQ_EN read %#x", before)
		for _, w := range enableWrites(before) {
			d.Logf("write engine+%#x <- %#x", w.off, w.val)
			r.Write32(w.off, w.val)
		}
		pnames := make([]string, 0, len(cfg.Power))
		for _, p := range cfg.Power {
			pnames = append(pnames, p.Name)
		}
		eng := &Engine{
			regs:       r,
			regBase:    d.Reg[0].Base,
			dartAddr:   cfg.DART,
			dartStream: cfg.DARTStream,
			powerNames: pnames,
			tqEnBefore: before,
		}
		got := map[string]uint32{}
		for _, rd := range postEnableReads() {
			d.Logf("read %s at engine+%#x", rd.name, rd.off)
			v := r.Read32(rd.off)
			d.Logf("%s = %#x", rd.name, v)
			got[rd.name] = v
		}
		eng.tqEnAfter = got["TM_TQ_EN"]
		eng.status = got["TM_STATUS"]
		eng.err1 = got["TM_ERROR1"]
		eng.err2 = got["TM_ERROR2"]
		eng.err3 = got["TM_ERROR3"]

		if cfg.DART != 0 && d.DMA != nil {
			_, dmaSize := d.DMA.Region()
			eng.dmaSize = uint64(dmaSize)
			eng.alloc = d.DMA.Translated(IOVABase)
			dartRegs, free, err := attachDART(d, regs, cfg, d.DMA)
			if err != nil {
				return err
			}
			defer free()
			eng.dartRegs = dartRegs
		} else {
			d.Logf("no DART attached")
		}
		d.Ready(eng)
		<-ctx.Done()
		return nil
	}}
}

// attachDART builds translation tables for the DMA window and points the
// first iommu ref at them. free releases the tables; the caller defers it
// so the stream keeps walking them until the driver returns.
func attachDART(d *dev.Device, regs func(base uint64) mmio.Regs, cfg Config, alloc *dma.Allocator) (mmio.Regs, func(), error) {
	dartRegs := regs(cfg.DART)
	base, size := alloc.Region()
	dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
	if err != nil {
		return nil, nil, fmt.Errorf("ane: dart build: %w", err)
	}
	d.Logf("DART attach stream %d at %#x", cfg.DARTStream, cfg.DART)
	if err := dart.Attach(dartRegs, cfg.DARTStream, dt); err != nil {
		dt.Free()
		return nil, nil, fmt.Errorf("ane: dart attach: %w", err)
	}
	return dartRegs, dt.Free, nil
}
