package layout

import (
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// margins are vertical margins that touch each other and so become one: as
// much as the biggest of them, less the most negative.
type margins struct{ pos, neg float64 }

func (m margins) with(v float64) margins {
	return margins{math.Max(m.pos, v), math.Min(m.neg, v)}
}

func (m margins) and(o margins) margins {
	return margins{math.Max(m.pos, o.pos), math.Min(m.neg, o.neg)}
}

func (m margins) size() float64 { return m.pos + m.neg }

// topMargin is what is known of the top of a block before it's laid out.
type topMargin struct {
	margins
	through bool    // it has nothing in it, so what is after it touches it as well
	start   margins // those without its own at the bottom, which don't move it then
}

// opens reports whether the margins of what is in a block touch the block's
// own, where it has no border or padding.
func opens(n *dom.Node, st *css.Style) bool {
	switch st.Display {
	case "block", "list-item":
	default:
		return false
	}
	switch n.Tag {
	case "html", "button", "fieldset", "input", "select", "textarea":
		return false
	}
	return !inColumns(st) && !scrolls(st) && !st.ScrollY && !flowRoot(st) && st.LineClamp == 0 &&
		st.Float != "left" && st.Float != "right" && !outOfFlow(st)
}

// scrolls reports whether what sticks out of the box is cut off by one that could scroll,
// so that floats and margins are kept in it. overflow: clip doesn't.
func scrolls(st *css.Style) bool {
	return st.Overflow == "hidden" && st.OverflowX != "clip" && st.OverflowY != "clip"
}

// flowRoot reports whether display, alignment, a container or containment keeps floats
// and margins in the box.
func flowRoot(st *css.Style) bool {
	return st.FlowRoot || st.AlignContent != "" && st.AlignContent != "normal" && (st.Display == "block" || st.Display == "list-item") || st.ContainerType != "" || st.Contains(css.ContainLayout|css.ContainPaint)
}

// topMargins is the margins that touch at the top of n, a block in the flow
// of one that is w wide: its own and those of the first blocks in it.
func (e *engine) topMargins(n *dom.Node, w float64) topMargin {
	if m, ok := e.tops[n]; ok && m.w == w {
		return m.topMargin
	}
	st := e.style(n)
	mt, _ := marginUsed(st.Margin[0], st.FontSize, w)
	m := topMargin{margins: margins{}.with(mt)}
	if _, repl := e.replacedElem(n); !repl && opens(n, st) {
		pad := resolveSides(st.Padding, st.FontSize, w)
		if pad[0]+st.BorderWidth[0] == 0 {
			// The width matters for margins in percent alone.
			m = e.topMarginsIn(n, m, w)
		}
		if m.through {
			some := func(l css.Length) bool { return l.Unit == css.UnitCalc || l.Unit != css.UnitAuto && l.Value != 0 }
			if pad[0]+pad[2]+st.BorderWidth[0]+st.BorderWidth[2] != 0 || some(st.Height) && (st.Height.Unit != css.UnitPercent || e.definite) || some(st.MinHeight) || st.AspectRatio > 0 || e.markedOutside(n, st) {
				m.through = false
			} else {
				m.start = m.margins
				mb, _ := marginUsed(st.Margin[2], st.FontSize, w)
				m.margins = m.with(mb)
			}
		}
	}
	e.tops[n] = knownTop{m, w}
	return m
}

type knownTop struct {
	topMargin
	w float64
}

func (e *engine) topMarginsIn(n *dom.Node, m topMargin, w float64) topMargin {
	was := e.definite
	defer func() { e.definite = was }()
	if st := e.style(n); st.Height.Unit != css.UnitPercent {
		e.definite = st.Height.Unit != css.UnitAuto
	}
	for _, seg := range e.partition(n) {
		if seg.block == nil {
			if !e.blank(seg.inlines) {
				return m
			}
			continue
		}
		if f := e.style(seg.block).Float; f == "left" || f == "right" || e.hidden(seg.block) {
			continue
		}
		in := e.topMargins(seg.block, w)
		m.margins = m.and(in.margins)
		if !in.through {
			return m
		}
	}
	m.through = true
	return m
}

// blank reports whether nodes put nothing on a line.
func (e *engine) blank(nodes []*dom.Node) bool {
	for _, n := range nodes {
		switch n.Type {
		case dom.TypeText:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
			if p := n.Parent; p != nil && strings.HasPrefix(e.style(p).WhiteSpace, "pre") && n.Text != "" {
				return false
			}
		case dom.TypeElement:
			if isEdge(n) {
				if margin, inner := e.edgeSides(n, 0); margin != 0 || inner != 0 {
					return false
				}
				continue
			}
			st := e.style(n)
			if e.hidden(n) || outOfFlow(st) && n.Tag != "br" {
				continue
			}
			if _, repl := e.replacedElem(n); repl || st.Display != "inline" && st.Display != "contents" || n.Tag == "br" {
				return false
			}
			for i, v := range resolveSides(st.Padding, st.FontSize, 0) {
				if i%2 == 1 && v+st.BorderWidth[i]+math.Abs(st.Margin[i].Value) != 0 {
					return false
				}
			}
			if !e.blank(e.composedChildren(n)) {
				return false
			}
		}
	}
	return true
}

// hidden reports whether n has no box.
func (e *engine) hidden(n *dom.Node) bool {
	return e.style(n).Display == "none" ||
		n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden")
}

// flow puts the blocks and lines of a box one below another from y on, and
// returns how high they are.
func (e *engine) flow(b *Box, segs []segment, st *css.Style, x, y, w, cbH float64, inFlow, heightSet bool) float64 {
	open := inFlow && opens(b.Node, st)
	top := open && b.Pad[0]+b.BorderW[0] == 0 // nothing is between b's top and what comes
	var last margins                          // what is at the end of what came before
	cy := y
	at := func() float64 {
		if top {
			return cy
		}
		return cy + last.size()
	}
	for _, seg := range segs {
		if seg.block == nil {
			lines := e.wrapLines(b, seg.inlines, st, x, at(), w, cbH)
			if len(lines) == 0 {
				continue
			}
			h := 0.0
			for _, ln := range lines {
				h = max(h, ln.Y+ln.H+ln.Cleared-at())
			}
			b.Children = append(b.Children, &Box{Anon: true, Style: st, X: x, Y: at(), W: w, H: h, ContentW: w, ContentH: h, Lines: lines})
			if h > 0 || !e.blank(seg.inlines) {
				cy, last, top = at()+h, margins{}, false
			}
			continue
		}
		cst := e.style(seg.block)
		if cst.Float == "left" || cst.Float == "right" {
			fy := at()
			if cst.Clear == "left" || cst.Clear == "right" || cst.Clear == "both" {
				fy = e.nextFloatClearY(fy, cst.Clear)
			}
			if child := e.layoutBlock(seg.block, x, fy, w, cbH); child != nil {
				e.addFloat(b, child, cst.Float, x, fy, w)
			}
			continue
		}
		if e.hidden(seg.block) {
			continue
		}
		e.definite = cbH >= 0
		m := e.topMargins(seg.block, w)
		edge := cy // where the border of the block begins
		if touching := m.margins; !top {
			if m.through {
				touching = m.start
			}
			edge += last.and(touching).size()
		}
		cleared := false
		if cst.Clear == "left" || cst.Clear == "right" || cst.Clear == "both" {
			if to := e.nextFloatClearY(edge, cst.Clear); to > edge {
				edge, top, cleared = to, false, true
			}
		}
		cx, cw := x, w
		if len(e.floats) > 0 && (scrolls(cst) || flowRoot(cst) || cst.Display == "table" || cst.Display == "flex" || cst.Display == "grid") {
			need := e.widthBesideFloats(seg.block, cst, w)
			for {
				l, r := e.floatBoundsAt(edge, 1, x, x+w)
				if cx, cw = l, r-l; cw >= min(need, w) {
					break
				}
				next, ok := e.nextFloatStepY(edge, 1)
				if !ok || next <= edge {
					break
				}
				edge, top = next, false
			}
			if cst.Width.Unit == css.UnitPercent {
				cw = w // what it is a part of
			}
		}
		own, _ := marginUsed(cst.Margin[0], cst.FontSize, cw)
		e.inFlow = seg.block
		child := e.layoutBlock(seg.block, cx, edge-own, cw, cbH)
		e.inFlow = nil
		if child == nil {
			continue
		}
		if cst.Display == "inline-block" && child.W < cw {
			switch st.LineAlign() {
			case "right":
				shiftBox(child, cw-child.W, 0)
			case "center":
				shiftBox(child, (cw-child.W)/2, 0)
			}
		}
		b.Children = append(b.Children, child)
		if m.through && child.H == 0 {
			if cleared { // it stands below the floats, and so does what comes next
				cy, last = edge, margins{}
			} else {
				last = last.and(m.margins)
			}
			continue
		}
		cy, top = edge+child.H, false
		last = child.end.with(child.Margin[2])
	}
	switch {
	case top: // there is nothing in it but margins, which are outside
		return cy - y
	case open && !heightSet && b.Pad[2]+b.BorderW[2] == 0 && !closedDetails(b.Node):
		b.end = last
		return cy - y
	}
	return cy + last.size() - y
}

// widthBesideFloats is the room a block that floats can't reach into needs
// beside them. With less it goes below.
func (e *engine) widthBesideFloats(n *dom.Node, st *css.Style, w float64) float64 {
	need := 40.0
	if isTable(st) {
		need = e.minContentWidth(n, w)
	}
	if v, ok := css.Resolve(st.Width, st.FontSize, w); ok && st.Width.Unit != css.UnitAuto {
		if st.BoxSizing != "border-box" {
			pad := resolveSides(st.Padding, st.FontSize, w)
			v += pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
		}
		need = max(v, need)
	}
	return need
}

// addFloat puts child, laid out at the top left of the room there is, where
// it floats to.
func (e *engine) addFloat(b, child *Box, side string, x, y, w float64) {
	fw := child.Margin[3] + child.W + child.Margin[1]
	fh := child.Margin[0] + child.H + child.Margin[2]
	fy, l, r := e.findFloatY(y, fw, fh, x, x+w)
	fx := l
	if side == "right" {
		fx = max(r-fw, l)
	}
	shiftBox(child, fx+child.Margin[3]+child.moved[0]-child.X, fy+child.Margin[0]+child.moved[1]-child.Y)
	b.Children = append(b.Children, child)
	e.floats = append(e.floats, floatRect{side: side, x: fx, y: fy, w: fw, h: fh, shape: newFloatShape(child, w)})
}

// closedDetails reports whether n is a <details> that shows only its summary.
// What it hides stands below that, so margins end there.
func closedDetails(n *dom.Node) bool {
	return n != nil && n.Tag == "details" && !n.HasAttr("open")
}
