package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"gioui.org/cpurender"
)

// eyeDropper is the picking of a color, which a page or the developer tools' color picker
// has asked for: a magnifier goes with the mouse, and a click takes the color in its
// middle (Chromium 162's components/eye_dropper). As there, what it
// picks from is a picture made when it opens. It has Gomium's windows in it, not the rest
// of the screen.
type eyeDropper struct {
	mu    sync.Mutex
	picks chan dropped // nil: nobody asks
	since time.Time
	over  *dropperView // the window that the mouse was last over
	own   dropperView  // of the tabs' window
}

type dropped struct {
	c  color.NRGBA
	ok bool
}

// dropperView is what a window has of it.
type dropperView struct {
	tag  bool // of its events
	at   f32.Point
	in   bool        // the mouse is over the window
	of   time.Time   // eyeDropper.since that pic is of
	pic  *image.RGBA // the window
	c    color.NRGBA
	seen bool // c is from pic
}

// The magnifier, in dp.
const (
	dropperSize  = 90                     // its diameter
	dropperPixel = 10                     // what a pixel of the screen is in it
	dropperWait  = 500 * time.Millisecond // a click sooner is of the button that opened it
)

// pickColor waits until the person has picked one. It is called by pages.
func (w *Tab) pickColor(ctx context.Context) (color.NRGBA, bool) {
	d, got := &w.win.dropper, make(chan dropped, 1)
	d.mu.Lock()
	if d.picks != nil { // another page's
		d.picks <- dropped{}
	}
	d.picks, d.since = got, time.Now()
	d.mu.Unlock()
	w.win.dropperMoved()
	defer w.win.dropperMoved()
	select {
	case p := <-got:
		return p.c, p.ok
	case <-ctx.Done():
	case <-w.ctx.Done():
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.picks == got {
		d.picks = nil
	}
	return color.NRGBA{}, false
}

// dropperMoved has all windows draw.
func (w *Window) dropperMoved() {
	w.frames.Lock()
	defer w.frames.Unlock()
	for _, t := range w.tabs {
		t.poke()
		if t.tools == nil {
			continue
		}
		if out := t.tools.out.Load(); out != nil {
			out.poke()
		}
	}
}

func (d *eyeDropper) shows() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.picks != nil
}

func (d *eyeDropper) end(c color.NRGBA, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.picks != nil {
		d.picks <- dropped{c, ok}
		d.picks = nil
	}
	d.over, d.own.pic = nil, nil
}

// take is a click or the Enter key.
func (d *eyeDropper) take(v *dropperView) {
	if v != nil && v.seen && time.Since(v.of) >= dropperWait {
		d.end(v.c, true)
	}
}

// key gives it a key, and reports whether nobody else is to hear of it.
func (d *eyeDropper) key(e key.Event) bool {
	if !d.shows() {
		return false
	}
	move := func(x, y float32) {
		if e.Modifiers.Contain(key.ModShift) {
			x, y = 10*x, 10*y
		}
		if d.over != nil {
			d.over.at = d.over.at.Add(f32.Pt(x, y))
		}
	}
	switch e.Name {
	case key.NameEscape:
		d.end(color.NRGBA{}, false)
	case key.NameReturn, key.NameEnter, key.NameSpace:
		d.take(d.over)
	case key.NameUpArrow:
		move(0, -1)
	case key.NameDownArrow:
		move(0, 1)
	case key.NameLeftArrow:
		move(-1, 0)
	case key.NameRightArrow:
		move(1, 0)
	default:
		return false
	}
	return true
}

// layoutDropper draws it over all of the tabs' window.
func (w *Window) layoutDropper(gtx layout.Context) {
	if !w.dropper.shows() {
		return
	}
	w.dropper.layout(gtx, &w.dropper.own)
}

// layout draws it over the window that gtx.Ops has the frame of so far.
func (d *eyeDropper) layout(gtx layout.Context, v *dropperView) {
	size := gtx.Constraints.Max
	d.mu.Lock()
	since := d.since
	d.mu.Unlock()
	if v.pic == nil || v.of != since || v.pic.Rect.Max != size {
		v.pic, v.of, v.in = image.NewRGBA(image.Rectangle{Max: size}), since, false
		var r cpurender.Renderer
		r.Render(v.pic, gtx.Ops)
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &v.tag)
	take := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Move | pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Leave, pointer.Cancel:
			v.in = false
			continue
		case pointer.Release:
			take = true
		}
		v.in, v.at, d.over = true, e.Position, v
	}
	if !v.in || d.over != v {
		return
	}
	at := image.Pt(int(math.Floor(float64(v.at.X))), int(math.Floor(float64(v.at.Y))))
	v.c, v.seen = colorAt(v.pic, at)
	if take {
		if d.take(v); !d.shows() {
			return
		}
	}
	pointer.CursorNone.Add(gtx.Ops)
	magnify(gtx, v.at, func(x, y int) (color.NRGBA, bool) { return colorAt(v.pic, at.Add(image.Pt(x, y))) })
}

// colorAt is the color of pic at pt.
func colorAt(pic *image.RGBA, pt image.Point) (color.NRGBA, bool) {
	if !pt.In(pic.Rect) {
		return color.NRGBA{}, false
	}
	c := pic.RGBAAt(pt.X, pt.Y)
	return color.NRGBA{c.R, c.G, c.B, 255}, true
}

// magnify draws the pixels around at in a circle, as Chromium's EyeDropperContentsView.
func magnify(gtx layout.Context, at f32.Point, pixel func(x, y int) (color.NRGBA, bool)) {
	dp := gtx.Metric.PxPerDp
	const n = dropperSize / dropperPixel
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(dp, dp)).Offset(at.Sub(f32.Pt(dropperSize*dp/2, dropperSize*dp/2)))).Push(gtx.Ops).Pop()
	all := image.Rect(0, 0, dropperSize, dropperSize)
	inside := clip.Ellipse(all).Push(gtx.Ops)
	fill := func(r image.Rectangle, c color.NRGBA) { paint.FillShape(gtx.Ops, c, clip.Rect(r).Op()) }
	for y := range n {
		for x := range n {
			c, ok := pixel(x-n/2, y-n/2)
			if !ok {
				c = color.NRGBA{255, 255, 255, 255}
			}
			fill(image.Rect(x*dropperPixel, y*dropperPixel, (x+1)*dropperPixel, (y+1)*dropperPixel), c)
		}
	}
	line := func(x0, y0, x1, y1 float32, wide float32, c color.NRGBA) {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(x0, y0))
		p.LineTo(f32.Pt(x1, y1))
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: wide}.Op())
	}
	grid := color.NRGBA{136, 136, 136, 255}
	for i := range n {
		v := float32(i * dropperPixel)
		line(v, 0, v, dropperSize, 1, grid)
		line(0, v, dropperSize, v, 1, grid)
	}
	box := func(in, wide float32, c color.NRGBA) {
		a, b := float32(dropperSize-dropperPixel)/2+in, float32(dropperSize+dropperPixel)/2-in
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(a, a))
		p.LineTo(f32.Pt(b, a))
		p.LineTo(f32.Pt(b, b))
		p.LineTo(f32.Pt(a, b))
		p.Close()
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: wide}.Op())
	}
	box(-0.5, 2, color.NRGBA{255, 255, 255, 255})
	box(0, 1, color.NRGBA{0, 0, 0, 255})
	inside.Pop()
	paint.FillShape(gtx.Ops, color.NRGBA{68, 68, 68, 255}, clip.Stroke{Path: clip.Ellipse(all).Path(gtx.Ops), Width: 2}.Op())
}
