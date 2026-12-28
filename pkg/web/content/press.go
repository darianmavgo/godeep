package content

import (
	"math"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// press is what the button of the mouse went down on, while it is down.
type press struct {
	held          bool
	took          bool      // the press has done all that a click does
	target        *dom.Node // nil over nothing
	downPrevented bool
	slider        *dom.Node  // which follows the mouse
	player        *dom.Node  // whose controls have a slider that does
	part          string     // which one
	kept          bool       // the page hears nothing of it: the controls have it
	grab          float64    // from the middle of its thumb to the mouse
	sized         *dom.Node  // whose corner is held
	size          [2]float64 // of its box, less where the mouse was
	field         *dom.Node  // whose text is being selected
	from, to      int        // what of it is selected in any case
	before        string     // its value
	finger        *finger    // it isn't the mouse's, on an emulated device
	frame         *frame     // the one it is in
	in            *dom.Node  // and its element
	dx, dy        float64    // and from a point in that to one in the document
	x, y          float64    // where it went down
	drag          bool       // the mouse may take along what is there
	picked        bool       // it went down on selected text, which stays selected
	dragged       bool       // it has taken something along: no click comes of it
}

// Click is a press and a release of the primary button at one place, in CSS
// px of the document.
func (p *Page) Click(docX, docY float64, currentFocus *dom.Node) ClickResult {
	res := p.Press(docX, docY, currentFocus)
	if p == nil || !p.press.held {
		return res
	}
	if res.Blur {
		currentFocus = nil
	} else if res.Focus != nil {
		currentFocus = res.Focus
	}
	up := p.Release(docX, docY, currentFocus)
	up.Handled = up.Handled || res.Handled
	up.Changed = up.Changed || res.Changed
	if up.Focus == nil && !up.Blur {
		up.Focus, up.Blur = res.Focus, res.Blur
	}
	if up.ScrollTo == nil {
		up.ScrollTo = res.ScrollTo
	}
	return up
}

// Press handles the primary button going down. That moves the focus, takes hold
// of a slider and opens a list; the rest is up to Release. MouseMove is told
// of the way in between.
func (p *Page) Press(docX, docY float64, currentFocus *dom.Node) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	p.seen.closed = true
	p.endComposing()
	p.press, p.sel.by, p.sel.put = press{}, 0, false
	p.focusPlayer(playerPart{})
	p.touched()
	extend := p.Extend
	p.Extend = false
	if p.LayoutBox(p.viewportW, currentFocus) == nil {
		return res
	}
	if p.touches() {
		if p.Glass != nil {
			docX, docY = p.underGlass(*p.Glass)
		}
		if res, took := p.fingerDown(theMouse(docX, docY)); took {
			return res
		}
	}
	clicks := p.sel.countClick(docX, docY)
	if p.Clicks > 0 {
		clicks, p.sel.clicks, p.Clicks = p.Clicks, p.Clicks, 0
	}
	p.playerShut = nil
	if p.player != nil {
		if res, took := p.pressPlayerMenu(docX, docY); took {
			return res
		}
	} else if p.menu != nil {
		return p.clickMenu(docX, docY)
	}
	if n, f, x, y := p.frameAt(docX, docY); f != nil {
		p.press = press{held: true, frame: f, in: n, dx: docX - x, dy: docY - y}
		return p.inFrame(p.press, currentFocus, func() ClickResult { f.page.Held = p.Held; return f.page.Press(x, y, f.focus) })
	}
	if p.usedHere() && p.LayoutBox(p.viewportW, currentFocus) == nil {
		return res
	}
	target := p.under(docX, docY)
	p.press = press{held: target == nil}
	if target == nil {
		p.taken()
		if currentFocus != nil {
			p.dispatchFocus(currentFocus, nil)
			res.Blur, res.Changed = true, true
		}
		return res
	}
	res.Handled = true
	if layout.HasControls(target) {
		_ = p.EnsureJS() // which works them, on a page without scripts too
	}
	p.ring.keys = false
	if p.Runtime != nil && p.JSDOM != nil {
		p.MouseMove(docX, docY)
		if now := p.under(docX, docY); now != nil {
			target = now // which may only be there with the mouse over it
		}
	}
	p.press = press{held: true, target: target}
	p.setActive(target)
	if part, kept := p.playerPartAt(target, docX, docY); kept {
		p.taken()
		if target != currentFocus {
			p.dispatchFocus(currentFocus, target)
		}
		p.press.kept, res.Focus, res.Changed = true, target, true
		p.focusPlayer(part)
		if !p.grabPlayer(target, docX, docY) {
			p.press.part = part.kind
		}
		return res
	}
	if p.Runtime != nil && p.JSDOM != nil {
		v, _ := p.Runtime.Call("__interactDown", p.JSDOM.ID(target), p.mouseInitJSON(target, docX, docY, 1, 0, 0.5), p.mouseInitJSON(target, docX, docY, 1, clicks, 0.5))
		p.press.downPrevented = v == true
		p.pressedOn(target)
	}
	p.press.x, p.press.y = docX, docY
	p.press.drag = !p.press.downPrevented && clicks <= 1 && !extend
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	if p.consumePending(&res) {
		p.press = press{}
		return res
	}
	if p.press.downPrevented {
		return res
	}
	p.taken()
	if n := p.cornerAt(target, docX, docY); n != nil {
		p.grabCorner(n, docX, docY)
		return res
	}
	if p.press.drag && p.onSelected(docX, docY) {
		p.press.picked = true
	} else if p.startSelect(target, docX, docY, extend) {
		res.Changed = true
	}
	focus := func(n *dom.Node) {
		if n != currentFocus {
			p.dispatchFocus(currentFocus, n)
			res.Changed = true
		}
		res.Focus = n
	}
	host := EditHost(target)
	for cur := target; cur != nil; cur = cur.Above() {
		switch {
		case cur.Type != dom.TypeElement:
		case cur == host:
			focus(cur)
			if !p.press.picked {
				p.pressArea(cur, docX, docY)
			}
			res.Changed = true
			return res
		case isEditableNode(cur):
			focus(cur)
			if !p.press.picked {
				p.pressField(cur, docX, docY, extend)
			}
			if !p.offerLogins(cur, cur.State&dom.Autofilled == 0) {
				p.offerTests(cur)
			}
			if layout.IsDate(cur) {
				p.pressDate(cur, docX)
			}
			res.Changed = true
			return res
		case isRange(cur):
			if !css.Disabled(cur) {
				focus(cur)
				p.grabSlider(cur, docX)
				res.Changed = true
			}
			return res
		case cur.Tag == "select" || cur.Tag == "option":
			sel := cur
			for sel != nil && sel.Tag != "select" {
				sel = sel.Parent
			}
			p.press.took = true
			if sel == nil || css.Disabled(sel) {
				return res
			}
			focus(sel)
			res.Changed = true
			if layout.IsMenu(sel) {
				p.openMenu(sel)
			} else if cur.Tag == "option" && !layout.Disabled(cur) {
				if sel.HasAttr("multiple") && (p.Held.Ctrl || p.Held.Meta || extend || p.Held.Shift) {
					p.chooseMore(sel, cur, extend || p.Held.Shift, &res)
				} else {
					p.choose(sel, cur, &res)
				}
			}
			return res
		case takesFocus(cur) && (host == nil || cur.Tag == "button"): // a link in what is edited doesn't
			focus(cur)
			return res
		}
	}
	if currentFocus != nil {
		p.dispatchFocus(currentFocus, nil)
		res.Blur, res.Changed = true, true
	}
	return res
}

// takesFocus reports whether n can have the focus.
func takesFocus(n *dom.Node) bool {
	if n.Type != dom.TypeElement {
		return false
	}
	switch n.Tag {
	case "input", "select", "textarea", "button":
		return !css.Disabled(n) && (n.Tag != "input" || inputType(n) != "hidden")
	case "a", "area":
		if n.Get("href") != "" {
			return true
		}
	case "iframe":
		return true
	case "audio", "video":
		if layout.HasControls(n) {
			return true
		}
	case "summary":
		if n.Parent != nil && n.Parent.Tag == "details" {
			return true
		}
	}
	if TakesText(n) {
		return true
	}
	_, err := strconv.Atoi(strings.TrimSpace(n.Get("tabindex")))
	return err == nil
}

// Held says which of the keys are down that events tell of.
type Held struct {
	Shift, Ctrl, Alt, Meta bool

	Still bool // the mouse is pressed or let go where it hasn't moved to: scripts hear of no move
	Again bool // a move to where the mouse is already is told too, as for a client

	Buttons int // with Again: those that the client says are down, as in MouseEvent.buttons
}

// Release handles the primary button coming up: a click, if that is over
// what it went down on.
func (p *Page) Release(docX, docY float64, currentFocus *dom.Node) (res ClickResult) {
	if p == nil || p.Doc == nil || !p.press.held {
		return res
	}
	was := p.press
	if p.dragging != nil {
		return p.letDragGo(currentFocus)
	}
	if was.frame != nil {
		p.press = press{}
		return p.releaseFrame(was, docX, docY, currentFocus)
	}
	if was.finger != nil {
		return p.fingerUp(docX, docY, currentFocus)
	}
	p.MouseMove(docX, docY)
	p.press = press{}
	p.setActive(nil)
	target := p.under(docX, docY)
	if was.kept {
		if was.player != nil {
			p.tellPlayer(was.player, "drag", "drop")
		} else if part, _ := p.playerPartAt(target, docX, docY); target == was.target && part.kind == was.part {
			p.usePlayer(part, &res)
		}
		p.hoverPlayer(target, docX, docY)
		p.ConsumeDOMChanged()
		p.consumePending(&res)
		res.Handled, res.Changed = true, true
		return res
	}
	clicked := commonAncestor(was.target, target)
	if was.dragged {
		clicked = nil
	}
	if was.picked && !was.dragged && docX == was.x && docY == was.y {
		p.caretInSelected(docX, docY)
		res.Changed = true
	}
	scripts := p.Runtime != nil && p.JSDOM != nil
	if scripts && (target != nil || was.target != nil) {
		id := 0
		if target != nil {
			id = p.JSDOM.ID(target)
		}
		v, _ := p.Runtime.Call("__interactUp", id, p.mouseInitJSON(target, docX, docY, 0, 0, 0), p.mouseInitJSON(target, docX, docY, 0, max(p.sel.clicks, 1), 0))
		if n := toIntAny(v); n != 0 { // it had captured the mouse
			clicked = p.JSDOM.Node(n)
		}
	}
	if s := was.slider; s != nil && nodeValue(s) != was.before {
		p.dispatchSimpleEvent(s, "change", true)
	}
	prevented := false
	if scripts && clicked != nil {
		v, _ := p.Runtime.Call("__interactClick", p.JSDOM.ID(clicked), p.mouseInitJSON(clicked, docX, docY, 0, max(p.sel.clicks, 1), 0))
		prevented = v == true
	}
	res.Handled = was.target != nil
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	leads := p.consumePending(&res)
	if prevented || was.took || was.slider != nil || was.sized != nil || clicked == nil || leads && p.NewTab {
		return res
	}
	done := p.activate(clicked, docX, docY, currentFocus, was.downPrevented)
	if leads && done.Navigate == "" && done.Post == nil { // else the link comes after what its script asked for
		done.Navigate, done.From, done.Post = res.Navigate, res.From, res.Post
	}
	if scripts && p.sel.clicks == 2 && done.Navigate == "" {
		_, _ = p.Runtime.Call("__interactDouble", p.JSDOM.ID(clicked), p.mouseInitJSON(clicked, docX, docY, 0, 2, 0))
		done.Changed = p.ConsumeDOMChanged() || done.Changed
		p.consumePending(&done)
	}
	done.Changed = done.Changed || res.Changed
	return done
}

// CancelPress forgets that the button is down.
func (p *Page) CancelPress() {
	if p == nil || !p.press.held {
		return
	}
	p.CancelDrag()
	if p.press.finger != nil {
		p.FingersCancel()
		return
	}
	was := p.press
	p.press = press{}
	p.setActive(nil)
	if was.frame != nil {
		was.frame.page.CancelPress()
	} else if was.kept {
		p.tellPlayer(was.target, "drag", "drop")
	} else if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__interactCancel", p.JSDOM.ID(was.target))
	}
}

// releaseFrame lets go of the button in the frame that was pressed.
func (p *Page) releaseFrame(was press, docX, docY float64, currentFocus *dom.Node) (res ClickResult) {
	if was.frame.page == nil {
		return res
	}
	return p.inFrame(was, currentFocus, func() ClickResult {
		was.frame.page.Held = p.Held
		return was.frame.page.Release(docX-was.dx, docY-was.dy, was.frame.focus)
	})
}

// inFrame has a frame take a press or a release with do. Its document gets the
// focus if that is what comes of it, and keys go there from then on.
func (p *Page) inFrame(at press, currentFocus *dom.Node, do func() ClickResult) (res ClickResult) {
	taken, page := currentFocus == at.in, at.frame.page
	take := func() {
		if !taken {
			taken = true
			p.taken()
			p.dispatchFocus(currentFocus, at.in)
		}
	}
	page.onFocus = take
	in := do()
	page.onFocus = nil
	if in.Focus != nil {
		take()
	}
	p.frameResult(at.in, at.frame, in, &res)
	if taken {
		res.Focus = at.in
	}
	res.Handled = true
	return res
}

// under is the element that the mouse is over at a point of the document: the
// root where there is nothing else.
func (p *Page) under(docX, docY float64) *dom.Node {
	n := p.HitTest(docX, docY)
	if n != nil && n.Type == dom.TypeText {
		n = n.Parent
	}
	if n == nil {
		n = p.Doc.First("html")
	}
	return n
}

// commonAncestor is the innermost element that both a and b are in.
func commonAncestor(a, b *dom.Node) *dom.Node {
	for ; a != nil; a = a.Up() {
		if a.Type != dom.TypeElement {
			continue
		}
		for c := b; c != nil; c = c.Up() {
			if c == a {
				return a
			}
		}
	}
	return nil
}

func isRange(n *dom.Node) bool { return n != nil && n.Tag == "input" && inputType(n) == "range" }

// sliderWay is where the middle of the thumb of a slider is at its least
// value, in the document, and how far it can go.
func (p *Page) sliderWay(n *dom.Node) (from, way float64, ok bool) {
	x, _, w, _, ok := p.Rect(n)
	b := p.boxIndex().Box(n)
	if !ok || b == nil {
		return 0, 0, false
	}
	track, thumb := layout.SliderParts(b)
	way = track.W - thumb.W
	return x + p.scrollX + (w-b.W)/2 + track.X - b.X + thumb.W/2, way, way > 0
}

// thumbWide is how wide the thumb of the slider n is.
func (p *Page) thumbWide(n *dom.Node) float64 {
	b := p.boxIndex().Box(n)
	if b == nil {
		return layout.SliderThumb
	}
	_, thumb := layout.SliderParts(b)
	return thumb.W
}

// grabSlider has the slider n follow the mouse from docX on. Away from its
// thumb, that comes there first.
func (p *Page) grabSlider(n *dom.Node, docX float64) {
	p.press.slider, p.press.before = n, nodeValue(n)
	if from, way, ok := p.sliderWay(n); ok {
		_, part := layout.RangeValue(n)
		if off := docX - (from + part*way); math.Abs(off) <= p.thumbWide(n)/2 {
			p.press.grab = off
		}
	}
	p.slide(docX)
}

// slide moves the slider that is held, if there is one.
func (p *Page) slide(docX float64) {
	n := p.press.slider
	if n == nil {
		return
	}
	if from, way, ok := p.sliderWay(n); ok {
		lo, hi, _ := layout.RangeLimits(n)
		p.setRange(n, lo+(docX-p.press.grab-from)/way*(hi-lo))
	}
}

// setRange gives the slider n the value nearest to v that it can have, and
// reports whether that is another one.
func (p *Page) setRange(n *dom.Node, v float64) bool {
	was := forms.Value(n)
	to := forms.SlidTo(n, v)
	if to == was {
		return false
	}
	n.SetLive("value", to, true)
	p.Changed()
	p.dispatchSimpleEvent(n, "input", true)
	return true
}

// keyRange moves the slider n by a key.
func (p *Page) keyRange(n *dom.Node, ev KeyInputEvent, res *ClickResult) {
	if css.Disabled(n) {
		return
	}
	lo, hi, step := layout.RangeLimits(n)
	if step == 0 {
		step = (hi - lo) / 100
	}
	v, _ := layout.RangeValue(n)
	switch page := max(step, (hi-lo)/10); ev.Key {
	case "ArrowRight", "ArrowUp":
		v += step
	case "ArrowLeft", "ArrowDown":
		v -= step
	case "PageUp":
		v += page
	case "PageDown":
		v -= page
	case "Home":
		v = lo
	case "End":
		v = hi
	default:
		return
	}
	if p.setRange(n, v) {
		p.dispatchSimpleEvent(n, "change", true)
		res.Changed = true
	}
}
