package content

import (
	"cmp"
	"image"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// Pinching: on an emulated device the person can enlarge what it shows of the page. The
// window for the layout and for scripts stays as it is, and the device shows a part of it,
// the visual viewport (CSSOM View). The mouse does that with Shift held: a drag up
// enlarges and one down shrinks, around the point where it began (Chromium's
// TouchEmulatorImpl and cc::Viewport).

const (
	pinchBy     = 0.002 // of the logarithm of the scale, for each pixel of the drag
	pinchSpan   = 125.0 // pixels: fingers that are nearer than that don't pinch
	pinchSlop   = 30.0  // that they go before they do
	pinchMargin = 100.0 // pixels: around a point so near to an edge that edge stays in place
)

// Glass is where the mouse is on the device, whatever the page's scale and position there.
type Glass struct {
	X, Y float64 // in pixels of the window, before its own zoom
	Zoom float64 // those that the window has for one of the device
}

// spot is what the device shows of the window that the page is laid out for.
type spot struct {
	x, y  float64 // its place in that
	told  [3]float64
	known bool // told holds what scripts know: scale and place
	ends  time.Time
}

// pinch is what the mouse does with Shift held.
type pinch struct {
	on     bool
	atX    float64 // the point that stays, in the pixels of the device
	atY    float64
	from   float64 // where the drag began, in those of the window
	scaled float64 // by the drag so far

	// of several fingers, in the pixels of the device
	first, span float64 // how far they were apart at first, and at the last step
	midX, midY  float64
}

// spare is how much further than the device shows the window for the layout goes.
func (p *Page) spare() (w, h float64) {
	if p == nil || !p.onDevice() || p.emu.fit.scale <= p.emu.fit.least {
		return 0, 0
	}
	w, h, _, _ = p.Viewport()
	return max(0, w-p.emu.fit.w/p.emu.fit.scale), max(0, h-p.emu.fit.h/p.emu.fit.scale)
}

// Visual is the visual viewport: its place in the window for the layout, its size and its scale.
func (p *Page) Visual() (x, y, w, h, scale float64) {
	if p == nil {
		return 0, 0, 0, 0, 1
	}
	if !p.onDevice() || p.emu.fit.scale <= 0 {
		w, h, _, _ = p.Viewport()
		return 0, 0, w, h, 1
	}
	fit := p.emu.fit
	return p.spot.x, p.spot.y, fit.w / fit.scale, fit.h / fit.scale, fit.scale
}

// Pinched is the size that the page has at least for the window that shows it, if the
// device shows less than what scripts are told.
func (p *Page) Pinched() (w, h float64, ok bool) {
	if sw, sh := p.spare(); sw == 0 && sh == 0 {
		return 0, 0, false
	}
	w, h, _, _ = p.Viewport()
	return w, h, true
}

// ShowFrom is ScrollTo for the window: x, y of the page is at its top left. On a pinched
// page that first moves what the device shows, and then the page.
func (p *Page) ShowFrom(x, y float64) {
	if p != nil && p.onDevice() && p.scroll.asked != nil {
		return // it has gone on since the window looked
	}
	w, h := p.spare()
	split := func(to, at, spare float64) (scroll, off float64) {
		if to = max(0, to); to < at {
			return to, 0
		}
		off = min(spare, to-at)
		return to - off, off
	}
	x, p.spot.x = split(x, p.scrollX, w)
	y, p.spot.y = split(y, p.scrollY, h)
	p.ScrollTo(x, y)
}

// moveView is ShowFrom for a finger: the window follows.
func (p *Page) moveView(x, y float64) {
	p.StopGlide(nil)
	p.chosenBy(p.Doc)
	p.scroll.asked = nil
	was := [2]float64{p.scrollX, p.scrollY}
	p.ShowFrom(x, y)
	if was != [2]float64{p.scrollX, p.scrollY} {
		p.scroll.jumps = append(p.scroll.jumps, p.Doc)
	}
	p.scroll.asked = &[2]float64{p.scrollX, p.scrollY}
}

// viewRect is the window that the page is painted for into dst, which shows it from there.
func (p *Page) viewRect(dst image.Rectangle, scale float64) image.Rectangle {
	w, h, ok := p.Pinched()
	if !ok {
		return dst
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }
	at := image.Pt(px(p.scrollX), px(p.scrollY))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(px(w), px(h)))}
}

// perPixel is how many pixels of the window there are for one of the device.
func (g *Glass) perPixel(p *Page) float64 {
	if g.Zoom > 0 {
		return g.Zoom * cmp.Or(p.emu.Scale, 1)
	}
	return 1
}

// onGlass is where a finger at x, y of the document is in the window: where the window
// said, or else by what the page shows now.
func (p *Page) onGlass(docX, docY float64) Glass {
	if p.Glass != nil {
		return *p.Glass
	}
	s := cmp.Or(p.emu.fit.scale, 1)
	return Glass{X: (docX - p.scrollX - p.spot.x) * s, Y: (docY - p.scrollY - p.spot.y) * s}
}

// underGlass is the point of the document that is there now.
func (p *Page) underGlass(g Glass) (docX, docY float64) {
	s := cmp.Or(p.emu.fit.scale, 1) * g.perPixel(p)
	return g.X/s + p.scrollX + p.spot.x, g.Y/s + p.scrollY + p.spot.y
}

// toEdge is v, or the edge of size that it is so near to that this stays in place.
func toEdge(v, size float64) float64 {
	if v < pinchMargin {
		return 0
	} else if v > size-pinchMargin {
		return size
	}
	return v
}

// startPinch begins a pinch around g.
func (p *Page) startPinch(g Glass) {
	if !p.onDevice() {
		return
	}
	by := g.perPixel(p)
	p.pinch = pinch{on: true, atX: toEdge(g.X/by, p.emu.fit.w), atY: toEdge(g.Y/by, p.emu.fit.h), from: g.Y, scaled: 1}
}

// pinches has the drag go on to g.
func (p *Page) pinches(g Glass) {
	by := math.Exp((p.pinch.from - g.Y) * pinchBy)
	p.zoomAround(p.emu.fit.scale*by/p.pinch.scaled, p.pinch.atX, p.pinch.atY)
	p.pinch.scaled = by
}

// zoomAround gives what the device shows another scale, within the page's limits. The
// point at x, y, in pixels of the device, stays there as far as that can be.
func (p *Page) zoomAround(scale, x, y float64) {
	fit := &p.emu.fit
	was := fit.scale
	if scale = max(fit.least, min(fit.most, scale)); scale == was {
		return
	}
	p.emu.own = scale
	fit.scale = scale
	p.showsAs()
	w, h := p.spare()
	p.spot.x = max(0, min(w, p.spot.x+x/was-x/scale))
	p.spot.y = max(0, min(h, p.spot.y+y/was-y/scale))
	p.scroll.asked = &[2]float64{p.scrollX, p.scrollY} // the window follows
	p.frameDirty = true
}

// ResetScale has the page shown at its own scale again.
func (p *Page) ResetScale() {
	if p == nil || p.emu.own == 0 {
		return
	}
	p.emu.own = 0
	x, y := p.scrollX+p.spot.x, p.scrollY+p.spot.y
	p.scroll.asked = nil
	p.fitDevice(p.lastBox)
	p.moveView(x, y)
	p.frameDirty = true
}

// UnderGlass is the point of the document that is at g now.
func (p *Page) UnderGlass(g Glass) (docX, docY float64) { return p.underGlass(g) }

// ZoomBy has the device show the page larger by that, around g.
func (p *Page) ZoomBy(by float64, g Glass) {
	if p != nil && p.onDevice() && by > 0 {
		p.zoomAround(p.emu.fit.scale*by, g.X/g.perPixel(p), g.Y/g.perPixel(p))
	}
}

// SetScale has the page shown at scale, within its limits.
func (p *Page) SetScale(scale float64) {
	if p == nil || p.iframeDepth > 0 || scale <= 0 {
		return
	}
	if !p.onDevice() {
		if scale <= 1 {
			return
		}
		p.emu.givenW, p.emu.givenH, p.emu.givenRatio = p.viewportW, p.viewportH, p.PixelRatio()
		p.emu.plainly()
		p.fitDevice(p.lastBox)
	}
	p.zoomAround(scale, 0, 0)
}

// tellLook has scripts hear of another visual viewport, and returns how long until there
// is more to tell, 0 for nothing.
func (p *Page) tellLook(now time.Time) time.Duration {
	l := &p.spot
	if p.Runtime == nil || !p.onDevice() {
		return 0
	}
	is := [3]float64{p.emu.fit.scale, l.x, l.y}
	if !l.known {
		l.told, l.known = is, true
	}
	if is != l.told {
		sized, moved := is[0] != l.told[0], is[1] != l.told[1] || is[2] != l.told[2]
		l.told = is
		if moved {
			l.ends = now.Add(scrollRest)
		}
		_, _ = p.Runtime.Call("__looks", sized, moved, false)
	}
	if l.ends.IsZero() {
		return 0
	}
	if f := p.press.finger; f != nil && f.scrolls {
		return 16 * time.Millisecond
	}
	if left := l.ends.Sub(now); left > 0 {
		return left
	}
	l.ends = time.Time{}
	_, _ = p.Runtime.Call("__looks", false, false, true)
	return 0
}

// fingerPinches has f, which scrolls, pinch instead while Shift is held, and reports
// whether it does. first: it begins to scroll with this.
func (p *Page) fingerPinches(f *finger, g Glass, first bool) bool {
	if !p.Held.Shift || !p.onDevice() {
		p.pinch.on = false
		return false
	}
	switch {
	case p.pinch.on:
		p.pinches(g)
	case first:
		p.startPinch(f.glass)
		p.pinches(g)
	default:
		p.startPinch(g)
	}
	f.stays(p, g)
	return true
}

// stays has f be at g, which may be another point of the page now.
func (f *finger) stays(p *Page, g Glass) {
	if p.onDevice() && p.Glass != nil { // others say where they are in the window for the layout
		x, y := p.underGlass(g)
		f.atX, f.atY = x-p.scrollX, y-p.scrollY
	}
}

// spanned is how far apart the fingers are and the middle of them, in the pixels of the
// device, as Chromium's ScaleGestureDetector has it.
func (p *Page) spanned() (span, midX, midY float64) {
	s, n := cmp.Or(p.emu.fit.scale, 1), float64(len(p.fingers))
	for _, f := range p.fingers {
		midX, midY = midX+f.atX*s/n, midY+f.atY*s/n
	}
	var x, y float64
	for _, f := range p.fingers {
		x, y = x+math.Abs(f.atX*s-midX)*2/n, y+math.Abs(f.atY*s-midY)*2/n
	}
	return math.Hypot(x, y), midX, midY
}

// spread begins anew with the fingers that are there, after one came or went.
func (p *Page) spread() {
	p.pinch = pinch{}
	if len(p.fingers) > 1 {
		p.pinch.first, _, _ = p.spanned()
	}
}

// fingersPinch has several fingers enlarge or shrink what the device shows by how much
// further apart they are, and take along what is under the middle of them.
func (p *Page) fingersPinch(stopped bool) {
	if !p.onDevice() {
		return
	}
	g := &p.pinch
	span, x, y := p.spanned()
	if !g.on {
		if stopped || max(span, g.first) < pinchSpan || math.Abs(span-g.first) <= pinchSlop {
			return
		}
		for _, f := range p.fingers {
			if f.Told || f.refused || f.still || !p.mayPinch(f.target) {
				return
			}
		}
		g.on, g.midX, g.midY = true, x, y
		g.span = max(g.first+math.Copysign(pinchSlop, span-g.first), pinchSpan)
		g.atX, g.atY = toEdge(x, p.emu.fit.w)-x, toEdge(y, p.emu.fit.h)-y
		for _, id := range slices.Sorted(maps.Keys(p.fingers)) {
			f := p.fingers[id]
			if f.sure = false; !f.scrolls {
				f.scrolls = true
				at := f.now(p)
				p.fingerCall("__touchScrolls", p.fingerInit(p.under(at.X, at.Y), at, 1))
			}
		}
	}
	s := p.emu.fit.scale
	if x != g.midX || y != g.midY {
		for _, f := range p.fingers {
			p.pan(f, (g.midX-x)/s, (g.midY-y)/s)
			break
		}
	}
	p.zoomAround(s*max(span, pinchSpan)/g.span, x+g.atX, y+g.atY)
	g.span, g.midX, g.midY = span, x, y
	if span < pinchSpan {
		g.on, g.first = false, span
	}
}

// mayPinch is what touch-action leaves of that on n.
func (p *Page) mayPinch(n *dom.Node) bool {
	for ; n != nil && n.Type == dom.TypeElement; n = n.Above() {
		if a := p.ComputedStyle(n, "touch-action"); a != "" && a != "auto" && a != "manipulation" && !strings.Contains(a, "pinch-zoom") {
			return false
		}
	}
	return true
}
