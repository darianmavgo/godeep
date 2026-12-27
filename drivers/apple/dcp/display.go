package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// display is the IOMFB side of dcp0: the Conn and the answers to the
// firmware's callbacks. Callback handlers run on the Conn's goroutine;
// mu guards what lsdev and the shell read.
type display struct {
	cfg   FDTConfig
	d     *dev.Device
	logf  func(string, ...any) // Device.LogQueue: the firmware never waits for the console
	rk    *rtkit.RTKit
	raw   *dma.Allocator // untranslated: page tables
	alloc *dma.Allocator // translated: buffers at their DART bus address
	regs  func(uint64) mmio.Regs64

	dcpTables *dart.Tables
	dcpDART   mmio.Regs

	conn *iomfb.Conn
	shm  *dma.Buffer

	// Owned by the Conn's goroutine.
	mmioNext   uint64
	blocks     map[int]uint64 // DispRegs index -> bus address
	mem        map[uint32]*dma.Buffer
	nextMem    uint32
	chunks     []byte
	dispTables *dart.Tables // display pipe + piodma DART, once attached

	upOnce sync.Once
	upErr  error
	status *Status // dcp0's service before IOMFB (set by the driver)
	scr    *screen // the panel as a gpu.Display, once IOMFB is up
	vsyncs map[chan time.Time]struct{}

	mu        sync.Mutex
	state     string
	modes     []iomfb.Mode
	attrs     []string
	scale     uint32
	nits      uint32
	mainDisp  bool
	swaps     int
	completes int
	lastSwap  uint32
	events    []string      // the last few notable callbacks
	doneSwap  uint32        // the newest swap the firmware said is on the panel
	done      chan struct{} // closed and replaced when doneSwap changes
	modeset   bool          // ignore hotplug callbacks: a mode set is under way (Linux's during_modeset)
	connected bool          // an external display's hotplug state
	hotplug   bool          // the last hotplug callback, also during a mode set
	drops     int           // times an external display went away
	changed    chan struct{} // closed and replaced when modes or connected change
	blSet      int            // brightness godeep asked for, in nits (0: never)
	blDAC      uint32         // its backlight value, waiting for the next swap
	blPending  bool           // blDAC needs to be sent on the next swap (even if 0)
	vrrEnabled bool           // adaptive sync enabled via SetVRR
	vrrFloor   iomfb.VRRFloor // armed adaptive-sync floor for the active mode
	edrTarget  uint32         // requested EDR headroom x1000 (0 or 1000: SDR)
	edrCurrent uint32         // last stepped EDR headroom x1000
	poweredOff atomic.Bool    // panel powered off via SetPowerState(false)
}

const (
	firmware135 = "13.5.0"
	mmioBusTop  = 0xfc000000 // the DART window in the dcp node's iommus
)

func newDisplay(cfg FDTConfig, d *dev.Device, logf func(string, ...any), rk *rtkit.RTKit, raw, alloc *dma.Allocator, regs func(uint64) mmio.Regs64, dt *dart.Tables, dartRegs mmio.Regs) *display {
	_, size := raw.Region()
	next := (DefaultDARTBus + uint64(size) + 0x1ff_ffff) &^ 0x1ff_ffff
	return &display{cfg: cfg, d: d, logf: logf, rk: rk, raw: raw, alloc: alloc, regs: regs,
		dcpTables: dt, dcpDART: dartRegs, mmioNext: next,
		blocks: map[int]uint64{}, mem: map[uint32]*dma.Buffer{}, nextMem: 1,
		state: "IOMFB not started (shell: dcp up)", done: make(chan struct{}), changed: make(chan struct{})}
}

func (x *display) setState(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	x.mu.Lock()
	x.state = s
	x.mu.Unlock()
	x.logf("iomfb: %s", s)
}

func (x *display) event(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	x.mu.Lock()
	x.events = append(x.events, s)
	if len(x.events) > 8 {
		x.events = x.events[len(x.events)-8:]
	}
	x.mu.Unlock()
	x.logf("iomfb: %s", s)
}

// lines is the IOMFB part of lsdev.
func (x *display) lines() []string {
	x.mu.Lock()
	out := []string{"IOMFB: " + x.state}
	if len(x.modes) > 0 {
		out = append(out, fmt.Sprintf("modes: %d, best %s", len(x.modes), x.modes[0]))
	}
	if x.nits != 0 {
		out = append(out, fmt.Sprintf("brightness %d nits (scale %d)", x.nits/max(x.scale, 1), x.scale))
	}
	if x.blSet != 0 {
		out = append(out, fmt.Sprintf("brightness set by godeep: %d nits", x.blSet))
	}
	if x.swaps > 0 {
		out = append(out, fmt.Sprintf("swaps %d, completed %d, last %d", x.swaps, x.completes, x.lastSwap))
	}
	ev := strings.Join(x.events, "; ")
	x.mu.Unlock()
	if x.conn != nil {
		s := x.conn.Stats()
		out = append(out, fmt.Sprintf("calls %d (last %s), callbacks %d (last %s), unanswered %d, slowest answer %v (%s)", s.Calls, s.LastCall, s.Callbacks, s.LastCallback, s.Unknown, s.Slowest, s.SlowestCallback))
		if s.Err != nil {
			out = append(out, "error: "+s.Err.Error())
		}
	}
	if ev != "" {
		out = append(out, "recent: "+ev)
	}
	return out
}

// Up brings IOMFB up once: endpoint 0x37, the shared buffer, the firmware's
// start sequence, power on (Asahi's 13.x order). The screen keeps iBoot's
// framebuffer: nothing is swapped.
func (x *display) Up(ctx context.Context) error {
	x.upOnce.Do(func() {
		x.upErr = x.up(ctx)
		if x.upErr == nil && x.cfg.Boot.Width > 0 && x.status != nil {
			// dcp0 becomes a display: the desktop prefers it to xnufb.
			x.scr = newScreen(x)
			x.d.Proc.Go(x.scr.runPointer)
			x.d.Ready(&Display{Status: x.status, screen: x.scr})
		}
	})
	return x.upErr
}

// vsync subscribes to swap_complete times until ctx ends.
func (x *display) vsync(ctx context.Context) <-chan time.Time {
	ch := make(chan time.Time, 1)
	x.mu.Lock()
	if x.vsyncs == nil {
		x.vsyncs = map[chan time.Time]struct{}{}
	}
	x.vsyncs[ch] = struct{}{}
	x.mu.Unlock()
	context.AfterFunc(ctx, func() {
		x.mu.Lock()
		delete(x.vsyncs, ch)
		x.mu.Unlock()
	})
	return ch
}

func (x *display) up(ctx context.Context) error {
	c := x.cfg
	if c.Firmware != firmware135 || (c.Compat != firmware135 && c.Compat != "13.3.0") {
		err := fmt.Errorf("DCP firmware %s (compat %s): only %s is ported", c.Firmware, c.Compat, firmware135)
		x.setState("refused: %v", err)
		return err
	}
	recv, send, err := x.rk.Endpoint(ctx, EPIOMFB)
	if err != nil {
		x.setState("endpoint 0x37: %v", err)
		return err
	}
	shm, err := x.alloc.Alloc(iomfb.ShmemSize, dart.PageSize)
	if err != nil {
		return fmt.Errorf("iomfb: shared buffer: %w", err)
	}
	clear(shm.Bytes)
	x.shm = shm
	x.conn = iomfb.New(shm.Bytes, send, recv, x.logf)
	x.handlers()
	x.d.Proc.Go(func(ctx context.Context) {
		if err := x.conn.Serve(ctx); err != nil && ctx.Err() == nil {
			x.setState("stopped: %v", err)
		}
	})
	if err := send(ctx, iomfb.SetShmem(shm.Bus)); err != nil {
		return err
	}
	x.setState("shared buffer at bus %#x, waiting for the firmware", shm.Bus)
	select {
	case <-x.conn.Initialized():
	case <-time.After(5 * time.Second):
		x.setState("no INITIALIZED within 5 s of SET_SHMEM")
		return errors.New("iomfb: the firmware never said initialized")
	case <-ctx.Done():
		return ctx.Err()
	}
	t0 := time.Now()
	err = x.conn.Do(ctx, func(ctx context.Context) error {
		step := func(m iomfb.Method, in []byte) ([]byte, error) {
			x.setState("%s %s (%.0f ms)", m.Tag, m.Name, time.Since(t0).Seconds()*1000)
			return x.conn.Call(ctx, m, in)
		}
		if _, err := step(iomfb.StartSignal, nil); err != nil {
			return err
		}
		x.event("DCP booted in %v", time.Since(t0).Round(time.Millisecond))
		if _, err := step(iomfb.GetColorRemapMode, iomfb.ColorRemapReq(6)); err != nil {
			return err
		}
		if _, err := step(iomfb.VideoPowerSavings, iomfb.U32(0)); err != nil {
			return err
		}
		if _, err := step(iomfb.FirstClientOpen, nil); err != nil {
			return err
		}
		out, err := step(iomfb.IsMainDisplay, nil)
		if err != nil {
			return err
		}
		main := le32(out) != 0
		x.mu.Lock()
		x.mainDisp = main
		x.mu.Unlock()
		if x.cfg.External {
			return nil // powered on once a display is attached (powerOn)
		}
		// Power on (Linux iomfb_poweron): display device 0 for the main
		// display, then set_power_state(1).
		handle := uint32(0)
		if !main {
			handle = 2
		}
		if _, err := step(iomfb.SetDisplayDevice, iomfb.U32(handle)); err != nil {
			return err
		}
		_, err = step(iomfb.SetPowerState, iomfb.PowerStateReq(true))
		return err
	})
	if err != nil {
		x.setState("bring-up failed: %v", err)
		return err
	}
	if x.cfg.External {
		x.setState("ready in %v, no display yet", time.Since(t0).Round(time.Millisecond))
		return nil
	}
	x.mu.Lock()
	n := len(x.modes)
	x.mu.Unlock()
	x.setState("ready in %v: main display, powered on, %d modes; the screen is still iBoot's framebuffer", time.Since(t0).Round(time.Millisecond), n)
	return nil
}

// powerOn turns an external display's pipe on (Linux's iomfb_poweron with
// main_display false: adaptive sync off first).
func (x *display) powerOn(ctx context.Context) error {
	return x.conn.Do(ctx, func(ctx context.Context) error {
		for _, s := range []struct {
			m  iomfb.Method
			in []byte
		}{
			{iomfb.SetDisplayDevice, iomfb.U32(2)},
			{iomfb.SetParameter, iomfb.ParameterReq(iomfb.ParamAdaptiveSync, 3)},
			{iomfb.SetPowerState, iomfb.PowerStateReq(true)},
		} {
			if _, err := x.conn.Call(ctx, s.m, s.in); err != nil {
				return err
			}
		}
		return nil
	})
}

// waitDisplay waits for the firmware to report an external display and its
// modes.
func (x *display) waitDisplay(ctx context.Context) error {
	for {
		x.mu.Lock()
		ok, n, changed := x.connected, len(x.modes), x.changed
		x.mu.Unlock()
		if ok && n > 0 {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return fmt.Errorf("the firmware reports connected=%v with %d modes: %w", ok, n, ctx.Err())
		}
	}
}

// modesetting brackets a mode set: hotplug callbacks in between mean
// nothing, unless the display is still away at the end.
func (x *display) modesetting(on bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.modeset = on
	if !on && x.connected && !x.hotplug {
		x.setConnected(false)
	}
}

// setConnected takes a hotplug callback in. An external display that goes
// away takes its modes and the mode that was set with it. x.mu is held.
func (x *display) setConnected(on bool) {
	if x.cfg.External && !on {
		x.modes = nil
		if x.connected {
			x.drops++
		}
	}
	x.connected = on
	x.signal()
}

// present says the firmware has a display and its modes.
func (x *display) present() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.connected && len(x.modes) > 0
}

// dropped is how often the external display has gone away.
func (x *display) dropped() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.drops
}

// signal wakes waitDisplay; x.mu is held.
func (x *display) signal() {
	close(x.changed)
	x.changed = make(chan struct{})
}

func le32(b []byte) uint32 {
	if len(b) < 4 {
		return 0
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func setTrue(out []byte) {
	if len(out) > 0 {
		out[0] = 1
	}
}

// handlers answers the firmware's callbacks (Asahi iomfb_v13_3.c's table).
func (x *display) handlers() {
	c := x.conn
	nop := func(context.Context, *iomfb.Conn, []byte, []byte) {}
	yes := func(_ context.Context, _ *iomfb.Conn, _, out []byte) { setTrue(out) }
	for _, id := range []int{2, 102, 103, 104, 107, 202, 208, 404, 406, 577, 584, 588, 591, 593, 594, 598} {
		c.Handle(id, nop)
	}
	for _, id := range []int{0, 1, 108, 109, 110, 111, 113, 413, 415, 552, 561, 563, 565, 567, 582} {
		c.Handle(id, yes)
	}
	// zero / false answers: the zeroed output is the answer.
	for _, id := range []int{6, 101, 115, 121, 122, 574, 596, 597} {
		c.Handle(id, nop)
	}
	c.Handle(3, func(_ context.Context, _ *iomfb.Conn, _, out []byte) { iomfb.PutRTBandwidth(out, x.cfg.BWScratch) })
	c.Handle(112, func(_ context.Context, _ *iomfb.Conn, _, out []byte) { // create_backlight_service
		if x.cfg.Panel.WidthMM > 0 {
			setTrue(out)
		}
	})
	c.Handle(114, func(_ context.Context, _ *iomfb.Conn, _, out []byte) { iomfb.PutTilingState(out) })
	c.Handle(124, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { iomfb.PutReadEDT(out, in) })
	c.Handle(129, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { iomfb.PutAllocBandwidth(out, in) })
	c.Handle(209, func(_ context.Context, _ *iomfb.Conn, _, out []byte) {
		if len(out) >= 8 {
			putLE64(out, uint64(time.Now().UnixMilli()))
		}
	})
	c.Handle(408, func(_ context.Context, _ *iomfb.Conn, _, out []byte) {
		if len(out) >= 8 {
			putLE64(out, x.cfg.ClockHz)
		}
	})
	// Boot: D120 arrives inside start_signal; Linux answers it with six
	// calls of its own, then says yes.
	c.Handle(120, func(ctx context.Context, c *iomfb.Conn, _, out []byte) {
		for _, s := range []struct {
			m  iomfb.Method
			in []byte
		}{
			{iomfb.SetCreateDFB, nil},
			{iomfb.CreateDefaultFB, nil},
			{iomfb.SetupVideoLimits, nil},
			{iomfb.FlushSupportsPower, iomfb.U32(1)},
			{iomfb.LateInitSignal, iomfb.U32(1)},
			{iomfb.SetDisplayRefreshProps, nil},
		} {
			x.setState("boot: %s %s", s.m.Tag, s.m.Name)
			if _, err := c.Call(ctx, s.m, s.in); err != nil {
				return
			}
		}
		setTrue(out)
	})
	c.Handle(100, func(ctx context.Context, c *iomfb.Conn, _, _ []byte) { c.Call(ctx, iomfb.ViSetTemperatureHint, nil) })
	c.Handle(206, func(ctx context.Context, c *iomfb.Conn, _, out []byte) {
		if _, err := c.Call(ctx, iomfb.PMUServiceMatched, nil); err == nil {
			setTrue(out)
		}
	})
	c.Handle(207, func(ctx context.Context, c *iomfb.Conn, _, out []byte) {
		if x.cfg.Panel.WidthMM > 0 {
			if _, err := c.Call(ctx, iomfb.BacklightServiceMatchd, nil); err != nil {
				return
			}
		}
		setTrue(out)
	})
	c.Handle(300, func(_ context.Context, _ *iomfb.Conn, in, _ []byte) {
		if id, v, ok := iomfb.Property(in); ok && id == iomfb.PropNits {
			x.mu.Lock()
			x.nits = v
			x.mu.Unlock()
		}
	})
	c.Handle(401, func(_ context.Context, _ *iomfb.Conn, in, out []byte) {
		p, ok := iomfb.ParseProp(in)
		// Linux's j314c value for the mini-LED panel's temperature.
		if ok && x.cfg.Panel.MiniLED && p.Obj == "PMUS" && p.Key == "Temperature" {
			iomfb.PutUintProp(out, 3029, true)
		}
	})
	c.Handle(414, func(_ context.Context, _ *iomfb.Conn, in, out []byte) {
		if p, ok := iomfb.ParseProp(in); ok && p.Obj == "IOMF" && p.Key == "Brightness_Scale" && !p.ValueNull {
			x.mu.Lock()
			x.scale = uint32(p.Value)
			x.mu.Unlock()
		}
		setTrue(out)
	})
	c.Handle(126, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // prop_start
		n := le32(in)
		if x.chunks != nil || n > 8<<20 {
			return
		}
		x.chunks = make([]byte, n)
		setTrue(out)
	})
	c.Handle(127, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // prop_chunk
		data, off, ok := iomfb.PropChunk(in)
		if !ok || x.chunks == nil || off+len(data) > len(x.chunks) {
			return
		}
		copy(x.chunks[off:], data)
		setTrue(out)
	})
	c.Handle(128, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // prop_end
		key := cstring(in[:min(len(in), 0x40)])
		blob := x.chunks
		x.chunks = nil
		if blob == nil {
			return
		}
		v, err := iomfb.ParseDict(blob)
		if err != nil {
			x.event("%s: %v", key, err)
			return
		}
		setTrue(out)
		switch key {
		case "TimingElements":
			ms, err := iomfb.Modes(v)
			if err != nil {
				x.event("TimingElements: %v", err)
				return
			}
			x.mu.Lock()
			x.modes = ms
			x.signal()
			x.mu.Unlock()
			for _, m := range ms {
				x.logf("iomfb: mode %s", m)
			}
		default:
			x.logf("iomfb: %s (%d bytes): %s", key, len(blob), strings.Join(iomfb.Keys(v), " "))
		}
	})
	c.Handle(411, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // map_reg
		r, ok := iomfb.ParseMapReg(in)
		if !ok || int(r.Index) >= len(x.cfg.DispRegs) {
			x.event("map_reg %+v refused", r)
			iomfb.PutMapReg(out, 0, 0, 0, 1)
			return
		}
		reg := x.cfg.DispRegs[r.Index]
		bus, err := x.mapBlock(int(r.Index))
		if err != nil {
			x.event("map_reg %d: %v", r.Index, err)
			iomfb.PutMapReg(out, 0, 0, 0, 1)
			return
		}
		iomfb.PutMapReg(out, bus, reg.Phys, reg.Size, 0)
	})
	c.Handle(452, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // map_physical
		pa, size, ok := iomfb.ParseMapPhysical(in)
		if !ok {
			return
		}
		for i, r := range x.cfg.DispRegs {
			if pa >= r.Phys && pa+size <= r.Phys+r.Size {
				bus, err := x.mapBlock(i)
				if err != nil {
					x.event("map_physical %#x: %v", pa, err)
					return
				}
				id := x.nextMem
				x.nextMem++
				iomfb.PutMapPhysical(out, bus+(pa-r.Phys), (size+0xfff)&^0xfff, id)
				return
			}
		}
		x.event("map_physical %#x+%#x refused: not a display register", pa, size)
	})
	c.Handle(451, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // allocate_buffer
		size, ok := iomfb.AllocBufferSize(in)
		if !ok || size == 0 || size > 64<<20 {
			x.event("allocate_buffer of %d refused", size)
			return
		}
		b, err := x.alloc.Alloc(int(size+dart.PageSize-1)&^(dart.PageSize-1), dart.PageSize)
		if err != nil {
			x.event("allocate_buffer %d: %v", size, err)
			return
		}
		clear(b.Bytes)
		id := x.nextMem
		x.nextMem++
		x.mem[id] = b
		iomfb.PutAllocBuffer(out, b.Bus, (size+0xfff)&^0xfff, id)
	})
	c.Handle(454, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // release_mem_desc
		id := le32(in)
		if b := x.mem[id]; b != nil {
			b.Free()
			delete(x.mem, id)
		}
		setTrue(out)
	})
	c.Handle(201, func(_ context.Context, _ *iomfb.Conn, in, out []byte) { // map_piodma
		id, ok := iomfb.ParseMapPIODMA(in)
		b := x.mem[uint32(id)]
		if !ok || b == nil {
			iomfb.PutMapPIODMA(out, 0, 22)
			return
		}
		if err := x.attachDisplayDART(); err != nil {
			x.event("map_piodma: %v", err)
			iomfb.PutMapPIODMA(out, 0, 22)
			return
		}
		// The display DART maps the DMA window at the same bus address
		// as the DCP's, so the buffer's address is the same there.
		iomfb.PutMapPIODMA(out, b.Bus, 0)
	})
	c.Handle(576, func(_ context.Context, _ *iomfb.Conn, in, _ []byte) {
		if len(in) >= 8 {
			on := le32(in) != 0
			x.event("hotplug: connected %v", on)
			x.mu.Lock()
			defer x.mu.Unlock()
			x.hotplug = on
			if !x.modeset {
				x.setConnected(on)
			}
		}
	})
	c.Handle(589, func(_ context.Context, _ *iomfb.Conn, in, _ []byte) { // swap_complete
		id, ok := iomfb.SwapComplete(in)
		if !ok {
			return
		}
		now := time.Now()
		x.mu.Lock()
		x.completes++
		x.doneSwap = id
		close(x.done)
		x.done = make(chan struct{})
		for ch := range x.vsyncs {
			select { // keep only the latest
			case <-ch:
			default:
			}
			ch <- now
		}
		x.mu.Unlock()
	})
	c.Handle(592, func(_ context.Context, _ *iomfb.Conn, in, _ []byte) { x.event("swap %d aborted", le32(in)) })
}

func putLE64(b []byte, v uint64) {
	for i := range 8 {
		b[i] = byte(v >> (8 * i))
	}
}

func cstring(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

// mapBlock maps display register block i into the DCP's DART (Linux:
// dma_map_resource) once, above the DMA window, and returns its bus
// address.
func (x *display) mapBlock(i int) (uint64, error) {
	if bus, ok := x.blocks[i]; ok {
		return bus, nil
	}
	if x.dcpTables == nil {
		return 0, errors.New("the DCP has no DART")
	}
	r := x.cfg.DispRegs[i]
	size := (r.Size + dart.PageSize - 1) &^ (dart.PageSize - 1)
	bus := x.mmioNext
	if bus+size > mmioBusTop {
		return 0, fmt.Errorf("no bus space for %#x bytes", size)
	}
	if err := x.dcpTables.Map(r.Phys&^(dart.PageSize-1), int(size), bus); err != nil {
		return 0, err
	}
	if err := dart.Invalidate(x.dcpDART, x.cfg.DARTStream); err != nil {
		return 0, err
	}
	x.mmioNext = (bus + size + 0x1ff_ffff) &^ 0x1ff_ffff
	x.blocks[i] = bus
	x.logf("iomfb: display registers %d (%#x+%#x) at bus %#x", i, r.Phys, r.Size, bus)
	return bus, nil
}

// attachDisplayDART puts the display pipe's stream and piodma's on godeep's
// tables: the DMA window at DefaultDARTBus, plus every region iBoot left
// there (the framebuffer above all), so the screen keeps showing, and extra
// ones.
func (x *display) attachDisplayDART(extra ...dart.Region) error {
	if x.dispTables != nil {
		return nil
	}
	u, p := x.cfg.Display, x.cfg.PIODMA
	if u.Base == 0 {
		return errors.New("no display-subsystem DART in the device tree")
	}
	base, size := x.raw.Region()
	t, err := dart.Build(x.raw, base, size&^(dart.PageSize-1), DefaultDARTBus)
	if err != nil {
		return err
	}
	seen := map[dart.Region]bool{}
	for _, r := range slices.Concat(u.Fixed, p.Fixed, extra) {
		if seen[r] {
			continue
		}
		seen[r] = true
		if err := t.MapRegions([]dart.Region{r}); err != nil {
			t.Free()
			return err
		}
	}
	regs := x.regs(u.Base)
	mem := func(pa uint64) mmio.Regs { return x.regs(pa) }
	if err := dart.AttachAny(regs, mem, u.Stream, t); err != nil {
		t.Free()
		return fmt.Errorf("display DART stream %d: %w", u.Stream, err)
	}
	if p.Base == u.Base && p.Stream != u.Stream {
		if err := dart.AttachAny(regs, mem, p.Stream, t); err != nil {
			x.event("piodma DART stream %d: %v", p.Stream, err)
		}
	}
	x.dispTables = t
	x.event("display DART %#x streams %d,%d on godeep's tables (%d regions kept)", u.Base, u.Stream, p.Stream, len(seen))
	return nil
}

// SetBrightness sets the panel's backlight in nits (clamped to the range
// Asahi's table covers) and swaps whatever is on screen again so it takes
// effect now; a swap already on its way carries it too.
func (x *display) SetBrightness(ctx context.Context, nits int) (int, error) {
	nits = min(max(nits, iomfb.MinNits), iomfb.MaxNits)
	x.mu.Lock()
	x.blSet, x.blDAC, x.blPending = nits, iomfb.NitsToDAC(nits), true
	x.mu.Unlock()
	if x.poweredOff.Load() {
		return nits, nil
	}
	var err error
	if x.scr != nil {
		err = x.scr.reswap(ctx)
	} else {
		_, err = x.SwapBoot(ctx, 0)
	}
	return nits, err
}

// SetPowerState powers the internal panel off (false) or back on (true) via
// IOMFB's set_power_state. While powered off, swaps are suppressed so DCP stays
// asleep; powering back on re-swaps the active surface and any pending brightness.
func (x *display) SetPowerState(ctx context.Context, on bool) error {
	if x.conn == nil {
		return errors.New("IOMFB is not up (dcp up)")
	}
	if !on {
		if x.poweredOff.Load() {
			return nil
		}
		if x.scr != nil {
			if err := x.scr.suspend(ctx); err != nil {
				return err
			}
		} else {
			x.poweredOff.Store(true)
		}
		err := x.conn.Do(ctx, func(ctx context.Context) error {
			_, err := x.conn.Call(ctx, iomfb.SetPowerState, iomfb.PowerStateReq(false))
			return err
		})
		if err != nil {
			x.poweredOff.Store(false)
			return err
		}
		x.event("panel powered off")
		return nil
	}
	if !x.poweredOff.Load() {
		return nil
	}
	err := x.conn.Do(ctx, func(ctx context.Context) error {
		_, err := x.conn.Call(ctx, iomfb.SetPowerState, iomfb.PowerStateReq(true))
		return err
	})
	if err != nil {
		return err
	}
	x.poweredOff.Store(false)
	x.event("panel powered on")
	if x.scr != nil {
		_ = x.scr.resume(ctx)
	} else {
		_, _ = x.SwapBoot(ctx, 0)
	}
	return nil
}

// Brightness is the last brightness in nits: godeep's if it set one, else
// what the firmware reported (0: unknown).
func (x *display) Brightness() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.blSet != 0 {
		return x.blSet
	}
	if x.nits != 0 {
		return int(x.nits / max(x.scale, 1))
	}
	return 0
}

// SwapBoot swaps iBoot's whole-panel framebuffer in as surface 0, notch
// rows included: the first swap godeep makes, with nothing new to map.
// clear switches other surfaces off (a bitmask).
func (x *display) SwapBoot(ctx context.Context, clear uint32) (time.Duration, error) {
	b := x.cfg.Boot
	if b.Bus == 0 || b.Width == 0 || b.Height == 0 {
		return 0, errors.New("no boot framebuffer description from the board")
	}
	format := iomfb.FormatL10R
	if b.Format == "a8r8g8b8" || b.Format == "x8r8g8b8" {
		format = iomfb.FormatBGRA
	}
	r := image.Rect(0, 0, b.Width, b.Height)
	return x.Swap(ctx, iomfb.Swap{Clear: clear, Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
		ID: 1, IOVA: b.Bus, Format: format, Width: b.Width, Height: b.Height, Stride: b.Stride,
		Src: r, Dst: r, Opaque: true,
	}}})
}

// SetVRR toggles adaptive sync (ProMotion variable refresh rate) using
// Aurora's VRRFloor policy via set_parameter_dcp(ParamAdaptiveSync, ...).
func (x *display) SetVRR(ctx context.Context, on bool) error {
	if x.conn == nil {
		return errors.New("IOMFB is not up (dcp up)")
	}
	x.mu.Lock()
	var rate uint32
	if len(x.modes) > 0 {
		m := x.modes[0]
		rate = m.RateQ16
		if rate == 0 && m.Hz > 0 {
			rate = uint32(m.Hz * 65536)
		}
	}
	low, high, ok := iomfb.RefreshRange(rate, 0, 0, !x.cfg.External)
	if !ok {
		x.mu.Unlock()
		return errors.New("dcp: active display mode does not support VRR")
	}
	if x.vrrFloor.On == 0 {
		x.vrrFloor.Arm(low, high, rate)
	}
	target := x.vrrFloor.Target(on)
	x.mu.Unlock()
	err := x.conn.Do(ctx, func(ctx context.Context) error {
		_, err := x.conn.Call(ctx, iomfb.SetParameter, iomfb.AdaptiveSyncReq(target))
		return err
	})
	if err != nil {
		return err
	}
	x.mu.Lock()
	x.vrrEnabled = on
	x.vrrFloor.Sent = target
	x.mu.Unlock()
	x.event("VRR %v (min %.2f Hz)", on, float64(target)/65536)
	return nil
}

// VRR reports whether adaptive sync is enabled and its active Hz range.
func (x *display) VRR() (enabled bool, lowHz, highHz float64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.vrrEnabled, float64(x.vrrFloor.On) / 65536, float64(x.vrrFloor.Off) / 65536
}

// EDRCeiling returns the panel's EDR headroom ceiling x1000 (0: SDR only).
func (x *display) EDRCeiling() uint32 { return x.cfg.Panel.EDRCeiling }

// SetEDR sets the target EDR headroom (x1000, e.g. 1000=SDR, 2000=2x SDR)
// clamped to the panel's advertised EDRPotentialHeadroom ceiling.
func (x *display) SetEDR(ctx context.Context, headroom uint32) error {
	ceil := x.cfg.Panel.EDRCeiling
	if ceil == 0 {
		return errors.New("dcp: panel does not advertise EDR headroom")
	}
	if headroom < iomfb.EDRUnity {
		headroom = iomfb.EDRUnity
	}
	if headroom > ceil {
		headroom = ceil
	}
	x.mu.Lock()
	if x.edrCurrent == 0 {
		x.edrCurrent = iomfb.EDRUnity
	}
	x.edrTarget = headroom
	x.edrCurrent = iomfb.EDRNext(x.edrCurrent, headroom, 0, 0)
	cur := x.edrCurrent
	x.mu.Unlock()
	x.event("EDR target %d -> step %d (ceiling %d)", headroom, cur, ceil)
	return nil
}

// has120Hz reports whether DCP advertised a ProMotion / high-refresh (>=100 Hz)
// preferred mode. On Apple Silicon ProMotion panels, IOMFB requires non-zero
// swap timestamps (ts1..3 = 120) to keep the display running at 120 Hz instead
// of dropping to 60 Hz.
func (x *display) has120Hz() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.modes) == 0 {
		return false
	}
	m := x.modes[0]
	rate := m.RateQ16
	if rate == 0 && m.Hz > 0 {
		rate = uint32(m.Hz * 65536)
	}
	return iomfb.NeedsDeadline(rate, m.VRR || x.vrrEnabled, !x.cfg.External, false) || m.Hz >= 100
}

// errRefused: the firmware answered a swap with an error.
var errRefused = errors.New("refused by the firmware")

// Swap submits one swap and waits (up to a second) for the firmware's
// swap_complete. It returns the time from submit to complete.
func (x *display) Swap(ctx context.Context, s iomfb.Swap) (time.Duration, error) {
	id, t0, err := x.submitSwap(ctx, s)
	if err != nil {
		return 0, err
	}
	return x.waitSwap(ctx, id, t0)
}

// submitSwap sends swap_start + swap_submit to DCP and returns the swap ID
// immediately without waiting for vsync/swap_complete, enabling the caller to
// overlap next-frame CPU rendering with display scanout.
func (x *display) submitSwap(ctx context.Context, s iomfb.Swap) (uint32, time.Time, error) {
	if x.conn == nil {
		return 0, time.Time{}, errors.New("IOMFB is not up (dcp up)")
	}
	x.mu.Lock()
	bl, blPending := x.blDAC, x.blPending
	x.mu.Unlock()
	if !s.SetBrightness && s.Brightness == 0 && blPending {
		s.Brightness = bl // a brightness change rides on the next swap, as Linux's does
		s.SetBrightness = true
	}
	var id uint32
	var t0 time.Time
	err := x.conn.Do(ctx, func(ctx context.Context) error {
		out, err := x.conn.Call(ctx, iomfb.SwapStart, iomfb.SwapStartReq())
		if err != nil {
			return err
		}
		var ret uint32
		id, ret = iomfb.SwapStartID(out)
		if ret != 0 {
			return fmt.Errorf("swap_start: ret %d", ret)
		}
		s.ID = id
		t0 = time.Now()
		out, err = x.conn.Call(ctx, iomfb.SwapSubmit, iomfb.SwapSubmitReq(s))
		if err != nil {
			return err
		}
		if r := iomfb.SwapSubmitRet(out); r != 0 {
			return fmt.Errorf("swap_submit %d: %w: ret %d", id, errRefused, r)
		}
		return nil
	})
	x.mu.Lock()
	x.swaps++
	x.lastSwap = id
	if err == nil && blPending && x.blDAC == bl {
		x.blPending = false // sent
	}
	x.mu.Unlock()
	if err != nil {
		return 0, time.Time{}, err
	}
	return id, t0, nil
}

// waitSwap blocks until DCP delivers swap_complete for id (up to 1 second).
func (x *display) waitSwap(ctx context.Context, id uint32, t0 time.Time) (time.Duration, error) {
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		x.mu.Lock()
		last, n, changed := x.doneSwap, x.completes, x.done
		x.mu.Unlock()
		if n > 0 && int32(last-id) >= 0 { // a later swap may have replaced it
			return time.Since(t0), nil
		}
		select {
		case <-changed:
		case <-deadline.C:
			return 0, fmt.Errorf("swap %d submitted, no swap_complete within 1 s", id)
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// SetMode sets timing mode i of the list (0: the best) with its color mode.
func (x *display) SetMode(ctx context.Context, i int) (iomfb.Mode, error) {
	x.mu.Lock()
	ms := x.modes
	x.mu.Unlock()
	if i < 0 || i >= len(ms) {
		return iomfb.Mode{}, fmt.Errorf("no mode %d (%d known)", i, len(ms))
	}
	m := ms[i]
	err := x.conn.Do(ctx, func(ctx context.Context) error {
		out, err := x.conn.Call(ctx, iomfb.SetDigitalOutMode, iomfb.DigitalOutModeReq(uint32(m.ColorID), uint32(m.TimingID)))
		if err == nil && le32(out) != 0 {
			x.event("set_digital_out_mode returned %d", le32(out))
		}
		return err
	})
	return m, err
}

// Modes lists the panel's modes, best first.
func (x *display) Modes() []iomfb.Mode {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]iomfb.Mode(nil), x.modes...)
}
