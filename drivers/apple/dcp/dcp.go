// Package dcp implements Layer 4 of godeep's Core Animation UI stack: the
// Apple Silicon Display Coprocessor (DCP) driver.
//
// DCP runs Apple's RTKit firmware on an embedded ARM64 coprocessor and sits
// behind an Apple DART IOMMU. This driver bridges three hardware pieces into
// compositor.DisplayBackend:
//  1. DART IOMMU: maps 16 KB-aligned DMA pixel buffers into DCP's IOVA space.
//  2. RTKit Mailbox IPC: wakes the DCP display endpoint and submits atomic
//     swap_submit plane descriptors per frame.
//  3. Swap-Complete Interrupts: converts DCP's vsync/swap-complete mailbox
//     messages into a Go channel (Vsync()) that drives ca.DisplayLink ticks
//     and recycles previous framebuffers without tearing.
package dcp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
	"godeep/pkg/compositor"
)

const (
	// Compatible is the FDT compatible string for M1 Pro/Max DCP.
	Compatible = "apple,t6000-dcp"

	// DefaultDisplayEP is DCP's RTKit application endpoint for display swaps.
	DefaultDisplayEP uint8 = 0x25

	// DefaultMaxPlanes is the conservative hardware plane budget on Apple DCP
	// (base plane + overlay/cursor plane).
	DefaultMaxPlanes = 2

	// Mailbox message tags for DCP swap IPC.
	msgSwapSubmit   uint64 = 1 << 56
	msgSwapComplete uint64 = 2 << 56
	msgTagMask      uint64 = 0xff << 56
	msgIDMask       uint64 = 0x00ff_ffff_ffff_ffff
)

// Config configures a DCP instance.
type Config struct {
	Mode       image.Point // active panel resolution (e.g. 3456x2234)
	MaxPlanes  int         // hardware planes available (default DefaultMaxPlanes)
	DisplayEP  uint8       // RTKit endpoint for display IPC (default DefaultDisplayEP)
	DARTRegs   mmio.Regs   // optional DART IOMMU register window
	DARTStream int         // DART stream index for DCP
	DARTBus    uint64      // base IOVA for linear DART mapping
}

// PlaneDesc is the 64-byte binary plane descriptor written into the shared DMA
// swap buffer for DCP firmware.
type PlaneDesc struct {
	IOVA    uint64
	Stride  uint32
	Format  uint32
	SrcX    int32
	SrcY    int32
	SrcW    int32
	SrcH    int32
	DstX    int32
	DstY    int32
	DstW    int32
	DstH    int32
	Opacity uint32 // 0..0xffff fixed-point
	ZOrder  uint32
	_       uint32
}

const planeDescSize = 64

// DCP implements compositor.DisplayBackend over Apple RTKit + DART.
type DCP struct {
	cfg      Config
	mbox     rtkit.Mailbox
	pool     *dma.Allocator // DART-translated allocator when DART is enabled
	dartTbls *dart.Tables
	swapBuf  *dma.Buffer // shared DMA buffer for atomic PlaneDesc arrays

	mu       sync.Mutex
	swapSeq  atomic.Uint64
	inFlight map[uint64]chan struct{}
	vsync    chan time.Time
}

// New creates a DCP driver bound to an RTKit mailbox and DMA allocator.
// If cfg.DARTRegs is non-nil, it programs the DART IOMMU to map dmaReg linearly
// at cfg.DARTBus so DCP can safely read DMA pixel buffers via IOVA.
func New(cfg Config, mbox rtkit.Mailbox, pool *dma.Allocator, dmaReg *dma.Region) (*DCP, error) {
	if cfg.Mode.X <= 0 || cfg.Mode.Y <= 0 {
		return nil, errors.New("dcp: invalid display mode")
	}
	if cfg.MaxPlanes <= 0 {
		cfg.MaxPlanes = DefaultMaxPlanes
	}
	if cfg.DisplayEP == 0 {
		cfg.DisplayEP = DefaultDisplayEP
	}

	var tbls *dart.Tables
	dcpPool := pool
	if cfg.DARTRegs != nil && dmaReg != nil && pool != nil {
		var err error
		tbls, err = dart.Build(pool, dmaReg.Base, len(dmaReg.Mem), cfg.DARTBus)
		if err != nil {
			return nil, fmt.Errorf("dcp: dart build: %w", err)
		}
		if err := dart.Attach(cfg.DARTRegs, cfg.DARTStream, tbls); err != nil {
			tbls.Free()
			return nil, fmt.Errorf("dcp: dart attach: %w", err)
		}
		dcpPool = pool.Translated(cfg.DARTBus)
	}

	// Allocate a 16 KB-aligned shared DMA buffer for atomic swap descriptors.
	swapBuf, err := dcpPool.Alloc(dma.PageAlign, dma.PageAlign)
	if err != nil {
		if tbls != nil {
			tbls.Free()
		}
		return nil, fmt.Errorf("dcp: alloc swap buffer: %w", err)
	}

	return &DCP{
		cfg:      cfg,
		mbox:     mbox,
		pool:     dcpPool,
		dartTbls: tbls,
		swapBuf:  swapBuf,
		inFlight: make(map[uint64]chan struct{}),
		vsync:    make(chan time.Time, 2),
	}, nil
}

// Pool returns the DART-translated DMA allocator for allocating DCP-visible
// dma.PixelBuffers.
func (d *DCP) Pool() *dma.Allocator { return d.pool }

// Caps implements compositor.DisplayBackend.
func (d *DCP) Caps() compositor.BackendCaps {
	return compositor.BackendCaps{
		Size:                   d.cfg.Mode,
		MaxPlanes:              d.cfg.MaxPlanes,
		SupportsHardwareCursor: true,
		SupportsScaling:        true,
		SupportsAlpha:          true,
		NativeFormat:           dma.FormatXRGB8888,
	}
}

// Vsync implements compositor.DisplayBackend. It ticks on every DCP
// swap-complete interrupt, driving ca.DisplayLink.
func (d *DCP) Vsync() <-chan time.Time { return d.vsync }

// Run processes inbound RTKit mailbox messages from DCP (swap-complete / vsync
// interrupts) until ctx is cancelled.
func (d *DCP) Run(ctx context.Context) error {
	recv := d.mbox.Recv()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-recv:
			if !ok {
				return nil
			}
			if msg.EP != d.cfg.DisplayEP {
				continue
			}
			if (msg.Data & msgTagMask) == msgSwapComplete {
				seq := msg.Data & msgIDMask
				d.completeSwap(seq)
			}
		}
	}
}

func (d *DCP) completeSwap(seq uint64) {
	d.mu.Lock()
	if ch, ok := d.inFlight[seq]; ok {
		delete(d.inFlight, seq)
		close(ch)
	}
	d.mu.Unlock()

	select {
	case d.vsync <- time.Now():
	default:
	}
}

// Submit implements compositor.DisplayBackend by serializing frame.Planes into
// the shared DMA descriptor buffer and sending a single atomic swap_submit
// RTKit mailbox message to DCP. It waits for DCP's swap-complete ack (or ctx
// cancellation) so previous framebuffers can be recycled tear-free.
func (d *DCP) Submit(ctx context.Context, frame compositor.Frame) error {
	if len(frame.Planes) > d.cfg.MaxPlanes {
		return fmt.Errorf("dcp: %d planes exceeds max %d", len(frame.Planes), d.cfg.MaxPlanes)
	}

	seq := d.swapSeq.Add(1)
	done := make(chan struct{})

	d.mu.Lock()
	// Encode plane count + PlaneDesc array into the shared DMA buffer.
	binary.LittleEndian.PutUint32(d.swapBuf.Bytes[0:4], uint32(len(frame.Planes)))
	binary.LittleEndian.PutUint32(d.swapBuf.Bytes[4:8], uint32(seq))
	off := 64
	for _, p := range frame.Planes {
		var iova uint64
		var format uint32
		if p.Buffer != nil {
			iova = p.Buffer.IOVA()
			format = uint32(p.Buffer.Format)
		}
		encodePlaneDesc(d.swapBuf.Bytes[off:off+planeDescSize], PlaneDesc{
			IOVA:    iova,
			Stride:  uint32(p.Stride),
			Format:  format,
			SrcX:    int32(p.SrcRect.Min.X),
			SrcY:    int32(p.SrcRect.Min.Y),
			SrcW:    int32(p.SrcRect.Dx()),
			SrcH:    int32(p.SrcRect.Dy()),
			DstX:    int32(p.DstRect.Min.X),
			DstY:    int32(p.DstRect.Min.Y),
			DstW:    int32(p.DstRect.Dx()),
			DstH:    int32(p.DstRect.Dy()),
			Opacity: uint32(p.Opacity * 0xffff),
			ZOrder:  uint32(p.ZOrder),
		})
		off += planeDescSize
	}
	d.inFlight[seq] = done
	d.mu.Unlock()

	msg := rtkit.Message{
		EP:   d.cfg.DisplayEP,
		Data: msgSwapSubmit | (seq & msgIDMask),
	}
	if err := d.mbox.Send(ctx, msg); err != nil {
		d.mu.Lock()
		delete(d.inFlight, seq)
		d.mu.Unlock()
		return err
	}

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		d.mu.Lock()
		delete(d.inFlight, seq)
		d.mu.Unlock()
		return ctx.Err()
	}
}

// Close frees the shared swap DMA buffer and DART tables.
func (d *DCP) Close() {
	if d.swapBuf != nil {
		d.swapBuf.Free()
		d.swapBuf = nil
	}
	if d.dartTbls != nil {
		d.dartTbls.Free()
		d.dartTbls = nil
	}
}

func encodePlaneDesc(b []byte, p PlaneDesc) {
	binary.LittleEndian.PutUint64(b[0:8], p.IOVA)
	binary.LittleEndian.PutUint32(b[8:12], p.Stride)
	binary.LittleEndian.PutUint32(b[12:16], p.Format)
	binary.LittleEndian.PutUint32(b[16:20], uint32(p.SrcX))
	binary.LittleEndian.PutUint32(b[20:24], uint32(p.SrcY))
	binary.LittleEndian.PutUint32(b[24:28], uint32(p.SrcW))
	binary.LittleEndian.PutUint32(b[28:32], uint32(p.SrcH))
	binary.LittleEndian.PutUint32(b[32:36], uint32(p.DstX))
	binary.LittleEndian.PutUint32(b[36:40], uint32(p.DstY))
	binary.LittleEndian.PutUint32(b[40:44], uint32(p.DstW))
	binary.LittleEndian.PutUint32(b[44:48], uint32(p.DstH))
	binary.LittleEndian.PutUint32(b[48:52], p.Opacity)
	binary.LittleEndian.PutUint32(b[52:56], p.ZOrder)
}
