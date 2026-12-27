package gomiumgio

import (
	"cmp"
	"image"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/paint"

	"godeep/pkg/web/devtools"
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
