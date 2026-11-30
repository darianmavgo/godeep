// Package ane drives the Apple Neural Engine ("apple,t6000-ane" / "ane,t8020"),
// M1 Pro's 16-core matrix/tensor accelerator sitting behind a DART IOMMU.
//
// Programs are submitted to the Task Queue (TQ) using DART-mapped DMA buffers
// for the compiled TD (Task Descriptor), weights, input tensors, and output tensors.
package ane

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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

	IOVABase    = 0x1000_0000
	ExecTimeout = 5 * time.Second

	// ANE Task Queue MMIO registers.
	REG_TQ_CTRL    = 0x0000
	REG_TQ_DESC_LO = 0x0008
	REG_TQ_DESC_HI = 0x000c
	REG_TQ_PUSH    = 0x0010
	REG_TQ_STATUS  = 0x0014 // bit 0 = idle, bit 1 = done, bit 2 = error (W1C done/err)
	REG_TQ_CYCLES  = 0x0018

	TQ_CTRL_ENABLE = 1 << 0
	TQ_STATUS_DONE = 1 << 1
	TQ_STATUS_ERR  = 1 << 2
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

// Program describes one ANE neural network evaluation request.
type Program struct {
	ProcedureID uint32
	Tiles       uint32
	Weights     *dma.Buffer // optional compiled weights buffer
	Input       *dma.Buffer
	Output      *dma.Buffer
}

// Result reports completion telemetry of one ANE inference run.
type Result struct {
	Cycles uint32
}

// Engine is the published Apple Neural Engine service.
type Engine struct {
	mu       sync.Mutex
	r        mmio.Regs
	alloc    *dma.Allocator
	dartRegs mmio.Regs
	runs     atomic.Uint64
	errs     atomic.Uint64
}

// New initializes the ANE Task Queue.
func New(r mmio.Regs, alloc *dma.Allocator) *Engine {
	r.Write32(REG_TQ_CTRL, TQ_CTRL_ENABLE)
	return &Engine{r: r, alloc: alloc}
}

// Allocator returns the DART-translated DMA allocator for tensors/weights.
func (e *Engine) Allocator() *dma.Allocator { return e.alloc }

// Execute builds a 64-byte Task Descriptor in DMA memory, pushes it onto the
// ANE Task Queue, and waits for inference completion.
func (e *Engine) Execute(ctx context.Context, p Program) (Result, error) {
	if e.alloc == nil {
		return Result{}, errors.New("ane: no DMA allocator")
	}
	if p.Input == nil || p.Output == nil {
		return Result{}, errors.New("ane: input and output tensors are required")
	}
	desc, err := e.alloc.Alloc(64, 64)
	if err != nil {
		return Result{}, err
	}
	defer desc.Free()

	binary.LittleEndian.PutUint32(desc.Bytes[0:], p.ProcedureID)
	binary.LittleEndian.PutUint32(desc.Bytes[4:], p.Tiles)
	if p.Weights != nil {
		binary.LittleEndian.PutUint64(desc.Bytes[8:], p.Weights.Bus)
	}
	binary.LittleEndian.PutUint64(desc.Bytes[16:], p.Input.Bus)
	binary.LittleEndian.PutUint64(desc.Bytes[24:], p.Output.Bus)
	binary.LittleEndian.PutUint32(desc.Bytes[32:], uint32(len(p.Input.Bytes)))
	binary.LittleEndian.PutUint32(desc.Bytes[36:], uint32(len(p.Output.Bytes)))

	e.mu.Lock()
	defer e.mu.Unlock()
	e.r.Write32(REG_TQ_STATUS, TQ_STATUS_DONE|TQ_STATUS_ERR)
	e.r.Write32(REG_TQ_DESC_LO, uint32(desc.Bus))
	e.r.Write32(REG_TQ_DESC_HI, uint32(desc.Bus>>32))
	e.r.Write32(REG_TQ_PUSH, 1)

	deadline := time.Now().Add(ExecTimeout)
	for {
		st := e.r.Read32(REG_TQ_STATUS)
		if st&TQ_STATUS_ERR != 0 {
			e.r.Write32(REG_TQ_STATUS, TQ_STATUS_ERR)
			e.errs.Add(1)
			return Result{}, fmt.Errorf("ane: execution error (%#x)", st)
		}
		if st&TQ_STATUS_DONE != 0 {
			e.r.Write32(REG_TQ_STATUS, TQ_STATUS_DONE)
			e.runs.Add(1)
			return Result{Cycles: e.r.Read32(REG_TQ_CYCLES)}, nil
		}
		if time.Now().After(deadline) {
			e.errs.Add(1)
			return Result{}, errors.New("ane: execution timed out")
		}
		t := time.NewTimer(100 * time.Microsecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return Result{}, ctx.Err()
		}
	}
}

// Devices reports ANE status for lsdev.
func (e *Engine) Devices() []string {
	out := []string{fmt.Sprintf("Apple Neural Engine (16-core TQ): runs %d, errors %d", e.runs.Load(), e.errs.Load())}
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
		if len(d.Reg) == 0 {
			return errors.New("ane: no registers")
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
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("ane: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var dartRegs mmio.Regs
		if cfg.DART != 0 && alloc != nil {
			dartRegs = regs(cfg.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("ane: dart build: %w", err)
			}
			defer dt.Free()
			if err := dart.Attach(dartRegs, cfg.DARTStream, dt); err != nil {
				return fmt.Errorf("ane: dart attach: %w", err)
			}
			alloc = alloc.Translated(IOVABase)
		}
		eng := New(regs(d.Reg[0].Base), alloc)
		eng.dartRegs = dartRegs
		d.Ready(eng)
		<-ctx.Done()
		return nil
	}}
}
