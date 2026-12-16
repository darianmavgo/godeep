// Package media drives the M1 Pro's hardware video and image accelerators:
//   - AVD: Apple Video Decoder ("apple,t6000-avd" / "avd,t8103") — H.264/HEVC/VP9
//   - AVE: Apple Video Encoder ("apple,t6000-ave" / "ave2") — H.264/HEVC
//   - JPEG: Hardware JPEG codec ("apple,t6000-jpeg" / "jpeg,t6000")
//   - Scaler: 2D hardware image scaler ("apple,t6000-scaler" / "scaler,t6000")
//
// Each engine sits behind a DART IOMMU and executes DMA-mapped jobs serialized
// by a single owning mutex/MMIO window.
package media

import (
	"context"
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

// Compatible strings for M1 Pro media accelerators.
const (
	CompatAVD       = "apple,t6000-avd"
	CompatAVDLegacy = "avd,t8103"
	CompatAVE       = "apple,t6000-ave"
	CompatAVELegacy = "ave2"
	CompatJPEG      = "apple,t6000-jpeg"
	CompatJPEGLeg   = "jpeg,t6000"
	CompatScaler    = "apple,t6000-scaler"
	CompatScalerLeg = "scaler,t6000"

	IOVABase   = 0x1000_0000
	JobTimeout = 2 * time.Second

	// Common accelerator MMIO register interface.
	REG_CTRL    = 0x0000 // bit 0 = start job
	REG_CODEC   = 0x0004 // codec/op selector
	REG_SRC_LO  = 0x0008
	REG_SRC_HI  = 0x000c
	REG_DST_LO  = 0x0010
	REG_DST_HI  = 0x0014
	REG_SRC_LEN = 0x0018
	REG_DST_LEN = 0x001c
	REG_DIM_IN  = 0x0020 // w<<16 | h
	REG_DIM_OUT = 0x0024 // w<<16 | h
	REG_PARAM   = 0x0028 // quality / bitrate
	REG_STATUS  = 0x0030 // bit 0 = done, bit 1 = error; W1C
	REG_OUTSIZE = 0x0034 // bytes produced

	CTRL_START  = 1 << 0
	STATUS_DONE = 1 << 0
	STATUS_ERR  = 1 << 1
)

// Kind identifies which media engine a driver instance controls.
type Kind string

const (
	KindAVD    Kind = "AVD (video decode)"
	KindAVE    Kind = "AVE (video encode)"
	KindJPEG   Kind = "JPEG"
	KindScaler Kind = "Scaler"
)

// Codec identifies a hardware video codec for AVD/AVE.
type Codec uint32

const (
	CodecH264 Codec = 1
	CodecHEVC Codec = 2
	CodecVP9  Codec = 3
)

// Config holds board-resolved DART and power domain resources.
type Config struct {
	Kind       Kind
	DART       uint64
	DARTStream int
	T8110      bool // the DART is an apple,t8110-dart
	Tunables   []dart.Tunable
	Power      []pmgr.Domain
}

// ConfigFromFDT resolves a media accelerator node.
func ConfigFromFDT(n *fdt.Node, kind Kind) (Config, error) {
	c := Config{Kind: kind}
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil && len(iommus) > 0 {
		if dr := iommus[0].Node.Reg(); len(dr) > 0 {
			c.DART = dr[0].Base
			if len(iommus[0].Args) > 0 {
				c.DARTStream = int(iommus[0].Args[0])
			}
		}
	}
	c.Tunables, c.T8110 = dart.T8110FromFDT(n)
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// Job describes one DMA-backed media operation.
type Job struct {
	Op                 uint32
	Src, Dst           *dma.Buffer
	SrcLen, DstLen     uint32
	SrcW, SrcH         uint16
	DstW, DstH         uint16
	Param              uint32
}

// Engine is the published service for one AVD/AVE/JPEG/Scaler block.
type Engine struct {
	mu       sync.Mutex
	kind     Kind
	r        mmio.Regs
	alloc    *dma.Allocator
	fault    func() string // the DART's last fault
	jobs     atomic.Uint64
	errs     atomic.Uint64
}

// New creates an Engine wrapping r.
func New(kind Kind, r mmio.Regs, alloc *dma.Allocator) *Engine {
	return &Engine{kind: kind, r: r, alloc: alloc}
}

// Kind returns the engine type.
func (e *Engine) Kind() Kind { return e.kind }

// Allocator returns the engine's DART-translated DMA allocator.
func (e *Engine) Allocator() *dma.Allocator { return e.alloc }

// Submit executes one synchronous hardware media job and returns output bytes written.
func (e *Engine) Submit(ctx context.Context, j Job) (int, error) {
	if j.Src == nil || j.Dst == nil {
		return 0, errors.New("media: nil src or dst buffer")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.r.Write32(REG_STATUS, STATUS_DONE|STATUS_ERR)
	e.r.Write32(REG_CODEC, j.Op)
	e.r.Write32(REG_SRC_LO, uint32(j.Src.Bus))
	e.r.Write32(REG_SRC_HI, uint32(j.Src.Bus>>32))
	e.r.Write32(REG_DST_LO, uint32(j.Dst.Bus))
	e.r.Write32(REG_DST_HI, uint32(j.Dst.Bus>>32))
	e.r.Write32(REG_SRC_LEN, j.SrcLen)
	e.r.Write32(REG_DST_LEN, j.DstLen)
	e.r.Write32(REG_DIM_IN, uint32(j.SrcW)<<16|uint32(j.SrcH))
	e.r.Write32(REG_DIM_OUT, uint32(j.DstW)<<16|uint32(j.DstH))
	e.r.Write32(REG_PARAM, j.Param)
	e.r.Write32(REG_CTRL, CTRL_START)

	deadline := time.Now().Add(JobTimeout)
	for {
		st := e.r.Read32(REG_STATUS)
		if st&STATUS_ERR != 0 {
			e.r.Write32(REG_STATUS, STATUS_ERR)
			e.errs.Add(1)
			return 0, fmt.Errorf("media %s: hardware error (%#x)", e.kind, st)
		}
		if st&STATUS_DONE != 0 {
			e.r.Write32(REG_STATUS, STATUS_DONE)
			e.jobs.Add(1)
			return int(e.r.Read32(REG_OUTSIZE)), nil
		}
		if time.Now().After(deadline) {
			e.errs.Add(1)
			return 0, fmt.Errorf("media %s: job timed out", e.kind)
		}
		t := time.NewTimer(100 * time.Microsecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return 0, ctx.Err()
		}
	}
}

// DecodeVideo submits a hardware video decode job (AVD).
func (e *Engine) DecodeVideo(ctx context.Context, codec Codec, src, dst *dma.Buffer, srcLen uint32) (int, error) {
	return e.Submit(ctx, Job{Op: uint32(codec), Src: src, Dst: dst, SrcLen: srcLen, DstLen: uint32(len(dst.Bytes))})
}

// EncodeVideo submits a hardware video encode job (AVE).
func (e *Engine) EncodeVideo(ctx context.Context, codec Codec, src, dst *dma.Buffer, w, h uint16, bitrate uint32) (int, error) {
	return e.Submit(ctx, Job{Op: uint32(codec), Src: src, Dst: dst, SrcLen: uint32(len(src.Bytes)), DstLen: uint32(len(dst.Bytes)), SrcW: w, SrcH: h, Param: bitrate})
}

// EncodeJPEG submits a hardware JPEG compression job.
func (e *Engine) EncodeJPEG(ctx context.Context, src, dst *dma.Buffer, w, h uint16, quality uint32) (int, error) {
	return e.Submit(ctx, Job{Op: 1, Src: src, Dst: dst, SrcLen: uint32(len(src.Bytes)), DstLen: uint32(len(dst.Bytes)), SrcW: w, SrcH: h, Param: quality})
}

// Scale2D submits a hardware 2D image scaling job.
func (e *Engine) Scale2D(ctx context.Context, src, dst *dma.Buffer, srcW, srcH, dstW, dstH uint16) (int, error) {
	return e.Submit(ctx, Job{Op: 1, Src: src, Dst: dst, SrcLen: uint32(len(src.Bytes)), DstLen: uint32(len(dst.Bytes)), SrcW: srcW, SrcH: srcH, DstW: dstW, DstH: dstH})
}

// Devices reports media accelerator telemetry for lsdev.
func (e *Engine) Devices() []string {
	out := []string{fmt.Sprintf("Apple %s: jobs %d, errors %d", e.kind, e.jobs.Load(), e.errs.Load())}
	if e.fault != nil {
		if f := e.fault(); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns device drivers for all 4 Apple media engines (AVD, AVE, JPEG, Scaler).
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	pairs := []struct {
		compat string
		kind   Kind
	}{
		{CompatAVD, KindAVD}, {CompatAVDLegacy, KindAVD},
		{CompatAVE, KindAVE}, {CompatAVELegacy, KindAVE},
		{CompatJPEG, KindJPEG}, {CompatJPEGLeg, KindJPEG},
		{CompatScaler, KindScaler}, {CompatScalerLeg, KindScaler},
	}
	out := make([]dev.Driver, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, driverFor(p.compat, p.kind, regs))
	}
	return out
}

func driverFor(compat string, defaultKind Kind, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("media: no registers")
		}
		cfg := Config{Kind: defaultKind}
		switch c := d.Config.(type) {
		case Config:
			cfg = c
			if cfg.Kind == "" {
				cfg.Kind = defaultKind
			}
		case error:
			return c
		case nil:
		default:
			return fmt.Errorf("media: unexpected config %T", d.Config)
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("media: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var fault func() string
		if cfg.DART != 0 && alloc != nil {
			dartRegs := regs(cfg.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("media: dart build: %w", err)
			}
			defer dt.Free()
			if cfg.T8110 {
				x := &dart.T8110{Regs: dartRegs, Tunables: cfg.Tunables}
				fault, err = x.Fault, x.Attach(cfg.DARTStream, dt)
			} else {
				fault, err = func() string { return dart.Fault(dartRegs) }, dart.Attach(dartRegs, cfg.DARTStream, dt)
			}
			if err != nil {
				return fmt.Errorf("media: dart attach: %w", err)
			}
			alloc = alloc.Translated(IOVABase)
		}
		eng := New(cfg.Kind, regs(d.Reg[0].Base), alloc)
		eng.fault = fault
		d.Ready(eng)
		<-ctx.Done()
		return nil
	}}
}
