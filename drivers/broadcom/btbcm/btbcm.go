// Package btbcm drives the Broadcom BCM4387 Bluetooth HCI controller over
// PCIe (PCI 14e4:5f69, class 0d:11:00 / "bluetooth,n88" on M1 Pro), after
// Linux's drivers/bluetooth/hci_bcm4377.c.
//
// Like Wi-Fi, Bluetooth uses DMA transfer/completion rings in host memory
// rung through BAR0 doorbells: HCI Command TX, HCI Event RX, ACL TX, and ACL RX.
package btbcm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// PCI identification for Broadcom BCM4387 Bluetooth on M1 Pro.
const (
	Compatible     = "pciclass,0d1100"
	VendorBroadcom = 0x14e4
	DeviceBCM4387  = 0x5f69

	// BAR0 doorbell & control registers (Linux hci_bcm4377.c).
	BAR0_DOORBELL  = 0x140
	BAR0_INT_STAT  = 0xc10
	BAR0_INT_MASK  = 0xc14
	RingHCICmd     = 0
	RingHCIEvent   = 1
	RingACLTX      = 2
	RingACLRX      = 3

	// Standard Bluetooth HCI opcodes.
	HCIOpReset       uint16 = 0x0c03
	HCIOpReadBDAddr  uint16 = 0x1009
	HCIOpLEScanEn    uint16 = 0x200c
	HCIEvtCmdComp    byte   = 0x0e
	CmdTimeout              = 2 * time.Second
	ringSlots               = 32
	ringItemSize            = 264 // 4-byte len/hdr + up to 260-byte HCI/ACL packet
)

// Ring is one circular DMA ring shared with the Bluetooth controller.
type Ring struct {
	Buf        *dma.Buffer
	RIdx, WIdx uint16
}

func newRing(alloc *dma.Allocator) (*Ring, error) {
	b, err := alloc.Alloc(ringSlots*ringItemSize, 4096)
	if err != nil {
		return nil, err
	}
	return &Ring{Buf: b}, nil
}

func (r *Ring) free() {
	if r != nil && r.Buf != nil {
		r.Buf.Free()
		r.Buf = nil
	}
}

func (r *Ring) push(pkt []byte) error {
	if len(pkt) > ringItemSize-4 {
		return fmt.Errorf("btbcm: packet %d exceeds slot", len(pkt))
	}
	next := (r.WIdx + 1) % ringSlots
	if next == r.RIdx {
		return errors.New("btbcm: ring full")
	}
	off := int(r.WIdx) * ringItemSize
	binary.LittleEndian.PutUint32(r.Buf.Bytes[off:], uint32(len(pkt)))
	copy(r.Buf.Bytes[off+4:], pkt)
	r.WIdx = next
	return nil
}

func (r *Ring) pop() ([]byte, bool) {
	if r.RIdx == r.WIdx {
		return nil, false
	}
	off := int(r.RIdx) * ringItemSize
	n := int(binary.LittleEndian.Uint32(r.Buf.Bytes[off:]))
	if n > ringItemSize-4 {
		n = ringItemSize - 4
	}
	out := append([]byte(nil), r.Buf.Bytes[off+4:off+4+n]...)
	r.RIdx = (r.RIdx + 1) % ringSlots
	return out, true
}

// Controller is the published service for a BCM4387 Bluetooth PCIe function.
type Controller struct {
	mu      sync.Mutex
	cmdMu   sync.Mutex
	fn      *pci.Function
	bar0    mmio.Regs
	bar2    mmio.Regs
	cmdRing *Ring
	evtRing *Ring
	aclTX   *Ring
	aclRX   *Ring
	bdAddr  [6]byte
	leScan  bool
	cmds    atomic.Uint64
	aclsTX  atomic.Uint64
	aclsRX  atomic.Uint64
}

// New creates a Bluetooth Controller over BAR0/BAR2 and allocates its 4 DMA rings.
func New(fn *pci.Function, bar0, bar2 mmio.Regs, alloc *dma.Allocator) (*Controller, error) {
	c := &Controller{fn: fn, bar0: bar0, bar2: bar2}
	if alloc != nil {
		var err error
		if c.cmdRing, err = newRing(alloc); err != nil {
			return nil, err
		}
		if c.evtRing, err = newRing(alloc); err != nil {
			c.Close()
			return nil, err
		}
		if c.aclTX, err = newRing(alloc); err != nil {
			c.Close()
			return nil, err
		}
		if c.aclRX, err = newRing(alloc); err != nil {
			c.Close()
			return nil, err
		}
		// Publish ring DMA bus addresses into BAR2 ring info table if present.
		if bar2 != nil {
			for i, r := range []*Ring{c.cmdRing, c.evtRing, c.aclTX, c.aclRX} {
				bar2.Write32(uint64(i*8), uint32(r.Buf.Bus))
				bar2.Write32(uint64(i*8+4), uint32(r.Buf.Bus>>32))
			}
		}
	}
	return c, nil
}

// Close releases all DMA rings.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cmdRing.free()
	c.evtRing.free()
	c.aclTX.free()
	c.aclRX.free()
}

func (c *Controller) ringDB(id uint16, widx uint16) {
	if c.bar0 != nil {
		c.bar0.Write32(BAR0_DOORBELL, uint32(id)<<16|uint32(widx))
	}
}

// SendHCI sends an HCI command (opcode + params) and waits for Command Complete (0x0e).
func (c *Controller) SendHCI(ctx context.Context, opcode uint16, params []byte) ([]byte, error) {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	if c.cmdRing == nil || c.evtRing == nil {
		return nil, errors.New("btbcm: HCI rings not initialized")
	}
	pkt := make([]byte, 3+len(params))
	binary.LittleEndian.PutUint16(pkt[0:], opcode)
	pkt[2] = byte(len(params))
	copy(pkt[3:], params)
	if err := c.cmdRing.push(pkt); err != nil {
		return nil, err
	}
	c.cmds.Add(1)
	c.ringDB(RingHCICmd, c.cmdRing.WIdx)

	cctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	for {
		if evt, ok := c.evtRing.pop(); ok && len(evt) >= 6 && evt[0] == HCIEvtCmdComp {
			if binary.LittleEndian.Uint16(evt[3:]) == opcode {
				if evt[5] != 0 {
					return nil, fmt.Errorf("btbcm: HCI %#04x status %#x", opcode, evt[5])
				}
				return evt[6:], nil
			}
		}
		t := time.NewTimer(time.Millisecond)
		select {
		case <-t.C:
		case <-cctx.Done():
			t.Stop()
			return nil, fmt.Errorf("btbcm: HCI %#04x: %w", opcode, cctx.Err())
		}
	}
}

// Reset sends HCI_Reset (0x0c03).
func (c *Controller) Reset(ctx context.Context) error {
	_, err := c.SendHCI(ctx, HCIOpReset, nil)
	return err
}

// ReadBDAddr reads the 6-byte Bluetooth device address (HCI_Read_BD_ADDR).
func (c *Controller) ReadBDAddr(ctx context.Context) ([6]byte, error) {
	b, err := c.SendHCI(ctx, HCIOpReadBDAddr, nil)
	if err != nil {
		return [6]byte{}, err
	}
	if len(b) < 6 {
		return [6]byte{}, errors.New("btbcm: short BD_ADDR reply")
	}
	var addr [6]byte
	// HCI returns BD_ADDR LSB-first.
	for i := 0; i < 6; i++ {
		addr[5-i] = b[i]
	}
	c.mu.Lock()
	c.bdAddr = addr
	c.mu.Unlock()
	return addr, nil
}

// SetLEScan enables or disables BLE scanning (HCI_LE_Set_Scan_Enable).
func (c *Controller) SetLEScan(ctx context.Context, enable bool) error {
	var en byte
	if enable {
		en = 1
	}
	if _, err := c.SendHCI(ctx, HCIOpLEScanEn, []byte{en, 1}); err != nil {
		return err
	}
	c.mu.Lock()
	c.leScan = enable
	c.mu.Unlock()
	return nil
}

// SendACL queues one Bluetooth ACL data packet.
func (c *Controller) SendACL(handle uint16, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.aclTX == nil {
		return errors.New("btbcm: ACL TX ring not initialized")
	}
	pkt := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint16(pkt[0:], handle)
	binary.LittleEndian.PutUint16(pkt[2:], uint16(len(payload)))
	copy(pkt[4:], payload)
	if err := c.aclTX.push(pkt); err != nil {
		return err
	}
	c.aclsTX.Add(1)
	c.ringDB(RingACLTX, c.aclTX.WIdx)
	return nil
}

// RecvACL waits for one inbound Bluetooth ACL data packet.
func (c *Controller) RecvACL(ctx context.Context) (handle uint16, payload []byte, err error) {
	for {
		c.mu.Lock()
		if c.aclRX == nil {
			c.mu.Unlock()
			return 0, nil, errors.New("btbcm: ACL RX ring not initialized")
		}
		if pkt, ok := c.aclRX.pop(); ok && len(pkt) >= 4 {
			c.aclsRX.Add(1)
			c.mu.Unlock()
			h := binary.LittleEndian.Uint16(pkt[0:])
			n := int(binary.LittleEndian.Uint16(pkt[2:]))
			if 4+n > len(pkt) {
				n = len(pkt) - 4
			}
			return h, pkt[4 : 4+n], nil
		}
		c.mu.Unlock()
		t := time.NewTimer(time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return 0, nil, ctx.Err()
		}
	}
}

// Devices reports Bluetooth controller status for lsdev.
func (c *Controller) Devices() []string {
	c.mu.Lock()
	addr, scan := c.bdAddr, c.leScan
	c.mu.Unlock()
	st := "idle"
	if scan {
		st = "LE scanning"
	}
	return []string{
		fmt.Sprintf("BCM4387 Bluetooth (PCI %04x:%04x, BD_ADDR %02x:%02x:%02x:%02x:%02x:%02x): %s; cmds %d, acl tx %d rx %d",
			c.fn.Vendor, c.fn.Device, addr[0], addr[1], addr[2], addr[3], addr[4], addr[5],
			st, c.cmds.Load(), c.aclsTX.Load(), c.aclsRX.Load()),
	}
}

// Driver returns the PCI driver for Broadcom BCM4387 Bluetooth.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		fn, ok := d.Config.(*pci.Function)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("btbcm: no PCI function")
		}
		if fn.Vendor != VendorBroadcom {
			return fmt.Errorf("btbcm: unsupported vendor %04x:%04x", fn.Vendor, fn.Device)
		}
		if fn.BARs[0].Size == 0 {
			return errors.New("btbcm: BAR0 not assigned")
		}
		var bar2 mmio.Regs
		if fn.BARs[2].Size > 0 {
			bar2 = regs(fn.BARs[2].CPU)
		}
		alloc := fn.DMA
		if alloc == nil {
			alloc = d.DMA
		}
		ctl, err := New(fn, regs(fn.BARs[0].CPU), bar2, alloc)
		if err != nil {
			return err
		}
		defer ctl.Close()
		d.Ready(ctl)
		<-ctx.Done()
		return nil
	}}
}
