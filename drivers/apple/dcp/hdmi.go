package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/gpio"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/gpu"
	"godeep/kernel/mmio"
)

// The HDMI port: an external display coprocessor (dcpext0), whose pixels go
// through a display crossbar and a Type-C PHY fixed in DisplayPort mode into
// a DisplayPort-to-HDMI converter on the logic board. The converter, the
// cable's hotplug line and the PHY are godeep's; the link training, the
// EDID and the modes are the firmware's.

const (
	CompatibleExt  = "apple,t6000-dcpext"
	CompatibleHDMI = "godeep,dcpext-hdmi" // the board's name for the one wired to the HDMI port

	smcDevice     = "smc"
	smcGPIOOutput = 1 << 24 // gpio-macsmc's CMD_OUTPUT

	hpdPoll       = 100 * time.Millisecond
	hpdSettle     = 500 * time.Millisecond // Linux's debounce
	attachTimeout = 20 * time.Second
	testFrames    = 60
)

// HDMIConfig is the HDMI port's hardware.
type HDMIConfig struct {
	FDTConfig
	PHY       dwc3.DPConfig
	ATC       uint32 // the PHY's number, as the firmware counts them
	Crossbar  uint64
	XBPower   []pmgr.Domain
	Pipe      uint         // the crossbar input this coprocessor drives
	PowerKeys []string     // the SMC GPIOs that power the port and the converter
	HPD       gpio.Pin     // high: a display is plugged in
	Sound     *SoundConfig // nil: no audio block
	Console   BootFB       // iBoot's framebuffer on the built-in panel, for mirroring (the board sets it)
}

// IsHDMI says whether a dcpext node drives an HDMI port.
func IsHDMI(n *fdt.Node) bool {
	t := n.Strings("apple,connector-type")
	return n.Compatible(CompatibleExt) && len(t) > 0 && t[0] == "HDMI-A" && len(n.U32s("hdmi-hpd-gpios")) > 0
}

// HDMIConfigFromFDT resolves the port from its dcpext node.
func HDMIConfigFromFDT(n *fdt.Node) (HDMIConfig, error) {
	var c HDMIConfig
	base, err := ConfigFromFDT(n, image.Point{})
	if err != nil {
		return c, err
	}
	c.FDTConfig = base
	c.External, c.Mode = true, image.Point{}
	if v := n.U32s("apple,dptx-phy"); len(v) == 1 {
		c.ATC = v[0]
	} else {
		return c, fmt.Errorf("hdmi: %s has no apple,dptx-phy", n.Path)
	}
	if v := n.U32s("mux-index"); len(v) == 1 {
		c.Pipe = uint(v[0])
	}
	if c.Pipe > 8 {
		return c, fmt.Errorf("hdmi: crossbar input %d", c.Pipe)
	}
	ref := func(prop, cells, names, name string) (*fdt.Node, error) {
		rs, err := n.Refs(prop, cells)
		if err != nil {
			return nil, err
		}
		for i, s := range n.Strings(names) {
			if s == name && i < len(rs) {
				return rs[i].Node, nil
			}
		}
		return nil, fmt.Errorf("hdmi: %s has no %s %q", n.Path, prop, name)
	}
	phy, err := ref("phys", "#phy-cells", "phy-names", "dp-phy")
	if err != nil {
		return c, err
	}
	if c.PHY, err = dwc3.DPConfigFromFDT(phy); err != nil {
		return c, err
	}
	xb, err := ref("mux-controls", "#mux-control-cells", "mux-control-names", "dp-xbar")
	if err != nil {
		return c, err
	}
	if len(xb.Reg()) == 0 {
		return c, fmt.Errorf("hdmi: %s has no registers", xb.Path)
	}
	c.Crossbar = xb.Reg()[0].Base
	if c.XBPower, err = pmgr.FromFDT(xb); err != nil {
		return c, err
	}
	for _, p := range []string{"hdmi-pwren-gpios", "dp2hdmi-pwren-gpios"} {
		rs, err := n.Refs(p, "#gpio-cells")
		if err != nil {
			return c, err
		}
		for _, r := range rs {
			if !r.Node.Compatible("apple,smc-gpio") || len(r.Args) == 0 {
				return c, fmt.Errorf("hdmi: %s is on %s, not the SMC", p, r.Node.Path)
			}
			c.PowerKeys = append(c.PowerKeys, fmt.Sprintf("gP%02x", r.Args[0]))
		}
	}
	if c.Sound, err = soundFromFDT(n); err != nil {
		return c, err
	}
	hpd, err := n.Refs("hdmi-hpd-gpios", "#gpio-cells")
	if err != nil {
		return c, err
	}
	if len(hpd) == 0 {
		return c, fmt.Errorf("hdmi: %s has no hotplug pin", n.Path)
	}
	c.HPD, err = gpio.PinFromRef(hpd[0])
	return c, err
}

// HDMI is the port's service. Run owns the hardware; mu guards the rest.
type HDMI struct {
	cfg  HDMIConfig
	disp *display
	port *dptxPort
	eps  []*epicEndpoint
	svc  epicService
	hpd  func() bool
	logf func(string, ...any)

	// busy is held (by a send) while the display is attached, detached or
	// drawn on.
	busy chan struct{}

	mu      sync.Mutex
	state   string
	plugged bool
	mode    iomfb.Mode
	want    gpu.Mode // SetMode; zero: the best
	repick  bool     // want changed: set the mode again
	err     error
	settled chan struct{} // closed once the first look at the port is over

	bufs [2]*dma.Buffer // the picture, in mode's size
	box  [2]image.Rectangle
	n    int // test frames shown

	// Mirroring (mirror.go). watch owns frames, stale and misses.
	panels chan *screen
	frames <-chan struct{}
	stale  bool         // the monitor lacks the panel's last frame
	misses int          // mirror swaps that failed in a row
	drops  atomic.Int64 // the display's drops when its mode was set
	linked bool         // the port is connected to its PHY; change's
	lost   bool         // the firmware never reported the display: look again when it does
	// Guarded by mu.
	panel      *screen
	mirrored   int
	ptr        pointer // the panel's pointer, in the mirrored picture's size (mirror.go; under busy)
	ptrGen     int     // the panel's pointer image ptr was made from
	ptrWidth   int     // the mirrored picture's width then
	ptrOn      bool    // on the monitor
	ptrRefused bool
	mirrorLine string

	// The desktop extended onto the monitor (extend.go). Guarded by mu.
	ext      *extension
	extended bool
	showing  string        // what the last swap put on the monitor: "extended", "mirrored" or ""
	turn     chan struct{} // Extend was called

	// Sound (sound.go).
	av          *epicEndpoint
	regs        func(uint64) mmio.Regs64
	lookup      func(context.Context, string) (any, error)
	sounding    chan struct{} // held (by a send) while something plays
	soundOpened int           // the serial of the service that was opened; the player's
}

// HDMIDriver drives the HDMI port.
func HDMIDriver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: CompatibleHDMI, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(HDMIConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("hdmi: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("hdmi: no DMA allocator")
		}
		h := &HDMI{cfg: c, state: "starting", busy: make(chan struct{}, 1), settled: make(chan struct{}), panels: make(chan *screen), turn: make(chan struct{}, 1),
			regs: regs, lookup: d.Lookup, sounding: make(chan struct{}, 1)}

		// Power: the port and the converter (SMC), then the PHY.
		v, err := d.Lookup(ctx, smcDevice)
		if err != nil {
			return fmt.Errorf("hdmi: the port's power needs the SMC: %w", err)
		}
		smc, ok := v.(interface {
			WriteU32(ctx context.Context, key string, v uint32) error
		})
		if !ok {
			return fmt.Errorf("hdmi: %q is not an SMC (%T)", smcDevice, v)
		}
		for _, k := range c.PowerKeys {
			if err := smc.WriteU32(ctx, k, smcGPIOOutput|1); err != nil {
				return fmt.Errorf("hdmi: power %s: %w", k, err)
			}
		}
		for _, p := range append(append([]pmgr.Domain(nil), c.PHY.Power...), c.XBPower...) {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("hdmi: power domain %s: %w", p.Name, err)
			}
		}
		pin := gpio.Block{R: regs(c.HPD.Block)}
		pin.Input(c.HPD.Pin)
		h.hpd = func() bool { return pin.Get(c.HPD.Pin) != (c.HPD.Flags&1 != 0) }

		// The way out before the coprocessor, as Linux does.
		phy := dwc3.NewDPPHY(c.PHY, func(b uint64) mmio.Regs { return regs(b) })
		crossbarSelect(regs(c.Crossbar), c.Pipe)
		if err := phy.On(); err != nil {
			return fmt.Errorf("hdmi: %w", err)
		}
		d.Logf("PHY in DisplayPort mode, crossbar on display pipe %d", c.Pipe)

		disp, release, err := boot(ctx, d, c.FDTConfig, regs, "dcpext0")
		if err != nil {
			return err
		}
		defer func() {
			// Put the firmware to sleep so the next start finds it as iBoot
			// left it. Once the driver is cancelled nothing reads the
			// mailbox: then the firmware runs on, and keeps its memory.
			if ctx.Err() != nil {
				return
			}
			sctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if err := disp.rk.Shutdown(sctx); err != nil {
				disp.logf("shutdown: %v", err)
				return
			}
			// Asleep it doesn't read its mailbox: the next start's run bit
			// has to be a change (Linux's nvme-apple does the same).
			asc.StopCPU(regs(c.CPU))
			release()
		}()
		h.disp, h.logf = disp, disp.logf
		h.port = newDPTXPort(h.logf, phy.SetRate)
		for _, id := range []uint8{EPSystem, EPDPAVServ, EPDisp0, EPAV, EPDPTX} {
			var answer func(epicService, uint16, uint32, []byte) []byte
			if id == EPDPTX {
				answer = h.apcall
			}
			e, err := startEPIC(ctx, d.Proc, disp.rk, disp.alloc, id, h.logf, answer)
			if err != nil {
				return fmt.Errorf("hdmi: %w", err)
			}
			if id == EPAV {
				h.av = e
			}
			h.eps = append(h.eps, e)
		}
		sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		h.svc, err = h.dptx().Service(sctx, dptxClass, 0)
		cancel()
		if err != nil {
			return fmt.Errorf("hdmi: %w", err)
		}
		if err := disp.Up(ctx); err != nil {
			return fmt.Errorf("hdmi: %w", err)
		}
		// The display pipe reads memory through its own DART, which the
		// firmware may use from the first connect on.
		if err := disp.conn.Do(ctx, func(context.Context) error { return disp.attachDisplayDART(c.Console.region()...) }); err != nil {
			return fmt.Errorf("hdmi: %w", err)
		}
		h.set("no display plugged in", nil)
		d.Ready(h)
		d.Proc.Go(func(ctx context.Context) { h.findPanel(ctx, d.Lookup) })
		return h.watch(ctx)
	}}
}

func (h *HDMI) dptx() *epicEndpoint { return h.eps[len(h.eps)-1] }

// apcall answers the firmware's calls on the DisplayPort ports. Only the
// first port is wired to anything.
func (h *HDMI) apcall(s epicService, group uint16, call uint32, req []byte) []byte {
	if s.Unit != 0 {
		h.logf("dptx: call %d for port %d, which has no PHY", call, s.Unit)
		return nil
	}
	return h.port.answer(group, call, req)
}

func (h *HDMI) set(state string, err error) {
	h.mu.Lock()
	h.state, h.err = state, err
	h.mu.Unlock()
	if err != nil {
		h.logf("hdmi: %s: %v", state, err)
	} else {
		h.logf("hdmi: %s", state)
	}
}

// watch follows the hotplug line. A level counts once it has held for
// hpdSettle: the converter also pulses the line to ask for service.
func (h *HDMI) watch(ctx context.Context) error {
	t := time.NewTicker(hpdPoll)
	defer t.Stop()
	last, plugged, first, start := h.hpd(), false, true, time.Now()
	since := start
	unfollow := func() {}
	defer func() { unfollow() }()
	for {
		h.mu.Lock()
		extended := h.extended && h.ext != nil
		var drawn <-chan struct{}
		if extended {
			drawn = h.ext.wake
		}
		h.mu.Unlock()
		if on := h.hpd(); on != last {
			last, since = on, time.Now()
		} else if time.Since(since) >= hpdSettle {
			if on != plugged {
				plugged = on
				h.mu.Lock()
				h.plugged = on
				h.mu.Unlock()
				h.change(ctx, on)
			}
		}
		// A monitor may take the link down and up again by itself (one does
		// a few seconds after its first picture) while the cable's line
		// stays up. The firmware trains the link again, but the mode is gone.
		if plugged && (h.disp.dropped() != int(h.drops.Load()) || h.lost && h.disp.present()) {
			h.change(ctx, true)
		}
		h.mu.Lock()
		repick := h.repick && h.mode.Width != 0
		h.repick = false
		h.mu.Unlock()
		if plugged && repick {
			h.change(ctx, true)
		}
		// The converter has just been powered: give it time to raise the line.
		if first && (plugged || time.Since(start) > 5*time.Second) {
			first = false
			close(h.settled)
		}
		select {
		case <-t.C:
		case s := <-h.panels:
			fctx, cancel := context.WithCancel(ctx)
			unfollow()
			unfollow = cancel
			h.frames, h.stale = s.follow(fctx), true
			h.mu.Lock()
			h.panel = s
			h.mu.Unlock()
		case <-h.frames:
			h.stale = h.stale || !extended
		case <-drawn:
			h.stale = true
		case <-h.turn:
			h.stale = true
		case <-ctx.Done():
			return ctx.Err()
		}
		if h.stale && plugged {
			h.refresh(ctx)
		}
	}
}

// up says whether the display shows the mode that was set: it hasn't gone
// away since, even if watch hasn't noticed yet. Swaps to a display that has
// gone away are never answered.
func (h *HDMI) up() bool {
	h.mu.Lock()
	ok := h.mode.Width != 0 && h.err == nil
	h.mu.Unlock()
	return ok && h.disp.present() && h.disp.dropped() == int(h.drops.Load())
}

// waitUp waits up to d for the display to be up.
func (h *HDMI) waitUp(ctx context.Context, d time.Duration) bool {
	for end := time.Now().Add(d); !h.up(); {
		if time.Now().After(end) {
			return false
		}
		select {
		case <-time.After(hpdPoll):
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// refresh brings the monitor up to date with the panel, unless a test is
// drawing on it: then the next tick tries again.
func (h *HDMI) refresh(ctx context.Context) {
	select {
	case h.busy <- struct{}{}:
	default:
		return
	}
	defer func() { <-h.busy }()
	if !h.up() {
		return
	}
	h.mu.Lock()
	m := h.mode
	h.mu.Unlock()
	h.stale = false
	err := h.show(ctx, m)
	switch {
	case err == nil:
		h.misses = 0
	case ctx.Err() != nil:
	case h.misses < 2: // one lost swap isn't the end: the next tick tries again
		h.misses++
		h.stale = true
		h.logf("hdmi: %v", err)
	default:
		h.misses = 0
		h.set("showing the desktop failed", err)
	}
}

func (h *HDMI) change(ctx context.Context, on bool) {
	select {
	case h.busy <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-h.busy }()
	if !on {
		h.linked, h.lost = false, false
		h.mu.Lock()
		h.mode = iomfb.Mode{}
		h.mu.Unlock()
		_, err := h.dptx().Call(ctx, h.svc, 0, 7, nil, 16) // release the display
		h.set("display unplugged", err)
		return
	}
	actx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	attach := h.attach
	h.mu.Lock()
	h.mode = iomfb.Mode{}
	h.mu.Unlock()
	if h.linked {
		h.set("the display went away, waiting for it", nil)
		attach = h.light
	}
	if err := attach(actx); err != nil {
		if h.lost || !h.linked {
			h.drops.Store(int64(h.disp.dropped()))
		} // else a drop since the display was reported still counts
		h.set("display plugged in, not working", err)
		return
	}
	h.mu.Lock()
	m := h.mode
	h.mu.Unlock()
	h.set("showing "+m.String(), nil)
}

// attach connects the port, which trains the link, and lights the display.
func (h *HDMI) attach(ctx context.Context) error {
	t0 := time.Now()
	h.set("display plugged in, training the link", nil)
	if err := dptxConnect(ctx, h.dptx(), h.svc, h.cfg.ATC, 0); err != nil {
		return err
	}
	h.linked = true
	select {
	case <-h.port.linked:
		h.logf("hdmi: %s after %v", h.port, time.Since(t0).Round(time.Millisecond))
	case <-time.After(time.Second):
		h.logf("hdmi: no link yet; the converter raises it itself")
	case <-ctx.Done():
		return ctx.Err()
	}
	return h.light(ctx)
}

// light waits for the firmware to report the display, sets its best mode
// and shows the built-in panel's picture on it.
func (h *HDMI) light(ctx context.Context) error {
	t0 := time.Now()
	err := h.disp.waitDisplay(ctx)
	if h.lost = err != nil; h.lost {
		return fmt.Errorf("%w; %s", err, h.port)
	}
	h.logf("hdmi: display reported after %v", time.Since(t0).Round(time.Millisecond))
	h.drops.Store(int64(h.disp.dropped()))
	h.disp.modesetting(true) // hotplug callbacks in between mean nothing
	err = h.disp.powerOn(ctx)
	if err != nil {
		h.disp.modesetting(false)
		return fmt.Errorf("power on: %w", err)
	}
	h.mu.Lock()
	want := h.want
	h.repick = false
	h.mu.Unlock()
	m, err := h.disp.SetMode(ctx, gpu.PickMode(h.Modes(), want))
	h.disp.modesetting(false)
	if err != nil {
		return fmt.Errorf("mode %s: %w", m, err)
	}
	h.mu.Lock()
	h.mode = m
	h.mu.Unlock()
	h.mu.Lock()
	if h.ext != nil {
		h.ext.on = false // nothing is on the monitor yet
	}
	h.mu.Unlock()
	return h.show(ctx, m)
}

// Modes implements gpu.ModeSetter: the monitor's, best first.
func (h *HDMI) Modes() []gpu.Mode {
	var out []gpu.Mode
	for _, m := range h.disp.Modes() {
		out = append(out, gpu.Mode{Width: m.Width, Height: m.Height, Hz: m.Hz})
	}
	return out
}

// SetMode implements gpu.ModeSetter.
func (h *HDMI) SetMode(m gpu.Mode) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.want != m {
		h.want, h.repick = m, true
	}
}

// buffers makes the two buffers large enough for the mode; fresh says one
// was new.
func (h *HDMI) buffers(m iomfb.Mode) (fresh bool, err error) {
	if m.Width < 64 || m.Height < 64 || m.Width > 7680 || m.Height > 4320 {
		return false, fmt.Errorf("mode %s: implausible size", m)
	}
	size := stride(m) * m.Height
	for i, b := range h.bufs {
		if b != nil && b.Size() >= size {
			continue
		}
		nb, err := h.disp.alloc.Alloc(size, dart.PageSize)
		if err != nil {
			return fresh, fmt.Errorf("picture of %d MB: %w", size>>20, err)
		}
		if b != nil {
			b.Free()
		}
		h.bufs[i], fresh = nb, true
	}
	return fresh, nil
}

// card draws the test picture into both buffers.
func (h *HDMI) card(m iomfb.Mode) error {
	if _, err := h.buffers(m); err != nil {
		return err
	}
	h.mu.Lock()
	e := h.ext
	h.mu.Unlock()
	if e != nil {
		e.lost()
	}
	for i, b := range h.bufs {
		testCard(b.Bytes, m.Width, m.Height, stride(m))
		h.box[i] = image.Rectangle{}
	}
	return nil
}

// stride is a row's bytes: 4 per pixel, rounded up to the 64 the display
// pipe reads at a time.
func stride(m iomfb.Mode) int { return (4*m.Width + 63) &^ 63 }

// frame moves the card's box one step and shows the result.
func (h *HDMI) frame(ctx context.Context, m iomfb.Mode) (time.Duration, error) {
	i := h.n % 2
	b, s := h.bufs[i], stride(m)
	cardRows(b.Bytes, m.Width, m.Height, s, h.box[i])
	h.box[i] = boxAt(h.n, m.Width, m.Height)
	fill(b.Bytes, s, h.box[i], 0xffffffff)
	h.n++
	r := image.Rect(0, 0, m.Width, m.Height)
	return h.disp.Swap(ctx, iomfb.Swap{Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
		ID: uint32(1 + i), IOVA: b.Bus, Format: iomfb.FormatBGRA, Width: m.Width, Height: m.Height, Stride: s,
		Src: r, Dst: r, Opaque: true,
	}}})
}

// Devices is the port in lsdev.
func (h *HDMI) Devices() []string {
	h.mu.Lock()
	out := []string{"HDMI: " + h.state}
	if h.err != nil {
		out = append(out, "error: "+h.err.Error())
	}
	if h.mirrorLine != "" {
		out = append(out, h.mirrorLine)
	}
	h.mu.Unlock()
	out = append(out, h.port.String())
	for _, e := range h.eps {
		out = append(out, fmt.Sprintf("endpoint %#x: %s", e.id, strings.Join(e.Services(), " ")))
	}
	out = append(out, h.disp.lines()...)
	if f := dart.Fault(h.disp.dcpDART); f != "" {
		out = append(out, "DART fault: "+f)
	}
	if b := h.disp.cfg.Display.Base; b != 0 {
		if f := dart.Fault(h.disp.regs(b)); f != "" {
			out = append(out, "display DART fault: "+f)
		}
	}
	return out
}

// SelfTest (selftest TestHDMI): a display is plugged in, the link is
// trained, its best mode is set, and frames complete at the mode's rate.
// That the picture is right takes a person.
func (h *HDMI) SelfTest(ctx context.Context) (string, error) {
	for tries := 1; ; tries++ {
		drops := h.disp.dropped()
		note, err := h.selfTest(ctx)
		again := h.disp.dropped() - drops
		if err == nil && tries > 1 {
			note += fmt.Sprintf("; on try %d: the display had gone away and come back", tries)
		}
		if err == nil || again == 0 && h.up() || tries == 4 {
			return note, err
		}
		h.mu.Lock()
		plugged := h.plugged
		h.mu.Unlock()
		if !plugged {
			return "", err
		}
		h.logf("hdmi: test: %v; the display went away: again", err)
		if !h.waitUp(ctx, 10*time.Second) {
			return "", fmt.Errorf("%w; the display didn't come back", err)
		}
	}
}

func (h *HDMI) selfTest(ctx context.Context) (string, error) {
	for _, wait := range []func() bool{
		func() bool { // the port has been looked at
			select {
			case <-h.settled:
				return true
			case <-ctx.Done():
				return false
			}
		},
		func() bool {
			select {
			case h.busy <- struct{}{}:
				return true
			case <-ctx.Done():
				return false
			}
		},
	} {
		if !wait() {
			return "", fmt.Errorf("still busy: %s", strings.Join(h.Devices(), "; "))
		}
	}
	release := sync.OnceFunc(func() { <-h.busy })
	defer release()
	h.mu.Lock()
	plugged, m, err := h.plugged, h.mode, h.err
	h.mu.Unlock()
	switch {
	case !plugged:
		return "", errors.New("no display on the HDMI port (the hotplug line is low)")
	case err != nil:
		return "", fmt.Errorf("%w (%s)", err, strings.Join(h.Devices(), "; "))
	case m.Width == 0:
		return "", fmt.Errorf("no mode set (%s)", strings.Join(h.Devices(), "; "))
	}
	if err := h.card(m); err != nil {
		return "", err
	}
	t0 := time.Now()
	for i := range testFrames {
		if _, err := h.frame(ctx, m); err != nil {
			return "", fmt.Errorf("frame %d: %w (%s)", i, err, strings.Join(h.Devices(), "; "))
		}
	}
	hz := testFrames / time.Since(t0).Seconds()
	note := fmt.Sprintf("%s; %s; %d frames at %.1f Hz", m, h.port, testFrames, hz)
	if m.Hz > 0 && (hz > 1.1*m.Hz || hz < 0.4*m.Hz) { // one in two refreshes at worst
		return "", fmt.Errorf("frames don't follow the display's refresh: %s", note)
	}
	if err := h.show(ctx, m); err != nil {
		return "", fmt.Errorf("%w; %s", err, note)
	}
	release()
	h.mu.Lock()
	extended := h.extended
	h.mu.Unlock()
	if extended { // the desktop has it: leave it alone
		return note + "; the desktop extends onto it", nil
	}
	line, err := h.mirrorTest(ctx)
	if err != nil {
		return "", fmt.Errorf("%w; %s", err, note)
	}
	own, err := h.extendTest(ctx)
	if err != nil {
		return "", fmt.Errorf("%w; %s; %s", err, note, line)
	}
	return note + "; " + line + "; " + own, nil
}
