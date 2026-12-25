package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// highAround is the height that a height of n in percent is a part of, as far as
// it follows from the styles of the boxes around n, for what asks for widths
// before there are boxes; else it is less than 0.
func (e *engine) highAround(n *dom.Node) float64 {
	p := parent(n)
	for p != nil && p.Type == dom.TypeElement {
		if d := e.style(p).Display; d != "contents" && d != "inline" {
			break
		}
		p = parent(p)
	}
	return e.highIn(p)
}

// highIn is the height of the content of p, if that follows from styles.
func (e *engine) highIn(p *dom.Node) float64 {
	if p == nil || p.Type != dom.TypeElement {
		if p != nil && p == e.doc && e.windowH > 0 {
			return e.windowH
		}
		return -1
	}
	st := e.style(p)
	if st.Height.ByContent() {
		return -1
	}
	pad := resolveSides(st.Padding, st.FontSize, 0)
	edges := pad[0] + pad[2] + st.BorderWidth[0] + st.BorderWidth[2]
	h := -1.0
	room, asked := -1.0, false
	around := func() float64 {
		if !asked {
			asked = true
			if outOfFlow(st) {
				room = e.highPlaced(p, st)
			} else {
				room = e.highAround(p)
			}
		}
		return room
	}
	// length is l as a height of the content.
	length := func(l css.Length) (float64, bool) {
		if l.Unit == css.UnitAuto || l.ByContent() || l.OfRoom() && around() < 0 {
			return 0, false
		}
		v, ok := css.Resolve(l, st.FontSize, room)
		if st.BoxSizing == "border-box" {
			v -= edges
		}
		return max(0, v), ok
	}
	if st.Height.Unit != css.UnitAuto {
		v, ok := length(st.Height)
		if !ok {
			return -1
		}
		h = v
	} else if h = e.highInRow(p, st, edges); h < 0 {
		return -1
	}
	if v, ok := length(st.MaxHeight); ok {
		h = min(h, v)
	}
	if v, ok := length(st.MinHeight); ok {
		h = max(h, v)
	}
	return h
}

// highPlaced is the height of the box that p, which is out of the flow, is
// placed in.
func (e *engine) highPlaced(p *dom.Node, st *css.Style) float64 {
	for a := parent(p); a != nil && a.Type == dom.TypeElement; a = parent(a) {
		as := e.style(a)
		if st.Position == "fixed" && !holdsFixed(as) || !holdsAbsolute(as) {
			continue
		}
		h := e.highIn(a)
		if h < 0 || as.Display == "inline" {
			return -1
		}
		pad := resolveSides(as.Padding, as.FontSize, 0)
		return h + pad[0] + pad[2]
	}
	if e.windowH > 0 {
		return e.windowH
	}
	return -1
}

// highInRow is the height of the content of p if it is an item that is
// stretched to the known height of a flex box of one row.
func (e *engine) highInRow(p *dom.Node, st *css.Style, edges float64) float64 {
	row := parent(p)
	if row == nil || row.Type != dom.TypeElement || outOfFlow(st) {
		return -1
	}
	rs := e.style(row)
	if !strings.HasSuffix(rs.Display, "flex") || strings.HasPrefix(rs.FlexDirection, "column") || strings.HasPrefix(rs.FlexWrap, "wrap") {
		return -1
	}
	align := rs.AlignItems
	if st.AlignSelf != "" && st.AlignSelf != "auto" {
		align = st.AlignSelf
	}
	if align != "" && align != "stretch" && align != "normal" {
		return -1
	}
	mt, autoT := marginUsed(st.Margin[0], st.FontSize, 0)
	mb, autoB := marginUsed(st.Margin[2], st.FontSize, 0)
	h := e.highIn(row)
	if h < 0 || autoT || autoB {
		return -1
	}
	return max(0, h-mt-mb-edges)
}
