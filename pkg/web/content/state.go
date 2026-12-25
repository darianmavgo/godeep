package content

import (
	"slices"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/paint"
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

// setFocusState is setHover for the focus. It shows (:focus-visible) in a
// field to type in, and where the keyboard put it.
func (p *Page) setFocusState(n *dom.Node) {
	if p.bubble != nil && p.bubble.at != n {
		p.closeBubble()
	}
	var one, shown []*dom.Node
	if n != nil && n.Tag != "iframe" { // which only has it within
		one = []*dom.Node{n}
		if p.saidFocus && p.showFocus || !p.saidFocus && (p.keyFocus || TakesText(n)) {
			shown = one
		}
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
	p.focusShown = p.setState(dom.FocusVisible, p.focusShown, shown)
	p.focusIn = p.setState(dom.FocusWithin, p.focusIn, chain(n))
}

// chain is n and what it is in, out of shadow trees too.
func chain(n *dom.Node) (up []*dom.Node) {
	for n != nil {
		if n.Type == dom.TypeElement {
			up = append(up, n)
		}
		if n.Parent == nil {
			n = n.ShadowHost
		} else {
			n = n.Parent
		}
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
