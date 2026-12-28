package content

import (
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// modal is the dialog that blocks the rest of the page, or nil.
func (p *Page) modal() (top *dom.Node) {
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n.State&dom.Modal != 0 && (top == nil || n.Top > top.Top) {
			top = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
	return top
}

// TakesEscape reports whether Escape closes something of the page: a list, a
// dialog or a popover.
func (p *Page) TakesEscape() bool {
	if p == nil || p.Doc == nil {
		return false
	}
	var over func(*dom.Node) bool
	over = func(n *dom.Node) bool {
		return n.State&(dom.Modal|dom.Popped|dom.Full) != 0 || slices.ContainsFunc(n.Children, over)
	}
	return p.MenuOpen() || over(p.Doc)
}

// keyEscape is what Escape does: scripts hear of it first and may stop it,
// then what is on top closes.
func (p *Page) keyEscape(focused *dom.Node) (res ClickResult) {
	if p.Fullscreen() { // the page doesn't hear of this one
		p.ExitFullscreen()
		return ClickResult{Handled: true, Changed: true, Focus: focused}
	}
	target := focused
	if target == nil {
		target = p.Doc.First("body")
	}
	prevented := p.dispatchKeyEvent(target, "keydown", "Escape", "")
	res.Changed = p.ConsumeDOMChanged()
	if p.consumePending(&res) {
		return res
	}
	switch {
	case prevented:
		res.Handled, res.Focus = true, focused
	case p.escape():
		res.Handled, res.Changed, res.Focus = true, true, focused
	}
	return res
}

// escape closes the dialog or the popover that is on top, if there is one.
func (p *Page) escape() bool {
	if p.Runtime == nil || p.JSDOM == nil {
		return false
	}
	v, _ := p.Runtime.Call("__escape")
	p.ConsumeDOMChanged()
	return v == true
}

// closeByForm closes the dialog around a form whose method is dialog, which is
// all that sending that does.
func (p *Page) closeByForm(form, submitter *dom.Node) bool {
	method := ""
	if submitter != nil {
		method = submitter.Get("formmethod")
	}
	if method == "" {
		method = form.Get("method")
	}
	if !strings.EqualFold(strings.TrimSpace(method), "dialog") {
		return false
	}
	for n := form; n != nil; n = n.Up() {
		if n.Tag != "dialog" || !n.HasAttr("open") {
			continue
		}
		if p.Runtime == nil || p.JSDOM == nil {
			n.RemoveAttr("open")
			p.Changed()
			return true
		}
		id := 0
		if submitter != nil {
			id = p.JSDOM.ID(submitter)
		}
		_, _ = p.Runtime.Call("__closeByForm", p.JSDOM.ID(n), id)
		p.ConsumeDOMChanged()
		break
	}
	return true
}

// Fullscreen reports whether the page wants the whole screen, for an element
// that is still in it.
func (p *Page) Fullscreen() bool {
	if p == nil || !p.full {
		return false
	}
	var full func(*dom.Node) bool
	full = func(n *dom.Node) bool {
		return n.State&dom.Full != 0 || n.ShadowRoot != nil && full(n.ShadowRoot) || slices.ContainsFunc(n.Children, full)
	}
	if !full(p.Doc) {
		p.ExitFullscreen()
	}
	return p.full
}

// ExitFullscreen ends it, as the person or the window does.
func (p *Page) ExitFullscreen() {
	if p == nil || !p.full {
		return
	}
	p.full = false
	p.fullSize = min(p.fullSize, sizeMoving)
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__endFullscreen")
		p.ConsumeDOMChanged()
	}
	p.Changed()
}

// dropFullscreen is ExitFullscreen in the middle of a script, which hears of it
// later.
func (p *Page) dropFullscreen() {
	if !p.full {
		return
	}
	p.full = false
	p.fullSize = min(p.fullSize, sizeMoving)
	p.Runtime.Post(func() { _, _ = p.Runtime.Call("__endFullscreen") })
	p.Changed()
}

// sizeState is what the window says of its size when it changes for the full
// screen. fullscreenchange waits for the last one.
type sizeState int

const (
	sizeUnknown sizeState = iota // it says nothing
	sizeMoving
	sizeSettled
)

// FullSized is told by the window, frame by frame, whether it has the size it
// gets with the page in the full screen, or out of it. A page in a frame is
// told once the one around it has heard of the change.
func (p *Page) FullSized(settled bool) {
	if p == nil {
		return
	}
	p.fullSize = sizeMoving
	if settled {
		p.fullSize = sizeSettled
	}
}

// onFull has the window look at Fullscreen.
func (p *Page) onFull() {
	if p.onUpdate != nil {
		p.onUpdate()
	}
}
