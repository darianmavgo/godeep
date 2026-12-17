// Package isp drives the Apple Silicon FaceTime HD camera's Image Signal
// Processor ("apple,t6000-isp"), after Asahi Linux's
// drivers/media/platform/apple/isp (isp-fw.c, isp-drv.c).
//
// The ISP is not an RTKit coprocessor and has no ASC mailbox: its ARM core
// is started through the "coproc" window (ISP_COPROC_*), the boot is a
// handshake of magic numbers in eight "gpio" scratch registers, and the
// firmware then talks over shared-memory IPC channels it describes in a
// table. After that boot it starts the command processor (print enable,
// PMU base, DSID, PMP, start) and, when a caller asks, streams NV12 frames
// (the Asahi capture sequence). A frame is copied out of the DMA buffer
// the firmware rendered; nothing here invents pixels. Shortly after the last
// caller is done the firmware is shut down and the block loses its power, so
// the camera and its light are off; the next caller boots it again, as Asahi
// does for every capture. The sensor's calibration setfile is loaded when
// `make native` put it in the image (setfile.go); without it capture
// continues uncalibrated, as Asahi does when the file is missing.
//
// On every GoBoot boot up to 2026-12-15 the core left WFI on CONTROL 0x10 and
// hung with status 0x28, GPIO_7 still 0 and no DART fault. m1n1 programs the
// ISP DART's address filter (DAPF) and GoBoot didn't; it does now (initDAPF),
// not yet confirmed by a native boot. CONTROL 0 does not park a hung core, so each
// start begins by power-cycling the block.
package isp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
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

// Compatible strings for the Apple camera ISP.
const (
	Compatible     = "apple,t6000-isp"
	CompatibleBase = "apple,isp"
)

// Coprocessor control ("coproc" window; isp-regs.h).
const (
	COPROC_FABRIC_0   = 0x738
	COPROC_FABRIC_1   = 0x798
	COPROC_FABRIC_2   = 0x7f8
	COPROC_FABRIC_3   = 0x858
	COPROC_RVBAR      = 0x1050000 // reset vector, 64-bit (m1n1 ISP_ASC_RVBAR)
	COPROC_EDPRCR     = 0x1010310
	COPROC_CONTROL    = 0x1400044
	COPROC_STATUS     = 0x1400048
	COPROC_IRQ_MASK_0 = 0x1400a00 // six masks, 4 bytes apart

	COPROC_IN_WFI = 0x3
)

// Interrupt windows ("mbox", "mbox2") and the scratch registers ("gpio").
const (
	MBOX_IRQ_ENABLE = 0x04

	GPIO_0        = 0x00 // eight, 4 bytes apart
	GPIO_1        = 0x04
	GPIO_3        = 0x0c
	GPIO_7        = 0x1c
	GPIO_CLOCK_EN = 0x20

	magicReady = 0x8042006
	magicGo    = 0xf7fbdff9
)

// IPC (isp-fw.c, isp-ipc.h).
const (
	ipcSize       = 0x1c000
	dataSize      = 0x28000
	bootArgsSize  = 0x180
	chanDescSize  = 0x100
	messageSize   = 64
	flagAck       = 0x1
	chanCommand   = 0
	chanReply     = 1
	chanReport    = 2
	stageTimeout  = time.Second // ISP_FIRMWARE_MAX_TRIES x 1 ms
	coprocRetries = 128
)

// Config holds the board-resolved resources of an ISP node.
type Config struct {
	Coproc, Mbox, GPIO, Mbox2 uint64        // reg-names "coproc", "mbox", "gpio", "mbox2"
	DARTs                     []dart.Stream // ISP sits behind three
	Fixed                     []dart.Region // firmware and heap, at the bus addresses iBoot gave them
	HeapTop                   uint64        // end of the "heap" region's bus range: our IOVAs start here
	VMSize                    uint64        // apple,dart-vm-size
	PlatformID                uint32        // apple,platform-id
	Power                     []pmgr.Domain
	Cycle                     []pmgr.Domain // the ISP's own domains (no parents), in power-on order
	RVBAR                     uint64        // apple,isp-rvbar: iBoot's vector, captured before GoBoot's power gate
	HasRVBAR                  bool          // the property was present (a zero vector is real; absence is an older GoBoot)
	HandoffStatus             uint32        // apple,isp-asc-status at that same moment
	HasHandoffStatus          bool
	Presets                   []Preset // sensor-presets children; empty if the tree has none
	Temporal                  uint32   // apple,temporal-filter
	HW                        Chip     // command-processor addresses for this compatible
	HasHW                     bool
}

// ConfigFromFDT resolves an apple,t6000-isp node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	for i, name := range n.Strings("reg-names") {
		if i >= len(reg) {
			break
		}
		switch name {
		case "coproc":
			c.Coproc = reg[i].Base
		case "mbox":
			c.Mbox = reg[i].Base
		case "gpio":
			c.GPIO = reg[i].Base
		case "mbox2":
			c.Mbox2 = reg[i].Base
		}
	}
	if c.Coproc == 0 || c.Mbox == 0 || c.GPIO == 0 {
		return c, fmt.Errorf("isp: %s: reg-names lack coproc, mbox or gpio", n.Path)
	}
	if v := n.U32s("apple,platform-id"); len(v) == 1 {
		c.PlatformID = v[0]
	} else {
		return c, fmt.Errorf("isp: %s has no apple,platform-id", n.Path)
	}
	if v := n.U32s("apple,dart-vm-size"); len(v) == 2 {
		c.VMSize = uint64(v[0])<<32 | uint64(v[1])
	} else {
		return c, fmt.Errorf("isp: %s has no apple,dart-vm-size", n.Path)
	}
	c.DARTs = dart.Streams(n)
	fixed, err := dart.FixedRegions(n)
	if err != nil {
		return c, err
	}
	c.Fixed = fixed
	if c.HeapTop, err = heapTop(n, fixed); err != nil {
		return c, err
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	if c.Cycle, err = pmgr.Listed(n); err != nil {
		return c, err
	}
	if v := n.U32s("apple,isp-rvbar"); len(v) == 2 {
		c.RVBAR = uint64(v[0])<<32 | uint64(v[1])
		c.HasRVBAR = true
	}
	if v := n.U32s("apple,isp-asc-status"); len(v) == 1 {
		c.HandoffStatus = v[0]
		c.HasHandoffStatus = true
	}
	c.Presets = parsePresets(n)
	if v := n.U32s("apple,temporal-filter"); len(v) == 1 {
		c.Temporal = v[0]
	}
	if hw, ok := chipFor(n.Strings("compatible")); ok {
		c.HW = hw
		c.HasHW = true
	}
	return c, nil
}

// restoreRVBAR is the reset vector to write before the core is reset.
// saved is iBoot's vector, read before GoBoot power-gates the block.
// live is the register now. A saved zero is not a vector to restore:
// either iBoot's was zero, or GoBoot did not capture one.
func restoreRVBAR(saved, live uint64) (uint64, bool) {
	if saved == 0 || saved == live {
		return live, false
	}
	return saved, true
}

// heapTop is the end of the "heap" memory region's bus range (isp-drv.c
// apple_isp_init_iommu): the firmware owns everything below it.
func heapTop(n *fdt.Node, fixed []dart.Region) (uint64, error) {
	names := n.Strings("memory-region-names")
	hs := n.U32s("memory-region")
	for i, name := range names {
		if name != "heap" || i >= len(hs) {
			continue
		}
		m := n.ByPhandle(hs[i])
		if m == nil || len(m.Reg()) == 0 {
			break
		}
		for _, r := range fixed {
			if r.Phys == m.Reg()[0].Base {
				return r.Bus + r.Size, nil
			}
		}
	}
	return 0, fmt.Errorf("isp: %s: no heap memory region mapped for it", n.Path)
}

// Channel is one IPC channel the firmware described.
type Channel struct {
	Name           string
	Type, Src, Num uint32
	IOVA           uint64
}

// Camera is the published ISP service: the booted firmware's channels,
// and Stream, which passes on what the sensor sees.
type Camera struct {
	mu       sync.Mutex
	chans    []Channel
	dartRegs mmio.Regs // nil while the block has no power
	status   string
	busy     bool
	reqs     chan *client
	done     chan struct{}
	// calibrated: the sensor's setfile was loaded for the last capture
	calibrated atomic.Bool
	noCal      atomic.Bool // leave the setfile out (SelfTest's comparison)
}

// client is one Stream call, as the owner goroutine sees it.
type client struct {
	ctx    context.Context
	frames chan Frame
	ended  chan error // buffered
	missed int
}

// ErrBusy is Stream while another program has the camera.
var ErrBusy = errors.New("isp: another program is using the camera")

// Channels returns the IPC channels the firmware set up.
func (c *Camera) Channels() []Channel {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Channel(nil), c.chans...)
}

// Status is the firmware and capture state the owner goroutine last set.
func (c *Camera) Status() string {
	if c == nil {
		return "isp: no camera"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == "" {
		return "firmware booted, capture idle"
	}
	return c.status
}

// Stream turns the camera on and passes its frames to f, about 30 a second
// (down to 15 in the dark), until f returns false (nil), ctx ends or the
// camera fails. Frames are f's to keep. An f that falls behind misses some.
func (c *Camera) Stream(ctx context.Context, f func(Frame) bool) error {
	if c == nil || c.reqs == nil {
		return errors.New("isp: camera is not running")
	}
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return ErrBusy
	}
	c.busy = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cl := &client{ctx: sctx, frames: make(chan Frame, 3), ended: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errors.New("isp: camera stopped")
	case c.reqs <- cl:
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return errors.New("isp: camera stopped")
		case err := <-cl.ended:
			return err
		case fr := <-cl.frames:
			if !f(fr) {
				return nil
			}
		}
	}
}

// Grab returns one frame. It does not invent a picture. The exposure has
// not settled if the camera was off.
func (c *Camera) Grab(ctx context.Context) (Frame, error) {
	var out Frame
	err := c.Stream(ctx, func(fr Frame) bool { out = fr; return false })
	return out, err
}

// Devices reports the ISP for lsdev.
func (c *Camera) Devices() []string {
	var names []string
	for _, ch := range c.Channels() {
		names = append(names, ch.Name)
	}
	out := []string{fmt.Sprintf("Apple FaceTime HD camera: %s; %d IPC channels (%s)",
		c.Status(), len(names), strings.Join(names, " "))}
	c.mu.Lock() // the power stays while we read
	defer c.mu.Unlock()
	if c.dartRegs != nil {
		if f := dart.Fault(c.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns the driver for both ISP compatible strings.
func Drivers(regs func(base uint64) mmio.Regs64) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("isp: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("isp: no DMA memory from the board")
		}
		base, size := d.DMA.Region()
		iova := (c.HeapTop + dart.PageSize - 1) &^ (dart.PageSize - 1)
		size &^= dart.PageSize - 1
		if iova+uint64(size) > c.VMSize {
			return fmt.Errorf("isp: DMA region %#x bytes at bus %#x is past the DART's %#x", size, iova, c.VMSize)
		}
		dt, err := dart.Build(d.DMA, base, size, iova)
		if err != nil {
			return fmt.Errorf("isp: dart build: %w", err)
		}
		defer dt.Free()
		if err := dt.MapRegions(c.Fixed); err != nil { // the firmware's code and heap, where iBoot put them
			return fmt.Errorf("isp: %w", err)
		}
		cam := &Camera{status: "firmware booted, capture idle", reqs: make(chan *client), done: make(chan struct{})}
		defer close(cam.done)

		// start powers the block and boots its firmware; stop undoes it, also
		// when ctx is already cancelled: the ISP must be off before its page
		// tables and buffers go.
		boots := 0
		stop := func(b *booter) {
			cam.mu.Lock()
			cam.dartRegs = nil
			cam.mu.Unlock()
			b.coproc.Write32(COPROC_CONTROL, 0)
			powerOff(context.WithoutCancel(ctx), c.Cycle, regs, d.Logf)
			b.free()
		}
		start := func() (*booter, error) {
			// Asahi: "Needs to be power cycled for IOMMU to behave correctly". It is
			// also the only thing that stops a core an earlier start left hung.
			powerOff(ctx, c.Cycle, regs, d.Logf)
			for _, p := range c.Power {
				if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
					return nil, fmt.Errorf("isp: power domain %s: %w", p.Name, err)
				}
			}
			b := &booter{c: c, coproc: regs(c.Coproc), mbox: regs(c.Mbox), gpio: regs(c.GPIO), alloc: d.DMA.Translated(iova), logf: d.Logf, cam: cam}
			b.quiet = boots > 0 // the firmware says hundreds of lines each time
			boots++
			if c.Mbox2 != 0 {
				b.mbox2 = regs(c.Mbox2)
			}
			for _, x := range c.DARTs {
				r := regs(x.Base)
				if err := dart.Attach(r, x.Stream, dt); err != nil {
					stop(b)
					return nil, fmt.Errorf("isp: dart %#x attach: %w", x.Base, err)
				}
				b.darts = append(b.darts, r)
			}
			if err := b.boot(ctx); err != nil {
				stop(b)
				return nil, err
			}
			cam.mu.Lock()
			cam.chans = append([]Channel(nil), b.pub...)
			if len(b.darts) > 0 {
				cam.dartRegs = b.darts[0]
			}
			cam.mu.Unlock()
			return b, nil
		}

		b, err := start()
		if err != nil {
			return err
		}
		d.Ready(cam)
		var cl *client
		for {
			err := b.serve(ctx, cl)
			if err != nil {
				d.Logf("%v", err)
			}
			stop(b)
			cam.setStatus("off")
			for b = nil; b == nil; {
				select {
				case <-ctx.Done():
					return nil
				case cl = <-cam.reqs:
				}
				if b, err = start(); err != nil {
					cam.setStatus(err.Error())
					cl.ended <- err
				}
			}
		}
	}}
}

// powerOff gates the ISP's own domains, the last one first (Asahi's
// apple_isp_power_down_domains, then the main one).
func powerOff(ctx context.Context, doms []pmgr.Domain, regs func(uint64) mmio.Regs64, logf func(string, ...any)) {
	for i := len(doms) - 1; i >= 0; i-- {
		if err := pmgr.Off(ctx, regs(doms[i].Addr), doms[i]); err != nil && logf != nil {
			logf("power off %s: %v", doms[i].Name, err)
		}
	}
}

type booter struct {
	c                 Config
	coproc            mmio.Regs64
	mbox, mbox2, gpio mmio.Regs
	alloc             *dma.Allocator
	ipc, data, extra  *dma.Buffer
	cmd               cmdArea
	darts             []mmio.Regs
	logf              func(string, ...any)
	nchans            int
	cam               *Camera
	pub               []Channel
	byName            map[string]*ipcChan
	surfs             []smSurf
	bt                *dma.Buffer
	btMiss            uint64
	preset            Preset
	meta              []metaSlot
	frames            []frameSlot
	ready             []Frame // rendered, for the client
	want              bool    // there is a client to copy frames for
	streaming         bool
	cpStarted         bool
	quiet             bool // leave the firmware's chatter out of the log
}

// free gives the memory back. The block must be off.
func (b *booter) free() {
	for _, p := range []**dma.Buffer{&b.ipc, &b.data, &b.extra} {
		if *p != nil {
			(*p).Free()
			*p = nil
		}
	}
	for _, s := range b.surfs {
		s.buf.Free()
	}
	for _, m := range b.meta {
		m.buf.Free()
	}
	for _, f := range b.frames {
		f.buf.Free()
	}
	b.surfs, b.meta, b.frames, b.bt = nil, nil, nil, nil
}

func (b *booter) log(format string, args ...any) {
	if b.logf != nil {
		b.logf(format, args...)
	}
}

// load64 reads a 64-bit coproc register as two 32-bit loads. A single
// Read64 is LDAR, and that instruction aborted GoBoot at COPROC_RVBAR
// (FAR 0x385050000). A fault here is recovered so the ISP proc keeps
// the error instead of dying on the vector.
func load64(r mmio.Regs, off uint64) (v uint64, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return uint64(r.Read32(off)) | uint64(r.Read32(off+4))<<32, true
}

func store64(r mmio.Regs, off, v uint64) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	r.Write32(off, uint32(v))
	r.Write32(off+4, uint32(v>>32))
	return true
}

// applyRVBAR writes iBoot's reset vector back when the power gate cleared it.
// No captured vector means GoBoot's read faulted; leave the register alone.
func (b *booter) applyRVBAR() {
	if !b.c.HasRVBAR || b.c.RVBAR == 0 {
		return
	}
	live, ok := load64(b.coproc, COPROC_RVBAR)
	if !ok {
		b.log("rvbar read faulted; leaving the vector")
		return
	}
	next, write := restoreRVBAR(b.c.RVBAR, live)
	if !write {
		return
	}
	if !store64(b.coproc, COPROC_RVBAR, next) {
		b.log("rvbar write faulted")
		return
	}
	b.log("rvbar %#x -> %#x", live, next)
}

// state is the line a failed stage 1 leaves in the kernel log: status, both
// vectors, how many fixed regions were mapped, and any DART fault.
func (b *booter) state() string {
	saved := "none"
	if b.c.HasRVBAR {
		saved = fmt.Sprintf("%#x", b.c.RVBAR)
	}
	hand := "none"
	if b.c.HasHandoffStatus {
		hand = fmt.Sprintf("%#x", b.c.HandoffStatus)
	}
	live := "fault"
	if v, ok := load64(b.coproc, COPROC_RVBAR); ok {
		live = fmt.Sprintf("%#x", v)
	}
	return fmt.Sprintf("status %#x rvbar live %s saved %s handoff %s regions %d heap %#x %s",
		b.coproc.Read32(COPROC_STATUS), live, saved, hand,
		len(b.c.Fixed), b.c.HeapTop, b.faults())
}

func (b *booter) faults() string {
	var parts []string
	for i, r := range b.darts {
		if f := dart.Fault(r); f != "" {
			parts = append(parts, fmt.Sprintf("dart%d %s", i, f))
		}
	}
	if len(parts) == 0 {
		return "dart ok"
	}
	return strings.Join(parts, "; ")
}

// wait polls r at off every millisecond until it reads want, for up to a
// second; what names the step for the error.
func wait(ctx context.Context, r mmio.Regs, off uint64, want uint32, what string) error {
	deadline := time.Now().Add(stageTimeout)
	for {
		v := r.Read32(off)
		if v == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("isp: %s: register %#x reads %#x, want %#x", what, off, v, want)
		}
		t := time.NewTimer(time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

func (b *booter) boot(ctx context.Context) error {
	var err error
	if b.ipc, err = b.alloc.Alloc(ipcSize, dart.PageSize); err != nil {
		return fmt.Errorf("isp: IPC surface: %w", err)
	}
	if b.data, err = b.alloc.Alloc(dataSize, dart.PageSize); err != nil {
		return fmt.Errorf("isp: data surface: %w", err)
	}
	if err := b.stage1(ctx); err != nil {
		return fmt.Errorf("isp: boot stage 1: %w", err)
	}
	if err := b.stage2(ctx); err != nil {
		return fmt.Errorf("isp: boot stage 2: %w", err)
	}
	chans, err := b.stage3(ctx)
	if err != nil {
		return fmt.Errorf("isp: boot stage 3: %w", err)
	}
	if err := b.bind(chans); err != nil {
		return err
	}
	b.pub = chans
	return nil
}

// resetCoproc parks the ISP's core (isp_reset_coproc). The block was just
// power-cycled, so this is a core that has not run yet.
func (b *booter) resetCoproc(ctx context.Context) error {
	r := b.coproc
	r.Write32(COPROC_EDPRCR, 0x2)
	for _, off := range []uint64{COPROC_FABRIC_0, COPROC_FABRIC_1, COPROC_FABRIC_2, COPROC_FABRIC_3} {
		r.Write32(off, 0xff00ff)
	}
	for i := uint64(0); i < 6; i++ {
		r.Write32(COPROC_IRQ_MASK_0+4*i, 0xffffffff)
	}
	for _, off := range []uint64{0x818, 0x81c} {
		for i := 0; i < coprocRetries && r.Read32(off) != 0; i++ {
		}
	}
	deadline := time.Now().Add(stageTimeout)
	for {
		st := r.Read32(COPROC_STATUS)
		if st&COPROC_IN_WFI != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("coprocessor not in WFI (status %#x)", st)
		}
		if err := sleep(ctx, time.Millisecond); err != nil {
			return err
		}
	}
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

// stage1 starts the core and waits for its first magic number.
func (b *booter) stage1(ctx context.Context) error {
	b.gpio.Write32(GPIO_CLOCK_EN, 1)
	// The warm reset fetches from RVBAR, so the vector has to be back
	// before resetCoproc, and again after it in case the reset clears it.
	b.applyRVBAR()
	if err := b.resetCoproc(ctx); err != nil {
		return fmt.Errorf("%w (%s)", err, b.state())
	}
	b.applyRVBAR()
	for i := uint64(0); i < 8; i++ {
		b.gpio.Write32(GPIO_0+4*i, 0)
	}
	b.mbox.Write32(MBOX_IRQ_ENABLE, 0)
	for _, r := range b.c.Fixed {
		b.log("fixed phys %#x bus %#x size %#x", r.Phys, r.Bus, r.Size)
	}
	b.log("%s", b.state())
	b.coproc.Write32(COPROC_CONTROL, 0)
	b.coproc.Write32(COPROC_CONTROL, 0x10)
	if err := wait(ctx, b.gpio, GPIO_7, magicReady, "first magic number"); err != nil {
		return fmt.Errorf("%w (%s)", err, b.state())
	}
	return nil
}

// stage2 hands the firmware its boot arguments.
func (b *booter) stage2(ctx context.Context) error {
	b.nchans = int(b.gpio.Read32(GPIO_0))
	argsOff := int(b.gpio.Read32(GPIO_1))
	extraSize := int(b.gpio.Read32(GPIO_3))
	if b.nchans == 0 || b.nchans > 64 {
		return fmt.Errorf("firmware offers %d IPC channels", b.nchans)
	}
	at := argsOff + 0x40
	if argsOff < 0 || at+bootArgsSize > ipcSize {
		return fmt.Errorf("boot arguments at %#x are outside the IPC surface", argsOff)
	}
	var err error
	if b.extra, err = b.alloc.Alloc(max(extraSize, dart.PageSize), dart.PageSize); err != nil {
		return fmt.Errorf("extra heap (%#x bytes): %w", extraSize, err)
	}
	argsIOVA := b.ipc.Bus + uint64(at)
	a := BootArgs{
		IPCIOVA: b.ipc.Bus, IPCSize: uint32(b.ipc.Size()),
		SharedBase: b.c.HeapTop & 0xffffffff, ExtraIOVA: b.extra.Bus, ExtraSize: uint64(b.extra.Size()),
		PlatformID: b.c.PlatformID, UnkIOVA1: uint32(argsIOVA + bootArgsSize - 0xc),
	}
	a.SharedSize = 0x10000000 - a.SharedBase
	copy(b.ipc.Bytes[at:], a.Encode())
	if b.cmd, err = commandArea(b.ipc.Bytes, b.ipc.Bus, at); err != nil {
		return err
	}
	b.gpio.Write32(GPIO_0, uint32(argsIOVA))
	b.gpio.Write32(GPIO_1, uint32(argsIOVA>>32))
	b.gpio.Write32(GPIO_7, magicGo)
	return wait(ctx, b.gpio, GPIO_7, magicReady, "second magic number")
}

// stage3 reads the channel table, marks the command slots free and
// releases the firmware.
func (b *booter) stage3(ctx context.Context) ([]Channel, error) {
	table := uint64(b.gpio.Read32(GPIO_0)) | uint64(b.gpio.Read32(GPIO_1))<<32
	raw, err := b.translate(table, b.nchans*chanDescSize)
	if err != nil {
		return nil, fmt.Errorf("channel table: %w", err)
	}
	chans, err := ParseChannels(raw, b.nchans)
	if err != nil {
		return nil, err
	}
	for _, ch := range chans {
		if ch.Type != chanCommand {
			continue
		}
		ring, err := b.translate(ch.IOVA, int(ch.Num)*messageSize)
		if err != nil {
			return nil, fmt.Errorf("channel %s: %w", ch.Name, err)
		}
		clear(ring)
		for j := 0; j < int(ch.Num); j++ {
			binary.LittleEndian.PutUint64(ring[j*messageSize:], flagAck)
		}
	}
	b.gpio.Write32(GPIO_3, magicReady)
	if err := wait(ctx, b.gpio, GPIO_3, 0, "third magic number"); err != nil {
		return nil, err
	}
	return chans, nil
}

// translate is the CPU view of [iova, iova+n) in the IPC surface.
func (b *booter) translate(iova uint64, n int) ([]byte, error) {
	if iova < b.ipc.Bus || iova-b.ipc.Bus+uint64(n) > uint64(len(b.ipc.Bytes)) {
		return nil, fmt.Errorf("bus %#x+%#x is outside the IPC surface %#x+%#x", iova, n, b.ipc.Bus, len(b.ipc.Bytes))
	}
	off := int(iova - b.ipc.Bus)
	return b.ipc.Bytes[off : off+n], nil
}

// BootArgs is struct isp_firmware_bootargs (0x180 bytes).
type BootArgs struct {
	IPCIOVA, SharedBase, SharedSize, ExtraIOVA, ExtraSize uint64
	PlatformID, IPCSize, UnkIOVA1                         uint32
}

// Encode lays the arguments out as the firmware reads them.
func (a BootArgs) Encode() []byte {
	b := make([]byte, bootArgsSize)
	le := binary.LittleEndian
	le.PutUint64(b[0x08:], a.IPCIOVA)
	le.PutUint64(b[0x10:], a.SharedBase)
	le.PutUint64(b[0x18:], a.SharedSize)
	le.PutUint64(b[0x20:], a.ExtraIOVA)
	le.PutUint64(b[0x28:], a.ExtraSize)
	le.PutUint32(b[0x30:], a.PlatformID)
	le.PutUint32(b[0x50:], a.IPCSize)
	le.PutUint32(b[0x68:], 0x40) // unk5
	le.PutUint32(b[0xa4:], 1)    // unk7
	le.PutUint32(b[0xbc:], a.UnkIOVA1)
	le.PutUint32(b[0x17c:], 3) // unk9
	return b
}

// ParseChannels decodes n struct isp_chan_desc entries.
func ParseChannels(raw []byte, n int) ([]Channel, error) {
	if len(raw) < n*chanDescSize {
		return nil, fmt.Errorf("isp: channel table: %d bytes for %d channels", len(raw), n)
	}
	le := binary.LittleEndian
	out := make([]Channel, 0, n)
	for i := 0; i < n; i++ {
		d := raw[i*chanDescSize : (i+1)*chanDescSize]
		name := d[:64]
		if j := bytes.IndexByte(name, 0); j >= 0 {
			name = name[:j]
		}
		ch := Channel{Name: string(name), Type: le.Uint32(d[0x40:]), Src: le.Uint32(d[0x44:]),
			Num: le.Uint32(d[0x48:]), IOVA: le.Uint64(d[0x50:])}
		if ch.Type != chanCommand && ch.Type != chanReply && ch.Type != chanReport {
			return nil, fmt.Errorf("isp: channel %q has type %d", ch.Name, ch.Type)
		}
		if ch.Num == 0 || ch.Num > 1024 {
			return nil, fmt.Errorf("isp: channel %q has %d slots", ch.Name, ch.Num)
		}
		out = append(out, ch)
	}
	return out, nil
}
