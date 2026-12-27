package css

import (
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// A page that styles its scroll bars with ::-webkit-scrollbar has bars that take
// room, between the border and the padding of a box. Those of the browser's own
// lie over the content.

const (
	barName = "-webkit-scrollbar"
	barWide = 15 // of a bar with nothing said about its width
)

// barParts are the pseudo-elements in one.
var barParts = map[string]bool{barName: true, barName + "-thumb": true, barName + "-track": true, barName + "-track-piece": true,
	barName + "-button": true, barName + "-corner": true, "-webkit-resizer": true}

// barStates are what may be asked of one, after its name.
var barStates = map[string]bool{"horizontal": true, "vertical": true, "enabled": true, "disabled": true, "hover": true, "active": true,
	"decrement": true, "increment": true, "start": true, "end": true, "double-button": true, "single-button": true, "no-button": true,
	"corner-present": true, "window-inactive": true}

// Bars are the scroll bars that a page has styled for an element.
type Bars struct {
	On           bool
	W            float64 // of the upright one
	H            float64 // of the one that lies
	Gutter, Both bool    // scrollbar-gutter: stable, and both-edges
	Plain        bool    // scrollbar-width of the root element has the window's drawn by the browser
}

// barsOf makes the bars of n out of the rules for them that match it. st is its
// style.
func (s *Styler) barsOf(n *dom.Node, st *Style, hits []*crule, rem float64) (b Bars) {
	plain := func(c *crule) bool { // rules for one of them alone, or with nothing in them, don't make any
		return c.r.Sel.PseudoElem == barName && len(c.r.Decls)+len(c.r.Rest) > 0
	}
	scrolls := st.Overflow == "hidden" && st.OverflowX != "clip" && st.OverflowY != "clip" ||
		n.NS == "" && (n.Tag == "html" || n.Tag == "body") // whose bars may be the window's
	root := n.NS == "" && n.Tag == "html"
	if s.rs.bars.count == 0 || s.on.As != nil && s.on.As.Overlay || !scrolls || !root && !slices.ContainsFunc(hits, plain) {
		return b
	}
	said := func(prop string) string {
		v, _, _ := s.declaredValue(n, "", prop)
		return strings.ToLower(strings.TrimSpace(v))
	}
	standard := func(v string) bool {
		switch v {
		case "", "auto", "initial", "unset", "revert", "revert-layer":
			return true
		}
		return false
	}
	if v := said("scrollbar-width"); !standard(v) && v != "inherit" { // those are the browser's own again
		b.Plain = root
		return b
	}
	if !slices.ContainsFunc(hits, plain) {
		return b
	}
	for at := n; at != nil && at.Type == dom.TypeElement; at = at.Above() {
		v, _, ok := s.declaredValue(at, "", "scrollbar-color")
		if v = strings.ToLower(strings.TrimSpace(v)); !ok || v == "inherit" || v == "unset" {
			continue
		}
		if !standard(v) {
			return b
		}
		break
	}
	b.On = true
	for i, way := range [2]string{":vertical", ":horizontal"} {
		var rules []*Rule
		for _, c := range hits {
			if name, ok := strings.CutPrefix(c.r.Sel.PseudoElem, barName); ok && (name == "" || name == way) {
				rules = append(rules, c.r)
			}
		}
		p := computeStyle(n, st, rules, barName, s.on, rem, s.remCache, s.units)
		size := func(l Length) (float64, bool) {
			if l.Unit == UnitAuto || l.ByContent() {
				return 0, false
			}
			v, ok := Resolve(l, p.FontSize, 0)
			return math.Floor(v), ok
		}
		wide, least, most := p.Width, p.MinWidth, p.MaxWidth
		if i == 1 {
			wide, least, most = p.Height, p.MinHeight, p.MaxHeight
		}
		w, ok := size(wide)
		if !ok {
			w = barWide // however far the page is zoomed
		}
		if v, ok := size(most); ok {
			w = min(w, v)
		}
		if v, ok := size(least); ok {
			w = max(w, v)
		}
		if p.Display == "none" {
			w = 0
		}
		if w = max(0, w); i == 0 {
			b.W = w
		} else {
			b.H = w
		}
	}
	v := said("scrollbar-gutter")
	b.Gutter = strings.Contains(v, "stable")
	b.Both = b.Gutter && strings.Contains(v, "both-edges")
	return b
}

// barredAs keeps what Barred made of a style. It is of no use to a copy of that.
type barredAs struct {
	of  *Style
	got [8]*Style
}

// Barred is st for the layout of a box with the bars that the page styled:
// upright and level say which of them an overflow of auto shows now. The border
// is wider by their room. inColumn is that it's an item of a flex box that goes down.
func (st *Style) Barred(upright, level, inColumn bool) *Style {
	if !st.Bars.On {
		return st
	}
	upright = st.OverflowY == "scroll" || st.OverflowY == "auto" && upright
	level = st.OverflowX == "scroll" || st.OverflowX == "auto" && level
	var room [4]float64
	near, far := 1, 3
	if st.RTL {
		near, far = 3, 1
	}
	if upright || st.Bars.Gutter {
		room[near] = st.Bars.W
	}
	if st.Bars.Both {
		room[far] = st.Bars.W
	}
	if level {
		room[2] = st.Bars.H
	}
	if room == [4]float64{} {
		return st
	}
	key := 0
	for i, on := range [3]bool{upright, level, inColumn} {
		if on {
			key |= 1 << i
		}
	}
	if st.barred == nil || st.barred.of != st {
		st.barred = &barredAs{of: st}
	}
	if is := st.barred.got[key]; is != nil {
		return is
	}
	cp := *st
	cp.Bars, cp.Unbarred = Bars{}, st
	// A box is not made larger by them.
	for _, side := range [2]struct {
		size Length
		a, b int
	}{{st.Width, 1, 3}, {st.Height, 0, 2}} {
		if side.size.Unit != UnitPx {
			continue
		}
		left := side.size.Value
		if st.BoxSizing == "border-box" {
			left -= st.BorderWidth[side.a] + st.BorderWidth[side.b]
		}
		for _, i := range [2]int{side.a, side.b} {
			room[i] = min(room[i], max(0, left))
			left -= room[i]
		}
	}
	for i := range room {
		cp.BorderWidth[i] += room[i]
	}
	cp.BarRoom = room
	if st.BoxSizing != "border-box" {
		basis := room[1] + room[3]
		if inColumn {
			basis = room[0] + room[2]
		}
		for _, l := range []*Length{&cp.Width, &cp.MinWidth, &cp.MaxWidth} {
			*l = l.less(room[1] + room[3])
		}
		for _, l := range []*Length{&cp.Height, &cp.MinHeight, &cp.MaxHeight} {
			*l = l.less(room[0] + room[2])
		}
		cp.FlexBasis = cp.FlexBasis.less(basis)
	}
	st.barred.got[key] = &cp
	return &cp
}

// less is l without px, but at least 0.
func (l Length) less(px float64) Length {
	switch {
	case px == 0 || l.Unit == UnitAuto || l.ByContent():
	case l.Unit == UnitPx:
		l.Value = max(0, l.Value-px)
	case l.Unit == UnitPercent, l.Unit == UnitCalc:
		l = Length{Unit: UnitCalc, Expr: "calc(" + l.expr() + " - " + cssPx(px) + ")", Floor: true}
	}
	return l
}
