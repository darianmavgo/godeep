package gomiumgio

import (
	"image"
	"math"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/devtools"
)

// toolsRoom is the part of the developer tools' page that is around the inspected page
// in the tab's window while the tools have a window of their own: the device toolbar and
// the rulers. The tools' page has it above its own top (devtools.RoomTop). The tools'
// window paints it, whose goroutine has the page, and the tab's window shows the picture
// and hands on what the person does with it.
type toolsRoom struct {
	tag     bool        // of its events
	at      image.Point // where it is in the tab's window
	size    image.Point
	scale   float64         // pixels per CSS pixel of the tools
	told    [2]float64      // the size that the frontend knows
	bounds  devtools.Bounds // of the page in it
	page    bool            // the page isn't all of it
	mouse   bool            // it is over it
	busy    time.Time       // until then it is painted with every frame of the tools
	paints  uint64          // of the tools' page at the last picture
	op      paint.ImageOp
	painted image.Point // the size of that
	filters []event.Filter
}

// setBounds takes where the frontend wants the page.
func (t *toolsView) setBounds(b devtools.Bounds) {
	if !b.Apart {
		t.bounds = b
		return
	}
	r, zoom := &t.beside, t.zoom.Load().(float64)
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1 }
	r.bounds = b
	r.page = b.Width > 1 && b.Height > 1 && !(near(b.X, 0) && near(b.Y, 0) && near(b.Width, r.told[0]*zoom) && near(b.Height, r.told[1]*zoom))
	r.busy = time.Now().Add(roomBusy)
}

// roomBusy is how long the room is painted again after something was done to it: the
// tools' page tells of its changes only where its window shows them.
const roomBusy = 700 * time.Millisecond

// around draws the room, and page in the place that it has for it.
func (t *toolsView) around(gtx layout.Context, page func(layout.Context)) {
	w, r, dp := t.of, &t.beside, float64(gtx.Metric.PxPerDp)
	r.at, r.size, r.scale = image.Pt(w.viewX, w.viewY), gtx.Constraints.Max, dp*t.zoom.Load().(float64)
	if size := [2]float64{float64(r.size.X) / r.scale, float64(r.size.Y) / r.scale}; size != r.told {
		r.told, r.busy = size, time.Now().Add(roomBusy)
		t.front.Room(size[0], size[1])
	}
	if !r.page {
		page(gtx)
		return
	}
	area := clip.Rect{Max: r.size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &r.tag)
	t.roomEvents(gtx)
	ws := &t.tab.web
	if r.mouse {
		ws.cursor.Add(gtx.Ops)
	}
	if r.painted != (image.Point{}) {
		in := gtx
		in.Constraints = layout.Exact(r.size)
		widget.Image{Src: r.op, Fit: widget.Fill}.Layout(in)
	}
	if ws.ring.shown && ws.ring.field[1] < 0 && gtx.Focused(&r.tag) {
		wasX, was := ws.scrollX, ws.scrollY
		ws.scrollX, ws.scrollY = 0, devtools.RoomTop
		t.tab.paintRing(gtx, r.size, r.scale)
		ws.scrollX, ws.scrollY = wasX, was
	}
	area.Pop()
	px := func(v float64) int { return int(math.Round(v * dp)) }
	b := r.bounds
	to := image.Rect(px(b.X), px(b.Y), px(b.X+b.Width), px(b.Y+b.Height)).Intersect(image.Rectangle{Max: r.size})
	if to.Empty() {
		return
	}
	offset := op.Offset(to.Min).Push(gtx.Ops)
	clipped := clip.Rect{Max: to.Size()}.Push(gtx.Ops)
	inner := gtx
	inner.Constraints = layout.Exact(to.Size())
	w.viewX, w.viewY = r.at.X+to.Min.X, r.at.Y+to.Min.Y
	page(inner)
	w.touchCursor(inner)
	clipped.Pop()
	offset.Pop()
	t.overPage(gtx, devtools.RoomTop, r.scale, &r.tag, ws.cursor, func() { r.op.Add(gtx.Ops); paint.PaintOp{}.Add(gtx.Ops) })
}

// overPage draws the open list of a select in the tools again, over the page: in Chromium
// it is a window of its own. top is the document's place at the top of what is shown.
func (t *toolsView) overPage(gtx layout.Context, top, scale float64, tag event.Tag, cursor pointer.Cursor, draw func()) {
	l := t.list
	if l[2] <= 0 || l[3] <= 0 {
		return
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }
	at := image.Rect(px(l[0]), px(l[1]-top), px(l[0]+l[2]), px(l[1]+l[3]-top)).Intersect(image.Rectangle{Max: gtx.Constraints.Max})
	if at.Empty() { // it is in the tools' own window
		return
	}
	if !gtx.Focused(tag) { // a click elsewhere shuts it
		t.list, t.shutList = [4]float64{}, true
		t.tab.poke()
		return
	}
	defer clip.Rect(at).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
	cursor.Add(gtx.Ops)
	draw()
}

// roomEvents hands the tools' page what is done in the room, as if its window showed it.
func (t *toolsView) roomEvents(gtx layout.Context) {
	r, ws := &t.beside, &t.tab.web
	tag := &r.tag
	if r.filters == nil {
		r.filters = append(chordFilters(tag),
			key.FocusFilter{Target: tag},
			key.Filter{Focus: tag, Optional: key.ModShift},
			pointer.Filter{
				Target:  tag,
				Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Leave | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
				ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			})
	}
	did := false
	for {
		ev, ok := gtx.Event(r.filters...)
		if !ok {
			break
		}
		if e, is := ev.(pointer.Event); is {
			switch e.Kind {
			case pointer.Press:
				gtx.Execute(key.FocusCmd{Tag: tag})
			case pointer.Move, pointer.Drag:
				r.mouse = true
			case pointer.Leave, pointer.Cancel:
				r.mouse = false
			}
			if ws.cacheScale <= 0 {
				continue
			}
			e.Position.X = float32(float64(e.Position.X) / r.scale * ws.cacheScale)
			e.Position.Y = float32((float64(e.Position.Y)/r.scale + devtools.RoomTop) * ws.cacheScale)
			ev = e
		}
		if len(ws.held) < maxHeld {
			ws.held = append(ws.held, heldEvent{ev, ws.scrollX, ws.scrollY})
		}
		did = true
	}
	if did {
		r.busy = time.Now().Add(roomBusy)
		t.tab.poke()
	}
}

// paintRoom makes the picture of the room, after the tools' window has shown its own.
func (t *toolsView) paintRoom(gtx layout.Context) {
	r, ws := &t.beside, &t.tab.web
	busy := gtx.Now.Before(r.busy)
	if t.out.Load() == nil || !r.page || r.size.X <= 0 || r.size.Y <= 0 || r.painted == r.size && r.paints == ws.paints && !busy {
		return
	}
	if busy {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
	}
	if ws.page == nil {
		return
	}
	top := int(math.Round(devtools.RoomTop * r.scale))
	img := image.NewNRGBA(image.Rect(0, top, r.size.X, top+r.size.Y))
	if !ws.page.PaintStill(img, r.scale) {
		return
	}
	r.op = paint.NewImageOp(&image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: image.Rectangle{Max: r.size}}) // it is opaque
	r.painted, r.paints = r.size, ws.paints
	t.of.poke()
}
