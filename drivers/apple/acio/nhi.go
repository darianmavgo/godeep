package acio

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/usb4"
	"godeep/kernel/dma"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
)

// Apple's NHI register layout (Linux's apple.c apple_nhi_ring_layout):
// per-hop windows 0x4000 apart, descriptor registers at +0 (base lo/hi,
// producer/consumer, size), options at +0x10.
const (
	nhiHopCount   = 0x0
	nhiTXDesc     = 0x10000
	nhiRXDesc     = 0x80000
	nhiStride     = 0x4000
	nhiOptions    = 0x10
	nhiIRQStatus  = 0xd0000
	nhiIRQEnable  = 0xd0010
	pdfStride     = 0x4000
	ctlTXEntries  = 2 // of the 232 shared TX entries, control ring 0 gets two
	ctlTimeout    = time.Second
	ctlRetries    = 4 // TB_CTL_RETRIES
	sofEOFAllMask = 0xffff<<16 | 0xffff
)

// ring is one NHI DMA ring, owned by the router goroutine.
type ring struct {
	nhi   mmio.Regs
	tx    bool
	hop   int
	size  int
	desc  *dma.Buffer
	bufs  *dma.Buffer // size frames of usb4.MaxFrame
	slot  []int       // which frame buffer each descriptor holds
	head  int         // next descriptor to post
	tail  int         // oldest posted, not yet completed
	frame int         // RX: frame size the NHI is told
}

func (r *ring) reg(off uint64) uint64 {
	base := uint64(nhiRXDesc)
	if r.tx {
		base = nhiTXDesc
	}
	return base + uint64(r.hop)*nhiStride + off
}

func newRing(nhi, pdf mmio.Regs, alloc *dma.Allocator, tx bool, hop, size int) (*ring, error) {
	r := &ring{nhi: nhi, tx: tx, hop: hop, size: size, slot: make([]int, size)}
	var err error
	if r.desc, err = alloc.Alloc(size*usb4.DescSize, 4096); err != nil {
		return nil, err
	}
	if r.bufs, err = alloc.Alloc(size*usb4.MaxFrame, 4096); err != nil {
		r.desc.Free()
		return nil, err
	}
	for i := range r.slot {
		r.slot[i] = i
	}
	// tb_ring_start for a raw ring (the control channel computes its own
	// CRC): base, size, then options with the valid bit.
	nhi.Write32(r.reg(0), uint32(r.desc.Bus))
	nhi.Write32(r.reg(4), uint32(r.desc.Bus>>32))
	opts := r.reg(nhiOptions)
	if tx {
		nhi.Write32(r.reg(12), uint32(size))
		nhi.Write32(opts+4, ctlTXEntries)
	} else {
		r.frame = usb4.MaxFrame
		nhi.Write32(r.reg(12), uint32(r.frame)<<16|uint32(size))
		nhi.Write32(opts+4, sofEOFAllMask)
		pdf.Write32(uint64(hop)*pdfStride, sofEOFAllMask)
	}
	// Linux writes the valid bit and the E2E flags together: firmware
	// samples them at once.
	nhi.Write32(opts, usb4.RingEnable|usb4.RingRaw)
	if !tx {
		for !r.full() { // give the NHI every buffer but one
			r.post(0, 0, 0)
		}
	}
	return r, nil
}

func (r *ring) full() bool { return (r.head+1)%r.size == r.tail }

// post writes the descriptor at head for its frame buffer and tells the
// NHI (producer for TX, consumer for RX).
func (r *ring) post(length int, eof, sof uint8) {
	b := r.slot[r.head]
	d := usb4.Desc{Phys: r.bufs.Bus + uint64(b*usb4.MaxFrame), Flags: usb4.DescPosted}
	if r.tx {
		d.Length, d.EOF, d.SOF = uint16(length), eof, sof
	}
	var raw [usb4.DescSize]byte
	d.Put(raw[:])
	off := r.head * usb4.DescSize
	for i := 0; i < usb4.DescSize; i += 4 {
		r.desc.Store32(off+i, uint32(raw[i])|uint32(raw[i+1])<<8|uint32(raw[i+2])<<16|uint32(raw[i+3])<<24)
	}
	r.head = (r.head + 1) % r.size
	if r.tx {
		r.nhi.Write32(r.reg(8), uint32(r.head)<<16)
	} else {
		r.nhi.Write32(r.reg(8), uint32(r.head))
	}
}

// done reports the descriptor at tail as completed and returns its third
// dword.
func (r *ring) done() (usb4.Desc, bool) {
	if r.head == r.tail {
		return usb4.Desc{}, false
	}
	d := usb4.ParseDescWord(r.desc.Load32(r.tail*usb4.DescSize + 8))
	return d, d.Flags&usb4.DescCompleted != 0
}

// send queues one control packet; it reaps finished TX descriptors first.
func (r *ring) send(t usb4.PacketType, words []uint32) error {
	for {
		if _, ok := r.done(); !ok {
			break
		}
		r.tail = (r.tail + 1) % r.size
	}
	if r.full() {
		return errors.New("acio: control TX ring full")
	}
	b, err := usb4.Frame(words)
	if err != nil {
		return err
	}
	copy(r.bufs.Bytes[r.slot[r.head]*usb4.MaxFrame:], b)
	r.post(len(b), uint8(t), uint8(t))
	return nil
}

// recv returns the next received frame, if one is there, and gives its
// buffer back to the NHI.
func (r *ring) recv() (usb4.PacketType, []byte, bool) {
	d, ok := r.done()
	if !ok {
		return 0, nil, false
	}
	b := r.slot[r.tail]
	n := int(d.Length)
	if n == 0 {
		n = r.frame // a length of 0 is a full frame (12-bit field)
	}
	frame := append([]byte(nil), r.bufs.Bytes[b*usb4.MaxFrame:b*usb4.MaxFrame+min(n, usb4.MaxFrame)]...)
	r.tail = (r.tail + 1) % r.size
	r.slot[r.head] = b
	r.post(0, 0, 0)
	return usb4.PacketType(d.EOF), frame, true
}

// stop turns the ring off (tb_ring_stop) and frees its memory.
func (r *ring) stop() {
	r.nhi.Write32(r.reg(nhiOptions), 0)
	r.nhi.Write32(r.reg(0), 0)
	r.nhi.Write32(r.reg(4), 0)
	r.nhi.Write32(r.reg(8), 0)
	r.nhi.Write32(r.reg(12), 0)
	r.desc.Free()
	r.bufs.Free()
}

// ctl is the control channel on ring 0.
type ctl struct {
	tx, rx *ring
	nhi    mmio.Regs
	irq    *irq.Line // optional RX0 interrupt line (polled if nil)
	seq    uint8
	events func(usb4.Packet) // hot-plug events and notifications that arrive meanwhile
	bad    int               // frames dropped (CRC, malformed)
}

// Read implements usb4.ConfigSpace.
func (c *ctl) Read(ctx context.Context, r usb4.Route, sp usb4.Space, port uint8, off uint16, n int) ([]uint32, error) {
	return c.read(ctx, r, sp, port, off, n)
}

// Write implements usb4.ConfigSpace.
func (c *ctl) Write(ctx context.Context, r usb4.Route, sp usb4.Space, port uint8, off uint16, data []uint32) error {
	return c.write(ctx, r, sp, port, off, data)
}

// poll handles everything received; a reply matching want is returned.
func (c *ctl) poll(want func(usb4.Packet) bool) (usb4.Packet, bool) {
	for {
		t, frame, ok := c.rx.recv()
		if !ok {
			return usb4.Packet{}, false
		}
		w, err := usb4.Unframe(frame)
		if err != nil {
			c.bad++
			continue
		}
		p, err := usb4.Parse(t, w)
		if err != nil {
			c.bad++
			continue
		}
		// tb_ctl_rx_callback: hot-plug events, XDomain requests and
		// asynchronous error notifications aren't replies.
		if t == usb4.PktEvent || t == usb4.PktXDomainReq || (t == usb4.PktError && p.Err.Async()) {
			c.event(p)
			continue
		}
		if want != nil && want(p) {
			return p, true
		}
		c.bad++ // a reply nobody waits for (late, after a timeout)
	}
}

func (c *ctl) event(p usb4.Packet) {
	switch {
	case p.Type == usb4.PktEvent:
		c.tx.send(usb4.PktError, usb4.AckPlug(p.Route, p.Port, p.Plug < 0))
	case p.Type == usb4.PktError && p.Err.Async():
		c.tx.send(usb4.PktNotifyAck, usb4.NotifyAck(p.Route))
	}
	if c.events != nil {
		c.events(p)
	}
}

// request sends a read or write and waits for its reply, retrying with
// the next sequence number like tb_cfg_read_raw.
func (c *ctl) request(ctx context.Context, t usb4.PacketType, r usb4.Route, a usb4.Address, data []uint32) (usb4.Packet, error) {
	var lastErr error
	for try := 0; try < ctlRetries; try++ {
		a.Seq = c.seq
		c.seq = (c.seq + 1) & 3
		var words []uint32
		var err error
		if t == usb4.PktRead {
			words, err = usb4.ReadRequest(r, a)
		} else {
			words, err = usb4.WriteRequest(r, a, data)
			a.Length = uint8(len(data))
		}
		if err != nil {
			return usb4.Packet{}, err
		}
		if err := c.tx.send(t, words); err != nil {
			return usb4.Packet{}, err
		}
		deadline := time.Now().Add(ctlTimeout)
		for time.Now().Before(deadline) {
			if p, ok := c.poll(func(p usb4.Packet) bool { return p.Matches(t, r, a) }); ok {
				if p.Type == usb4.PktError {
					return p, fmt.Errorf("acio: %v at route %#x port %d", p.Err, uint64(p.Route), p.Port)
				}
				return p, nil
			}
			if c.irq != nil {
				select {
				case <-c.irq.C:
					if c.nhi != nil {
						if st := c.nhi.Read32(nhiIRQStatus); st != 0 {
							c.nhi.Write32(nhiIRQStatus, st)
						}
					}
					c.irq.Done()
				case <-time.After(2 * time.Millisecond):
				case <-ctx.Done():
					return usb4.Packet{}, ctx.Err()
				}
			} else {
				if err := ctx.Err(); err != nil {
					return usb4.Packet{}, err
				}
				time.Sleep(100 * time.Microsecond)
			}
		}
		lastErr = fmt.Errorf("acio: no reply to %s of %v %#x+%d (route %#x)", kind(t), a.Space, a.Offset, a.Length, uint64(r))
	}
	return usb4.Packet{}, lastErr
}

func kind(t usb4.PacketType) string {
	if t == usb4.PktRead {
		return "read"
	}
	return "write"
}

func (c *ctl) read(ctx context.Context, r usb4.Route, sp usb4.Space, port uint8, off uint16, n int) ([]uint32, error) {
	p, err := c.request(ctx, usb4.PktRead, r, usb4.Address{Offset: off, Length: uint8(n), Port: port, Space: sp}, nil)
	if err != nil {
		return nil, err
	}
	return p.Data, nil
}

func (c *ctl) write(ctx context.Context, r usb4.Route, sp usb4.Space, port uint8, off uint16, data []uint32) error {
	_, err := c.request(ctx, usb4.PktWrite, r, usb4.Address{Offset: off, Port: port, Space: sp}, data)
	return err
}

// rootRouter is what bring-up learned about the host router.
type rootRouter struct {
	hdr    usb4.SwitchHeader
	apple  uint16 // offset of the Apple VSE capability
	ports  []usb4.PortHeader
	locked int // lane adapters that were locked
}

// bringUp does what tb_switch_configure and apple_nhi_probe do for the
// root router once the control channel runs: enumerate it (enabled,
// notification timeout, CM USB4 version), find Apple's capability, unlock
// the lane adapters, and write the cable information, which starts the
// link.
func (c *ctl) bringUp(ctx context.Context, cableInfo uint32) (rootRouter, error) {
	var rt rootRouter
	w, err := c.read(ctx, 0, usb4.SpaceSwitch, 0, 0, usb4.HeaderDwords)
	if err != nil {
		return rt, fmt.Errorf("root router header: %w", err)
	}
	if rt.hdr, err = usb4.ParseSwitchHeader(w); err != nil {
		return rt, err
	}
	cfg := rt.hdr.Configure().Words()
	if err := c.write(ctx, 0, usb4.SpaceSwitch, 0, usb4.RouterCS1, cfg[:]); err != nil {
		return rt, fmt.Errorf("enumerating the root router: %w", err)
	}
	rt.apple, err = usb4.FindVSE(rt.hdr.FirstCap, usb4.VSEApple, func(off uint16) (uint32, uint32, error) {
		v, err := c.read(ctx, 0, usb4.SpaceSwitch, 0, off, 2)
		if err != nil {
			return 0, 0, err
		}
		return v[0], v[1], nil
	})
	if err != nil {
		return rt, fmt.Errorf("Apple capability: %w", err)
	}
	for port := uint8(1); port <= rt.hdr.MaxPort; port++ {
		w, err := c.read(ctx, 0, usb4.SpacePort, port, 0, usb4.PortHeaderDwords)
		if err != nil {
			continue // Linux skips adapters it can't read
		}
		ph, err := usb4.ParsePortHeader(w)
		if err != nil {
			continue
		}
		rt.ports = append(rt.ports, ph)
		if ph.Type != usb4.PortLane || rt.hdr.USB4Version() == 0 {
			continue
		}
		v, err := c.read(ctx, 0, usb4.SpacePort, port, usb4.AdpCS4, 1)
		if err != nil || v[0]&usb4.AdpCS4Lck == 0 {
			continue
		}
		rt.locked++
		c.write(ctx, 0, usb4.SpacePort, port, usb4.AdpCS4, []uint32{v[0] &^ usb4.AdpCS4Lck}) // a warning in Linux
	}
	if err := c.write(ctx, 0, usb4.SpaceSwitch, 0, rt.apple+usb4.AppleCableInfoOff, []uint32{cableInfo}); err != nil {
		return rt, fmt.Errorf("writing the cable information: %w", err)
	}
	return rt, nil
}
