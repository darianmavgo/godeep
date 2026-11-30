// Package acio drives Apple's USB4 / Thunderbolt 4 Native Host Interface (NHI)
// controller ("apple,t6000-acio" / "acio"), after Linux's drivers/thunderbolt/nhi.c.
//
// ACIO exposes TX and RX DMA descriptor rings (behind DART) carrying USB4
// control-channel packets (configuration space reads/writes, plug events, and
// PCIe/DisplayPort/USB3 tunnel paths).
package acio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible strings for Apple ACIO / USB4 host routers.
const (
	Compatible     = "apple,t6000-acio"
	CompatibleBase = "acio"

	IOVABase = 0x1000_0000

	// Standard USB4 NHI MMIO registers (Linux nhi_regs.h).
	REG_TX_RING_BASE    = 0x00000 // + 16*hop: phys_lo, phys_hi, prod/cons, ring_size
	REG_RX_RING_BASE    = 0x08000
	REG_TX_OPTIONS_BASE = 0x19800 // + 32*hop: VALID | RAW
	REG_RX_OPTIONS_BASE = 0x29800
	REG_RING_INT_CLEAR  = 0x37800
	REG_RING_INT_MASK   = 0x38200
	REG_HOP_COUNT       = 0x39640 // bits [10:0] = max hops/rings

	RING_FLAG_VALID = 1 << 31
	RING_FLAG_RAW   = 1 << 30
	DESC_DONE       = 1 << 1

	// USB4 control PDF (Packet Descriptor Field) types.
	PDFReadReq  uint8 = 1
	PDFWriteReq uint8 = 2
	PDFNotify   uint8 = 3
	PDFHotPlug  uint8 = 5

	ringSize = 32
	descSize = 16
	pktSize  = 256
)

// Config is what the board resolves from the device tree.
type Config struct {
	DART       uint64
	DARTStream int
	Power      []pmgr.Domain
}

// ConfigFromFDT resolves an apple,t6000-acio node.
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

// ControlPacket is one USB4 control-channel packet.
type ControlPacket struct {
	PDF     uint8
	Payload []byte
}

// Router owns an ACIO NHI controller and its Ring 0 control channel.
type Router struct {
	mu       sync.Mutex
	r        mmio.Regs
	alloc    *dma.Allocator
	dartRegs mmio.Regs
	hops     int

	txDesc, txBuf *dma.Buffer
	rxDesc, rxBuf *dma.Buffer
	txProd        uint16
	rxCons        uint16
	txPkts        atomic.Uint64
	rxPkts        atomic.Uint64
}

// New initializes NHI Ring 0 (control channel) in DMA memory and programs its
// MMIO ring base and option registers.
func New(r mmio.Regs, alloc *dma.Allocator) (*Router, error) {
	if alloc == nil {
		return nil, errors.New("acio: no DMA allocator")
	}
	hops := int(r.Read32(REG_HOP_COUNT) & 0x7ff)
	if hops == 0 {
		hops = 12
	}
	rt := &Router{r: r, alloc: alloc, hops: hops}
	var err error
	if rt.txDesc, err = alloc.Alloc(ringSize*descSize, 4096); err != nil {
		return nil, err
	}
	if rt.txBuf, err = alloc.Alloc(ringSize*pktSize, 4096); err != nil {
		rt.Close()
		return nil, err
	}
	if rt.rxDesc, err = alloc.Alloc(ringSize*descSize, 4096); err != nil {
		rt.Close()
		return nil, err
	}
	if rt.rxBuf, err = alloc.Alloc(ringSize*pktSize, 4096); err != nil {
		rt.Close()
		return nil, err
	}

	// Pre-populate RX descriptors pointing at rxBuf slots.
	for i := 0; i < ringSize; i++ {
		d := rt.rxDesc.Bytes[i*descSize:]
		addr := rt.rxBuf.Bus + uint64(i*pktSize)
		binary.LittleEndian.PutUint64(d[0:], addr)
		binary.LittleEndian.PutUint32(d[8:], pktSize)
		binary.LittleEndian.PutUint32(d[12:], 0)
	}

	// Program TX Ring 0.
	r.Write32(REG_TX_RING_BASE+0, uint32(rt.txDesc.Bus))
	r.Write32(REG_TX_RING_BASE+4, uint32(rt.txDesc.Bus>>32))
	r.Write32(REG_TX_RING_BASE+8, 0)
	r.Write32(REG_TX_RING_BASE+12, ringSize)
	r.Write32(REG_TX_OPTIONS_BASE, RING_FLAG_VALID|RING_FLAG_RAW)

	// Program RX Ring 0 (producer at ringSize-1).
	r.Write32(REG_RX_RING_BASE+0, uint32(rt.rxDesc.Bus))
	r.Write32(REG_RX_RING_BASE+4, uint32(rt.rxDesc.Bus>>32))
	r.Write32(REG_RX_RING_BASE+8, uint32(ringSize-1)<<16)
	r.Write32(REG_RX_RING_BASE+12, uint32(pktSize)<<16|ringSize)
	r.Write32(REG_RX_OPTIONS_BASE, RING_FLAG_VALID|RING_FLAG_RAW)
	return rt, nil
}

// Close disables Ring 0 and frees all DMA ring buffers.
func (rt *Router) Close() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.r != nil {
		rt.r.Write32(REG_TX_OPTIONS_BASE, 0)
		rt.r.Write32(REG_RX_OPTIONS_BASE, 0)
	}
	for _, b := range []*dma.Buffer{rt.txDesc, rt.txBuf, rt.rxDesc, rt.rxBuf} {
		if b != nil {
			b.Free()
		}
	}
	rt.txDesc, rt.txBuf, rt.rxDesc, rt.rxBuf = nil, nil, nil, nil
}

// SendControl posts one USB4 control packet on TX Ring 0 and advances the producer index.
func (rt *Router) SendControl(pkt ControlPacket) error {
	if len(pkt.Payload) > pktSize {
		return fmt.Errorf("acio: packet %d exceeds %d bytes", len(pkt.Payload), pktSize)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	slot := int(rt.txProd)
	copy(rt.txBuf.Bytes[slot*pktSize:], pkt.Payload)
	d := rt.txDesc.Bytes[slot*descSize:]
	binary.LittleEndian.PutUint64(d[0:], rt.txBuf.Bus+uint64(slot*pktSize))
	binary.LittleEndian.PutUint32(d[8:], uint32(len(pkt.Payload))|uint32(pkt.PDF)<<16)
	binary.LittleEndian.PutUint32(d[12:], 0)
	rt.txProd = (rt.txProd + 1) % ringSize
	rt.r.Write32(REG_TX_RING_BASE+8, uint32(rt.txProd)<<16)
	rt.txPkts.Add(1)
	return nil
}

// PollControl checks RX Ring 0 for one completed inbound USB4 control packet.
func (rt *Router) PollControl() (ControlPacket, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	slot := int(rt.rxCons)
	flags := rt.rxDesc.Load32(slot*descSize + 8)
	if flags&DESC_DONE == 0 {
		return ControlPacket{}, false
	}
	length := int(flags & 0xfff)
	if length > pktSize {
		length = pktSize
	}
	pdf := uint8(flags >> 16 & 0xf)
	payload := append([]byte(nil), rt.rxBuf.Bytes[slot*pktSize:slot*pktSize+length]...)
	// Repost RX descriptor.
	rt.rxDesc.Store32(slot*descSize+8, pktSize)
	rt.rxCons = (rt.rxCons + 1) % ringSize
	rt.r.Write32(REG_RX_RING_BASE+8, uint32(rt.rxCons)<<16)
	rt.rxPkts.Add(1)
	return ControlPacket{PDF: pdf, Payload: payload}, true
}

// Devices reports USB4/Thunderbolt NHI status for lsdev.
func (rt *Router) Devices() []string {
	out := []string{
		fmt.Sprintf("Apple ACIO USB4/Thunderbolt NHI (%d hops, Ring 0 active): tx %d pkts, rx %d pkts",
			rt.hops, rt.txPkts.Load(), rt.rxPkts.Load()),
	}
	if rt.dartRegs != nil {
		if f := dart.Fault(rt.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns device drivers for Apple ACIO USB4/Thunderbolt controllers.
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("acio: no registers")
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case error:
			return c
		case nil:
		default:
			return fmt.Errorf("acio: unexpected config %T", d.Config)
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("acio: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var dartRegs mmio.Regs
		if cfg.DART != 0 && alloc != nil {
			dartRegs = regs(cfg.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("acio: dart build: %w", err)
			}
			defer dt.Free()
			if err := dart.Attach(dartRegs, cfg.DARTStream, dt); err != nil {
				return fmt.Errorf("acio: dart attach: %w", err)
			}
			alloc = alloc.Translated(IOVABase)
		}
		rt, err := New(regs(d.Reg[0].Base), alloc)
		if err != nil {
			return err
		}
		defer rt.Close()
		rt.dartRegs = dartRegs
		d.Ready(rt)
		<-ctx.Done()
		return nil
	}}
}
