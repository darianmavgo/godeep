package gomiumgio

import (
	"cmp"
	"image"
	"image/color"
	"math"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/darianmavgo/gomium/web/devtools"
)

// overPage is the picture of a page with what the developer tools draw on it: the
// highlight of an element, the lines of grids.
type overPage struct {
	img   *image.NRGBA
	op    paint.ImageOp
	of    int // Tab.web.pictures that it was made of
	scale float64
	valid bool
}

// OverlayChanged is devtools.Drawn's.
func (t *toolsView) OverlayChanged() {
	t.overStale.Store(true)
	t.of.poke()
}

// overlay is what the tools draw over the page and who gets the mouse before it, nil if
// there is nothing of that. The window has the page.
func (w *Tab) overlay() *devtools.Overlay {
	if t := w.tools; t != nil && t.front != nil && !t.ended && w.web.page != nil && w.web.page == t.seen {
		if o := t.front.Session.Overlay(); o.Shows() {
			return o
		}
	}
	return nil
}

// pageOp is the picture of the page to show, once PaintWebViewport has made it.
func (w *Tab) pageOp(scale float64) paint.ImageOp {
	ws := &w.web
	o := w.overlay()
	if o == nil {
		ws.over = overPage{}
		return ws.cacheOp
	}
	v := &ws.over
	if stale := w.tools.overStale.Swap(false); !stale && v.valid && v.of == ws.pictures && v.scale == scale {
		return v.op
	}
	from := ws.cacheImg
	v.img = image.NewNRGBA(image.Rectangle{Max: from.Rect.Size()}) // Gio may still have the last one
	for y := range v.img.Rect.Dy() {
		copy(v.img.Pix[y*v.img.Stride:(y+1)*v.img.Stride], from.Pix[y*from.Stride:])
	}
	zoom := w.Zoom() * cmp.Or(ws.shownBy, 1) // the tools' own drawing doesn't grow with a device's page
	o.Paint(v.img, scale/zoom, zoom)
	v.op = paint.NewImageOp(&image.RGBA{Pix: v.img.Pix, Stride: v.img.Stride, Rect: v.img.Rect})
	v.of, v.scale, v.valid = ws.pictures, scale, true
	return v.op
}

// lastOp is the picture to show while the page is away.
func (w *Tab) lastOp() paint.ImageOp {
	ws := &w.web
	if w.tools != nil && ws.over.valid && ws.over.of == ws.pictures && ws.over.img.Rect.Size() == ws.cacheSize {
		return ws.over.op
	}
	return ws.cacheOp
}

// overlayEvent gives the tools a button of the mouse, and reports whether the page is not
// to hear of it.
func (w *Tab) overlayEvent(e pointer.Event, scale float64) bool {
	o := w.overlay()
	if o == nil {
		return false
	}
	x, y := float64(e.Position.X)/scale, float64(e.Position.Y)/scale
	switch e.Kind {
	case pointer.Press:
		return o.MouseDown(x, y, held(e.Modifiers))
	case pointer.Release:
		return o.MouseUp(x, y)
	}
	return false
}

// overlayKey tells them of a key, which the page hears too.
func (w *Tab) overlayKey(e key.Event) {
	if e.Name == key.NameEscape {
		if o := w.overlay(); o != nil {
			o.Escape()
		}
	}
}

// paintFlashes draws where the page was painted again and where things moved, for the
// tools that ask for it. scale is pixels per CSS pixel of the page.
func (w *Tab) paintFlashes(gtx layout.Context, size image.Point, scale float64) {
	t := w.tools
	if t == nil || t.front == nil || t.ended {
		return
	}
	l := t.front.Session.Overlay().Flashes()
	if len(l) == 0 {
		return
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	px := func(v int, round func(float64) float64) int { return int(round(float64(v) * scale)) }
	for _, f := range l {
		r := image.Rect(px(f.Min.X, math.Floor), px(f.Min.Y, math.Floor), px(f.Max.X, math.Ceil), px(f.Max.Y, math.Ceil))
		fill := func(c color.NRGBA, r image.Rectangle) { paint.FillShape(gtx.Ops, c, clip.Rect(r).Op()) }
		fill(f.Fill, r)
		if f.Line.A == 0 {
			continue
		}
		in, out := r.Inset(1), r.Inset(-1) // half of the line is on either side of the edge
		if in.Empty() {
			fill(f.Line, out)
			continue
		}
		fill(f.Line, image.Rect(out.Min.X, out.Min.Y, out.Max.X, in.Min.Y))
		fill(f.Line, image.Rect(out.Min.X, in.Max.Y, out.Max.X, out.Max.Y))
		fill(f.Line, image.Rect(out.Min.X, in.Min.Y, in.Min.X, in.Max.Y))
		fill(f.Line, image.Rect(in.Max.X, in.Min.Y, out.Max.X, in.Max.Y))
	}
	gtx.Execute(op.InvalidateCmd{})
}

// meterShown is the frame rate meter as it was drawn last.
type meterShown struct {
	op    paint.ImageOp
	of    *devtools.Meter // nil if there is none
	at    int             // Tab.web.pictures
	scale float64
}

// countFrame tells the tools' frame rate meter of the page's new picture.
func (w *Tab) countFrame(gtx layout.Context) {
	ws, t := &w.web, w.tools
	v := &ws.meter
	if t == nil || t.front == nil || t.ended {
		*v = meterShown{}
		return
	}
	m := t.front.Session.Overlay().Meter()
	scale := float64(gtx.Metric.PxPerDp)
	if v.of == m && v.at == ws.pictures && v.scale == scale {
		return
	}
	if m == nil {
		*v = meterShown{}
		return
	}
	if v.of == m && v.at != ws.pictures {
		m.Frame(gtx.Now, ws.tick.wantsFrame)
	}
	*v = meterShown{of: m, at: ws.pictures, scale: scale, op: paint.NewImageOp(m.Picture(scale))}
}

// paintMeter draws it in the corner of the page.
func (w *Tab) paintMeter(gtx layout.Context) {
	if v := &w.web.meter; v.of != nil {
		defer clip.Rect{Max: v.op.Size()}.Push(gtx.Ops).Pop()
		v.op.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
}
