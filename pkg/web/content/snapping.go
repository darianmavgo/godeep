package content

import (
	"math"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/snap"
)

// snapping is a box, or the document for the window, that comes to rest where
// scroll-snap-type and what is in it say.
type snapping struct {
	snap.Box
	late bool // it was scrolling as the layout changed

	// What the last events said is snapped to. nil before the first.
	changing, change *[2]*dom.Node
}

// snapEvent is a "scrollsnapchange" or a "scrollsnapchanging" that is due.
type snapEvent struct {
	of     *dom.Node
	kind   string
	target [2]*dom.Node // on x and y
}

// findSnapping brings what snaps up to date after a layout, and snaps again
// what has changed.
func (p *Page) findSnapping() {
	s := &p.scroll
	if s.resnaps {
		return
	}
	all := layout.Snappers(p.lastBox)
	if len(all) == 0 && len(s.snaps) == 0 {
		return
	}
	s.resnaps = true
	defer func() { s.resnaps = false }()
	is := make(map[*dom.Node]*snapping, len(all))
	for _, sn := range all {
		n, b := p.Doc, sn.Box
		if b != nil {
			n = b.Node
		}
		w, h, _, _ := p.Viewport()
		now := snap.Box{Rect: sn.Shows(w, h), Areas: sn.Areas}
		now.Axes[0], now.Axes[1], now.Pair = sn.Style.SnapType.Axes()
		if b != nil {
			now.Least, now.Most = b.ScrollLimits()
		} else {
			ew, eh, _ := p.boxIndex().ScrollSize(p.Doc.First("html"))
			now.Most = [2]float64{max(0, ew-w), max(0, eh-h)}
		}
		if now.Loose = sn.Style.SnapType.Loose; now.Loose {
			now.Near = [2]float64{(now.Rect[2] - now.Rect[0]) / 3, (now.Rect[3] - now.Rect[1]) / 3}
		}
		old := s.snaps[n]
		if old == nil {
			old = &snapping{}
			is[n] = old
		} else {
			is[n] = old
			for i, t := range old.Target {
				if t != nil && slices.ContainsFunc(now.Areas, func(a snap.Area) bool { return a.Node == t }) {
					now.Target[i] = t
				}
			}
			if sameSnapping(&old.Box, &now) {
				continue
			}
		}
		old.Box = now
		old.late = true
	}
	for n, old := range s.snaps {
		if is[n] == nil && old.change != nil && *old.change != [2]*dom.Node{} {
			s.snapped = append(s.snapped, snapEvent{of: n, kind: "scrollsnapchange"})
		}
	}
	s.snaps = is
	for n, sn := range is {
		if sn.late && p.glideOf(n) == nil && !p.byHand(n) {
			p.snapAgain(n, sn)
		}
	}
}

// byHand reports whether the user is scrolling n.
func (p *Page) byHand(n *dom.Node) bool {
	return slices.ContainsFunc(p.scroll.ends, func(e scrollEnd) bool { return e.of == n && e.hand })
}

func sameSnapping(a, b *snap.Box) bool {
	return a.Axes == b.Axes && a.Pair == b.Pair && a.Loose == b.Loose && a.Rect == b.Rect && a.Least == b.Least && a.Most == b.Most && a.Target == b.Target &&
		slices.EqualFunc(a.Areas, b.Areas, func(x, y snap.Area) bool { x.Focus = y.Focus; return x == y })
}

// restOf is where w comes to rest in n.
func (p *Page) restOf(sn *snapping, w snap.Way) (at [2]float64, target [2]*dom.Node, ok bool) {
	for i := range sn.Areas {
		sn.Areas[i].Focus = slices.Contains(p.focusIn, sn.Areas[i].Node)
	}
	sn.Aimed = nil
	if len(p.targeted) > 0 {
		sn.Aimed = p.targeted[0]
	}
	at, target, ok = sn.Find(w)
	return [2]float64{p.whole(at[0]), p.whole(at[1])}, target, ok
}

// whole is the scroll position nearest to v that there is: one of whole pixels
// of the screen.
func (p *Page) whole(v float64) float64 {
	by := p.PixelRatio()
	return math.Round(v*by) / by
}

// snapAgain keeps n at what it is snapped to after a layout.
func (p *Page) snapAgain(n *dom.Node, sn *snapping) {
	sn.late = false
	at, _, ok := p.scrolledTo(n)
	if !ok {
		return
	}
	to, target, ok := p.restOf(sn, snap.Stay(at))
	was := sn.Target
	sn.Target = target
	if ok {
		if sn.changing == nil {
			sn.changing = &target
		}
		if to != at {
			of := n
			if n == p.Doc {
				of = p.Doc.First("html")
			}
			if was == target || p.ComputedStyle(of, "scroll-behavior") != "smooth" || !p.Glide(n, to[0], to[1]) {
				p.jump(n, to)
			} else {
				return // it isn't there yet
			}
		}
	}
	p.tellSnapped(n, sn)
}

// jump scrolls n, a box or the document, at once.
func (p *Page) jump(n *dom.Node, to [2]float64) {
	if n == p.Doc {
		p.ScrollTo(to[0], to[1])
		p.scroll.asked = &[2]float64{p.scrollX, p.scrollY}
	} else if p.scrollBox(n, to[0], to[1]) {
		p.frameDirty = true
	}
	p.scroll.jumps = append(p.scroll.jumps, n)
}

// tellSnapping has the event "scrollsnapchanging" come if what a scroll of n
// goes to is another than it was.
func (p *Page) tellSnapping(n *dom.Node, sn *snapping, target [2]*dom.Node) {
	if sn.changing == nil || *sn.changing != target {
		sn.changing = &target
		p.scroll.snapped = append(p.scroll.snapped, snapEvent{n, "scrollsnapchanging", target})
	}
}

// tellSnapped has the event "scrollsnapchange" come if n is snapped to
// something else than it was.
func (p *Page) tellSnapped(n *dom.Node, sn *snapping) {
	target := sn.Target
	p.tellSnapping(n, sn, target)
	if sn.change == nil || *sn.change != target {
		sn.change = &target
		p.scroll.snapped = append(p.scroll.snapped, snapEvent{n, "scrollsnapchange", target})
	}
}

// Snapped is where a script's scroll of n, a box or the document, to x, y comes
// to rest. how has the ways that the script names, x and y, or it is "by" for
// one from where n is.
func (p *Page) Snapped(n *dom.Node, how string, x, y float64) (float64, float64) {
	p.boxIndex()
	sn := p.scroll.snaps[n]
	if sn == nil || math.IsNaN(x) || math.IsNaN(y) {
		return p.whole(x), p.whole(y)
	}
	way := snap.To([2]float64{x, y}, [2]bool{how == "x" || how == "xy", how == "y" || how == "xy"})
	if how == "by" {
		at, _, _ := p.scrolledTo(n)
		way = snap.By(at, [2]float64{x - at[0], y - at[1]})
	}
	at, target, ok := p.restOf(sn, way)
	sn.Target = target
	p.tellSnapping(n, sn, target)
	if !ok {
		return p.whole(x), p.whole(y)
	}
	return at[0], at[1]
}

// Nudged notes that the user scrolls n, nil for the window, on by a step of the
// wheel or a key: it goes on to the next place to rest that way.
func (p *Page) Nudged(n *dom.Node, dx, dy float64) {
	if p == nil || len(p.scroll.snaps) == 0 {
		return
	}
	if n == nil {
		n = p.Doc
	}
	p.scroll.nudged, p.scroll.nudge = n, [2]float64{dx, dy}
}

// handWay is how the user has scrolled n.
func (p *Page) handWay(n *dom.Node, at [2]float64) snap.Way {
	if s := &p.scroll; s.nudged == n && s.nudge != [2]float64{} && !math.IsInf(s.nudge[0]+s.nudge[1], 0) {
		w := snap.Toward(at, s.nudge)
		w.Fine = true
		return w
	}
	return snap.To(at, [2]bool{true, true})
}

// letGo snaps n after the user has scrolled it. It reports whether n goes on.
func (p *Page) letGo(n *dom.Node) bool {
	sn := p.scroll.snaps[n]
	if sn == nil {
		return false
	}
	at, _, ok := p.scrolledTo(n)
	if !ok {
		return false
	}
	to, target, ok := p.restOf(sn, p.handWay(n, at))
	if p.scroll.nudged == n {
		p.scroll.nudged = nil
	}
	sn.Target = target
	p.tellSnapping(n, sn, target)
	if !ok || math.Abs(to[0]-at[0]) < 1 && math.Abs(to[1]-at[1]) < 1 {
		return false
	}
	if !p.Glide(n, to[0], to[1]) {
		p.jump(n, to)
	}
	return true
}

// sendSnapEvents sends the events that are due.
func (p *Page) sendSnapEvents() {
	due := p.scroll.snapped
	p.scroll.snapped = nil
	if p.Runtime == nil {
		return
	}
	for _, e := range due {
		var id [2]int
		for i, n := range e.target {
			for n != nil && n.Type == dom.TypeElement && len(n.Tag) > 2 && n.Tag[:2] == "::" { // what it is of
				n = n.Parent
			}
			if n != nil {
				id[i] = p.JSDOM.ID(n)
			}
		}
		_, _ = p.Runtime.Call("__snapEvent", p.JSDOM.ID(e.of), e.kind, id[1], id[0], e.of == p.Doc)
	}
}

// ScrollRoom is the scroll-margin of n or, with in set, its scroll-padding, in
// pixels from the top on. n is the root element for the window.
func (p *Page) ScrollRoom(n *dom.Node, in bool) (px [4]float64) {
	ix := p.boxIndex()
	st := p.Styles[n]
	if st == nil {
		return px
	}
	four, w, h := &st.ScrollMargin, 0.0, 0.0
	if in {
		four = &st.ScrollPad
		if b := ix.Box(n); n == p.Doc.First("html") {
			w, h, _, _ = p.Viewport()
		} else if b != nil {
			w, h = b.W-b.BorderW[1]-b.BorderW[3], b.H-b.BorderW[0]-b.BorderW[2]
		}
	}
	if *four == [4]css.Length{} {
		return px
	}
	return layout.ScrollEdges(st, four, w, h)
}

// maySnap reports whether a layout could move something to where it snaps.
func (p *Page) maySnap() bool {
	if p.styler == nil || !p.styler.Snaps() {
		if !p.sheets.checked {
			p.checkSheets()
		}
		if p.styler == nil || p.sheets.dirty {
			p.loadSheets()
		}
	}
	return p.styler.Snaps()
}

// SettleWindow has the window where it is after a layout, if that can matter.
func (p *Page) SettleWindow() {
	if p.scroll.resnaps || !p.boxDirty && !p.stylesDirty && p.lastBox != nil {
		return
	}
	root := p.Doc.First("html")
	if p.onDevice() && p.emu.Mobile { // which shows as much as there is
		p.ensureBox()
		return
	}
	if p.scroll.snaps[p.Doc] != nil || p.lastBox == nil && p.maySnap() || root != nil && strings.Contains(root.Attr["style"], "scroll-snap") {
		p.ensureBox()
	}
}

// Snaps reports whether scrolling in n, a box or the document, snaps.
func (p *Page) Snaps(n *dom.Node) bool { return p.scroll.snaps[n] != nil }

// chosenBy notes that a script or the user scrolls n, a box or the document: it
// isn't for scroll-initial-target any more to say where it is.
func (p *Page) chosenBy(n *dom.Node) {
	if p.scroll.chosen[n] {
		return
	}
	if p.scroll.chosen == nil {
		p.scroll.chosen = map[*dom.Node]bool{}
	}
	p.scroll.chosen[n] = true
}

// showFirst scrolls to what has scroll-initial-target.
func (p *Page) showFirst() {
	s := &p.scroll
	if s.resnaps || !p.styler.Snaps() {
		return
	}
	s.resnaps = true
	defer func() { s.resnaps = false }()
	for _, f := range layout.Firsts(p.lastBox) {
		in, n := p.Doc, f.Of.Node
		root := p.Doc.First("html")
		scroller := root
		if f.In != nil {
			in, scroller = f.In.Node, f.In.Node
		}
		if s.chosen[in] || scroller == nil || p.glideOf(in) != nil {
			continue
		}
		at, can, ok := p.scrolledTo(in)
		x, y, w, h, okN := p.Rect(n)
		if !ok || !okN {
			continue
		}
		vw, vh, _, _ := p.Viewport()
		see := [4]float64{0, 0, vw, vh} // left, top, right, bottom
		if b := f.In; b != nil {
			bx, by, _, _, _ := p.Rect(in)
			see = [4]float64{bx + b.BorderW[3], by + b.BorderW[0], bx + b.W - b.BorderW[1], by + b.H - b.BorderW[2]}
		}
		room, pad := p.ScrollRoom(n, false), p.ScrollRoom(scroller, true)
		it := [4]float64{x - room[3], y - room[0], x + w + room[1], y + h + room[2]}
		see = [4]float64{see[0] + pad[3], see[1] + pad[0], see[2] - pad[1], see[3] - pad[2]}
		to := at
		for i := range to {
			switch f.Of.Style.SnapAlign[1-i] {
			case snap.Center:
				to[i] += (it[i] + it[i+2] - see[i] - see[i+2]) / 2
			case snap.End:
				to[i] += it[i+2] - see[i+2]
			default:
				to[i] += it[i] - see[i]
			}
			to[i] = p.whole(max(can[0][i], min(to[i], can[1][i])))
		}
		if to != at {
			p.jump(in, to)
		}
	}
}
