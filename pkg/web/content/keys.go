package content

import (
	"fmt"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// keyTarget is where a key goes: to the focus, or else to the body.
func (p *Page) keyTarget(focused *dom.Node) *dom.Node {
	if focused != nil {
		return focused
	}
	if b := p.Doc.First("body"); b != nil {
		return b
	}
	return p.Doc.First("html")
}

// Typing reports whether what is typed goes into n, or into what has the focus
// in the frame n.
func (p *Page) Typing(n *dom.Node) bool {
	if p == nil || n == nil {
		return false
	}
	if f := p.frames[n]; f != nil && f.page != nil {
		return f.page.Typing(f.focus)
	}
	return TakesText(n)
}

// typesAt is what scripts see as focused before they hear of a key that types; nil if ev isn't one.
func (p *Page) typesAt(ev KeyInputEvent) **dom.Node {
	if !keyMakesPress(ev) || ev.Told || ev.Typed {
		return nil
	}
	n := p.FocusedByScript()
	return &n
}

// typeElsewhere types the key ev in what has the focus now, if scripts that heard of the key moved
// that from was. It reports whether they did.
func (p *Page) typeElsewhere(was *dom.Node, ev KeyInputEvent, res *ClickResult) bool {
	now := p.FocusedByScript()
	if now == was {
		return false
	}
	changed := res.Changed
	if ev.Typed = true; p.Typing(now) {
		*res = p.KeyInput(now, ev)
	} else {
		*res = p.KeyDown(now, ev)
	}
	res.Changed = res.Changed || changed
	if now == nil {
		res.Blur = true
	}
	return true
}

// KeyDown is a key going down when no text field has the focus. Scripts hear
// of it first. Then it works what has the focus, or else ClickResult.Default
// leaves it to the window, to scroll by. KeyUp follows.
func (p *Page) KeyDown(focused *dom.Node, ev KeyInputEvent) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	p.seen.closed = true
	p.keyPressed = nil
	switch ev.Key {
	case "Tab", "Escape":
		return p.KeyInput(focused, ev)
	}
	p.touched()
	if f := p.frames[focused]; f != nil && f.page != nil {
		p.frameResult(focused, f, f.page.KeyDown(f.focus, ev), &res)
		return res
	}
	p.usedHere()
	if p.player != nil && p.keyPlayerMenu(ev, &res) {
		res.Handled, res.Focus = true, focused
		return res
	}
	if p.keyKept(focused, ev, false, &res) {
		return res
	}
	defer p.keyOf(ev)()
	target := p.keyTarget(focused)
	by := p.typesAt(ev)
	stopped := p.dispatchKeyEvent(target, "keydown", ev.Key, ev.Text)
	if by != nil && !stopped && p.PendingPost == nil && p.PendingNav == "" {
		if res.Changed = p.ConsumeDOMChanged(); p.typeElsewhere(*by, ev, &res) {
			return res
		}
	}
	pressStopped := stopped
	link := focused != nil && (focused.Tag == "a" || focused.Tag == "area") && focused.HasAttr("href")
	if !stopped && keyMakesPress(ev) && !(link && ev.Key == "Enter") { // which a link takes at once
		pressStopped = p.dispatchKeyEvent(target, "keypress", ev.Key, ev.Text)
	}
	res.Handled, res.Focus = true, focused
	res.Changed = p.ConsumeDOMChanged() || res.Changed
	if p.consumePending(&res) || stopped {
		return res
	}
	if focused != nil && !isConnected(focused) {
		focused = nil
	}
	switch {
	case ev.Key == "Enter":
		if !pressStopped && !ev.Again {
			p.enterOn(focused, &res)
		}
	case ev.Text == " " && spaceWorks(focused):
		p.keyPressed = focused // the click comes when the key is up again
	case p.keyRadio(focused, ev, &res):
	case p.playView(focused, ev):
	case p.keyPlayer(focused, ev, &res):
	default:
		res.Default = !pressStopped
	}
	return res
}

// Shortcut tells the page of a key that is no typing: one that is held with
// others, or such a key itself. ClickResult.Default is false if a script keeps
// the window from what the key does. KeyUp follows.
func (p *Page) Shortcut(focused *dom.Node, ev KeyInputEvent) (res ClickResult) {
	res.Default = true
	if p == nil || p.Doc == nil {
		return res
	}
	if f := p.frames[focused]; f != nil && f.page != nil {
		p.frameResult(focused, f, f.page.Shortcut(f.focus, ev), &res)
		return res
	}
	defer p.keyOf(ev)()
	res.Default = !p.dispatchKeyEvent(p.keyTarget(focused), "keydown", ev.Key, ev.Text)
	res.Changed = p.ConsumeDOMChanged()
	p.consumePending(&res)
	return res
}

// Clip tells the page of a "copy", a "cut" or a "paste" of text, for one that
// no field takes. text is then what a script has put on the clipboard; stopped
// says that the page wants no more than that.
func (p *Page) Clip(focused *dom.Node, typ, text string) (put string, stopped bool, res ClickResult) {
	if p == nil || p.Doc == nil {
		return "", false, res
	}
	if f := p.frames[focused]; f != nil && f.page != nil {
		put, stopped, in := f.page.Clip(f.focus, typ, text)
		p.frameResult(focused, f, in, &res)
		return put, stopped, res
	}
	put, stopped = p.clipEvent(focused, typ, text)
	res.Changed = p.ConsumeDOMChanged()
	p.consumePending(&res)
	return put, stopped, res
}

func (p *Page) clipEvent(focused *dom.Node, typ, text string) (put string, stopped bool) {
	if p.Runtime == nil || p.JSDOM == nil {
		return "", false
	}
	id := 0
	if focused != nil {
		id = p.JSDOM.ID(focused)
	}
	v, _ := p.Runtime.Call("__userClip", id, typ, text)
	return strings.CutPrefix(fmt.Sprint(v), "own ")
}

// KeyUp is a key going up again.
func (p *Page) KeyUp(focused *dom.Node, ev KeyInputEvent) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	if f := p.frames[focused]; f != nil && f.page != nil {
		p.frameResult(focused, f, f.page.KeyUp(f.focus, ev), &res)
		return res
	}
	if p.keyKept(focused, ev, true, &res) {
		p.keyPressed = nil
		return res
	}
	defer p.keyOf(ev)()
	pressed := p.keyPressed
	p.keyPressed = nil
	stopped := p.dispatchKeyEvent(p.keyTarget(focused), "keyup", ev.Key, ev.Text)
	res.Changed = p.ConsumeDOMChanged()
	if p.consumePending(&res) {
		return res
	}
	if ev.Text == " " && pressed != nil && pressed == focused && !stopped {
		p.clickByKey(focused, &res)
	}
	return res
}

// enterOn is what Enter does to n, which has the focus.
func (p *Page) enterOn(n *dom.Node, res *ClickResult) {
	if n == nil {
		return
	}
	switch n.Tag {
	case "a", "area":
		if n.HasAttr("href") {
			p.clickByKey(n, res)
		}
	case "button", "summary":
		p.clickByKey(n, res)
	case "video", "audio":
		if layout.HasControls(n) {
			p.clickByKey(n, res)
		}
	case "input":
		switch inputType(n) {
		case "checkbox", "radio":
			p.enterForm(n, res)
		default:
			p.clickByKey(n, res)
		}
	}
}

// enterForm is what Enter does in a field of a form: it clicks the form's
// first submit button. A form without one is sent.
func (p *Page) enterForm(n *dom.Node, res *ClickResult) {
	form := associatedForm(p.Doc, n)
	if form == nil {
		return
	}
	var button func(*dom.Node) *dom.Node
	button = func(c *dom.Node) *dom.Node {
		if isSubmit(c) && associatedForm(p.Doc, c) == form {
			return c
		}
		for _, k := range c.Children {
			if b := button(k); b != nil {
				return b
			}
		}
		return nil
	}
	if b := button(p.Doc); b != nil {
		p.commitField(p.entered.n)
		p.clickByKey(b, res)
		if res.Focus == b { // a real click would move it
			res.Focus = n
		}
		return
	}
	p.activateFormSubmit(form, nil, res)
}

func isSubmit(n *dom.Node) bool {
	switch n.Tag {
	case "button":
		t := strings.ToLower(strings.TrimSpace(n.Get("type")))
		return t != "button" && t != "reset"
	case "input":
		t := inputType(n)
		return t == "submit" || t == "image"
	}
	return false
}

// spaceWorks reports whether the space bar works n rather than scrolls.
func spaceWorks(n *dom.Node) bool {
	return n != nil && (n.Tag == "button" || n.Tag == "summary" || n.Tag == "input" || layout.HasControls(n))
}

// keyPlayer handles the keys that seek in a video or sound with controls, and
// set how loud it is.
func (p *Page) keyPlayer(n *dom.Node, ev KeyInputEvent, res *ClickResult) bool {
	switch ev.Key {
	case "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End":
	default:
		return false
	}
	if !layout.HasControls(n) || p.EnsureJS() != nil || p.mediaEls == nil {
		return false
	}
	part := "timeline"
	if ev.Key == "ArrowUp" || ev.Key == "ArrowDown" {
		part = "volume"
	}
	p.tellPlayer(n, "key", part+" "+ev.Key+" 5")
	res.Changed = p.ConsumeDOMChanged() || res.Changed
	p.consumePending(res)
	return true
}

// clickByKey clicks n without a mouse: there is a click event only.
func (p *Page) clickByKey(n *dom.Node, res *ClickResult) {
	if css.Disabled(n) {
		return
	}
	if layout.HasControls(n) {
		if p.EnsureJS() == nil {
			p.usePlayer(playerPart{n, "play"}, res)
		}
		return
	}
	x, y, w, h, _ := p.Rect(n)
	docX, docY := x+w/2+p.scrollX, y+h/2+p.scrollY
	if n.Tag == "input" && inputType(n) == "image" {
		docX, docY = x+p.scrollX, y+p.scrollY // no place in it was clicked
	}
	stopped := false
	if p.Runtime != nil && p.JSDOM != nil {
		v, _ := p.Runtime.Call("__clickByKey", p.JSDOM.ID(n), p.key.held.Shift, p.key.held.Ctrl)
		stopped = v == true
	}
	res.Changed = p.ConsumeDOMChanged() || res.Changed
	if p.consumePending(res) || stopped {
		return
	}
	changed := res.Changed
	*res = p.activate(n, docX, docY, n, false)
	res.Changed = res.Changed || changed
}
