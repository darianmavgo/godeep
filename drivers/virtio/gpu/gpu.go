// Package gpu drives a virtio GPU in 2D mode (virtio device ID 16:
// Parallels Desktop's 1af4:1050
// over modern virtio-pci), and publishes it as a gpu.Display.
//
// The display follows the host: the device raises VIRTIO_GPU_EVENT_DISPLAY
// in its configuration when the preferred size changes (Parallels: the VM
// window was resized, or went full screen on a Retina display); the driver
// polls for it, re-reads the display info and tells Watch subscribers
// (gpu.Resizer), who make surfaces of the new size.
//
// The 2D protocol runs on the control queue: GET_DISPLAY_INFO for the
// preferred size; per surface RESOURCE_CREATE_2D and
// RESOURCE_ATTACH_BACKING (the pixels live in our DMA memory); SET_SCANOUT
// to show one; per frame TRANSFER_TO_HOST_2D + RESOURCE_FLUSH of the
// damaged rectangle. One goroutine owns the device; requests reach it
// over a channel and are polled to completion (commands are rare and
// short, and polling sidesteps the HVF interrupt bug).
package gpu

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"

	kpci "godeep/drivers/pci"
	vmmio "godeep/drivers/virtio/mmio"
	vpci "godeep/drivers/virtio/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	kgpu "godeep/kernel/gpu"
	"godeep/kernel/mmio"
)

// DeviceID is virtio-gpu's device ID.
const DeviceID = 16

// Control commands and responses (virtio spec 5.7.6.7).
const (
	cmdGetDisplayInfo  = 0x0100
	cmdResourceCreate  = 0x0101
	cmdResourceUnref   = 0x0102
	cmdSetScanout      = 0x0103
	cmdResourceFlush   = 0x0104
	cmdTransferToHost  = 0x0105
	cmdAttachBacking   = 0x0106
	cmdDetachBacking   = 0x0107
	cmdUpdateCursor    = 0x0300 // cursor queue (5.7.6.10)
	cmdMoveCursor      = 0x0301
	cursorCmdSize      = 56 // header, pos {scanout, x, y, pad}, resource, hot x, hot y, pad
	formatB8G8R8A8     = 1  // the cursor's format: with alpha
	CursorSize         = 64 // the cursor resource is 64x64, as the spec asks
	respOKNoData       = 0x1100
	respOKDisplayInfo  = 0x1101
	respErrUnspec      = 0x1200
	formatB8G8R8X8     = 2 // bytes B, G, R, X: XRGB8888 little-endian
	hdrSize            = 24
	maxScanouts        = 16
	displayInfoSize    = hdrSize + maxScanouts*24
	maxSurfacePixels   = 4096 * 4096
	commandTimeout     = 10 * time.Second // a full-screen Retina transfer is 30 MB
	defaultW, defaultH = 1024, 768
	eventDisplay       = 1 // config events_read: the display info changed
	cfgEventsRead      = 0
	cfgEventsClear     = 4
	eventPoll          = 200 * time.Millisecond
)

// transport is what the driver needs of virtio-mmio or virtio-pci.
type transport interface {
	Queue(index, max int, a *dma.Allocator) (*vmmio.Queue, error)
	DriverOK()
	Reset()
	Config32(off uint64) uint32
	SetConfig32(off uint64, v uint32)
}

// mmioTransport adds the configuration write virtio-mmio's Transport lacks.
type mmioTransport struct{ *vmmio.Transport }

func (t mmioTransport) SetConfig32(off uint64, v uint32) { t.R.Write32(vmmio.Config+off, v) }

// PCICompatible is what drivers/pci names a display controller.
const PCICompatible = "pciclass,030000"

// PCIDriver drives a modern virtio-gpu PCI function (1af4:1050: Parallels
// Desktop with --video-adapter-type virtio). Polled: no MSI-X routing.
func PCIDriver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: PCICompatible, Run: func(ctx context.Context, d *dev.Device) error {
		f, ok := d.Config.(*kpci.Function)
		if !ok {
			return errors.New("virtio-gpu: no PCI function")
		}
		if f.Vendor != vpci.VendorID || f.Device != vpci.ModernDeviceID(DeviceID) {
			return fmt.Errorf("virtio-gpu: %04x:%04x isn't a modern virtio-gpu (Parallels: prlctl set VM --video-adapter-type virtio)", f.Vendor, f.Device)
		}
		caps, err := vpci.FindCaps(f)
		if err != nil {
			return err
		}
		a := d.DMA
		if f.DMA != nil {
			a = f.DMA
		}
		t, err := vpci.InitModern(ctx, f, caps, regs, 0)
		if err != nil {
			return err
		}
		return serve(ctx, d, t, a)
	}}
}

// Driver returns the virtio-gpu driver for "virtio,device10" nodes.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: vmmio.Compatible(DeviceID), Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("virtio-gpu: no registers")
		}
		t, err := vmmio.Init(ctx, regs(d.Reg[0].Base), 0)
		if err != nil {
			return err
		}
		return serve(ctx, d, mmioTransport{t}, d.DMA)
	}}
}

// Display is the published service: a gpu.Display on scanout 0.
type Display struct {
	reqs chan request
	down chan struct{}
	dev  *device // touched only by request closures, on the owner goroutine

	mu       sync.Mutex
	size     image.Point
	watchers map[chan image.Point]struct{}

	surfaces, flushes, resizes atomic.Int64
	cursorCmds                 atomic.Int64
	showing                    atomic.Uint32 // resource on screen (0: none)
	errs                       atomic.Int64
	lastErr                    atomic.Value // string: the last failed command
	slowest                    atomic.Int64 // ns: the slowest command so far
	slowestCmd                 atomic.Uint32
}

var (
	_ kgpu.Display = (*Display)(nil)
	_ kgpu.Resizer = (*Display)(nil)
	_ kgpu.Cursor  = (*Display)(nil)
)

type request struct {
	do   func() error // runs on the owner goroutine
	done chan error
}

// call runs fn on the device's goroutine.
func (d *Display) call(ctx context.Context, fn func() error) error {
	r := request{do: fn, done: make(chan error, 1)}
	select {
	case d.reqs <- r:
	case <-d.down:
		return errors.New("virtio-gpu: device stopped")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.done:
		return err
	case <-d.down:
		return errors.New("virtio-gpu: device stopped")
	}
}

// Size is the host's preferred size for scanout 0, as of the last event.
func (d *Display) Size() image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.size
}

// Watch implements gpu.Resizer.
func (d *Display) Watch(ctx context.Context) <-chan image.Point {
	c := make(chan image.Point, 1)
	d.mu.Lock()
	d.watchers[c] = struct{}{}
	d.mu.Unlock()
	context.AfterFunc(ctx, func() {
		d.mu.Lock()
		delete(d.watchers, c)
		d.mu.Unlock()
	})
	return c
}

// resized records a new preferred size and tells every watcher (a slow
// one gets only the latest).
func (d *Display) resized(p image.Point) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p == d.size {
		return
	}
	d.size = p
	d.resizes.Add(1)
	for c := range d.watchers {
		select {
		case <-c:
		default:
		}
		c <- p
	}
}

// Devices reports the display for lsdev.
func (d *Display) Devices() []string {
	s := d.Size()
	out := fmt.Sprintf("%dx%d scanout 0, showing resource %d, %d surfaces, %d flushes, %d resizes",
		s.X, s.Y, d.showing.Load(), d.surfaces.Load(), d.flushes.Load(), d.resizes.Load())
	if ns := d.slowest.Load(); ns > 0 {
		out += fmt.Sprintf(", slowest command %#x %v", d.slowestCmd.Load(), time.Duration(ns).Round(time.Microsecond))
	}
	if n := d.cursorCmds.Load(); n > 0 {
		out += fmt.Sprintf(", %d hardware cursor commands", n)
	}
	if n := d.errs.Load(); n > 0 {
		out += fmt.Sprintf(", %d errors (last: %v)", n, d.lastErr.Load())
	}
	return []string{out}
}

// Surface is a host resource backed by DMA memory.
type Surface struct {
	d    *Display
	id   uint32
	w, h int
	buf  *dma.Buffer
	gone atomic.Bool
}

func (s *Surface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *Surface) Pix() []byte             { return s.buf.Bytes[:s.w*s.h*4] }
func (s *Surface) Stride() int             { return 4 * s.w }

// Present copies damage to the host and flushes it to the screen.
func (s *Surface) Present(ctx context.Context, damage image.Rectangle) error {
	r := damage.Intersect(s.Bounds())
	if r.Empty() {
		return nil
	}
	if s.gone.Load() {
		s.d.errs.Add(1)
		s.d.lastErr.Store(fmt.Sprintf("present to released surface %d", s.id))
		return errors.New("virtio-gpu: surface released")
	}
	return s.d.call(ctx, func() error { return s.d.dev.present(s, r) })
}

// NewSurface creates a w×h surface, freed when ctx ends.
func (d *Display) NewSurface(ctx context.Context, w, h int) (kgpu.Surface, error) {
	if w <= 0 || h <= 0 || w*h > maxSurfacePixels {
		return nil, fmt.Errorf("virtio-gpu: bad surface size %dx%d", w, h)
	}
	var s *Surface
	err := d.call(ctx, func() error {
		var err error
		s, err = d.dev.create(w, h)
		return err
	})
	if err != nil {
		return nil, err
	}
	d.surfaces.Add(1)
	// The owner's lifetime is the surface's: a killed program's pixels
	// leave the screen and its memory goes back to the DMA pool.
	context.AfterFunc(ctx, func() {
		s.gone.Store(true)
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		if d.call(ctx, func() error { return d.dev.release(s) }) == nil {
			d.surfaces.Add(-1)
		}
	})
	return s, nil
}

// SnapshotPixels returns a copy of the currently shown surface pixels for
// debugd / gooutside live frame streaming.
func (d *Display) SnapshotPixels() ([]byte, int, image.Point) {
	var pix []byte
	var stride int
	var size image.Point
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = d.call(ctx, func() error {
		s := d.dev.shown
		if s == nil {
			s = d.dev.bg
		}
		if s == nil || s.gone.Load() {
			return nil
		}
		src := s.Pix()
		pix = make([]byte, len(src))
		copy(pix, src)
		stride = s.Stride()
		size = s.Bounds().Size()
		return nil
	})
	return pix, stride, size
}

// Show puts s on scanout 0 (nil: the background, or blank).
func (d *Display) Show(ctx context.Context, s kgpu.Surface) error {
	if s == nil { // give the screen up: the background, or blank
		return d.call(ctx, func() error {
			d.dev.shownBy = nil
			return d.dev.idle()
		})
	}
	vs, ok := s.(*Surface)
	if !ok || vs.d != d {
		return errors.New("virtio-gpu: not a surface of this display")
	}
	if vs.gone.Load() {
		return errors.New("virtio-gpu: surface released")
	}
	return d.call(ctx, func() error { return d.dev.scanout(vs) })
}

// ShowBackground implements gpu.Backgrounder.
func (d *Display) ShowBackground(ctx context.Context, s kgpu.Surface) error {
	if s == nil {
		return d.call(ctx, func() error {
			bg := d.dev.bg
			d.dev.bg = nil
			if bg != nil && d.dev.shown == bg {
				return d.dev.scanout(nil)
			}
			return nil
		})
	}
	vs, ok := s.(*Surface)
	if !ok || vs.d != d {
		return errors.New("virtio-gpu: not a surface of this display")
	}
	return d.call(ctx, func() error {
		if vs.gone.Load() {
			return errors.New("virtio-gpu: surface released")
		}
		old := d.dev.bg
		d.dev.bg = vs
		if d.dev.shown == nil || d.dev.shown == old {
			return d.dev.scanout(vs)
		}
		return nil
	})
}

// device is the owner goroutine's state.
type device struct {
	ctx      context.Context
	q        *vmmio.Queue
	a        *dma.Allocator
	cmd, rsp *dma.Buffer
	nextID   uint32
	shown    *Surface
	bg       *Surface   // shown when nothing else is (gpu.Backgrounder)
	shownBy  []*Surface // surfaces Shown, oldest first: a released one gives the screen back to the one before it
	disp     *Display
	dead     error // a command timed out: the device must be reset

	// The hardware cursor (queue 1): the device draws it over the
	// scanout, so moving it costs one small command, not a transfer.
	cq     *vmmio.Queue // nil: no cursor queue
	ccmd   *dma.Buffer
	cursor *Surface // the 64x64 cursor image (nil until SetCursor)
	cerr   error    // why the cursor queue doesn't work
}

// serve runs the device on transport t until ctx ends.
func serve(ctx context.Context, d *dev.Device, t transport, a *dma.Allocator) error {
	defer t.Reset()
	if a == nil {
		return errors.New("virtio-gpu: the board has no DMA region")
	}
	q, err := t.Queue(0, 64, a) // controlq
	if err != nil {
		return err
	}
	defer q.Free()
	// cursorq: optional (the display works without it, the pointer is
	// then drawn in software)
	cq, cerr := t.Queue(1, 16, a)
	var ccmd *dma.Buffer
	if cerr == nil {
		defer cq.Free()
		if ccmd, cerr = a.Alloc(4096, dma.DefaultAlign); cerr == nil {
			defer ccmd.Free()
			cq.SuppressInterrupts(true)
		} else {
			cq = nil
		}
	} else {
		cq = nil
	}
	cmd, err := a.Alloc(4096, dma.DefaultAlign)
	if err != nil {
		return err
	}
	defer cmd.Free()
	rsp, err := a.Alloc(4096, dma.DefaultAlign)
	if err != nil {
		return err
	}
	defer rsp.Free()
	q.SuppressInterrupts(true)
	t.DriverOK()

	g := &device{ctx: ctx, q: q, a: a, cmd: cmd, rsp: rsp, nextID: 1, cq: cq, ccmd: ccmd, cerr: cerr}
	size, err := g.displayInfo()
	if err != nil {
		if d, ok := t.(interface{ Describe() string }); ok {
			err = fmt.Errorf("%w (%s; used %s)", err, d.Describe(), q.Describe())
		}
		return err
	}
	t.SetConfig32(cfgEventsClear, t.Config32(cfgEventsRead)) // the size just read covers them
	disp := &Display{reqs: make(chan request), down: make(chan struct{}), size: size, watchers: map[chan image.Point]struct{}{}}
	disp.dev = g
	g.disp = disp
	defer close(disp.down)
	d.Ready(disp)
	tick := time.NewTicker(eventPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-disp.reqs:
			err := r.do()
			if err != nil {
				disp.errs.Add(1)
				disp.lastErr.Store(err.Error())
			}
			r.done <- err
			if g.dead != nil {
				return g.dead
			}
		case <-tick.C:
			ev := t.Config32(cfgEventsRead)
			if ev == 0 {
				continue
			}
			t.SetConfig32(cfgEventsClear, ev)
			if ev&eventDisplay != 0 {
				if size, err := g.displayInfo(); err == nil {
					disp.resized(size)
				}
			}
		}
	}
}

// submit sends the command in g.cmd[:n] and waits for a response of
// rspLen bytes, returning the response type. split > 0 sends the first
// split bytes and the rest in two descriptors: Parallels fails
// RESOURCE_ATTACH_BACKING with ERR_INVALID_PARAMETER when the memory
// entries share the header's descriptor (Linux splits them too; RenkuOS #567).
func (g *device) submit(n, rspLen int, split ...int) (uint32, error) {
	le := binary.LittleEndian
	le.PutUint32(g.rsp.Bytes[0:], 0)
	segs := []vmmio.Seg{{Phys: g.cmd.Bus, Len: n}}
	if len(split) == 1 && split[0] > 0 && split[0] < n {
		segs = []vmmio.Seg{{Phys: g.cmd.Bus, Len: split[0]}, {Phys: g.cmd.Bus + uint64(split[0]), Len: n - split[0]}}
	}
	segs = append(segs, vmmio.Seg{Phys: g.rsp.Bus, Len: rspLen, Write: true})
	head, err := g.q.AddChain(segs)
	if err != nil {
		return 0, err
	}
	g.q.Kick()
	start := time.Now()
	deadline := start.Add(commandTimeout)
	wait := 20 * time.Microsecond
	for {
		id, _, ok := g.q.Used()
		if ok && id != head {
			continue // a command that timed out, finishing late: not ours
		}
		if ok {
			if d := time.Since(start); g.disp != nil && d > time.Duration(g.disp.slowest.Load()) {
				g.disp.slowest.Store(int64(d))
				g.disp.slowestCmd.Store(le.Uint32(g.cmd.Bytes[0:]))
			}
			typ := le.Uint32(g.rsp.Bytes[0:])
			if typ >= respErrUnspec {
				return typ, fmt.Errorf("virtio-gpu: command %#x failed: %#x", le.Uint32(g.cmd.Bytes[0:]), typ)
			}
			return typ, nil
		}
		if time.Now().After(deadline) {
			// The device still owns the command and response buffers:
			// nothing else can go through them. Fatal: the driver restarts
			// and resets the device.
			g.dead = fmt.Errorf("virtio-gpu: command %#x timed out after %v", le.Uint32(g.cmd.Bytes[0:]), commandTimeout)
			return 0, g.dead
		}
		tm := time.NewTimer(wait)
		select {
		case <-tm.C:
		case <-g.ctx.Done():
			tm.Stop()
			return 0, g.ctx.Err()
		}
		wait = min(2*wait, time.Millisecond)
	}
}

// header writes a control header for cmd and clears the rest of the
// command buffer up to n bytes; it returns the buffer to fill.
func (g *device) header(cmd uint32, n int) []byte {
	b := g.cmd.Bytes[:n]
	clear(b)
	binary.LittleEndian.PutUint32(b[0:], cmd)
	return b
}

func putRect(b []byte, r image.Rectangle) {
	le := binary.LittleEndian
	le.PutUint32(b[0:], uint32(r.Min.X))
	le.PutUint32(b[4:], uint32(r.Min.Y))
	le.PutUint32(b[8:], uint32(r.Dx()))
	le.PutUint32(b[12:], uint32(r.Dy()))
}

func (g *device) simple(n int, split ...int) error {
	typ, err := g.submit(n, hdrSize, split...)
	if err != nil {
		return err
	}
	if typ != respOKNoData {
		return fmt.Errorf("virtio-gpu: unexpected response %#x", typ)
	}
	return nil
}

func (g *device) displayInfo() (image.Point, error) {
	g.header(cmdGetDisplayInfo, hdrSize)
	typ, err := g.submit(hdrSize, displayInfoSize)
	if err != nil {
		return image.Point{}, err
	}
	if typ != respOKDisplayInfo {
		return image.Point{}, fmt.Errorf("virtio-gpu: display info: response %#x", typ)
	}
	le := binary.LittleEndian
	for i := 0; i < maxScanouts; i++ {
		m := g.rsp.Bytes[hdrSize+24*i:]
		w, h, enabled := le.Uint32(m[8:]), le.Uint32(m[12:]), le.Uint32(m[16:])
		if enabled != 0 && w > 0 && h > 0 {
			return image.Pt(int(w), int(h)), nil
		}
	}
	return image.Pt(defaultW, defaultH), nil
}

func (g *device) create(w, h int) (*Surface, error) { return g.createFormat(w, h, formatB8G8R8X8) }

func (g *device) createFormat(w, h int, format uint32) (*Surface, error) {
	buf, err := g.a.Alloc(w*h*4, 4096)
	if err != nil {
		return nil, err
	}
	clear(buf.Bytes)
	id := g.nextID
	g.nextID++
	le := binary.LittleEndian
	b := g.header(cmdResourceCreate, 40)
	le.PutUint32(b[24:], id)
	le.PutUint32(b[28:], format)
	le.PutUint32(b[32:], uint32(w))
	le.PutUint32(b[36:], uint32(h))
	if err := g.simple(40); err != nil {
		buf.Free()
		return nil, err
	}
	b = g.header(cmdAttachBacking, 48)
	le.PutUint32(b[24:], id)
	le.PutUint32(b[28:], 1) // one entry: the buffer is contiguous
	le.PutUint64(b[32:], buf.Bus)
	le.PutUint32(b[40:], uint32(w*h*4))
	if err := g.simple(48, 32); err != nil { // header + {id, nr_entries}, then the entry
		g.unref(id)
		buf.Free()
		return nil, err
	}
	return &Surface{d: g.disp, id: id, w: w, h: h, buf: buf}, nil
}

func (g *device) unref(id uint32) error {
	b := g.header(cmdResourceUnref, 32)
	binary.LittleEndian.PutUint32(b[24:], id)
	return g.simple(32)
}

func (g *device) release(s *Surface) error {
	if g.bg == s {
		g.bg = nil
	}
	g.forget(s)
	if g.shown == s {
		// back to what was showing before it (the desktop, after a
		// full-screen program), else the background
		var err error
		if n := len(g.shownBy); n > 0 {
			err = g.scanout(g.shownBy[n-1])
		} else {
			err = g.idle()
		}
		if err != nil {
			return err
		}
	}
	b := g.header(cmdDetachBacking, 32)
	binary.LittleEndian.PutUint32(b[24:], s.id)
	if err := g.simple(32); err != nil {
		return err
	}
	if err := g.unref(s.id); err != nil {
		return err
	}
	s.buf.Free() // the host no longer reads it
	return nil
}

// idle shows the background surface, if there is a live one, or blanks.
func (g *device) idle() error {
	if g.bg != nil && !g.bg.gone.Load() {
		return g.scanout(g.bg)
	}
	return g.scanout(nil)
}

func (g *device) scanout(s *Surface) error {
	le := binary.LittleEndian
	b := g.header(cmdSetScanout, 48)
	var id uint32
	if s != nil {
		putRect(b[24:], s.Bounds())
		id = s.id
	}
	le.PutUint32(b[40:], 0) // scanout 0
	le.PutUint32(b[44:], id)
	if err := g.simple(48); err != nil {
		return err
	}
	g.shown = s
	if s != nil && s != g.bg {
		g.forget(s)
		g.shownBy = append(g.shownBy, s)
	}
	g.disp.showing.Store(id)
	if s != nil {
		return g.present(s, s.Bounds())
	}
	return nil
}

// forget takes s out of the history of shown surfaces.
func (g *device) forget(s *Surface) {
	for i, x := range g.shownBy {
		if x == s {
			g.shownBy = append(g.shownBy[:i], g.shownBy[i+1:]...)
			return
		}
	}
}

func (g *device) present(s *Surface, r image.Rectangle) error {
	le := binary.LittleEndian
	// Transfer whole rows: the virtio spec leaves open whether a partial
	// rectangle's source rows are the resource's stride apart (resource stride) or
	// packed; full-width bands mean the same either way (verified on
	// Parallels).
	band := image.Rect(0, r.Min.Y, s.w, r.Max.Y)
	b := g.header(cmdTransferToHost, 56)
	putRect(b[24:], band)
	le.PutUint64(b[40:], uint64(band.Min.Y*s.Stride()))
	le.PutUint32(b[48:], s.id)
	if err := g.simple(56); err != nil {
		return err
	}
	b = g.header(cmdResourceFlush, 48)
	putRect(b[24:], r)
	le.PutUint32(b[40:], s.id)
	if err := g.simple(48); err != nil {
		return err
	}
	g.disp.flushes.Add(1)
	return nil
}

// SetCursor implements gpu.Cursor: img (at most 64x64, straight alpha)
// becomes the hardware pointer with its hot spot at hot; nil hides it.
func (d *Display) SetCursor(ctx context.Context, img *image.NRGBA, hot image.Point, at image.Point) error {
	if img != nil {
		if b := img.Bounds(); b.Dx() > CursorSize || b.Dy() > CursorSize {
			return fmt.Errorf("virtio-gpu: cursor %v is over %dx%d", b.Size(), CursorSize, CursorSize)
		}
	}
	return d.call(ctx, func() error { return d.dev.setCursor(img, hot, at) })
}

// MoveCursor implements gpu.Cursor.
func (d *Display) MoveCursor(ctx context.Context, p image.Point) error {
	return d.call(ctx, func() error { return d.dev.cursorCmd(cmdMoveCursor, 0, p, image.Point{}) })
}

func (g *device) setCursor(img *image.NRGBA, hot, at image.Point) error {
	if g.cq == nil {
		return fmt.Errorf("virtio-gpu: no cursor queue: %v", g.cerr)
	}
	if img == nil {
		return g.cursorCmd(cmdUpdateCursor, 0, at, image.Point{})
	}
	if g.cursor == nil {
		c, err := g.createFormat(CursorSize, CursorSize, formatB8G8R8A8)
		if err != nil {
			return err
		}
		g.cursor = c
	}
	// B, G, R, A bytes; premultiplied alpha is what hosts expect of a
	// cursor (Linux's virtio-gpu hands ARGB8888 premultiplied too)
	pix := g.cursor.Pix()
	clear(pix)
	b := img.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			sp := img.Pix[img.PixOffset(b.Min.X+x, b.Min.Y+y):]
			a := uint32(sp[3])
			d := pix[(y*CursorSize+x)*4:]
			d[0] = byte(uint32(sp[2]) * a / 255)
			d[1] = byte(uint32(sp[1]) * a / 255)
			d[2] = byte(uint32(sp[0]) * a / 255)
			d[3] = byte(a)
		}
	}
	le := binary.LittleEndian
	c := g.header(cmdTransferToHost, 56)
	putRect(c[24:], g.cursor.Bounds())
	le.PutUint32(c[48:], g.cursor.id)
	if err := g.simple(56); err != nil {
		return err
	}
	return g.cursorCmd(cmdUpdateCursor, g.cursor.id, at, hot)
}

// cursorCmd sends one cursor-queue command and waits for the device to
// take it (the cursor queue has no responses).
func (g *device) cursorCmd(cmd, res uint32, at, hot image.Point) error {
	if g.cq == nil {
		return fmt.Errorf("virtio-gpu: no cursor queue: %v", g.cerr)
	}
	le := binary.LittleEndian
	b := g.ccmd.Bytes[:cursorCmdSize]
	clear(b)
	le.PutUint32(b[0:], cmd)
	le.PutUint32(b[24:], 0) // scanout 0
	le.PutUint32(b[28:], uint32(max(at.X, 0)))
	le.PutUint32(b[32:], uint32(max(at.Y, 0)))
	le.PutUint32(b[40:], res)
	le.PutUint32(b[44:], uint32(hot.X))
	le.PutUint32(b[48:], uint32(hot.Y))
	head, err := g.cq.AddChain([]vmmio.Seg{{Phys: g.ccmd.Bus, Len: cursorCmdSize}})
	if err != nil {
		return err
	}
	g.cq.Kick()
	deadline := time.Now().Add(time.Second)
	for wait := 5 * time.Microsecond; ; wait = min(2*wait, time.Millisecond) {
		if id, _, ok := g.cq.Used(); ok && id == head {
			g.disp.cursorCmds.Add(1)
			return nil
		}
		if time.Now().After(deadline) {
			// the buffer may still be the device's: no more cursor
			g.cq, g.cerr = nil, errors.New("a cursor command timed out")
			return errors.New("virtio-gpu: cursor command timed out")
		}
		tm := time.NewTimer(wait)
		select {
		case <-tm.C:
		case <-g.ctx.Done():
			tm.Stop()
			return g.ctx.Err()
		}
	}
}
