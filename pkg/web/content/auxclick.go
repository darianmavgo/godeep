package content

import (
	"encoding/json"

	"github.com/darianmavgo/gomium/web/dom"
)

// The other buttons of the mouse, numbered as in a page's events.
const (
	MiddleButton = 1
	RightButton  = 2
)

// otherInit is mouseInitJSON for another button than the primary one.
func (p *Page) otherInit(target *dom.Node, docX, docY float64, button int, down bool, detail int) string {
	buttons, pressure := 0, 0.0
	if down {
		buttons, pressure = map[int]int{MiddleButton: 4, RightButton: 2}[button], 0.5
	}
	m := p.mouseInit(target, docX, docY, buttons, detail, pressure)
	m["button"], m["which"] = button, button+1
	b, _ := json.Marshal(m)
	return string(b)
}

// menuButton is the button that contextmenu tells of: none on an emulated device.
func menuButton(none bool) int {
	if none {
		return -1
	}
	return RightButton
}

// PressOther handles the middle or the right button going down. It moves the
// focus, but works no control.
func (p *Page) PressOther(docX, docY float64, button int, currentFocus *dom.Node) (res ClickResult) {
	if p.touches() {
		if button != RightButton {
			return res
		}
		defer p.mute(2)()
	}
	if p == nil || p.Doc == nil || p.press.held {
		return res
	}
	p.other = press{}
	p.touched()
	if p.LayoutBox(p.viewportW, currentFocus) == nil || p.MenuOpen() {
		return res
	}
	if n, f, x, y := p.frameAt(docX, docY); f != nil {
		p.other = press{held: true, frame: f, in: n, dx: docX - x, dy: docY - y}
		return p.inFrame(p.other, currentFocus, func() ClickResult {
			f.page.Held = p.Held
			return f.page.PressOther(x, y, button, f.focus)
		})
	}
	p.usedHere()
	target := p.under(docX, docY)
	if target == nil {
		return res
	}
	p.other = press{held: true, target: target}
	p.ring.keys = false
	if p.Runtime != nil && p.JSDOM != nil {
		p.MouseMove(docX, docY)
		v, _ := p.Runtime.Call("__interactDown", p.JSDOM.ID(target), p.otherInit(target, docX, docY, button, true, 0), p.otherInit(target, docX, docY, button, true, 1))
		p.other.downPrevented = v == true
	}
	res.Changed = p.ConsumeDOMChanged()
	if p.consumePending(&res) || p.other.downPrevented {
		return res
	}
	p.taken()
	if button == RightButton && p.pressSelected(target, docX, docY) {
		res.Changed = true
	}
	host := EditHost(target)
	for cur := target; cur != nil; cur = cur.Above() {
		if cur == host || takesFocus(cur) && (host == nil || cur.Tag == "button") {
			if cur != currentFocus {
				p.dispatchFocus(currentFocus, cur)
				res.Changed = true
			}
			res.Focus = cur
			return res
		}
	}
	if currentFocus != nil {
		p.dispatchFocus(currentFocus, nil)
		res.Blur, res.Changed = true, true
	}
	return res
}

// CancelOther forgets that the button is down.
func (p *Page) CancelOther() {
	if p == nil || !p.other.held {
		return
	}
	was := p.other
	p.other = press{}
	if was.frame != nil {
		was.frame.page.CancelOther()
	} else if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__interactCancel", p.JSDOM.ID(was.target))
	}
}

// ReleaseOther handles that button coming up. The middle one opens a link, and
// ClickResult.Navigate is then for a tab of its own. The right one opens the
// browser's menu, unless a script prevents that.
func (p *Page) ReleaseOther(docX, docY float64, button int, currentFocus *dom.Node) (res ClickResult) {
	if p.touches() {
		if button != RightButton {
			return res
		}
		defer p.mute(2)()
	}
	if p == nil || p.Doc == nil || !p.other.held {
		return res
	}
	was := p.other
	p.other = press{}
	if f := was.frame; f != nil {
		if f.page == nil {
			return res
		}
		return p.inFrame(was, currentFocus, func() ClickResult {
			f.page.Held = p.Held
			return f.page.ReleaseOther(docX-was.dx, docY-was.dy, button, f.focus)
		})
	}
	scripts := p.Runtime != nil && p.JSDOM != nil
	if scripts {
		p.MouseMove(docX, docY)
	}
	target := p.under(docX, docY)
	clicked := commonAncestor(was.target, target)
	prevented, menu := false, button == RightButton && target != nil
	if scripts {
		id := 0
		if target != nil {
			id = p.JSDOM.ID(target)
		}
		v, _ := p.Runtime.Call("__interactUp", id, p.otherInit(target, docX, docY, button, false, 0), p.otherInit(target, docX, docY, button, false, 1))
		if n := toIntAny(v); n != 0 { // it had captured the mouse
			clicked = p.JSDOM.Node(n)
		}
		if clicked != nil {
			v, _ := p.Runtime.Call("__interactOther", p.JSDOM.ID(clicked), "auxclick", p.otherInit(clicked, docX, docY, button, false, 1))
			prevented = v == true
		}
		if button == RightButton && target != nil {
			v, _ := p.Runtime.Call("__interactOther", p.JSDOM.ID(target), "contextmenu", p.otherInit(target, docX, docY, menuButton(p.touches()), false, 0))
			menu = v != true
		}
	}
	res.Handled, res.Changed = true, p.ConsumeDOMChanged()
	if p.consumePending(&res) {
		return res
	}
	if menu {
		res.Menu = p.contextMenu(target, docX, docY)
	}
	if prevented || button != MiddleButton {
		return res
	}
	for cur := clicked; cur != nil; cur = cur.Above() {
		if cur.Type == dom.TypeElement && cur.Tag == "a" && cur.Get("href") != "" && EditHost(cur) == nil {
			if to, err := p.Resolve(cur.Get("href")); err == nil && !isJavaScript(cur.Get("href")) {
				p.tellElsewhere(to, true)
				res.Navigate, res.From = to, p.Referral(to, cur)
			}
			break
		}
	}
	return res
}
