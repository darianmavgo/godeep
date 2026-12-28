package content

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Chromium makes no box for an inline element that needs none ("culled"). Its rects are
// then those of what is in it: one for each text and each element with a box, on each
// line. Where they begin and end together is the same.

// shownPart is something in a culled inline element.
type shownPart struct {
	at            [][4]float64 // one for each line
	blank         bool         // a text of nothing but white space
	before, after bool         // a text with white space there
}

// piecesOf are the rects of n in the document, as Element.getClientRects has them.
func (p *Page) piecesOf(ix *layout.Index, n *dom.Node) [][4]float64 {
	whole := ix.Pieces(n)
	if len(whole) == 0 || !p.culled(ix, n, whole) {
		return whole
	}
	parts, ok := p.partsIn(ix, n, nil)
	if !ok || len(parts) < 2 {
		return whole
	}
	const near = 1.0 / 32
	for _, ln := range whole {
		var last *[4]float64
		var after, blank bool
		var gap *shownPart
		for i := range parts {
			c := &parts[i]
			if c.blank {
				blank, gap = true, c
				continue
			}
			for j := range c.at {
				r := &c.at[j]
				if y := r[1] + r[3]/2; y < ln[1] || y >= ln[1]+ln[3] || r[0] < ln[0]-near || r[0]+r[2] > ln[0]+ln[2]+near {
					continue
				}
				from := ln[0]
				if last != nil {
					from = last[0] + last[2]
				}
				switch room := r[0] - from; {
				case room < -near:
					return whole // it doesn't run from left to right
				case room < near:
				case last != nil && after:
					last[2] += room
				case last != nil && blank:
					gap.at = append(gap.at, [4]float64{from, ln[1], room, ln[3]})
				case c.before:
					r[0], r[2] = from, r[2]+room
				}
				last, after, blank = r, c.after, false
			}
		}
		if last != nil {
			if room := ln[0] + ln[2] - last[0] - last[2]; room >= near && after {
				last[2] += room
			} else if room >= near && blank {
				gap.at = append(gap.at, [4]float64{last[0] + last[2], ln[1], room, ln[3]})
			}
		}
	}
	var out [][4]float64
	for _, c := range parts {
		out = append(out, c.at...)
	}
	if len(out) < len(whole) {
		return whole
	}
	return out
}

// partsIn adds what is in n to l. It reports whether that is text and inline elements only.
func (p *Page) partsIn(ix *layout.Index, n *dom.Node, l []shownPart) ([]shownPart, bool) {
	for _, c := range n.ShownChildren() {
		if c.Type == dom.TypeText {
			t := shownPart{blank: strings.TrimSpace(c.Text) == ""}
			if t.blank {
				l = append(l, t)
				continue
			}
			runes := []rune(c.Text)
			t.before, t.after = unicode.IsSpace(runes[0]), unicode.IsSpace(runes[len(runes)-1])
			for _, r := range p.textRects(ix, c, 0, math.MaxInt) {
				t.at = append(t.at, [4]float64{r.X, r.Y, r.W, r.H})
			}
			l = append(l, t)
			continue
		}
		st := p.Styles[c]
		if c.Type != dom.TypeElement || st == nil || st.Display == "none" || outOfFlow(st) {
			continue
		}
		at := ix.Pieces(c)
		switch {
		case st.Display == "contents":
		case c.Tag == "br":
			l = append(l, shownPart{at: at})
			continue
		case ix.Box(c) != nil || !p.culled(ix, c, at):
			if ix.Box(c) != nil && st.Display == "block" {
				return nil, false
			}
			l = append(l, shownPart{at: slices.Clone(at)})
			continue
		}
		var ok bool
		if l, ok = p.partsIn(ix, c, l); !ok {
			return nil, false
		}
	}
	return l, true
}

// culled reports whether the element n, which has these pieces, needs no box in Chromium
// (LayoutInline::ComputeInitialShouldCreateBoxFragment, InlineItemsBuilder).
func (p *Page) culled(ix *layout.Index, n *dom.Node, at [][4]float64) bool {
	st := p.Styles[n]
	if n.Type != dom.TypeElement || n.NS != "" || st == nil || st.Display != "inline" || ix.Box(n) != nil || len(at) == 0 {
		return false
	}
	set := func(l [4]css.Length) bool {
		return slices.ContainsFunc(l[:], func(l css.Length) bool { return l.Unit == css.UnitAuto || l.Value != 0 || l.Expr != "" })
	}
	if _, lined := st.Outlined(); lined || st.Background.A != 0 || st.Pictured() || st.BorderWidth != [4]float64{} || len(st.BoxShadows) > 0 || set(st.Padding) || set(st.Margin) {
		return false
	}
	if st.Position != "static" && st.Position != "" || st.Isolated || st.Opacity < 1 || len(st.Filters) > 0 || len(st.Backdrop) > 0 || st.Masked() || st.Clip != nil || st.Anchor != nil {
		return false
	}
	empty := true
	for _, c := range n.ShownChildren() {
		if c.Type == dom.TypeText {
			empty = empty && strings.TrimSpace(c.Text) == ""
			continue
		}
		in := p.Styles[c]
		if c.Type != dom.TypeElement || in == nil || in.Display == "none" || outOfFlow(in) {
			continue
		}
		empty = false
		if c.Tag == "br" || in.Display == "contents" {
			continue
		}
		if ix.Box(c) != nil || set(in.Margin) || in.VerticalAlign != "" && in.VerticalAlign != "baseline" {
			return false
		}
		// A font with other measures, which shows in how high it is.
		if c := ix.Pieces(c); len(c) > 0 && !set(in.Padding) && in.BorderWidth == [4]float64{} && !slices.ContainsFunc(at, func(r [4]float64) bool {
			return math.Abs(r[1]-c[0][1]) < 0.02 && math.Abs(r[3]-c[0][3]) < 0.02
		}) {
			return false
		}
	}
	return !empty
}
