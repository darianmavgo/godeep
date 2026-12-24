package layout

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// The marker of a list item is its bullet or number.

// markerStyle is the style of the marker of n, nil if it has none.
func (e *engine) markerStyle(n *dom.Node, st *css.Style) *css.Style {
	m := st.Marker
	if m == nil {
		if st.ListType == "none" {
			return nil
		}
		m = css.Anonymous(st, "inline")
	} else if st.ListType == "none" && !m.HasContent {
		return nil
	}
	cp := *m
	cp.Display, cp.Position, cp.Float = "inline", "static", "none"
	cp.TextTransform, cp.WhiteSpace = "", "pre"
	if !cp.HasContent && strings.HasPrefix(st.ListType, "disclosure") {
		cp.Display = "inline-block"
	}
	return &cp
}

// markerText is what a marker says, "" for one that is drawn.
func (e *engine) markerText(n *dom.Node, st, mst *css.Style) string {
	if mst.HasContent {
		return e.content(n, "::marker", mst)
	}
	kind := st.ListType
	switch kind {
	case "", "circle", "square":
		return ""
	case "disclosure-closed", "disclosure-open":
		return ""
	}
	if q := kind[0]; q == '"' || q == '\'' {
		return kind[1 : len(kind)-1]
	}
	if kind == "decimal" { // <ol type=a>
		if p := listOf(n); p != nil && p.Tag == "ol" {
			switch p.Get("type") {
			case "a":
				kind = "lower-alpha"
			case "A":
				kind = "upper-alpha"
			case "i":
				kind = "lower-roman"
			case "I":
				kind = "upper-roman"
			}
		}
	}
	return numeral(e.number(n), kind) + ". "
}

// listOf is the list that n is an item of.
func listOf(n *dom.Node) *dom.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if isList(p) || p.Parent == nil || p.Parent.Type != dom.TypeElement {
			return p
		}
	}
	return nil
}

func isList(n *dom.Node) bool {
	return n.Tag == "ol" || n.Tag == "ul" || n.Tag == "menu" || n.Tag == "dir"
}

// number is the number of a list item.
func (e *engine) number(n *dom.Node) int {
	list := listOf(n)
	if list == nil {
		return 1
	}
	if !e.counted[list] {
		if e.numbers == nil {
			e.numbers, e.counted = map[*dom.Node]int{}, map[*dom.Node]bool{}
		}
		e.counted[list] = true
		var items []*dom.Node
		var walk func(*dom.Node)
		walk = func(p *dom.Node) {
			for _, c := range p.Children {
				if c.Type != dom.TypeElement {
					continue
				}
				d := e.style(c).Display
				if d == "none" {
					continue
				}
				if d == "list-item" && c.Tag != "summary" {
					items = append(items, c)
				}
				if !isList(c) {
					walk(c)
				}
			}
		}
		walk(list)
		next, step := 1, 1
		if list.Tag == "ol" {
			if list.HasAttr("reversed") {
				next, step = len(items), -1
			}
			next = attrInt(list, "start", next)
		}
		for _, it := range items {
			if it.Tag == "li" {
				next = attrInt(it, "value", next)
			}
			e.numbers[it] = next
			next += step
		}
	}
	return e.numbers[n]
}

// numeral is v as a counter style writes it, in digits if that can't.
func numeral(v int, kind string) string {
	switch kind {
	case "decimal-leading-zero":
		if v >= 0 && v < 10 {
			return "0" + strconv.Itoa(v)
		}
	case "lower-alpha", "lower-latin", "upper-alpha", "upper-latin", "lower-greek":
		if v < 1 {
			break
		}
		letters := []rune("abcdefghijklmnopqrstuvwxyz")
		if kind == "lower-greek" {
			letters = []rune("αβγδεζηθικλμνξοπρστυφχψω")
		}
		s := ""
		for ; v > 0; v = (v - 1) / len(letters) {
			s = string(letters[(v-1)%len(letters)]) + s
		}
		if strings.HasPrefix(kind, "upper") {
			s = strings.ToUpper(s)
		}
		return s
	case "lower-roman", "upper-roman":
		if v < 1 || v > 3999 {
			break
		}
		var s strings.Builder
		for _, d := range []struct {
			v int
			s string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for ; v >= d.v; v -= d.v {
				s.WriteString(d.s)
			}
		}
		if kind == "upper-roman" {
			return strings.ToUpper(s.String())
		}
		return s.String()
	}
	return strconv.Itoa(v)
}

// markerInside is the marker of n as the first thing in it, if it goes there.
func (e *engine) markerInside(n *dom.Node, st *css.Style) *dom.Node {
	if st.Display != "list-item" || !st.ListInside {
		return nil
	}
	if m, ok := e.pseudoMarker[n]; ok {
		return m
	}
	mst := e.markerStyle(n, st)
	if mst == nil {
		return nil
	}
	mst.Content = e.markerText(n, st, mst)
	mst.ContentParts = nil
	if mst.Content == "" && !mst.HasContent {
		px := func(v float64) css.Length { return css.Length{Unit: css.UnitPx, Value: v} }
		if strings.HasPrefix(st.ListType, "disclosure") {
			size := mst.FontSize * disclosure
			mst.Display, mst.BoxSizing = "inline-block", "border-box"
			mst.Width, mst.Height, mst.Margin[1] = px(size), px(size), px(mst.FontSize*0.4)
			mst.VerticalAlign = "0px"
			return e.pseudoNode(n, "::marker", mst, &e.pseudoMarker)
		}
		size, y := e.bulletPlace(mst)
		bullet(mst, st.ListType)
		mst.Display, mst.BoxSizing = "inline-block", "border-box"
		mst.Width, mst.Height, mst.Margin[1] = px(size), px(size), px(mst.FontSize+1)
		mst.VerticalAlign = strconv.FormatFloat(math.Round(e.styleFace(mst).Ascent)-y-size, 'f', 0, 64) + "px"
	}
	return e.pseudoNode(n, "::marker", mst, &e.pseudoMarker)
}

// marker puts the marker of the list item b beside its first line, and
// returns the height that it needs itself. Sizes and distances are Blink's.
func (e *engine) marker(b *Box, n *dom.Node, st *css.Style, x, y float64) float64 {
	mst := e.markerStyle(n, st)
	if mst == nil {
		return 0
	}
	text := e.markerText(n, st, mst)
	if text == "" && mst.HasContent {
		return 0
	}
	high, up, _ := e.strut(mst)
	base, ok := lineBaseline(b, false)
	if ok {
		high = 0
	} else {
		base = y + up
	}
	face := e.styleFace(mst)
	mst.Display, mst.Float = "block", "left" // out of the way of what is in b
	m := &Box{Style: mst, Node: &dom.Node{Type: dom.TypeElement, Tag: "::marker", Parent: n}}
	if text != "" {
		m.W, m.H = face.Measure(text), face.Ascent+face.Descent
		m.X, m.Y = x-m.W, base-face.Ascent
		m.Lines = []Line{{Y: m.Y, H: m.H, Baseline: base, Runs: []Run{{Text: text, X: m.X, W: m.W, Face: face, Color: mst.Ink(), Node: m.Node}}}}
	} else {
		ascent := math.Round(face.Ascent)
		size, down := e.bulletPlace(mst)
		if strings.HasPrefix(st.ListType, "disclosure") {
			size = mst.FontSize * disclosure
			down = ascent - size
		}
		m.W, m.H = size, size
		m.X, m.Y = x-math.Floor(ascent*2/3)-7, base-ascent+down
		bullet(mst, st.ListType)
		if st.ListType == "circle" {
			m.BorderW = mst.BorderWidth
		}
	}
	m.ContentW, m.ContentH = m.W-m.BorderW[1]-m.BorderW[3], m.H-m.BorderW[0]-m.BorderW[2]
	if st.RTL { // on the other side
		to := 2*x + b.ContentW - m.X - m.W
		shiftBox(m, to-m.X, 0)
	}
	b.Children = append(b.Children, m)
	return high
}

// bulletPlace is the size of a bullet and how far it is below the top of the
// text beside it.
func (e *engine) bulletPlace(st *css.Style) (size, down float64) {
	ascent := math.Round(e.styleFace(st).Ascent)
	off := math.Floor(ascent * 2 / 3)
	return math.Floor((off + 1) / 2), math.Floor(3 * (ascent - off) / 2)
}

// disclosure is the size of the triangle of a <summary>, in that of its text.
const disclosure = 0.66

// Disclosure is the triangle that b is the marker of, or "".
func Disclosure(b *Box) string {
	if b.Node == nil || b.Node.Tag != "::marker" || b.Style == nil || b.Style.HasContent || !strings.HasPrefix(b.Style.ListType, "disclosure") {
		return ""
	}
	return b.Style.ListType
}

// bullet gives st the shape of a bullet.
func bullet(st *css.Style, kind string) {
	if strings.HasPrefix(kind, "disclosure") {
		return
	}
	if kind != "square" {
		st.BorderRadius = css.Length{Unit: css.UnitPercent, Value: 50}
	}
	if kind == "circle" {
		st.BorderWidth = [4]float64{1, 1, 1, 1}
		st.BorderColor, st.BorderColors = st.Color, [4]color.NRGBA{st.Color, st.Color, st.Color, st.Color}
		return
	}
	st.HasBG, st.Background = true, st.Color
}
