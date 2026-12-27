package content

import (
	"math"
	"strings"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

// On an emulated device the mouse is a finger (Chromium's TouchEmulator and its gesture
// detector): the page hears pointer and touch events, a drag scrolls, and a tap clicks.

const (
	fingerSlop = 8                      // CSS pixels that a finger may move and still tap
	fingerLong = 500 * time.Millisecond // one that stays longer doesn't tap
)

type finger struct {
	fromX, fromY float64 // in the window
	atX, atY     float64
	since        time.Time
	glass        Glass // where it came down
	far          bool  // it has moved more than a tap may
	scrolls      bool
	still        bool // touch-action keeps it from scrolling
	refused      bool // a script has, for the tap too
	sure         bool // scripts can still keep it from scrolling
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

func (p *Page) fingerDown(docX, docY float64) (res ClickResult, took bool) {
	if p.player != nil || p.menu != nil {
		return res, false
	}
	if _, f, _, _ := p.frameAt(docX, docY); f != nil {
		return res, false // whose finger it is
	}
	target := p.under(docX, docY)
	if target == nil || layout.HasControls(target) || target.Tag == "input" && target.Get("type") == "range" {
		return res, false // these follow the mouse
	}
	x, y := docX-p.scrollX, docY-p.scrollY
	f := &finger{glass: p.onGlass(docX, docY), fromX: x, fromY: y, atX: x, atY: y, since: time.Now(), sure: true}
	p.press = press{held: true, target: target, finger: f}
	p.setActive(target)
	if p.JSDOM != nil {
		f.refused = p.fingerCall("__touchDown", p.JSDOM.ID(target), p.mouseInitJSON(target, docX, docY, 1, 0, 1))
	}
	p.ConsumeDOMChanged()
	p.consumePending(&res)
	res.Handled, res.Changed = true, true
	return res, true
}

func (p *Page) fingerMove(docX, docY float64) bool {
	f := p.press.finger
	x, y := docX-p.scrollX, docY-p.scrollY
	if x == f.atX && y == f.atY {
		return false
	}
	byX, byY := f.atX-x, f.atY-y
	f.atX, f.atY = x, y
	first := false
	if !f.far && math.Hypot(x-f.fromX, y-f.fromY) > fingerSlop {
		f.far, first = true, true
		byX, byY = f.fromX-x, f.fromY-y
		p.setActive(nil)
	}
	under, id := p.under(docX, docY), 0
	if under != nil && p.JSDOM != nil {
		id = p.JSDOM.ID(under)
	}
	init := p.mouseInitJSON(under, docX, docY, 1, 0, 1)
	stopped := p.fingerCall("__touchMove", id, init, f.far, f.sure && !f.scrolls)
	if p.press.finger != f { // a script has taken the page away
		return true
	}
	if f.far && !f.scrolls && !f.still && !f.refused && !stopped {
		if acrossOK, downOK := p.mayPan(p.press.target); math.Abs(byX) > math.Abs(byY) && !acrossOK || math.Abs(byX) <= math.Abs(byY) && !downOK {
			f.still = true
		} else {
			f.scrolls = true
			p.fingerCall("__touchScrolls", init)
		}
		f.sure = false
	}
	if g := p.onGlass(docX, docY); f.scrolls && !p.fingerPinches(f, g, first) {
		defer f.stays(p, g)
		if first || byX != 0 || byY != 0 {
			if far := math.Hypot(byX, byY); first && far > 0 {
				byX, byY = byX*(far-fingerSlop)/far, byY*(far-fingerSlop)/far
			}
			p.pan(p.press.target, byX, byY)
		}
	}
	p.ConsumeDOMChanged()
	return true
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
func (p *Page) pan(on *dom.Node, dx, dy float64) {
	f := p.press.finger
	if _, took := p.Wheel(f.fromX+p.scrollX, f.fromY+p.scrollY, dx, dy, false, time.Now()); took {
		return
	}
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
	p.fingerMove(docX, docY)
	f := p.press.finger
	target := p.press.target
	p.press = press{}
	p.setActive(nil)
	res.Handled, res.Changed = true, true
	if f == nil {
		return res
	}
	stopped := p.fingerCall("__touchUp", "touchend", p.mouseInitJSON(target, docX, docY, 0, 0, 0), f.sure)
	p.ConsumeDOMChanged()
	if p.consumePending(&res) || f.far || f.refused || stopped || time.Since(f.since) > fingerLong {
		return res
	}
	// A tap: now the page hears of a mouse that comes, presses and lets go.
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
