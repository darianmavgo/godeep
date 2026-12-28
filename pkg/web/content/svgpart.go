package content

import (
	"cmp"
	"math"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// A drawing in a page is one box, so what of it is under the mouse is looked
// for here, in the shapes themselves.

// svgHits are the outlines of shapes that were looked at.
type svgHits map[*dom.Node]*svgHit

type svgHit struct {
	of    string // the attributes and the scale it was made for
	shape *skia.SVGShape
}

// svgLooker looks for a part of one drawing.
type svgLooker struct {
	p     *Page
	uses  int  // how many <use> it is in
	lines bool // around counts the lines of shapes
	ids   map[string]*dom.Node
}

// byID is the element with that id in the tree that n is in.
func (l *svgLooker) byID(n *dom.Node, id string) *dom.Node {
	if id == "" {
		return nil
	}
	of, ok := l.ids[id]
	if !ok {
		for n.Parent != nil {
			n = n.Parent
		}
		of = n.ByID(id)
		if l.ids == nil {
			l.ids = map[string]*dom.Node{}
		}
		l.ids[id] = of
	}
	return of
}

// svgPart is the part of the drawing n, which is w by h, at the point x, y of
// it, nil if there is none.
func (p *Page) svgPart(n *dom.Node, x, y, w, h float64) *dom.Node {
	view, ok := svgView(n, w, h)
	if !ok {
		return nil
	}
	l := svgLooker{p: p}
	vw, vh := svgRoom(n, w, h)
	return l.in(n, view, [2]float64{x, y}, [2]float64{vw, vh})
}

func svgView(n *dom.Node, w, h float64) (css.Matrix, bool) {
	how := strings.ToLower(strings.TrimSpace(n.Get("preserveAspectRatio")))
	if how == "" {
		how = "xmidymid meet"
	}
	return skia.SVGView(n.Get("viewBox"), how, w, h)
}

// svgRoom is what percentages in the <svg> or <symbol> n are of, if it is w by h.
func svgRoom(n *dom.Node, w, h float64) (float64, float64) {
	if f := strings.Fields(strings.ReplaceAll(n.Get("viewBox"), ",", " ")); len(f) == 4 {
		vw, _ := strconv.ParseFloat(f[2], 64)
		vh, _ := strconv.ParseFloat(f[3], 64)
		if vw > 0 && vh > 0 {
			return vw, vh
		}
	}
	return w, h
}

// undo is the point that m puts at pt.
func undo(m css.Matrix, pt [2]float64) (x, y float64, ok bool) {
	det := m.A*m.D - m.B*m.C
	if math.Abs(det) < 1e-12 {
		return 0, 0, false
	}
	x, y = pt[0]-m.E, pt[1]-m.F
	return (m.D*x - m.C*y) / det, (m.A*y - m.B*x) / det, true
}

// in is the part among what is in n that is at pt, a point of the drawing's
// box. m is where the units of n are put in that, and room what percentages
// are of.
func (l *svgLooker) in(n *dom.Node, m css.Matrix, pt, room [2]float64) *dom.Node {
	for i := len(n.Children) - 1; i >= 0; i-- {
		if c := n.Children[i]; c.Type == dom.TypeElement && c.NS == "svg" {
			if at := l.at(c, m, pt, room); at != nil {
				return at
			}
		}
	}
	return nil
}

// at is n or the part of it that is at pt.
func (l *svgLooker) at(n *dom.Node, m css.Matrix, pt, room [2]float64) *dom.Node {
	st := l.p.Styles[n]
	if st == nil || st.Display == "none" {
		return nil
	}
	switch n.Tag {
	case "g", "a", "switch", "svg", "use", "text", "image", "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
	default:
		return nil
	}
	m = m.Mul(l.moves(n, st))
	if !l.shown(n, st, m, pt, room) {
		return nil
	}
	length := func(name string, of float64) float64 { return l.length(n, name, of) }
	switch n.Tag {
	case "g", "a", "switch":
		return l.in(n, m, pt, room)
	case "svg":
		x, y, w, h := length("x", room[0]), length("y", room[1]), room[0], room[1]
		if v := n.Get("width"); v != "" && v != "auto" {
			w = length("width", room[0])
		}
		if v := n.Get("height"); v != "" && v != "auto" {
			h = length("height", room[1])
		}
		return l.view(n, m.Mul(css.Matrix{A: 1, D: 1, E: x, F: y}), pt, w, h, st.Overflow != "visible" || n.Get("overflow") == "")
	case "use":
		ref := strings.TrimPrefix(n.Get("href"), "#")
		if ref == "" {
			ref = strings.TrimPrefix(n.Get("xlink:href"), "#")
		}
		of := l.byID(n, ref)
		if of == nil || of.NS != "svg" || l.uses > 8 {
			return nil
		}
		m = m.Mul(css.Matrix{A: 1, D: 1, E: length("x", room[0]), F: length("y", room[1])})
		l.uses++
		defer func() { l.uses-- }()
		var at *dom.Node
		if of.Tag == "symbol" || of.Tag == "svg" {
			w, h := room[0], room[1]
			if n.Get("width") != "" {
				w = length("width", room[0])
			}
			if n.Get("height") != "" {
				h = length("height", room[1])
			}
			at = l.view(of, m, pt, w, h, true)
		} else {
			at = l.at(of, m, pt, room)
		}
		if at != nil {
			return n // what is in it belongs to another tree
		}
		return nil
	}
	rule := svgRule(st)
	if rule == (svgRules{}) && n.Tag != "text" { // what is in a text has its own
		return nil
	}
	x, y, ok := undo(m, pt)
	if !ok {
		return nil
	}
	switch n.Tag {
	case "text":
		if at := l.letter(n, m, x, y); at != nil {
			return at
		}
		return nil
	case "image":
		box := l.picture(n, room)
		if (rule.fill || rule.box) && x >= box[0] && y >= box[1] && x < box[0]+box[2] && y < box[1]+box[3] {
			return n
		}
		return nil
	}
	s := l.shape(n, m, room)
	if s == nil {
		return nil
	}
	if b := s.Bounds(); rule.box && x >= b[0] && y >= b[1] && x <= b[0]+b[2] && y <= b[1]+b[3] {
		return n
	}
	if rule.stroke {
		if n.Get("vector-effect") == "non-scaling-stroke" {
			if s.Strokes(pt[0], pt[1], st.SVG, &m) {
				return n
			}
		} else if s.Strokes(x, y, st.SVG, nil) {
			return n
		}
	}
	if rule.fill && n.Tag != "line" && s.Fills(x, y, st.SVG.Get("fill-rule") == "evenodd") {
		return n
	}
	return nil
}

// view looks in the <svg> or <symbol> n, which takes w by h from the corner that
// m puts in the box.
func (l *svgLooker) view(n *dom.Node, m css.Matrix, pt [2]float64, w, h float64, clip bool) *dom.Node {
	fit, ok := svgView(n, w, h)
	if !ok {
		return nil
	}
	if clip {
		if x, y, ok := undo(m, pt); !ok || x < 0 || y < 0 || x >= w || y >= h {
			return nil
		}
	}
	vw, vh := svgRoom(n, w, h)
	return l.in(n, m.Mul(fit), pt, [2]float64{vw, vh})
}

// moves is what the transform of n does, of which a style is stronger than the
// attribute.
func (l *svgLooker) moves(n *dom.Node, st *css.Style) css.Matrix {
	if st.Transform != "" && st.Transform != "none" {
		for top := n.Parent; top != nil; top = top.Parent {
			if top.NS == "svg" && top.Tag == "svg" {
				if m, ok := svgTurn(top, st); ok {
					return m
				}
				break
			}
		}
	}
	if t := n.Get("transform"); t != "" {
		return skia.SVGTransform(t)
	}
	return css.Matrix{A: 1, D: 1}
}

// length is the attribute name of n in the units it is in.
func (l *svgLooker) length(n *dom.Node, name string, of float64) float64 {
	return l.lengthOf(n, n.Get(name), of)
}

func (l *svgLooker) lengthOf(n *dom.Node, v string, of float64) float64 {
	if v = strings.TrimSpace(v); v == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return f
	}
	if p, ok := strings.CutSuffix(v, "%"); ok {
		if f, err := strconv.ParseFloat(p, 64); err == nil {
			return f * of / 100
		}
	}
	if l.p.styler == nil {
		return 0
	}
	px, _ := l.p.styler.ToPx(v, l.p.Styles[n], of)
	return px
}

// svgSides are the attributes of shapes that are lengths, with what
// percentages are of: 0 the width, 1 the height, 2 both.
var svgSides = map[string][]struct {
	name string
	of   int
}{
	"rect":    {{"x", 0}, {"y", 1}, {"width", 0}, {"height", 1}, {"rx", 0}, {"ry", 1}},
	"circle":  {{"cx", 0}, {"cy", 1}, {"r", 2}},
	"ellipse": {{"cx", 0}, {"cy", 1}, {"rx", 0}, {"ry", 1}},
	"line":    {{"x1", 0}, {"y1", 1}, {"x2", 0}, {"y2", 1}},
}

func (l *svgLooker) shape(n *dom.Node, m css.Matrix, room [2]float64) *skia.SVGShape {
	k := math.Sqrt(math.Abs(m.A*m.D - m.B*m.C))
	exp := math.Exp2(math.Ceil(math.Log2(k))) // so that a little zoom doesn't ask for new outlines
	attrs := map[string]string{}
	of := ""
	add := func(name, v string) {
		attrs[name] = v
		of += v + ";"
	}
	sides := map[string]string{}
	l.p.styler.ShapeSides(n, l.p.Styles[n], func(name, v string) { sides[name] = v })
	for _, side := range svgSides[n.Tag] {
		if v := cmp.Or(sides[side.name], n.Get(side.name)); v != "" {
			base := math.Sqrt((room[0]*room[0] + room[1]*room[1]) / 2)
			if side.of < 2 {
				base = room[side.of]
			}
			add(side.name, strconv.FormatFloat(l.lengthOf(n, v, base), 'f', -1, 64))
		} else {
			of += ";"
		}
	}
	switch n.Tag {
	case "path":
		attrs["d"] = n.Get("d")
		of = attrs["d"]
	case "polyline", "polygon":
		attrs["points"] = n.Get("points")
		of = attrs["points"]
	}
	if n.Tag == "ellipse" { // one radius is as the other if it isn't given
		if attrs["rx"] == "" {
			attrs["rx"] = attrs["ry"]
		} else if attrs["ry"] == "" {
			attrs["ry"] = attrs["rx"]
		}
	}
	p := l.p
	if h := p.svgHits[n]; h != nil && h.of == of && h.shape.Exact(exp) {
		return h.shape
	}
	if p.svgHits == nil || len(p.svgHits) > 20000 {
		p.svgHits = svgHits{}
	}
	h := &svgHit{of, skia.NewSVGShape(n.Tag, attrs, exp)}
	if h.shape != nil {
		p.svgHits[n] = h
	}
	return h.shape
}

// picture is the x, y, width and height of an <image>.
func (l *svgLooker) picture(n *dom.Node, room [2]float64) [4]float64 {
	box := [4]float64{l.length(n, "x", room[0]), l.length(n, "y", room[1]), l.length(n, "width", room[0]), l.length(n, "height", room[1])}
	if wide, high := n.Get("width") != "", n.Get("height") != ""; !wide || !high {
		if img := l.p.picture(n); img != nil {
			w, h := skia.NaturalOf(img, 1).Size()
			switch {
			case wide && w > 0:
				h = box[2] * h / w
			case high && h > 0:
				w = box[3] * w / h
			}
			if !wide {
				box[2] = w
			}
			if !high {
				box[3] = h
			}
		}
	}
	return box
}

// svgRules is what of a shape takes the mouse.
type svgRules struct{ fill, stroke, box bool }

func svgRule(st *css.Style) (r svgRules) {
	on := st.PointerEvents
	visible := st.Visibility != "hidden" && st.Visibility != "collapse"
	switch on {
	case "", "auto", "visiblepainted", "visible", "visiblefill", "visiblestroke":
		if !visible {
			return r
		}
	}
	switch on {
	case "none":
	case "visiblefill", "fill":
		r.fill = true
	case "visiblestroke", "stroke":
		r.stroke = true
	case "visible", "all":
		r.fill, r.stroke = true, true
	case "bounding-box":
		r.box = true
	default: // what is painted
		r.fill = st.SVG.Get("fill") != "none"
		s := st.SVG.Get("stroke")
		r.stroke = s != "" && s != "none"
	}
	return r
}

// shown is whether clip-path leaves the point.
func (l *svgLooker) shown(n *dom.Node, st *css.Style, m css.Matrix, pt, room [2]float64) bool {
	ref, ok := strings.CutPrefix(strings.TrimSpace(n.Get("clip-path")), "url(")
	if !ok {
		return true
	}
	ref, _, _ = strings.Cut(ref, ")")
	clip := l.byID(n, strings.TrimPrefix(strings.Trim(ref, `"' `), "#"))
	if clip == nil || !strings.EqualFold(clip.Tag, "clipPath") {
		return true
	}
	if clip.Get("clipPathUnits") == "objectBoundingBox" {
		if svgSides[n.Tag] == nil && n.Tag != "path" && n.Tag != "polygon" && n.Tag != "polyline" {
			return true
		}
		s := l.shape(n, m, room)
		if s == nil {
			return false
		}
		b := s.Bounds()
		m = m.Mul(css.Matrix{A: b[2], D: b[3], E: b[0], F: b[1]})
	}
	if cst := l.p.Styles[clip]; cst != nil {
		m = m.Mul(l.moves(clip, cst))
	}
	for _, c := range clip.Children {
		if c.Type != dom.TypeElement || c.NS != "svg" {
			continue
		}
		cst, cm := l.p.Styles[c], m
		if c.Tag == "use" {
			cm = cm.Mul(css.Matrix{A: 1, D: 1, E: l.length(c, "x", room[0]), F: l.length(c, "y", room[1])})
			if c = l.byID(c, strings.TrimPrefix(c.Get("href"), "#")); c == nil {
				continue
			}
			cst = l.p.Styles[c]
		}
		if cst == nil || cst.Visibility == "hidden" {
			continue
		}
		cm = cm.Mul(l.moves(c, cst))
		x, y, ok := undo(cm, pt)
		if !ok {
			continue
		}
		if c.Tag == "text" {
			return true
		}
		if s := l.shape(c, cm, room); s != nil && s.Fills(x, y, c.Get("clip-rule") == "evenodd") {
			return true
		}
	}
	return false
}

// svgRun is a piece of a text with one style in one line.
type svgRun struct {
	el      *dom.Node
	x, y, w float64
}

// letter is the element whose letters are at x, y in the <text> n.
func (l *svgLooker) letter(n *dom.Node, m css.Matrix, x, y float64) *dom.Node {
	if l.p.fonts == nil {
		return nil
	}
	k := math.Sqrt(math.Abs(m.A*m.D - m.B*m.C))
	if k == 0 {
		return nil
	}
	var runs []svgRun
	px, py, chunk, space := 0.0, 0.0, 0, true
	anchor := func() {
		if chunk == len(runs) {
			return
		}
		by := 0.0
		for up := runs[chunk].el; up != nil && up.NS == "svg"; up = up.Parent {
			if a := svgWord(up, "text-anchor"); a != "" {
				switch a {
				case "middle":
					by = (px - runs[chunk].x) / 2
				case "end":
					by = px - runs[chunk].x
				}
				break
			}
		}
		for ; chunk < len(runs); chunk++ {
			runs[chunk].x -= by
		}
	}
	first := func(el *dom.Node, name string) (float64, bool) {
		v := strings.Fields(strings.ReplaceAll(el.Get(name), ",", " "))
		if len(v) == 0 {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSuffix(v[0], "px"), 64)
		if err != nil {
			f, _ = l.p.styler.ToPx(v[0], l.p.Styles[el], 0)
		}
		return f, true
	}
	var walk func(el *dom.Node)
	walk = func(el *dom.Node) {
		st := l.p.Styles[el]
		if st == nil || st.Display == "none" {
			return
		}
		ax, isX := first(el, "x")
		ay, isY := first(el, "y")
		if isX || isY {
			anchor()
		}
		if isX {
			px = ax
		}
		if isY {
			py = ay
		}
		dx, _ := first(el, "dx")
		dy, _ := first(el, "dy")
		px, py = px+dx, py+dy
		for _, c := range el.Children {
			switch {
			case c.Type == dom.TypeText:
				var b strings.Builder
				for _, r := range c.Text {
					if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
						if !space {
							b.WriteByte(' ')
						}
						space = true
						continue
					}
					space = false
					b.WriteRune(r)
				}
				if b.Len() == 0 {
					continue
				}
				face := l.p.fonts.Face(st.FontFamily, st.FontSize*k, st.FontWeight, st.FontStyle == "italic")
				w := face.Measure(b.String()) / k
				runs = append(runs, svgRun{el, px, py, w})
				px += w
			case c.Type == dom.TypeElement && (c.Tag == "tspan" || c.Tag == "a"):
				walk(c)
			}
		}
	}
	walk(n)
	anchor()
	if len(runs) > 0 && svgRule(l.p.Styles[n]).box { // all that is between its letters too
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, r := range runs {
			st := l.p.Styles[r.el]
			face := l.p.fonts.Face(st.FontFamily, st.FontSize*k, st.FontWeight, st.FontStyle == "italic")
			x0, y0, x1, y1 = min(x0, r.x), min(y0, r.y-face.Ascent/k), max(x1, r.x+r.w), max(y1, r.y+face.Descent/k)
		}
		if x >= x0 && y >= y0 && x < x1 && y < y1 {
			return n
		}
	}
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		st := l.p.Styles[r.el]
		if x < r.x || x >= r.x+r.w {
			continue
		}
		face := l.p.fonts.Face(st.FontFamily, st.FontSize*k, st.FontWeight, st.FontStyle == "italic")
		if rule := svgRule(st); y >= r.y-face.Ascent/k && y < r.y+face.Descent/k && (rule.fill || rule.stroke || rule.box) {
			return r.el
		}
	}
	return nil
}

// svgWord is what the style attribute or the attribute name of n says.
func svgWord(n *dom.Node, name string) string {
	for _, d := range strings.Split(n.Get("style"), ";") {
		if k, v, ok := strings.Cut(d, ":"); ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.ToLower(strings.TrimSpace(v))
		}
	}
	return strings.ToLower(strings.TrimSpace(n.Get(name)))
}
