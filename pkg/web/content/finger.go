package content

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Fingers: the page hears pointer and touch events of them, a drag scrolls, and a tap
// clicks. They come from a client of the developer tools (FingerDown and so on), and
// from the mouse on an emulated device (Chromium's TouchEmulator and its gesture
// detector). Two of them pinch (pinch.go).

const (
	fingerSlop = 15                     // CSS pixels that a finger may move and still tap
	mouseSlop  = 8                      // the same for the mouse on an emulated device
	fingerLong = 500 * time.Millisecond // that mouse doesn't tap if it stays longer
)

// Finger is where a finger is in the document, and what the glass feels of it.
type Finger struct {
	ID               int
	X, Y             float64
	RadiusX, RadiusY float64
	Angle, Force     float64
	When             time.Time // when it did that; now if zero
	Told             bool      // scripts hear of it and that is all: it doesn't tap or scroll, nor work a control
	mouse            bool
}

func (f Finger) slop() float64 {
	if f.mouse {
		return mouseSlop
	}
	return fingerSlop
}

func orNow(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now()
	}
	return t
}

// theMouse is the finger that the mouse is.
func theMouse(docX, docY float64) Finger {
	return Finger{X: docX, Y: docY, RadiusX: 11.5, RadiusY: 11.5, Force: 1, mouse: true}
}

type finger struct {
	Finger
	target       *dom.Node
	fromX, fromY float64 // in the window
	atX, atY     float64
	since        time.Time
	glass        Glass // where it came down
	far          bool  // it has moved more than a tap may
	many         bool  // there has been another one with it: it doesn't tap
	scrolls      bool
	still        bool // touch-action keeps it from scrolling
	refused      bool // a script has, for the tap too
	sure         bool // scripts can still keep it from scrolling
	path         []fingerAt
}

// now is f where it is in the document, which may have scrolled under it.
func (f *finger) now(p *Page) Finger {
	at := f.Finger
	at.X, at.Y = f.atX+p.scrollX, f.atY+p.scrollY
	return at
}

// fingerIn is a finger that is in a frame, or that works a control as the mouse does.
type fingerIn struct {
	in     *dom.Node
	f      *frame
	dx, dy float64 // from a point there to one in the document
	x, y   float64
}

// touches reports whether what the mouse does is what a finger does now.
func (p *Page) touches() bool {
	return p != nil && p.emu.Emulation != nil && p.emu.Mouse && !p.tapping
}

// mute has scripts not hear of the pointer (1), nor of the mouse (2), until the func is called.
func (p *Page) mute(n int) func() {
	if p.Runtime == nil {
		return func() {}
	}
	_, _ = p.Runtime.Call("__mute", n)
	return func() { _, _ = p.Runtime.Call("__mute", 0) }
}

// fingerCall tells scripts something about the finger, and reports whether they prevented it.
func (p *Page) fingerCall(fn string, args ...any) bool {
	if p.Runtime == nil || p.JSDOM == nil {
		return false
	}
	v, _ := p.Runtime.Call(fn, args...)
	return v == true
}

func (p *Page) fingerInit(target *dom.Node, f Finger, buttons int) string {
	m := p.mouseInit(target, f.X, f.Y, buttons, 0, 1)
	m["finger"] = map[string]any{"key": f.ID, "rx": f.RadiusX, "ry": f.RadiusY, "angle": f.Angle, "force": f.Force}
	m["screenX"], m["screenY"] = p.fingerOnScreen(f.X-p.scrollX, f.Y-p.scrollY)
	b, _ := json.Marshal(m)
	return string(b)
}

// FingerDown puts a finger on the page. The keys that are held are in p.Held.
func (p *Page) FingerDown(at Finger, currentFocus *dom.Node) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	if _, in := p.fingersIn[at.ID]; in || p.fingers[at.ID] != nil {
		return p.FingersMove([]Finger{at})
	}
	if p.LayoutBox(p.viewportW, currentFocus) == nil {
		return res
	}
	put := func(in fingerIn) {
		if p.fingersIn == nil {
			p.fingersIn = map[int]fingerIn{}
		}
		in.x, in.y = at.X, at.Y
		p.fingersIn[at.ID] = in
	}
	if n, f, x, y := p.frameAt(at.X, at.Y); f != nil && f.page != nil && p.player == nil && p.menu == nil {
		put(fingerIn{in: n, f: f, dx: at.X - x, dy: at.Y - y})
		f.page.Held = p.Held
		at.X, at.Y = x, y
		p.frameResult(n, f, f.page.FingerDown(at, f.focus), &res)
		res.Handled = true
		return res
	}
	p.touched()
	p.usedHere()
	held := p.fling != nil // the finger stops it, and does no more than that
	p.fling = nil
	if res, took := p.fingerDown(at); took || p.press.held {
		if f := p.fingers[at.ID]; f != nil && held {
			f.many = true
		}
		return res
	}
	put(fingerIn{})
	return p.Press(at.X, at.Y, currentFocus)
}

// FingersMove moves fingers that are down.
func (p *Page) FingersMove(l []Finger) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	inside := map[*frame][]Finger{}
	var here []Finger
	for _, at := range l {
		if in, ok := p.fingersIn[at.ID]; ok {
			in.x, in.y = at.X, at.Y
			p.fingersIn[at.ID] = in
			if in.f == nil {
				res.Changed = p.MouseMove(at.X, at.Y) || res.Changed
				continue
			}
			at.X, at.Y = at.X-in.dx, at.Y-in.dy
			inside[in.f] = append(inside[in.f], at)
			if len(inside[in.f]) == 1 {
				defer func() {
					if in.f.page != nil {
						in.f.page.Held = p.Held
						p.frameResult(in.in, in.f, in.f.page.FingersMove(inside[in.f]), &res)
					}
				}()
			}
		} else if p.fingers[at.ID] != nil {
			here = append(here, at)
		}
	}
	res.Changed = p.fingersMove(here) || res.Changed
	p.consumePending(&res)
	return res
}

// FingerUp lifts the finger with an ID, at when or now. That is a tap if it hasn't
// moved.
func (p *Page) FingerUp(id int, when time.Time, currentFocus *dom.Node) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	if in, ok := p.fingersIn[id]; ok {
		delete(p.fingersIn, id)
		if in.f == nil {
			return p.Release(in.x, in.y, currentFocus)
		}
		if in.f.page != nil {
			in.f.page.Held = p.Held
			p.frameResult(in.in, in.f, in.f.page.FingerUp(id, when, in.f.focus), &res)
			if res.Focus == nil && in.f.focus != nil && currentFocus != in.in { // the frame has it now
				p.dispatchFocus(currentFocus, in.in)
				res.Focus = in.in
			}
		}
		return res
	}
	if f := p.fingers[id]; f != nil {
		return p.liftFinger(f, when, currentFocus)
	}
	return res
}

// FingersCancel takes all fingers from the page without a tap.
func (p *Page) FingersCancel() {
	if p == nil {
		return
	}
	for _, in := range p.fingersIn {
		if in.f == nil {
			p.CancelPress()
		} else if in.f.page != nil {
			in.f.page.FingersCancel()
		}
	}
	p.fingersIn = nil
	if len(p.fingers) == 0 {
		return
	}
	var l []any
	for _, id := range slices.Sorted(maps.Keys(p.fingers)) {
		f := p.fingers[id]
		at := f.now(p)
		l = append(l, p.fingerInit(p.under(at.X, at.Y), at, 0))
	}
	p.fingers = nil
	if p.press.finger != nil {
		p.press = press{}
		p.setActive(nil)
	}
	p.fingerCall("__touchesCancel", l)
	p.ConsumeDOMChanged()
}

func (p *Page) fingerDown(at Finger) (res ClickResult, took bool) {
	if p.player != nil || p.menu != nil {
		return res, false
	}
	if _, f, _, _ := p.frameAt(at.X, at.Y); f != nil {
		return res, false // whose finger it is
	}
	target := p.under(at.X, at.Y)
	if target == nil || !at.Told && (layout.HasControls(target) || target.Tag == "input" && target.Get("type") == "range") {
		return res, false // these follow the mouse
	}
	x, y := at.X-p.scrollX, at.Y-p.scrollY
	f := &finger{Finger: at, glass: p.onGlass(at.X, at.Y), target: target, fromX: x, fromY: y, atX: x, atY: y, since: orNow(at.When), sure: true, many: len(p.fingers) > 0}
	if f.many {
		for _, one := range p.fingers {
			one.many = true
		}
	} else {
		p.fingers = map[int]*finger{}
		p.press = press{held: true, target: target, finger: f}
		p.setActive(target)
	}
	f.note(f.since)
	p.fingers[at.ID] = f
	p.spread()
	if p.JSDOM != nil {
		f.refused = p.fingerCall("__touchDown", p.JSDOM.ID(target), p.fingerInit(target, at, 1))
	}
	p.ConsumeDOMChanged()
	p.consumePending(&res)
	res.Handled, res.Changed = true, true
	return res, true
}

func (p *Page) fingersMove(l []Finger) bool {
	l = slices.DeleteFunc(slices.Clone(l), func(at Finger) bool {
		f := p.fingers[at.ID]
		return at.X-p.scrollX == f.atX && at.Y-p.scrollY == f.atY
	})
	if len(l) == 0 {
		return false
	}
	// Chromium tells of the last one first, and then of the others.
	slices.SortFunc(l, func(a, b Finger) int { return a.ID - b.ID })
	l = append(l[len(l)-1:], l[:len(l)-1]...)
	first, far, sure := false, false, true
	var byX, byY float64
	var last *finger
	var init string
	var ids []any
	for _, at := range l {
		f := p.fingers[at.ID]
		if f == nil { // a script has taken it away
			return true
		}
		x, y := at.X-p.scrollX, at.Y-p.scrollY
		byX, byY = f.atX-x, f.atY-y
		f.Finger, f.atX, f.atY = at, x, y
		f.note(orNow(at.When))
		if !f.far && !f.Told && math.Hypot(x-f.fromX, y-f.fromY) > f.slop() {
			f.far, first = true, true
			byX, byY = f.fromX-x, f.fromY-y
			p.setActive(nil)
		}
		far = far || f.far || f.Told && f.refused || len(p.fingers) > 1 // Chromium holds back only the moves of a single one
		sure = sure && f.sure && !f.scrolls
		under, id := p.under(at.X, at.Y), 0
		if under != nil && p.JSDOM != nil {
			id = p.JSDOM.ID(under)
		}
		init = p.fingerInit(under, at, 1)
		p.fingerCall("__touchMove", id, init)
		last, ids = f, append(ids, at.ID)
	}
	stopped := far && p.fingerCall("__touchMoved", ids, sure)
	f := last
	if p.fingers[f.ID] != f { // a script has taken the page away
		return true
	}
	if len(p.fingers) == 1 && p.press.finger == f {
		p.fingerScrolls(f, byX, byY, first, stopped, init)
	} else if len(p.fingers) > 1 {
		p.fingersPinch(stopped)
	}
	p.ConsumeDOMChanged()
	return true
}

// fingerScrolls has f, the only one, scroll by what it has moved if it may.
func (p *Page) fingerScrolls(f *finger, byX, byY float64, first, stopped bool, init string) {
	if f.far && !f.scrolls && !f.still && !f.refused && !stopped {
		if acrossOK, downOK := p.mayPan(f.target); math.Abs(byX) > math.Abs(byY) && !acrossOK || math.Abs(byX) <= math.Abs(byY) && !downOK {
			f.still = true
		} else {
			f.scrolls = true
			p.fingerCall("__touchScrolls", init)
		}
		f.sure = false
	}
	g := p.onGlass(f.atX+p.scrollX, f.atY+p.scrollY)
	if f.scrolls && !p.fingerPinches(f, g, first) && (first || byX != 0 || byY != 0) {
		defer f.stays(p, g)
		if far := math.Hypot(byX, byY); first && far > 0 {
			byX, byY = byX*(far-f.slop())/far, byY*(far-f.slop())/far
		}
		p.pan(f, byX, byY)
	}
}

// mayPan is what touch-action leaves of scrolling with a finger on n.
func (p *Page) mayPan(n *dom.Node) (across, down bool) {
	across, down = true, true
	for ; n != nil && n.Type == dom.TypeElement; n = n.Above() {
		a, d := false, false
		for _, word := range strings.Fields(p.ComputedStyle(n, "touch-action")) {
			switch word {
			case "auto", "manipulation":
				a, d = true, true
			case "pan-x", "pan-left", "pan-right":
				a = true
			case "pan-y", "pan-up", "pan-down":
				d = true
			}
		}
		across, down = across && a, down && d
		if b := p.boxIndex().Box(n); b != nil {
			if can, _, _ := b.Scrollable(); can {
				break
			}
		}
	}
	return across, down
}

// pan scrolls what is under the finger, or else the window.
func (p *Page) pan(f *finger, dx, dy float64) {
	if _, took := p.Wheel(f.fromX+p.scrollX, f.fromY+p.scrollY, dx, dy, false, time.Now()); took {
		return
	}
	p.PanWindow(dx, dy)
}

// PanWindow scrolls the window as a finger does: on an enlarged page that moves what the
// device shows, and then the page.
func (p *Page) PanWindow(dx, dy float64) {
	box := p.LayoutBox(p.viewportW, nil)
	if box == nil {
		return
	}
	w, h, left, top := p.Viewport()
	least := [2]float64{w, h}
	left, top = left+p.spot.x, top+p.spot.y
	if vw, vh, ok := p.ViewSize(); ok { // which may show less than scripts are told
		w, h = vw, vh
	}
	wide, high := box.Extent()
	wide, high = max(wide, least[0]), max(high, least[1])
	x, y := max(0, min(left+dx, wide-w)), max(0, min(top+dy, high-h))
	if x != left || y != top {
		p.moveView(x, y)
	}
}

func (p *Page) fingerUp(docX, docY float64, currentFocus *dom.Node) (res ClickResult) {
	if p.Glass != nil {
		docX, docY = p.underGlass(*p.Glass)
	}
	defer func() { p.pinch = pinch{} }()
	f := p.press.finger
	at := f.Finger
	at.X, at.Y, at.Force = docX, docY, 1
	p.fingersMove([]Finger{at})
	if f.Force = 0; p.press.finger != f {
		f.refused = true
	}
	return p.liftFinger(f, time.Time{}, currentFocus)
}

func (p *Page) liftFinger(f *finger, when time.Time, currentFocus *dom.Node) (res ClickResult) {
	long := f.mouse && orNow(when).Sub(f.since) > fingerLong
	delete(p.fingers, f.ID)
	p.spread()
	if p.press.finger == f {
		p.press = press{}
		p.setActive(nil)
	}
	res.Handled, res.Changed = true, true
	if f.scrolls {
		p.startFling(f, orNow(when))
	}
	stopped := p.fingerCall("__touchUp", p.fingerInit(f.target, f.now(p), 0), f.sure)
	p.ConsumeDOMChanged()
	if p.consumePending(&res) || f.far || f.many || f.refused || f.Told || stopped || long {
		return res
	}
	// A tap: now the page hears of a mouse that comes, presses and lets go, where the
	// finger came down.
	docX, docY := f.fromX+p.scrollX, f.fromY+p.scrollY
	p.tapping = true
	p.fingerCall("__tap", true)
	defer func() {
		p.tapping = false
		p.fingerCall("__tap", false)
	}()
	down := p.Press(docX, docY, currentFocus)
	if down.Blur {
		currentFocus = nil
	} else if down.Focus != nil {
		currentFocus = down.Focus
	}
	if res = down; p.press.held {
		res = p.Release(docX, docY, currentFocus)
		if res.Focus == nil && !res.Blur {
			res.Focus, res.Blur = down.Focus, down.Blur
		}
	}
	res.Handled, res.Changed = true, true
	return res
}
