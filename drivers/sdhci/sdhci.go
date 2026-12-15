// Package sdhci drives an SD Host Controller (the standard register set:
// virtualized's sdhci-pci; the Mac's Genesys GL9755 card reader behind PCIe) with
// an SD card in it, polled and by PIO: card identification, 4-bit bus at
// 25 MHz, single and multi-block reads and writes. The card is published
// as a block.Device (block.Writer unless it's write-protected), so lsblk,
// partitions and FAT/ext4 work as for any disk.
//
// One goroutine owns the controller; requests come over a channel. Every
// register access is a single aligned 32-bit access: the 8- and 16-bit
// registers are reached through the 32-bit word that holds them, and the
// command is written together with the transfer mode (writing the command
// half issues it).
package sdhci

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/pci"
	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// Compatibles: SD host controllers by PCI class (no DMA / SDMA).
const (
	Compatible    = "pciclass,080500"
	CompatibleDMA = "pciclass,080501"

	// Genesys Logic GL9755 PCI IDs (MacBook Pro M1 Pro SD card reader).
	VendorGenesys = 0x17a0
	DeviceGL9755  = 0x9755

	// GL9755 PCI config space registers (Linux sdhci-pci-gli.c).
	gl9755PE    = 0x64
	gl9755PEL0s = 1 << 23
	gl9755PEL1  = 1 << 24
	gl9755WT    = 0x78
	gl9755WTEn  = 1 << 30
)

// Registers (32-bit words).
const (
	SYS_ADDR       = 0x00 // SDMA system address
	BLOCK          = 0x04 // block size (low 12) | SDMA boundary [14:12] | block count (high 16)
	ARGUMENT       = 0x08
	XFER_CMD       = 0x0c // transfer mode (low 16) | command (high 16)
	RESPONSE       = 0x10 // 0x10..0x1c
	BUFFER         = 0x20
	PRESENT        = 0x24
	HOST_CTRL      = 0x28 // host control (byte 0), power (byte 1)
	CLOCK          = 0x2c // clock control (low 16), timeout (byte 2), reset (byte 3)
	INT_STATUS     = 0x30 // normal (low 16) | error (high 16), write 1 to clear
	INT_ENABLE     = 0x34
	SIGNAL_ENABLE  = 0x38
	CAPABILITIES   = 0x40
	HOST_VERSION   = 0xfc // high 16
	presentInhibit = 1<<0 | 1<<1
	presentCard    = 1 << 16
	presentStable  = 1 << 17 // card detect has settled (debounced)
	presentWP      = 1 << 19 // write enabled when set
	capSDMA        = 1 << 22
	blockSDMA512K  = 7 << 12

	intCmdDone   = 1 << 0
	intXferDone  = 1 << 1
	intDMA       = 1 << 3
	intWriteRdy  = 1 << 4
	intReadRdy   = 1 << 5
	intError     = 1 << 15
	errorBits    = 0xffff << 16
	resetAll     = 1 << 24
	resetCmdData = 1<<25 | 1<<26
	clkIntEnable = 1 << 0
	clkIntStable = 1 << 1
	clkCard      = 1 << 2
	power33      = 0x0f << 8 // 3.3 V, on
	hostBus4     = 1 << 1
	hostDMAMask  = 3 << 3 // 00 = SDMA

	// command register (upper half of XFER_CMD)
	rspNone  = 0
	rsp136   = 1
	rsp48    = 2
	rsp48b   = 3
	crcCheck = 1 << 3
	idxCheck = 1 << 4
	dataPres = 1 << 5

	// transfer mode (lower half)
	xferDMA        = 1 << 0
	xferBlockCount = 1 << 1
	xferAutoCMD12  = 1 << 2
	xferRead       = 1 << 4
	xferMulti      = 1 << 5

	BlockSize = 512
	maxBlocks = 128 // per command: 64 KB
	cmdTimout = time.Second
)

// Response kinds of the commands used here.
const (
	r1  = rsp48 | crcCheck | idxCheck
	r1b = rsp48b | crcCheck | idxCheck
	r2  = rsp136 | crcCheck
	r3  = rsp48
	r6  = r1
	r7  = r1
)

// pciConfig is the slice of pci.Function needed for GL9755 vendor quirks.
type pciConfig interface {
	ConfigRead32(reg uint64) uint32
	ConfigWrite32(reg uint64, v uint32)
}

// initGL9755 applies Genesys Logic GL9755 PCI config quirks (disabling L0s/L1
// ASPM instability per Linux sdhci-pci-gli.c).
func initGL9755(cfg pciConfig) {
	wt := cfg.ConfigRead32(gl9755WT)
	cfg.ConfigWrite32(gl9755WT, wt|gl9755WTEn)
	pe := cfg.ConfigRead32(gl9755PE)
	cfg.ConfigWrite32(gl9755PE, pe&^(gl9755PEL0s|gl9755PEL1))
	cfg.ConfigWrite32(gl9755WT, wt&^gl9755WTEn)
}

// Driver returns the driver for an SD host controller found on PCI.
func Driver(regs func(base uint64) mmio.Regs, compatible string) dev.Driver {
	return dev.Driver{Compatible: compatible, Run: func(ctx context.Context, d *dev.Device) error {
		f, ok := d.Config.(*pci.Function)
		if !ok || f.BARs[0].Size == 0 {
			return errors.New("sdhci: no PCI function with a BAR0")
		}
		gl9755 := f.Vendor == VendorGenesys && f.Device == DeviceGL9755
		if gl9755 {
			initGL9755(f)
		}
		alloc := f.DMA
		if alloc == nil {
			alloc = d.DMA
		}
		return RunWithOptions(ctx, d, regs(f.BARs[0].CPU), Options{
			DMA:    alloc,
			UseDMA: compatible == CompatibleDMA || gl9755,
			GL9755: gl9755,
		})
	}}
}

// Options configures optional SDMA and vendor quirks for RunWithOptions.
type Options struct {
	DMA    *dma.Allocator
	UseDMA bool
	GL9755 bool
}

// Card is the published service.
type Card struct {
	reqs     chan *req
	blocks   uint64
	readOnly bool
	info     string
}

type req struct {
	lba   uint64
	p     []byte
	write bool
	done  chan error
}

func (c *Card) BlockSize() int    { return BlockSize }
func (c *Card) Blocks() uint64    { return c.blocks }
func (c *Card) Devices() []string { return []string{c.info} }
func (c *Card) ReadBlocks(ctx context.Context, lba uint64, p []byte) error {
	return c.do(ctx, lba, p, false)
}

// WriteBlocks implements block.Writer.
func (c *Card) WriteBlocks(ctx context.Context, lba uint64, p []byte) error {
	if c.readOnly {
		return block.ErrReadOnly
	}
	return c.do(ctx, lba, p, true)
}

func (c *Card) do(ctx context.Context, lba uint64, p []byte, write bool) error {
	if err := block.Check(c, lba, p); err != nil {
		return err
	}
	r := &req{lba: lba, p: p, write: write, done: make(chan error, 1)}
	select {
	case c.reqs <- r:
	case <-ctx.Done():
		return ctx.Err()
	}
	return <-r.done
}

type host struct {
	r      mmio.Regs
	base   uint64 // base clock, Hz
	rca    uint32
	sdhc   bool // block addressing
	clock  uint32
	dmaBuf *dma.Buffer // non-nil when SDMA is active
	gl9755 bool
}

// Run initializes the controller (PIO) and serves requests until ctx is done.
func Run(ctx context.Context, d *dev.Device, r mmio.Regs) error {
	return RunWithOptions(ctx, d, r, Options{})
}

// RunWithOptions initializes the controller (using SDMA when supported and
// configured, falling back to PIO otherwise) and serves requests until ctx ends.
func RunWithOptions(ctx context.Context, d *dev.Device, r mmio.Regs, opt Options) error {
	h := &host{r: r, gl9755: opt.GL9755}
	if opt.UseDMA && opt.DMA != nil && r.Read32(CAPABILITIES)&capSDMA != 0 {
		if b, err := opt.DMA.Alloc(maxBlocks*BlockSize, 4096); err == nil {
			if b.Bus <= 0xffff_ffff { // SDMA SYS_ADDR is 32-bit
				h.dmaBuf = b
				defer b.Free()
			} else {
				b.Free()
			}
		}
	}
	// An empty GL9755 slot sets the card-detect bit and CMD55 times out
	// (native boots 2026-12-04 and 2026-12-14). Returning that error
	// restarts the driver, and the third restart marks it failed, so a
	// card inserted later is never seen. Keep waiting instead.
	saidEmpty := false
	logged := false
	for {
		if err := h.waitCard(ctx, d, &saidEmpty); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		c, err := h.init(ctx)
		if err == nil {
			c.reqs = make(chan *req)
			d.Ready(c)
			return h.serve(ctx, c)
		}
		if ctx.Err() != nil {
			return nil
		}
		if !errors.Is(err, errNotSDCard) {
			return err
		}
		if !logged && d != nil {
			d.Logf("%v; waiting for a card", err)
			logged = true
		}
		t := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// serve handles block requests until ctx is cancelled.
func (h *host) serve(ctx context.Context, c *Card) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case q := <-c.reqs:
			q.done <- h.transfer(ctx, q.lba, q.p, q.write)
		}
	}
}

var (
	errNoCard    = errors.New("sdhci: no card")
	errNotSDCard = errors.New("sdhci: not an SD card")
)

// settle waits for card detect to settle (PRESENT bit 17): right after a
// controller reset the card-inserted bit isn't valid yet. The 12-04
// native boot read "no card" first, then, after a reset, took the empty
// slot for a card and failed at CMD55.
// A controller that never sets the bit is read as it is after a second.
func (h *host) settle(ctx context.Context) error {
	_ = h.wait(ctx, "card detect to settle", time.Second, func() bool { return h.r.Read32(PRESENT)&presentStable != 0 })
	return ctx.Err() // a timeout isn't fatal: then bit 16 is all there is
}

// waitCard returns once a card is in the slot: an empty slot is not an
// error, the driver just waits (polling every half second) for a card.
func (h *host) waitCard(ctx context.Context, d *dev.Device, said *bool) error {
	if err := h.reset(ctx, resetAll); err != nil {
		return err
	}
	for {
		if err := h.settle(ctx); err != nil {
			return err
		}
		if h.r.Read32(PRESENT)&presentCard != 0 {
			return nil
		}
		if said != nil && !*said && d != nil {
			d.Logf("no card in the slot; waiting for one")
			*said = true
		}
		t := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

func (h *host) wait(ctx context.Context, what string, timeout time.Duration, done func() bool) error {
	deadline := time.Now().Add(timeout)
	for i := 0; !done(); i++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("sdhci: timeout waiting for %s", what)
		}
		if i > 100 {
			t := time.NewTimer(50 * time.Microsecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	return nil
}

func (h *host) reset(ctx context.Context, bits uint32) error {
	h.r.Write32(CLOCK, h.r.Read32(CLOCK)&0x00ffffff|bits)
	return h.wait(ctx, "reset", 100*time.Millisecond, func() bool { return h.r.Read32(CLOCK)&bits == 0 })
}

// setClock runs the card clock at hz or the nearest below (SDHCI 3.0's
// 10-bit divided clock: base / (2*div), div 0 = base).
func (h *host) setClock(ctx context.Context, hz uint64) error {
	div := uint64(0)
	if h.base > hz {
		div = (h.base + 2*hz - 1) / (2 * hz)
	}
	div = min(div, 0x3ff)
	v := h.r.Read32(CLOCK) &^ 0xffff
	h.r.Write32(CLOCK, v) // stop
	ctl := uint32(div&0xff)<<8 | uint32(div>>8&3)<<6 | clkIntEnable
	h.r.Write32(CLOCK, v|ctl)
	if err := h.wait(ctx, "internal clock", 20*time.Millisecond, func() bool { return h.r.Read32(CLOCK)&clkIntStable != 0 }); err != nil {
		return err
	}
	h.r.Write32(CLOCK, v|ctl|clkCard)
	if div == 0 {
		h.clock = uint32(h.base)
	} else {
		h.clock = uint32(h.base / (2 * div))
	}
	return nil
}

// cmd issues a command (no data) and returns its 32-bit response.
func (h *host) cmd(ctx context.Context, idx int, arg uint32, flags uint32) (uint32, error) {
	if err := h.cmdStart(ctx, idx, arg, flags, 0); err != nil {
		return 0, err
	}
	if err := h.waitInt(ctx, intCmdDone, fmt.Sprintf("CMD%d", idx)); err != nil {
		return 0, err
	}
	if flags&3 == rsp48b { // busy: wait for the transfer-complete that ends it
		if err := h.waitInt(ctx, intXferDone, fmt.Sprintf("CMD%d busy", idx)); err != nil {
			return 0, err
		}
	}
	return h.r.Read32(RESPONSE), nil
}

func (h *host) cmdStart(ctx context.Context, idx int, arg, flags, mode uint32) error {
	inhibit := uint32(1 << 0)
	if flags&dataPres != 0 || flags&3 == rsp48b {
		inhibit = presentInhibit
	}
	if err := h.wait(ctx, "command line", cmdTimout, func() bool { return h.r.Read32(PRESENT)&inhibit == 0 }); err != nil {
		return err
	}
	h.r.Write32(INT_STATUS, 0xffffffff)
	h.r.Write32(ARGUMENT, arg)
	h.r.Write32(XFER_CMD, (uint32(idx)<<8|flags)<<16|mode)
	return nil
}

// waitInt waits for an interrupt status bit, failing on any error bit, and
// clears it.
func (h *host) waitInt(ctx context.Context, bit uint32, what string) error {
	var st uint32
	err := h.wait(ctx, what, cmdTimout, func() bool {
		st = h.r.Read32(INT_STATUS)
		return st&(bit|intError) != 0
	})
	if err != nil {
		h.reset(ctx, resetCmdData)
		return err
	}
	if st&intError != 0 {
		h.r.Write32(INT_STATUS, st&errorBits|intError)
		h.reset(ctx, resetCmdData)
		return fmt.Errorf("sdhci: %s: error status %#x", what, st>>16)
	}
	h.r.Write32(INT_STATUS, bit)
	return nil
}

func (h *host) init(ctx context.Context) (*Card, error) {
	r := h.r
	if err := h.reset(ctx, resetAll); err != nil {
		return nil, err
	}
	caps := r.Read32(CAPABILITIES)
	ver := r.Read32(HOST_VERSION) >> 16 & 0xff
	h.base = uint64(caps>>8&0xff) * 1_000_000
	if ver < 2 { // SDHCI 1.0/2.0: 6-bit field
		h.base = uint64(caps>>8&0x3f) * 1_000_000
	}
	if h.base == 0 {
		return nil, errors.New("sdhci: no base clock in the capabilities")
	}
	if err := h.settle(ctx); err != nil {
		return nil, err
	}
	if r.Read32(PRESENT)&presentCard == 0 {
		return nil, errNoCard
	}
	r.Write32(HOST_CTRL, r.Read32(HOST_CTRL)&^0xff00|power33)
	r.Write32(INT_ENABLE, 0xffffffff) // status bits, polled
	r.Write32(SIGNAL_ENABLE, 0)       // no interrupts
	r.Write32(CLOCK, r.Read32(CLOCK)&^0x0f0000|0x0e<<16)
	if err := h.setClock(ctx, 400_000); err != nil {
		return nil, err
	}
	time.Sleep(time.Millisecond) // 74 clocks before the first command

	if _, err := h.cmd(ctx, 0, 0, rspNone); err != nil { // GO_IDLE
		return nil, err
	}
	v2 := true
	if resp, err := h.cmd(ctx, 8, 0x1aa, r7); err != nil || resp&0xfff != 0x1aa { // SEND_IF_COND
		v2 = false
	}
	arg := uint32(0x00ff8000) // 2.7-3.6 V
	if v2 {
		arg |= 1 << 30 // HCS: we take SDHC/SDXC
	}
	var ocr uint32
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := h.cmd(ctx, 55, 0, r1); err != nil {
			return nil, fmt.Errorf("%w (CMD55: %w)", errNotSDCard, err)
		}
		var err error
		if ocr, err = h.cmd(ctx, 41, arg, r3); err != nil {
			return nil, err
		}
		if ocr&(1<<31) != 0 {
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("sdhci: card stays busy (ACMD41)")
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.sdhc = ocr&(1<<30) != 0
	if _, err := h.cmd(ctx, 2, 0, r2); err != nil { // ALL_SEND_CID
		return nil, err
	}
	cid := h.resp136()
	rca, err := h.cmd(ctx, 3, 0, r6) // SEND_RELATIVE_ADDR
	if err != nil {
		return nil, err
	}
	h.rca = rca &^ 0xffff
	if _, err := h.cmd(ctx, 9, h.rca, r2); err != nil { // SEND_CSD
		return nil, err
	}
	blocks, err := capacity(h.resp136())
	if err != nil {
		return nil, err
	}
	if _, err := h.cmd(ctx, 7, h.rca, r1b); err != nil { // SELECT
		return nil, err
	}
	if _, err := h.cmd(ctx, 55, h.rca, r1); err == nil { // 4-bit bus
		if _, err := h.cmd(ctx, 6, 2, r1); err == nil {
			r.Write32(HOST_CTRL, r.Read32(HOST_CTRL)|hostBus4)
		}
	}
	if !h.sdhc {
		if _, err := h.cmd(ctx, 16, BlockSize, r1); err != nil { // SET_BLOCKLEN
			return nil, err
		}
	}
	if err := h.setClock(ctx, 25_000_000); err != nil {
		return nil, err
	}
	c := &Card{blocks: blocks, readOnly: r.Read32(PRESENT)&presentWP == 0}
	kind := "SDSC"
	if h.sdhc {
		kind = "SDHC/SDXC"
	}
	pnm := bits(cid, 103, 64) // product name: 5 ASCII characters
	name := string([]byte{byte(pnm >> 32), byte(pnm >> 24), byte(pnm >> 16), byte(pnm >> 8), byte(pnm)})
	c.info = fmt.Sprintf("%s card %q, %d MB, %d-bit at %d MHz", kind, name, blocks*BlockSize>>20,
		map[bool]int{true: 4, false: 1}[r.Read32(HOST_CTRL)&hostBus4 != 0], h.clock/1_000_000)
	if h.dmaBuf != nil {
		r.Write32(HOST_CTRL, r.Read32(HOST_CTRL)&^hostDMAMask) // SDMA mode (00)
		c.info += ", SDMA"
	} else {
		c.info += ", PIO"
	}
	if h.gl9755 {
		c.info += ", GL9755"
	}
	if c.readOnly {
		c.info += ", write-protected"
	}
	return c, nil
}

// resp136 returns a long response: 120 bits (the CRC is stripped) in four
// words, resp[0] lowest.
func (h *host) resp136() [4]uint32 {
	var v [4]uint32
	for i := range v {
		v[i] = h.r.Read32(RESPONSE + 4*uint64(i))
	}
	return v
}

// bits returns CSD/CID bits [hi:lo] (the register's own numbering) from a
// long response, which holds bits 127:8 shifted down by 8.
func bits(v [4]uint32, hi, lo int) uint64 {
	var x uint64
	for b := hi; b >= lo; b-- {
		i := b - 8
		x = x<<1 | uint64(v[i/32]>>(i%32)&1)
	}
	return x
}

// capacity decodes the card's size in 512-byte blocks from its CSD.
func capacity(csd [4]uint32) (uint64, error) {
	switch bits(csd, 127, 126) {
	case 0: // CSD 1.0 (SDSC)
		cSize, mult, blLen := bits(csd, 73, 62), bits(csd, 49, 47), bits(csd, 83, 80)
		return (cSize + 1) << (mult + 2) << blLen / BlockSize, nil
	case 1: // CSD 2.0 (SDHC/SDXC): (C_SIZE+1) * 512 KB
		return (bits(csd, 69, 48) + 1) * 1024, nil
	}
	return 0, fmt.Errorf("sdhci: unknown CSD structure %d", bits(csd, 127, 126))
}

// transfer reads or writes p from block lba on, maxBlocks at a time.
func (h *host) transfer(ctx context.Context, lba uint64, p []byte, write bool) error {
	for len(p) > 0 {
		n := min(len(p)/BlockSize, maxBlocks)
		if err := h.chunk(ctx, lba, p[:n*BlockSize], write); err != nil {
			return err
		}
		p, lba = p[n*BlockSize:], lba+uint64(n)
	}
	return nil
}

func (h *host) chunk(ctx context.Context, lba uint64, p []byte, write bool) error {
	n := len(p) / BlockSize
	addr := uint32(lba)
	if !h.sdhc {
		addr = uint32(lba * BlockSize)
	}
	idx, mode := 17, uint32(0) // READ_SINGLE_BLOCK
	if write {
		idx = 24
	} else {
		mode |= xferRead
	}
	if n > 1 {
		idx++ // 18 / 25: multiple blocks, stopped by auto CMD12
		mode |= xferMulti | xferBlockCount | xferAutoCMD12
	}
	if h.dmaBuf != nil {
		if write {
			copy(h.dmaBuf.Bytes, p)
		}
		mode |= xferDMA
		h.r.Write32(SYS_ADDR, uint32(h.dmaBuf.Bus))
		h.r.Write32(BLOCK, uint32(n)<<16|blockSDMA512K|BlockSize)
		if err := h.cmdStart(ctx, idx, addr, r1|dataPres, mode); err != nil {
			return err
		}
		if err := h.waitInt(ctx, intCmdDone, fmt.Sprintf("CMD%d", idx)); err != nil {
			return err
		}
		for {
			var st uint32
			err := h.wait(ctx, "SDMA transfer", cmdTimout, func() bool {
				st = h.r.Read32(INT_STATUS)
				return st&(intXferDone|intDMA|intError) != 0
			})
			if err != nil {
				h.reset(ctx, resetCmdData)
				return err
			}
			if st&intError != 0 {
				h.r.Write32(INT_STATUS, st&errorBits|intError)
				h.reset(ctx, resetCmdData)
				return fmt.Errorf("sdhci: SDMA error status %#x", st>>16)
			}
			if st&intXferDone != 0 {
				h.r.Write32(INT_STATUS, intXferDone|intDMA)
				break
			}
			if st&intDMA != 0 {
				h.r.Write32(INT_STATUS, intDMA)
				h.r.Write32(SYS_ADDR, h.r.Read32(SYS_ADDR))
			}
		}
		if !write {
			copy(p, h.dmaBuf.Bytes[:len(p)])
		}
		return nil
	}
	h.r.Write32(BLOCK, uint32(n)<<16|BlockSize)
	if err := h.cmdStart(ctx, idx, addr, r1|dataPres, mode); err != nil {
		return err
	}
	if err := h.waitInt(ctx, intCmdDone, fmt.Sprintf("CMD%d", idx)); err != nil {
		return err
	}
	ready := uint32(intReadRdy)
	if write {
		ready = intWriteRdy
	}
	for b := 0; b < n; b++ {
		if err := h.waitInt(ctx, ready, "data buffer"); err != nil {
			return err
		}
		blk := p[b*BlockSize : (b+1)*BlockSize]
		for i := 0; i < BlockSize; i += 4 {
			if write {
				h.r.Write32(BUFFER, uint32(blk[i])|uint32(blk[i+1])<<8|uint32(blk[i+2])<<16|uint32(blk[i+3])<<24)
			} else {
				w := h.r.Read32(BUFFER)
				blk[i], blk[i+1], blk[i+2], blk[i+3] = byte(w), byte(w>>8), byte(w>>16), byte(w>>24)
			}
		}
	}
	return h.waitInt(ctx, intXferDone, "transfer complete")
}
