//go:build windows && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"sync"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"godeep/apps/sh"
	"godeep/kernel"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
)

const (
	gioDisplayCompat = "hosted,gio-display"
	gioInputCompat   = "hosted,gio-input"
	defaultWinW      = 1280
	defaultWinH      = 800
)

func init() {
	dev.Register(dev.Driver{
		Compatible: gioDisplayCompat,
		Run: func(ctx context.Context, d *dev.Device) error {
			gd, ok := d.Config.(*gioDisplay)
			if !ok || gd == nil {
				return errors.New("gio-display: missing config")
			}
			d.Ready(gd)
			<-ctx.Done()
			return nil
		},
	})
	dev.Register(dev.Driver{
		Compatible: gioInputCompat,
		Run: func(ctx context.Context, d *dev.Device) error {
			gi, ok := d.Config.(*input.Broadcaster)
			if !ok || gi == nil {
				return errors.New("gio-input: missing config")
			}
			d.Ready(gi)
			<-ctx.Done()
			return nil
		},
	})
}

// Run boots godeep with a native Windows 11 Gio window (gpu.Display +
// input.Source) unless headless is true. Must be called from main().
func Run(ctx context.Context, headless bool, boot func(context.Context, kernel.Board) error) error {
	if headless || os.Getenv("GODEEP_HEADLESS") == "1" {
		return boot(ctx, NewBoard())
	}
	sh.HostClipboardWrite = writeWindowsClipboard

	win := new(app.Window)
	win.Option(
		app.Title("godeep"),
		app.Size(unit.Dp(defaultWinW), unit.Dp(defaultWinH)),
	)

	gd := newGioDisplay(win, image.Pt(defaultWinW, defaultWinH))
	gi := &input.Broadcaster{Kind: "gio-window"}
	keyCh := make(chan byte, 256)
	shutCh := make(chan struct{})

	devs := []dev.Node{
		{Name: "gpu0", Compatible: gioDisplayCompat, Config: gd},
		{Name: "input0", Compatible: gioInputCompat, Config: gi},
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var bootErr error
	var bootDone = make(chan struct{})
	proc.Kthread("godeep-boot", func() {
		defer close(bootDone)
		b := newBoardWith(keyCh, devs, shutCh)
		b.Info = "hosted/gio (Windows 11)"
		bootErr = boot(ctx, b)
		// Kernel exited: terminate the process so app.Main() returns.
		if bootErr != nil {
			fmt.Fprintln(os.Stderr, "godeep:", bootErr)
			os.Exit(1)
		}
		os.Exit(0)
	})

	proc.Kthread("gio-loop", func() {
		runGioWindow(win, gd, gi, keyCh)
		// Window closed by user: request clean kernel shutdown.
		close(shutCh)
		<-bootDone
		os.Exit(0)
	})

	app.Main()
	return bootErr
}

func runGioWindow(win *app.Window, gd *gioDisplay, gi *input.Broadcaster, keyCh chan<- byte) {
	var ops op.Ops
	var inputTag int
	focused := false
	var lastButtons pointer.Buttons

	for {
		switch e := win.Event().(type) {
		case app.DestroyEvent:
			return
		case app.Win32ViewEvent:
			if e.Valid() {
				setWindowIcon(e.HWND)
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			gd.setScale(e.Metric.PxPerDp)
			if e.Size.X > 0 && e.Size.Y > 0 {
				gd.setSize(e.Size)
			}

			// Register full-window input area for pointer and keyboard events.
			area := clip.Rect{Max: e.Size}.Push(gtx.Ops)
			event.Op(gtx.Ops, &inputTag)
			if !focused {
				gtx.Execute(key.FocusCmd{Tag: &inputTag})
				focused = true
			}

			// Drain pointer events.
			for {
				ev, ok := gtx.Event(pointer.Filter{
					Target:  &inputTag,
					Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
					ScrollY: pointer.ScrollRange{Min: -1000, Max: 1000},
				})
				if !ok {
					break
				}
				pe, ok := ev.(pointer.Event)
				if !ok {
					continue
				}
				handlePointerEvent(pe, e.Size, &lastButtons, gi)
				if pe.Kind == pointer.Press {
					gtx.Execute(key.FocusCmd{Tag: &inputTag})
				}
			}

			// Drain keyboard events (Focus: nil matches unconditionally whenever the window is active;
			// Tab must also be matched explicitly per Gio's key.Filter docs).
			const allMods = key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand
			for {
				ev, ok := gtx.Event(
					key.Filter{Optional: allMods},
					key.Filter{Name: key.NameTab, Optional: allMods},
				)
				if !ok {
					break
				}
				if ke, ok := ev.(key.Event); ok {
					handleKeyEvent(ke, gi, keyCh)
				}
			}

			// Paint the current framebuffer surface (or centered godeep logo while booting).
			if img := gd.snapshotForPaint(); img != nil {
				paint.NewImageOp(img).Add(gtx.Ops)
				paint.PaintOp{}.Add(gtx.Ops)
			} else {
				paint.Fill(gtx.Ops, color.NRGBA{R: 0x1a, G: 0x1b, B: 0x26, A: 0xff})
				if lg := splashLogo(); lg != nil {
					lb := lg.Bounds()
					off := image.Pt((e.Size.X-lb.Dx())/2, (e.Size.Y-lb.Dy())/2)
					st := op.Offset(off).Push(gtx.Ops)
					paint.NewImageOp(lg).Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					st.Pop()
				}
			}

			area.Pop()
			e.Frame(gtx.Ops)
		}
	}
}

func sendByte(ch chan<- byte, b byte) {
	select {
	case ch <- b:
	default:
	}
}

func handlePointerEvent(pe pointer.Event, sz image.Point, lastButtons *pointer.Buttons, gi *input.Broadcaster) {
	if sz.X > 1 && sz.Y > 1 {
		x := int(pe.Position.X)
		y := int(pe.Position.Y)
		if x < 0 {
			x = 0
		} else if x >= sz.X {
			x = sz.X - 1
		}
		if y < 0 {
			y = 0
		} else if y >= sz.Y {
			y = sz.Y - 1
		}
		ax := int32(x * input.AbsMax / (sz.X - 1))
		ay := int32(y * input.AbsMax / (sz.Y - 1))
		gi.Send(input.Event{Kind: input.Absolute, X: ax, Y: ay})
	}

	switch pe.Kind {
	case pointer.Press, pointer.Release:
		down := pe.Kind == pointer.Press
		changed := pe.Buttons ^ *lastButtons
		*lastButtons = pe.Buttons
		if changed == 0 {
			// Fallback: assume primary button if state diff wasn't set.
			gi.Send(input.Event{Kind: input.Button, Code: 0, Down: down})
		} else {
			if changed.Contain(pointer.ButtonPrimary) {
				gi.Send(input.Event{Kind: input.Button, Code: 0, Down: pe.Buttons.Contain(pointer.ButtonPrimary)})
			}
			if changed.Contain(pointer.ButtonSecondary) {
				gi.Send(input.Event{Kind: input.Button, Code: 1, Down: pe.Buttons.Contain(pointer.ButtonSecondary)})
			}
			if changed.Contain(pointer.ButtonTertiary) {
				gi.Send(input.Event{Kind: input.Button, Code: 2, Down: pe.Buttons.Contain(pointer.ButtonTertiary)})
			}
		}
	case pointer.Scroll:
		if pe.Scroll.Y != 0 {
			dy := int32(-1)
			if pe.Scroll.Y < 0 {
				dy = 1
			}
			gi.Send(input.Event{Kind: input.Wheel, DY: dy})
		}
	}
}

func handleKeyEvent(ke key.Event, gi *input.Broadcaster, keyCh chan<- byte) {
	mods := gioModsToHID(ke.Modifiers)
	usage := gioKeyToHID(ke.Name)
	if usage != 0 {
		kind := input.KeyUp
		if ke.State == key.Press {
			kind = input.KeyDown
		}
		gi.Send(input.Event{Kind: kind, Code: uint16(usage), Mods: mods})
	}

	// Emit console bytes on key press (unless Super/Win is held, which is a desktop shortcut).
	if ke.State != key.Press || mods&(input.ModLGUI|input.ModRGUI) != 0 {
		return
	}
	// Ctrl+Shift+V: paste directly from the native Windows 11 clipboard.
	if ke.Name == "V" && mods&(input.ModLCtrl|input.ModRCtrl) != 0 && mods&(input.ModLShift|input.ModRShift) != 0 {
		if text := readWindowsClipboard(); text != "" {
			for _, b := range []byte(text) {
				if b == '\n' {
					b = '\r'
				}
				if b == '\r' || b >= 0x20 || b == '\t' {
					sendByte(keyCh, b)
				}
			}
		}
		return
	}
	// Navigation keys not in kernel/input.Translate.
	switch ke.Name {
	case key.NameHome:
		for _, c := range []byte("\x1b[H") {
			sendByte(keyCh, c)
		}
		return
	case key.NameEnd:
		for _, c := range []byte("\x1b[F") {
			sendByte(keyCh, c)
		}
		return
	case key.NamePageUp:
		for _, c := range []byte("\x1b[5~") {
			sendByte(keyCh, c)
		}
		return
	case key.NamePageDown:
		for _, c := range []byte("\x1b[6~") {
			sendByte(keyCh, c)
		}
		return
	}
	if usage != 0 {
		if b := input.Translate(usage, mods, isCapsLockOn()); len(b) > 0 {
			for _, c := range b {
				sendByte(keyCh, c)
			}
			return
		}
	}
}

func gioModsToHID(m key.Modifiers) byte {
	var out byte
	if m.Contain(key.ModCtrl) {
		out |= input.ModLCtrl
	}
	if m.Contain(key.ModShift) {
		out |= input.ModLShift
	}
	if m.Contain(key.ModAlt) {
		out |= input.ModLAlt
	}
	if m.Contain(key.ModSuper) || m.Contain(key.ModCommand) {
		out |= input.ModLGUI
	}
	return out
}

func gioKeyToHID(name key.Name) byte {
	if len(name) == 1 {
		c := name[0]
		if c >= 'A' && c <= 'Z' {
			return 0x04 + (c - 'A')
		}
		if c >= 'a' && c <= 'z' {
			return 0x04 + (c - 'a')
		}
		if c >= '1' && c <= '9' {
			return 0x1e + (c - '1')
		}
		if c == '0' {
			return 0x27
		}
		switch c {
		case ' ':
			return 0x2c
		case '-':
			return 0x2d
		case '=':
			return 0x2e
		case '[':
			return 0x2f
		case ']':
			return 0x30
		case '\\':
			return 0x31
		case ';':
			return 0x33
		case '\'':
			return 0x34
		case '`':
			return 0x35
		case ',':
			return 0x36
		case '.':
			return 0x37
		case '/':
			return 0x38
		}
	}
	switch name {
	case key.NameReturn, key.NameEnter:
		return 0x28
	case key.NameEscape:
		return 0x29
	case key.NameDeleteBackward:
		return 0x2a
	case key.NameTab:
		return 0x2b
	case key.NameSpace:
		return 0x2c
	case key.NameDeleteForward:
		return 0x4c
	case key.NameRightArrow:
		return 0x4f
	case key.NameLeftArrow:
		return 0x50
	case key.NameDownArrow:
		return 0x51
	case key.NameUpArrow:
		return 0x52
	case key.NameF1:
		return 0x3a
	case key.NameF2:
		return 0x3b
	case key.NameF3:
		return 0x3c
	case key.NameF4:
		return 0x3d
	case key.NameF5:
		return 0x3e
	case key.NameF6:
		return 0x3f
	case key.NameF7:
		return 0x40
	case key.NameF8:
		return 0x41
	case key.NameF9:
		return 0x42
	case key.NameF10:
		return 0x43
	case key.NameF11:
		return 0x44
	case key.NameF12:
		return 0x45
	}
	return 0
}

// --- gpu.Display + gpu.Resizer + gpu.Cursor backed by a Gio window ---

type gioDisplay struct {
	win *app.Window

	mu       sync.Mutex
	size     image.Point
	scale    int
	shown    *gioSurface
	history  []*gioSurface
	rgba     *image.RGBA
	paintBuf *image.RGBA
	dirty    bool
	watchers map[chan image.Point]struct{}
}

func (d *gioDisplay) Scale() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.scale < 1 {
		return 1
	}
	return d.scale
}

func (d *gioDisplay) setScale(pxPerDp float32) {
	s := int(pxPerDp + 0.5)
	if s < 1 {
		s = 1
	}
	d.mu.Lock()
	d.scale = s
	d.mu.Unlock()
}

// SetCursor and MoveCursor implement gpu.Cursor so kernel/wm lets Windows 11
// draw the native hardware cursor instead of a duplicate software arrow.
func (d *gioDisplay) SetCursor(ctx context.Context, img *image.NRGBA, hot, at image.Point) error {
	return nil
}

func (d *gioDisplay) MoveCursor(ctx context.Context, p image.Point) error {
	return nil
}

func newGioDisplay(win *app.Window, initial image.Point) *gioDisplay {
	return &gioDisplay{
		win:      win,
		size:     initial,
		watchers: map[chan image.Point]struct{}{},
	}
}

func (d *gioDisplay) Size() image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.size
}

func (d *gioDisplay) setSize(sz image.Point) {
	d.mu.Lock()
	if sz == d.size {
		d.mu.Unlock()
		return
	}
	d.size = sz
	for ch := range d.watchers {
		select {
		case ch <- sz:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- sz:
			default:
			}
		}
	}
	d.mu.Unlock()
}

func (d *gioDisplay) Watch(ctx context.Context) <-chan image.Point {
	ch := make(chan image.Point, 1)
	d.mu.Lock()
	d.watchers[ch] = struct{}{}
	d.mu.Unlock()
	context.AfterFunc(ctx, func() {
		d.mu.Lock()
		delete(d.watchers, ch)
		d.mu.Unlock()
		close(ch)
	})
	return ch
}

func (d *gioDisplay) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return nil, errors.New("gio-display: bad surface size")
	}
	s := &gioSurface{d: d, w: w, h: h, pix: make([]byte, 4*w*h)}
	context.AfterFunc(ctx, func() {
		d.mu.Lock()
		d.forget(s)
		if d.shown == s {
			d.shown = nil
			if n := len(d.history); n > 0 {
				d.shown = d.history[n-1]
				d.copyToRGBALocked(d.shown, d.shown.Bounds())
			} else {
				d.rgba = nil
			}
			d.mu.Unlock()
			d.win.Invalidate()
			return
		}
		d.mu.Unlock()
	})
	return s, nil
}

func (d *gioDisplay) forget(s *gioSurface) {
	for i, x := range d.history {
		if x == s {
			d.history = append(d.history[:i], d.history[i+1:]...)
			return
		}
	}
}

func (d *gioDisplay) Show(ctx context.Context, s gpu.Surface) error {
	if s == nil {
		d.mu.Lock()
		d.shown, d.history, d.rgba = nil, nil, nil
		d.mu.Unlock()
		d.win.Invalidate()
		return nil
	}
	sf, ok := s.(*gioSurface)
	if !ok || sf.d != d {
		return errors.New("gio-display: not this display's surface")
	}
	d.mu.Lock()
	d.shown = sf
	d.forget(sf)
	d.history = append(d.history, sf)
	d.copyToRGBALocked(sf, sf.Bounds())
	d.mu.Unlock()
	d.win.Invalidate()
	return nil
}

// copyToRGBALocked swizzles r from sf's little-endian XRGB8888 (B,G,R,X) into
// d.rgba's RGBA (R,G,B,0xFF). Caller holds d.mu.
func (d *gioDisplay) copyToRGBALocked(sf *gioSurface, r image.Rectangle) {
	b := sf.Bounds()
	if d.rgba == nil || d.rgba.Bounds() != b {
		d.rgba = image.NewRGBA(b)
		r = b
	} else {
		r = r.Intersect(b)
	}
	if r.Empty() {
		return
	}
	srcStride := sf.Stride()
	dstStride := d.rgba.Stride
	for y := r.Min.Y; y < r.Max.Y; y++ {
		sp := sf.pix[y*srcStride+4*r.Min.X:]
		dp := d.rgba.Pix[y*dstStride+4*r.Min.X:]
		n := r.Dx()
		for i := 0; i < n; i++ {
			dp[4*i+0] = sp[4*i+2] // R
			dp[4*i+1] = sp[4*i+1] // G
			dp[4*i+2] = sp[4*i+0] // B
			dp[4*i+3] = 0xff      // A
		}
	}
	d.dirty = true
}

// snapshotForPaint returns a *image.RGBA for Gio's PaintOp, reusing paintBuf
// to avoid allocating megabytes on every frame.
func (d *gioDisplay) snapshotForPaint() *image.RGBA {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rgba == nil {
		return nil
	}
	if d.paintBuf == nil || d.paintBuf.Bounds() != d.rgba.Bounds() {
		d.paintBuf = image.NewRGBA(d.rgba.Bounds())
		d.dirty = true
	}
	if d.dirty {
		copy(d.paintBuf.Pix, d.rgba.Pix)
		d.dirty = false
	}
	return d.paintBuf
}

// SnapshotPixels returns a copy of the current XRGB8888 framebuffer for
// godeep's look/screenshot tools.
func (d *gioDisplay) SnapshotPixels() ([]byte, int, image.Point) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shown == nil {
		return nil, 0, image.Point{}
	}
	pix := make([]byte, len(d.shown.pix))
	copy(pix, d.shown.pix)
	return pix, d.shown.Stride(), image.Pt(d.shown.w, d.shown.h)
}

type gioSurface struct {
	d    *gioDisplay
	w, h int
	pix  []byte
}

func (s *gioSurface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *gioSurface) Pix() []byte             { return s.pix }
func (s *gioSurface) Stride() int             { return 4 * s.w }

func (s *gioSurface) Present(ctx context.Context, damage image.Rectangle) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.d.mu.Lock()
	if s.d.shown != s {
		s.d.mu.Unlock()
		return nil
	}
	s.d.copyToRGBALocked(s, damage)
	s.d.mu.Unlock()
	s.d.win.Invalidate()
	return nil
}
