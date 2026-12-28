package content

import (
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/paint"
)

// setHover tells the styles which element the mouse is over: it and what it
// is in match :hover. nil is none.
func (p *Page) setHover(n *dom.Node) { p.hovered = p.setState(dom.Hover, p.hovered, p.pointedAlong(n)) }

// setActive is setHover for what the mouse button is held on.
func (p *Page) setActive(n *dom.Node) {
	p.pressed = p.setState(dom.Active, p.pressed, p.pointedAlong(n))
}

// pointedAlong is chain with the fields of the labels in it, which look as if
// the mouse were on them.
func (p *Page) pointedAlong(n *dom.Node) []*dom.Node {
	up := chain(n)
	for _, l := range up {
		if l.Tag == "label" {
			if to := p.labelTarget(l); to != nil && !slices.Contains(up, to) {
				up = append(up, to)
			}
		}
	}
	return up
}

// focusRing is what decides whether the focus shows (:focus-visible).
type focusRing struct {
	keys  bool // a key has been pressed since the mouse moved the focus
	mouse bool // the person's last way to move it was the mouse
	said  bool // the script that moved it said
	shown bool // whether it shows
}

// setFocusState is setHover for the focus.
func (p *Page) setFocusState(n *dom.Node) {
	if p.bubble != nil && p.bubble.at != n {
		p.closeBubble()
	}
	if p.focusAt = n; p.unfocused { // nothing shows it then
		n = nil
	}
	var one []*dom.Node
	if n != nil && n.Tag != "iframe" { // which only has it within
		one = []*dom.Node{n}
	}
	// So do the hosts of the shadow trees that it is in.
	on := one
	for up := n; up != nil && one != nil; {
		if up.Parent == nil && up.ShadowHost != nil {
			on, up = append(on, up.ShadowHost), up.ShadowHost
		} else {
			up = up.Parent
		}
	}
	p.focusOn = p.setState(dom.Focus, p.focusOn, on)
	p.showFocus()
	p.focusIn = p.setState(dom.FocusWithin, p.focusIn, chain(n))
}

// SetFocused tells the page whether the keyboard is with it, or with another
// window or the developer tools. Its active element stays what it is.
func (p *Page) SetFocused(focused bool) {
	p.keysAway = !focused
	focused = focused || p.emu.Emulation != nil && p.emu.Focus
	if p.unfocused == !focused {
		return
	}
	p.unfocused = !focused
	p.setFocusState(p.focusAt)
	for _, f := range p.frames {
		if f.page != nil {
			f.page.SetFocused(focused)
		}
	}
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__pageFocus", focused, true)
	}
}

// showFocus has the focus show as Chromium does (SelectorChecker::
// MatchesFocusVisiblePseudoClass): in a field to type in, where the mouse didn't
// put it, after a key, and as a script asks.
func (p *Page) showFocus() {
	var shown []*dom.Node
	r := p.ring
	for _, n := range p.focusOn[:min(1, len(p.focusOn))] { // not the hosts
		if r.said && r.shown || !r.said && (r.keys || !r.mouse || TakesText(n)) {
			shown = append(shown, n)
		}
	}
	p.focusShown = p.setState(dom.FocusVisible, p.focusShown, shown)
}

// userFocus notes that the person moves the focus, with the mouse unless a key
// was the last thing.
func (p *Page) userFocus() { p.ring.mouse, p.ring.said = !p.ring.keys, false }

// keyed notes that a key was pressed, which shows where the focus is.
func (p *Page) keyed(ev KeyInputEvent) {
	if h := ev.Held; !p.ring.keys && !h.Ctrl && !h.Alt && !h.Meta && !ev.Word {
		p.ring.keys = true
		p.showFocus()
	}
}

// chain is n and what it is in, out of shadow trees too.
func chain(n *dom.Node) (up []*dom.Node) {
	for n != nil {
		if n.Type == dom.TypeElement {
			up = append(up, n)
		}
		n = n.Above()
	}
	return up
}

func (p *Page) setState(s dom.State, was, is []*dom.Node) []*dom.Node {
	changed := false
	set := func(n *dom.Node, to dom.State) {
		if n.State&s == to {
			return
		}
		n.State = n.State&^s | to
		if p.styler != nil && p.styler.Uses(s) {
			n.MarkStyle(dom.StyleAttr)
			changed = true
		}
		if s&(dom.Hover|dom.Active) != 0 && paint.Shades(n, p.Styles[n]) && !p.boxDirty && !p.frameDirty && !p.redrawn(n) {
			p.frameDirty = true
		}
	}
	for _, n := range was {
		if !slices.Contains(is, n) {
			set(n, 0)
		}
	}
	for _, n := range is {
		set(n, s)
	}
	if changed && !p.stylesDirty && p.Doc != nil {
		p.RefreshStyles() // which says if there is anything to paint
	}
	return is
}

// MouseLeave tells the page that the mouse is no longer over it. It reports
// whether that changed anything.
func (p *Page) MouseLeave() bool {
	if p == nil || p.Doc == nil {
		return false
	}
	if p.dragging != nil {
		return false // it goes on when the mouse is back
	}
	old := p.pointer.hover
	p.pointer.hover, p.pointer.out = nil, true
	p.leaveFrame(old, nil)
	p.setHover(nil)
	p.hoverPlayer(nil, 0, 0)
	if old != nil && p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__interactHover", p.JSDOM.ID(old), 0, p.mouseInitJSON(old, p.pointer.x, p.pointer.y, 0, 0, 0))
	}
	return p.ConsumeDOMChanged()
}
