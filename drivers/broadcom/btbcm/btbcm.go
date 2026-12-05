// Package btbcm drives the BCM4387's Bluetooth function (PCI 14e4:5f71, the
// Mac's combo module) after Linux's drivers/bluetooth/hci_bcm4377.c, and
// runs godeep's Bluetooth host (net/bluetooth) on it.
//
// The controller boots firmware the host hands it by DMA, then talks
// through "converged IPC": transfer rings the host fills (control
// messages, HCI commands, ACL data) and completion rings the controller
// fills (acknowledgements, HCI events, incoming ACL data), with their
// indexes in a small shared array. Linux takes an MSI when the controller
// writes a completion; this driver polls the completion heads instead.
//
// Status: not tested against the real controller yet (needs a native boot
// on this Mac); the host stack above it is tested against the same
// controller through Linux (board/hosted, GODEEP_HCI).
package btbcm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/bluetooth/hci"
	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/net/bluetooth"
)

// Compatible matches the Bluetooth function by vendor and device: it has
// the same PCI class as the Wi-Fi function (drivers/pci publishes
// pciVVVV,DDDD for functions with such a driver).
const (
	Compatible     = "pci14e4,5f71"
	VendorBroadcom = 0x14e4
	DeviceBCM4387  = 0x5f71
)

// BCM4387 configuration (bcm4377_hw_variants[BCM4387]).
const (
	otpOffset       = 0x413c
	otpSize         = 0xe0
	bar0Window1     = 0x18002000
	bar0Window2     = 0x18109000
	bar0Core2Win2   = 0x18106000
	dmaWindow       = 0xfffffe00 // the controller only reaches [0, this)
	cfgBar0Window1  = 0x80
	cfgBar0Window2  = 0x70
	cfgCore2Window1 = 0x74
	cfgCore2Window2 = 0x78
	cfgBar2Window   = 0x84
	cfgSubsysCtrl   = 0x88

	bar0FWDoorbell = 0x140
	bar0RTIControl = 0x144
	bar0Sleep      = 0x150
	bar0Doorbell   = 0x174
	bar0HostWinLo  = 0x590
	bar0HostWinHi  = 0x594
	bar0HostWinSz  = 0x598

	bar2Bootstage = 0x200454
	bar2FWLo      = 0x200478
	bar2FWHi      = 0x20047c
	bar2FWSize    = 0x200480
	bar2CtxLo     = 0x20048c
	bar2CtxHi     = 0x200450
	bar2RTIStatus = 0x20045c
	bar2RTIWinLo  = 0x200494
	bar2RTIWinHi  = 0x200498
	bar2RTIWinSz  = 0x20049c

	sleepAwake = 2
)

// Board is what the device tree says about this Mac's module.
type Board struct {
	Type    string // brcm,board-type: "apple,madagascar"
	Cal     []byte // brcm,taurus-cal-blob
	BFCal   []byte // brcm,taurus-bf-cal-blob (beamforming; stepping c2)
	Address []byte // local-bd-address, 6 bytes as sent; nil: none
}

// Driver returns the driver; regs maps a BAR, board reads the device tree.
func Driver(regs func(base uint64) mmio.Regs, board func() Board) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		fn, ok := d.Config.(*pci.Function)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			// the device tree's node for the module (bluetooth@0,1 under
			// the PCIe port) has this compatible too: it only carries the
			// calibration (btBoard); the PCI function is the device
			d.Ready(dtNode{})
			<-ctx.Done()
			return nil
		}
		if fn.Vendor != VendorBroadcom || fn.Device != DeviceBCM4387 {
			return fmt.Errorf("btbcm: unsupported %04x:%04x", fn.Vendor, fn.Device)
		}
		if fn.DMA == nil {
			return errors.New("btbcm: no DMA memory")
		}
		b := board()
		if b.Type == "" || len(b.Cal) == 0 || len(b.BFCal) == 0 {
			return errors.New("btbcm: the device tree has no brcm,board-type or taurus calibration blobs")
		}
		c := &ctl{fn: fn, board: b, logf: d.Logf}
		if err := c.probe(ctx, regs); err != nil {
			return err // buffers stay allocated: the chip may still write them
		}
		defer c.free()
		if !d.Proc.Go(c.poll) {
			return errors.New("btbcm: can't start the ring poller")
		}
		if err := c.open(ctx); err != nil {
			return err
		}
		return hci.Serve(ctx, d, bluetooth.Config{Transport: c, Setup: c.setup, Name: "BCM4387 " + c.stepping})
	}}
}

// dtNode is the service of the device tree's node for the module.
type dtNode struct{}

func (dtNode) String() string { return "device tree node: calibration for the PCI function (bt0)" }

type xferRing struct {
	spec       xferSpec
	ring, pay  *dma.Buffer // entries (nil if virtual); mapped payloads
	generation byte
	used       [ringEntries]bool // message ids awaiting an acknowledgement
	waiters    map[byte]chan struct{}
}

type complRing struct {
	spec    complSpec
	ring    *dma.Buffer
	enabled bool
}

// ctl is one controller. mu guards the rings and the shared indexes; the
// poller is the only reader of the completion rings.
type ctl struct {
	fn             *pci.Function
	board          Board
	logf           func(string, ...any)
	bar0, bar2     mmio.Regs
	stepping       string
	vendor         string
	ctx, state     *dma.Buffer
	periph         *dma.Buffer
	mu             sync.Mutex
	xfer           [nXferRings]*xferRing
	compl          [nComplRings]*complRing
	rx             chan []byte
	rxDropped      int
	pollWake       chan struct{}
	stats          struct{ in, out, acks int }
	bootstage, rti uint32
}

func (c *ctl) free() {
	for _, r := range c.xfer {
		if r != nil {
			if r.ring != nil {
				r.ring.Free()
			}
			if r.pay != nil {
				r.pay.Free()
			}
		}
	}
	for _, r := range c.compl {
		if r != nil && r.ring != nil {
			r.ring.Free()
		}
	}
	for _, b := range []*dma.Buffer{c.ctx, c.state, c.periph} {
		if b != nil {
			b.Free()
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// probe sets up the chip's windows, reads the OTP, boots the firmware and
// starts RTI (bcm4377_probe).
//
// Linux resets the function, waits 100 ms, writes the windows, and only
// then reads the boot stage at BAR2 0x200454. It never reads BAR2 offset
// 0: that access crashes the chip, and every later read faults too. The
// boots through 12-05 did the reset first and then read those low
// offsets, so the retry without a reset ran on a chip that was already
// crashed. This tries the chip as m1n1 left it, and reads only the boot
// stage. One function reset follows only if that read faults or the chip
// is not at stage 0.
func (c *ctl) probe(ctx context.Context, regs func(uint64) mmio.Regs) error {
	err := c.probeOnce(ctx, regs, false)
	if err == nil || (!errors.Is(err, errBAR2) && !errors.Is(err, errNeedReset)) {
		return err
	}
	c.logf("%v; resetting the function once", err)
	return c.probeOnce(ctx, regs, true)
}

var (
	errBAR2      = errors.New("btbcm: BAR2 faults")
	errNeedReset = errors.New("btbcm: chip is not at boot stage 0")
)

// read32 reads one register, returning a bus fault (godeep turns it into a
// panic in this goroutine) as an error instead of dying. The panic's
// address is FAR_EL1.
func read32(r mmio.Regs, off uint64) (v uint32, err error) {
	defer func() {
		if p := recover(); p != nil {
			msg := fmt.Sprint(p)
			if a, ok := p.(interface{ Addr() uintptr }); ok {
				msg += fmt.Sprintf(" [addr %#x]", a.Addr())
			}
			err = errors.New(msg)
		}
	}()
	return r.Read32(off), nil
}

// windows maps the backplane the way Linux's bcm4377_init_cfg does, then
// logs the readback, the raw BAR dwords, and the root port's memory window.
func (c *ctl) windows() {
	cmd := c.fn.ConfigRead32(pci.COMMAND) & 0xffff
	c.fn.ConfigWrite32(pci.COMMAND, cmd|pci.CMD_MEMORY|pci.CMD_BUS_MASTER|1<<10)
	c.fn.ConfigWrite32(cfgBar0Window1, bar0Window1)
	c.fn.ConfigWrite32(cfgBar0Window2, bar0Window2)
	c.fn.ConfigWrite32(cfgCore2Window1, 0x18011000)
	c.fn.ConfigWrite32(cfgCore2Window2, bar0Core2Win2)
	c.fn.ConfigWrite32(cfgBar2Window, 0x19000000)
	ctrl := c.fn.ConfigRead32(cfgSubsysCtrl)
	c.fn.ConfigWrite32(cfgSubsysCtrl, ctrl&^(1<<19)|1<<16)
	root := "none"
	if w, ok := c.fn.MemWindow(); ok {
		root = fmt.Sprintf("%#08x", w)
	}
	c.logf("btbcm: windows bar0 %#08x %#08x core2 %#08x %#08x bar2 %#08x (want 0x19000000) subsys %#08x",
		c.fn.ConfigRead32(cfgBar0Window1), c.fn.ConfigRead32(cfgBar0Window2),
		c.fn.ConfigRead32(cfgCore2Window1), c.fn.ConfigRead32(cfgCore2Window2),
		c.fn.ConfigRead32(cfgBar2Window), c.fn.ConfigRead32(cfgSubsysCtrl))
	c.logf("btbcm: cfg BAR0 %#08x %#08x BAR2 %#08x %#08x root MEM_BASE %s",
		c.fn.ConfigRead32(pci.BAR0), c.fn.ConfigRead32(pci.BAR0+4),
		c.fn.ConfigRead32(pci.BAR0+8), c.fn.ConfigRead32(pci.BAR0+12), root)
}

func (c *ctl) probeOnce(ctx context.Context, regs func(uint64) mmio.Regs, reset bool) error {
	if reset {
		if err := c.flr(ctx); err != nil {
			c.logf("btbcm: function reset: %v; continuing", err)
		}
		if err := sleep(ctx, 100*time.Millisecond); err != nil { // the BARs crash the chip if touched sooner
			return err
		}
	}
	c.windows()
	if c.fn.BARs[0].Size < otpOffset+otpSize || c.fn.BARs[2].Size < bar2RTIWinSz+4 {
		return fmt.Errorf("btbcm: BARs too small (BAR0 %#x, BAR2 %#x)", c.fn.BARs[0].Size, c.fn.BARs[2].Size)
	}
	if c.fn.BARs[0].CPU == 0 || c.fn.BARs[2].CPU == 0 {
		return fmt.Errorf("btbcm: BARs not assigned (BAR0 %#x, BAR2 %#x)", c.fn.BARs[0].CPU, c.fn.BARs[2].CPU)
	}
	c.bar0, c.bar2 = regs(c.fn.BARs[0].CPU), regs(c.fn.BARs[2].CPU)
	otp := make([]byte, otpSize)
	for i := 0; i < otpSize; i += 4 {
		binary.LittleEndian.PutUint32(otp[i:], c.bar0.Read32(uint64(otpOffset+i)))
	}
	var err error
	if c.stepping, c.vendor, err = parseOTP(otp); err != nil {
		return err
	}
	c.logf("btbcm: BCM4387 stepping %s, module vendor %s, board %s (BAR0 %#x+%#x, BAR2 %#x+%#x)", c.stepping, c.vendor, c.board.Type,
		c.fn.BARs[0].CPU, c.fn.BARs[0].Size, c.fn.BARs[2].CPU, c.fn.BARs[2].Size)
	stage, err := read32(c.bar2, bar2Bootstage)
	if err != nil {
		return fmt.Errorf("%w: boot stage %#x: %v", errBAR2, bar2Bootstage, err)
	}
	c.logf("btbcm: boot stage %#x", stage)
	if stage != 0 && !reset {
		return fmt.Errorf("%w: %#x", errNeedReset, stage)
	}
	if c.xfer[0] == nil {
		if err := c.allocate(); err != nil {
			return err
		}
	}
	if err := c.boot(ctx); err != nil {
		return err
	}
	return c.startRTI(ctx)
}

// flr is a PCIe function level reset, keeping the config the scan set up.
func (c *ctl) flr(ctx context.Context) error {
	pcie := uint64(0)
	for p := uint64(c.fn.ConfigRead32(0x34) & 0xfc); p != 0; {
		v := c.fn.ConfigRead32(p)
		if v&0xff == 0x10 {
			pcie = p
			break
		}
		p = uint64(v >> 8 & 0xfc)
	}
	if pcie == 0 {
		return errors.New("no PCIe capability")
	}
	if c.fn.ConfigRead32(pcie+4)&(1<<28) == 0 {
		return errors.New("no function level reset")
	}
	var saved [16]uint32
	for i := range saved {
		saved[i] = c.fn.ConfigRead32(uint64(4 * i))
	}
	devctl := c.fn.ConfigRead32(pcie+8) & 0xffff // status bits above are write-1-to-clear
	c.fn.ConfigWrite32(pcie+8, devctl|1<<15)
	if err := sleep(ctx, 100*time.Millisecond); err != nil {
		return err
	}
	for i := 4; i <= 9; i++ { // BARs
		c.fn.ConfigWrite32(uint64(4*i), saved[i])
	}
	c.fn.ConfigWrite32(0x0c, saved[3])
	c.fn.ConfigWrite32(0x3c, saved[15])
	c.fn.ConfigWrite32(pci.COMMAND, saved[1]&0xffff)
	return nil
}

// alloc is a DMA buffer the controller can reach.
func (c *ctl) alloc(size int) (*dma.Buffer, error) {
	b, err := c.fn.DMA.Alloc(size, 4096)
	if err != nil {
		return nil, err
	}
	if b.Bus+uint64(size) > dmaWindow {
		b.Free()
		return nil, fmt.Errorf("btbcm: DMA buffer at %#x is outside the controller's 32-bit window", b.Bus)
	}
	clear(b.Bytes[:size])
	return b, nil
}

func (c *ctl) allocate() error {
	var err error
	for i := range xferSpecs {
		s := xferSpecs[i]
		r := &xferRing{spec: s, waiters: map[byte]chan struct{}{}}
		if !s.virtual {
			if r.ring, err = c.alloc(ringEntries * (entrySize + s.payload)); err != nil {
				return err
			}
		}
		if s.mapped > 0 {
			if r.pay, err = c.alloc(ringEntries * s.mapped); err != nil {
				return err
			}
		}
		c.xfer[i] = r
	}
	for i := range complSpecs {
		s := complSpecs[i]
		r := &complRing{spec: s}
		if r.ring, err = c.alloc(s.entries * (entrySize + s.payload)); err != nil {
			return err
		}
		c.compl[i] = r
	}
	if c.ctx, err = c.alloc(contextSize); err != nil {
		return err
	}
	if c.state, err = c.alloc(ringStateSize); err != nil {
		return err
	}
	if c.periph, err = c.alloc(0x20); err != nil {
		return err
	}
	encodeContext(c.ctx.Bytes, contextAddrs{
		peripheralInfo: c.periph.Bus, ringState: c.state.Bus,
		controlCompl: c.compl[complControlAck].ring.Bus, controlXfer: c.xfer[xferControl].ring.Bus,
	})
	c.rx = make(chan []byte, 256)
	c.pollWake = make(chan struct{}, 1)
	return nil
}

// waitStage polls the boot stage and RTI status until they change from
// what was last seen (the MSI Linux waits for), then records them.
func (c *ctl) waitStage(ctx context.Context, timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for {
		bs, rti := c.bar2.Read32(bar2Bootstage), c.bar2.Read32(bar2RTIStatus)
		if bs != c.bootstage || rti != c.rti {
			c.bootstage, c.rti = bs, rti
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("timed out at boot stage %d, RTI %d", bs, rti)
		}
		if err := sleep(ctx, 2*time.Millisecond); err != nil {
			return err
		}
	}
}

func (c *ctl) firmware(suffix string) ([]byte, string, error) {
	names := firmwareNames(c.stepping, c.board.Type, c.vendor, suffix)
	for _, n := range names {
		if b, err := fwFS.ReadFile("fw/" + n); err == nil {
			return b, n, nil
		}
	}
	return nil, "", fmt.Errorf("btbcm: no firmware fw/%s (copy it with tools/omarchy/btfw.sh)", names[0])
}

func (c *ctl) boot(ctx context.Context) error {
	c.bootstage, c.rti = c.bar2.Read32(bar2Bootstage), c.bar2.Read32(bar2RTIStatus)
	if c.bootstage != 0 || c.rti != 0 {
		return fmt.Errorf("btbcm: boot stage %d, RTI %d after reset (want 0, 0)", c.bootstage, c.rti)
	}
	img, name, err := c.firmware("bin")
	if err != nil {
		return err
	}
	fw, err := c.alloc(len(img))
	if err != nil {
		return fmt.Errorf("btbcm: firmware buffer (%d bytes): %w", len(img), err)
	}
	defer fw.Free()
	copy(fw.Bytes, img)
	c.bar0.Write32(bar0HostWinLo, 0)
	c.bar0.Write32(bar0HostWinHi, 0)
	c.bar0.Write32(bar0HostWinSz, dmaWindow)
	c.bar2.Write32(bar2FWLo, uint32(fw.Bus))
	c.bar2.Write32(bar2FWHi, uint32(fw.Bus>>32))
	c.bar2.Write32(bar2FWSize, uint32(len(img)))
	c.bar0.Write32(bar0FWDoorbell, 0)
	if err := c.waitStage(ctx, 5*time.Second); err != nil {
		return fmt.Errorf("btbcm: firmware %s: %w", name, err)
	}
	if c.bootstage != 2 {
		return fmt.Errorf("btbcm: firmware %s: boot stage %d, want 2", name, c.bootstage)
	}
	c.logf("btbcm: booted %s (%d bytes)", name, len(img))
	return nil
}

func (c *ctl) startRTI(ctx context.Context) error {
	c.bar0.Write32(bar0RTIControl, 1)
	if err := c.waitStage(ctx, time.Second); err != nil || c.rti != 1 {
		return fmt.Errorf("btbcm: RTI state 1: %v (status %d)", err, c.rti)
	}
	c.bar2.Write32(bar2RTIWinLo, 0)
	c.bar2.Write32(bar2RTIWinHi, 0)
	c.bar2.Write32(bar2RTIWinSz, dmaWindow)
	c.bar2.Write32(bar2CtxLo, uint32(c.ctx.Bus))
	c.bar2.Write32(bar2CtxHi, uint32(c.ctx.Bus>>32))
	c.bar0.Write32(bar0RTIControl, 2)
	if err := c.waitStage(ctx, time.Second); err != nil || c.rti != 2 {
		return fmt.Errorf("btbcm: RTI state 2: %v (status %d)", err, c.rti)
	}
	c.mu.Lock()
	c.compl[complControlAck].enabled = true
	c.mu.Unlock()
	return nil
}

// get16 and set16 access the shared indexes with whole-word accesses
// (the host's indexes never share a word with the controller's).
func (c *ctl) get16(off int) uint16 {
	return uint16(c.state.Load32(off&^3) >> (8 * (off & 2)))
}

func (c *ctl) set16(off int, v uint16) {
	w := c.state.Load32(off &^ 3)
	shift := 8 * (off & 2)
	c.state.Store32(off&^3, w&^(0xffff<<shift)|uint32(v)<<shift)
}

func (c *ctl) doorbell(idx int, v uint16) {
	c.bar0.Write32(bar0Doorbell, uint32(v)<<16|uint32(idx)<<8|1<<5)
}

// enqueue puts data on transfer ring id; with wait it returns once the
// controller acknowledged it (control messages).
func (c *ctl) enqueue(ctx context.Context, id int, data []byte, wait bool) error {
	c.mu.Lock()
	r := c.xfer[id]
	s := r.spec
	if len(data) > s.payload && len(data) > s.mapped {
		c.mu.Unlock()
		return fmt.Errorf("btbcm: %d-byte packet too big for ring %d", len(data), id)
	}
	head, tail := c.get16(xferHead(id)), c.get16(xferTail(id))
	next := (head + 1) % ringEntries
	if next == tail {
		c.mu.Unlock()
		return errRingFull
	}
	msgid := -1
	for i, u := range r.used {
		if !u {
			msgid = i
			break
		}
	}
	if msgid < 0 {
		c.mu.Unlock()
		return errRingFull
	}
	r.used[msgid] = true
	raw := uint16(r.generation)<<8 | uint16(msgid)
	off := int(head) * (entrySize + s.payload)
	e := r.ring.Bytes[off : off+entrySize]
	if len(data) <= s.payload {
		putXferEntry(e, flagInFooter, len(data), 0, raw)
		copy(r.ring.Bytes[off+entrySize:], data)
	} else {
		putXferEntry(e, flagMapped, len(data), r.pay.Bus+uint64(msgid*s.mapped), raw)
		copy(r.pay.Bytes[msgid*s.mapped:], data)
	}
	var done chan struct{}
	if wait {
		done = make(chan struct{})
		r.waiters[byte(msgid)] = done
	}
	c.bar0.Write32(bar0Sleep, sleepAwake)
	c.set16(xferHead(id), next) // an atomic store: the entry is visible first
	if !s.sync {
		c.doorbell(s.doorbell, next)
	}
	c.stats.out++
	c.mu.Unlock()
	c.kick()
	if !wait {
		return nil
	}
	t := time.NewTimer(time.Second)
	defer t.Stop()
	select {
	case <-done:
		return nil
	case <-t.C:
	case <-ctx.Done():
	}
	c.mu.Lock()
	delete(r.waiters, byte(msgid))
	c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("btbcm: ring %d: no acknowledgement", id)
}

var errRingFull = errors.New("btbcm: ring full")

// open creates the HCI, ACL and SCO rings (bcm4377_hci_open).
func (c *ctl) open(ctx context.Context) error {
	for _, id := range []int{complHCIACLAck, complHCIACLEvt, complSCOAck, complSCOEvt} {
		r := c.compl[id]
		clear(r.ring.Bytes[:r.spec.entries*(entrySize+r.spec.payload)])
		if err := c.enqueue(ctx, xferControl, createComplMsg(r.spec, r.ring.Bus), true); err != nil {
			return fmt.Errorf("btbcm: creating completion ring %d: %w", id, err)
		}
		c.mu.Lock()
		r.enabled = true
		c.mu.Unlock()
	}
	for _, id := range []int{xferHCIH2D, xferHCID2H, xferSCOH2D, xferSCOD2H, xferACLH2D, xferACLD2H} {
		r := c.xfer[id]
		var bus uint64
		if r.ring != nil {
			bus = r.ring.Bus
		}
		c.mu.Lock()
		c.set16(xferHead(id), 0)
		r.generation++
		r.used = [ringEntries]bool{}
		c.mu.Unlock()
		if err := c.enqueue(ctx, xferControl, createXferMsg(r.spec, bus), true); err != nil {
			return fmt.Errorf("btbcm: creating transfer ring %d: %w", id, err)
		}
		c.mu.Lock()
		if r.spec.d2hOnly { // empty buffers for incoming ACL data
			for i := 0; i < ringEntries; i++ {
				putXferEntry(r.ring.Bytes[i*entrySize:], flagMapped, r.spec.mapped,
					r.pay.Bus+uint64(i*r.spec.mapped), uint16(r.generation)<<8|uint16(i))
			}
		}
		if r.spec.virtual || r.spec.d2hOnly { // let the controller send
			c.set16(xferHead(id), 0xf)
			c.doorbell(r.spec.doorbell, 0xf)
		}
		c.mu.Unlock()
	}
	c.logf("btbcm: rings up")
	return nil
}

func (c *ctl) kick() {
	select {
	case c.pollWake <- struct{}{}:
	default:
	}
}

// poll services the completion rings: quickly while traffic flows (a
// mouse reports every few milliseconds), slowly when idle.
func (c *ctl) poll(ctx context.Context) {
	idle := 0
	for ctx.Err() == nil {
		if c.service() {
			idle = 0
		} else {
			idle++
		}
		d := time.Millisecond
		if idle > 1000 { // a second without traffic
			d = 20 * time.Millisecond
		}
		t := time.NewTimer(d)
		select {
		case <-t.C:
		case <-c.pollWake:
			t.Stop()
			idle = 0
		case <-ctx.Done():
			t.Stop()
		}
	}
}

// service drains every enabled completion ring; it reports whether there
// was anything.
func (c *ctl) service() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	any := false
	if rti := c.bar2.Read32(bar2RTIStatus); rti > 2 && rti != c.rti {
		c.logf("btbcm: RTI status %d", rti)
		c.rti = rti
	}
	for _, r := range c.compl {
		if r == nil || !r.enabled {
			continue
		}
		id := r.spec.id
		tail := c.get16(complTail(id))
		for n := 0; tail != c.get16(complHead(id)) && n < r.spec.entries; n++ {
			if int(tail) >= r.spec.entries {
				c.logf("btbcm: completion ring %d: bad tail %d", id, tail)
				break
			}
			size := entrySize + r.spec.payload
			e := r.ring.Bytes[int(tail)*size : (int(tail)+1)*size]
			c.completion(r, parseComplEntry(e), e[entrySize:])
			tail = (tail + 1) % uint16(r.spec.entries)
			c.set16(complTail(id), tail)
			any = true
		}
	}
	return any
}

// completion handles one entry: an acknowledgement for a transfer ring
// this host fills, or incoming data on one the controller fills.
func (c *ctl) completion(r *complRing, e complEntry, footer []byte) {
	if e.xfer >= nXferRings || r.spec.xfers&(1<<e.xfer) == 0 || c.xfer[e.xfer] == nil {
		c.logf("btbcm: completion ring %d: entry for transfer ring %d", r.spec.id, e.xfer)
		return
	}
	x := c.xfer[e.xfer]
	gen, msgid := byte(e.msgid>>8), byte(e.msgid)
	switch e.xfer {
	case xferHCID2H, xferACLD2H, xferSCOD2H:
		typ := byte(bluetooth.PktEvent)
		switch e.xfer {
		case xferACLD2H:
			typ = bluetooth.PktACL
		case xferSCOD2H:
			typ = bluetooth.PktSCO
		}
		var payload []byte
		switch {
		case x.spec.d2hOnly && e.flags&flagMapped != 0:
			if gen == x.generation && int(msgid) < ringEntries && e.length <= x.spec.mapped {
				payload = x.pay.Bytes[int(msgid)*x.spec.mapped : int(msgid)*x.spec.mapped+e.length]
			}
		case e.length <= len(footer):
			payload = footer[:e.length]
		}
		if payload != nil && typ != bluetooth.PktSCO {
			pkt := append([]byte{typ}, payload...)
			select {
			case c.rx <- pkt:
				c.stats.in++
			default:
				c.rxDropped++
			}
		}
		head := (c.get16(xferHead(e.xfer)) + 1) % ringEntries // hand the slot back
		c.set16(xferHead(e.xfer), head)
		c.doorbell(x.spec.doorbell, head)
	default:
		if gen != x.generation || int(msgid) >= ringEntries || !x.used[msgid] {
			return
		}
		x.used[msgid] = false
		c.stats.acks++
		if w := x.waiters[msgid]; w != nil {
			delete(x.waiters, msgid)
			close(w)
		}
	}
}

// Send and Recv make the controller a bluetooth.Transport.
func (c *ctl) Send(ctx context.Context, pkt []byte) error {
	if len(pkt) < 2 {
		return errors.New("btbcm: empty packet")
	}
	ring := xferHCIH2D
	switch pkt[0] {
	case bluetooth.PktCommand:
	case bluetooth.PktACL:
		ring = xferACLH2D
	default:
		return fmt.Errorf("btbcm: can't send packet type %d", pkt[0])
	}
	for tries := 0; ; tries++ {
		err := c.enqueue(ctx, ring, pkt[1:], false)
		if !errors.Is(err, errRingFull) || tries == 100 {
			return err
		}
		if err := sleep(ctx, time.Millisecond); err != nil {
			return err
		}
	}
}

func (c *ctl) Recv(ctx context.Context) ([]byte, error) {
	select {
	case p := <-c.rx:
		return p, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// setup sends the module's calibration and regulatory data and, when the
// firmware has only its placeholder address, the Mac's address from the
// device tree (bcm4377_hci_setup, set_bdaddr).
func (c *ctl) setup(ctx context.Context, h *bluetooth.Host) error {
	cal := c.board.Cal
	if c.stepping == "c2" {
		cal = c.board.BFCal
	}
	for i, p := range calibrationCommands(cal) {
		if _, err := h.Command(ctx, opSendCalibration, p); err != nil {
			return fmt.Errorf("btbcm: calibration chunk %d: %w", i, err)
		}
	}
	ptb, name, err := c.firmware("ptb")
	if err != nil {
		return err
	}
	for i, p := range ptbCommands(ptb) {
		if _, err := h.Command(ctx, opSendPTB, p); err != nil {
			return fmt.Errorf("btbcm: %s chunk %d: %w", name, i, err)
		}
	}
	a, err := h.Command(ctx, bluetooth.OpReadBDAddr, nil)
	if err != nil {
		return err
	}
	if defaultAddress(a) {
		if len(c.board.Address) != 6 {
			return errors.New("btbcm: the controller has no address and the device tree gives none")
		}
		if _, err := h.Command(ctx, opSetAddress, c.board.Address); err != nil {
			return fmt.Errorf("btbcm: setting the address: %w", err)
		}
	}
	return nil
}

// String is the transport's counters, for lsdev (through the host's line).
func (c *ctl) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return fmt.Sprintf("rings: in %d, out %d, acks %d, dropped %d", c.stats.in, c.stats.out, c.stats.acks, c.rxDropped)
}
