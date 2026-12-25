package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Scroll bars that the page styled take room, as a border would (css.Bars).
// Whether one of overflow: auto is needed shows only when all is laid out. So
// the page is laid out again if it is, with the bars that it had as a start.

// barred is st with the room of the bars that n has.
func (e *engine) barred(n *dom.Node, st *css.Style) *css.Style {
	switch {
	case n.Tag == "fieldset" || st.Display == "inline" || st.Display == "contents" || st.Display == "none" || n.Tag == "html" && n.NS == "":
		return st
	case n.Tag == "body" && n.NS == "" && n.Parent != nil && n.Parent.Tag == "html": // its bars may be the window's
		if up := e.styles[n.Parent]; up == nil || up.Overflow == "" || up.Overflow == "visible" {
			return st
		}
	}
	inColumn := false
	if n.Parent != nil {
		if up := e.styles[n.Parent]; up != nil && (up.Display == "flex" || up.Display == "inline-flex") {
			inColumn = up.FlexDirection == "column" || up.FlexDirection == "column-reverse"
		}
	}
	if st.Overflow != "hidden" {
		return st
	}
	return st.Barred(n.UprightBar, n.LevelBar, inColumn)
}

// barsChange notes which of the bars in b that overflow: auto may show are
// needed, and reports whether those are others than it was laid out with. A bar
// goes only if gone is set: else two layouts could each ask for the other.
func (b *Box) barsChange(gone bool) (changed bool) {
	b.each(func(b *Box) bool {
		if b.Style == nil || b.Anon || b.Node == nil || b.Node.NS == "" && (b.Node.Tag == "html" || b.Node.Tag == "body" && !b.scrollport()) {
			return true // windowChange sees to those of the window
		}
		st := b.Style
		if st.Unbarred != nil {
			st = st.Unbarred
		}
		if !st.Bars.On {
			return true
		}
		var over [2]float64
		if b.scrollport() && (st.Bars.W > 0 || st.Bars.H > 0) {
			over[0], over[1] = b.ScrollRange()
		}
		see := func(has *bool, needs bool) {
			if *has != needs && (needs || gone) {
				*has, changed = needs, true
			}
		}
		see(&b.Node.LevelBar, st.OverflowX == "auto" && st.Bars.H > 0 && over[0] > 0)
		see(&b.Node.UprightBar, st.OverflowY == "auto" && st.Bars.W > 0 && over[1] > 0)
		return true
	})
	return changed
}

// unbar gives the boxes in b their own styles back.
func (b *Box) unbar() {
	b.each(func(b *Box) bool {
		if b.Style != nil && b.Style.Unbarred != nil {
			b.Bar, b.Style = b.Style.BarRoom, b.Style.Unbarred
		}
		return true
	})
}

// Line is how wide the border of b is that is drawn.
func (b *Box) Line() (w [4]float64) {
	for i := range w {
		w[i] = b.BorderW[i] - b.Bar[i]
	}
	return w
}

// windowBars are the bars that the page styled for the window that shows it:
// those of its body, or else of its root element el. over is what becomes of
// what doesn't fit in the window, across and down.
func (e *engine) windowBars(el *dom.Node) (bars css.Bars, over [2]string) {
	root := e.styles[el]
	if root == nil || root.Bars.Plain || el.Tag != "html" || el.NS != "" {
		return bars, over
	}
	st := root
	bars = root.Bars
	if body := el.First("body"); body != nil && body.Parent == el && e.styles[body] != nil {
		if in := e.styles[body]; in.Bars.On {
			bars = in.Bars
		}
		if root.Overflow == "" || root.Overflow == "visible" {
			st = e.styles[body]
		}
	}
	over = [2]string{st.OverflowX, st.OverflowY}
	for i, v := range over {
		switch v {
		case "", "visible":
			over[i] = "auto"
		case "clip":
			over[i] = "hidden"
		}
	}
	return bars, over
}

// windowRoom is what the bars of the window take of it now.
func (e *engine) windowRoom(el *dom.Node) (w, h float64) {
	bars, over := e.windowBars(el)
	if !bars.On {
		return 0, 0
	}
	if over[1] == "scroll" || over[1] == "auto" && el.UprightBar {
		w = bars.W
	}
	if over[0] == "scroll" || over[0] == "auto" && el.LevelBar {
		h = bars.H
	}
	return min(w, e.windowW), min(h, max(0, e.windowH))
}

// leave takes the bars of the window from what e lays out in.
func (e *engine) leave(barW, barH float64) {
	e.windowW, e.windowH = max(0, e.windowW-barW), max(0, e.windowH-barH)
	e.posCB[2], e.posCB[3] = max(1, e.posCB[2]-barW), max(0, e.posCB[3]-barH)
}

// windowChange is barsChange for the bars of the window, which leave w and h
// of it for the page b.
func (e *engine) windowChange(b *Box, w, h float64, gone bool) (changed bool) {
	el := b.Node
	bars, over := e.windowBars(el)
	if !bars.On {
		return false
	}
	wide, high := b.scrollSize()
	see := func(has *bool, needs bool) {
		if *has != needs && (needs || gone) {
			*has, changed = needs, true
		}
	}
	see(&el.LevelBar, over[0] == "auto" && bars.H > 0 && b.X+wide >= w+1)
	see(&el.UprightBar, over[1] == "auto" && bars.W > 0 && h > 0 && b.Y+high >= h+1)
	return changed
}
