// Package layout places a gdl document's nodes: a small flexbox (row, col,
// stack; grow, gap, align, justify, padding, margin, min/max) in device
// pixels. Pure arithmetic: text is measured through Env.Measure, so the
// same code lays out for any font backend, and host tests pin the boxes.
package layout

import (
	"image"
	"math"
	"strconv"
	"strings"

	"godeep/kernel/style"
	"godeep/pkg/gdl"
)

// Env is what layout needs from outside the document.
type Env struct {
	Vars  map[string]string // the style sheet's custom properties (style.Sheet.Vars)
	Scale float64           // device pixels per logical pixel (2 on Retina); 0 means 1
	// Measure is the size in device pixels of s set in font ("ui" or
	// "mono") at size device pixels.
	Measure func(font string, bold bool, size float64, s string) (w, h float64)
	// Text is what a text node shows (its bound value, formatted); nil
	// shows its text property.
	Text func(n *gdl.Node) string
}

// DefaultTextSize is a text node's size without one, in logical pixels,
// unless the style sheet sets --font-size.
const DefaultTextSize = 14

// Box is a laid-out node.
type Box struct {
	Node     *gdl.Node
	Rect     image.Rectangle // the border box, in device pixels
	Inner    image.Rectangle // inside the padding: where children and text go
	Text     string          // a text node's text
	Children []*Box
}

// Layout places d's root in the screen rectangle r.
func Layout(d *gdl.Doc, r image.Rectangle, env Env) *Box {
	if env.Scale <= 0 {
		env.Scale = 1
	}
	l := &lay{env: env}
	m := l.measure(d.Root)
	// The root takes the whole rectangle unless it sets its own size.
	w, h := float64(r.Dx()), float64(r.Dy())
	if _, ok := l.length(d.Root, "width"); ok {
		w = m.w
	}
	if _, ok := l.length(d.Root, "height"); ok {
		h = m.h
	}
	mg := l.box(d.Root, "margin")
	return l.place(m, float64(r.Min.X)+mg[3], float64(r.Min.Y)+mg[0], w-mg[1]-mg[3], h-mg[0]-mg[2])
}

type lay struct{ env Env }

// sized is a node with its preferred size (border box, without margin).
type sized struct {
	n    *gdl.Node
	w, h float64
	text string
	kids []*sized
}

func (l *lay) tok(t string) string {
	for i := 0; i < 16 && gdl.IsVar(t); i++ {
		v, ok := l.env.Vars[t[len("var(--"):len(t)-1]]
		if !ok {
			return ""
		}
		t = strings.TrimSpace(v)
	}
	return t
}

// length is a length property in device pixels.
func (l *lay) length(n *gdl.Node, name string) (float64, bool) {
	toks := n.Props[name]
	if len(toks) != 1 {
		return 0, false
	}
	v, err := style.ParseLength(l.tok(toks[0]))
	if err != nil {
		return 0, false
	}
	return v * l.env.Scale, true
}

// box is a 1-to-4 lengths property (top, right, bottom, left).
func (l *lay) box(n *gdl.Node, name string) [4]float64 {
	var v []float64
	for _, t := range n.Props[name] {
		x, err := style.ParseLength(l.tok(t))
		if err != nil {
			x = 0
		}
		v = append(v, x*l.env.Scale)
	}
	switch len(v) {
	case 1:
		return [4]float64{v[0], v[0], v[0], v[0]}
	case 2:
		return [4]float64{v[0], v[1], v[0], v[1]}
	case 3:
		return [4]float64{v[0], v[1], v[2], v[1]}
	case 4:
		return [4]float64{v[0], v[1], v[2], v[3]}
	}
	return [4]float64{}
}

func (l *lay) number(n *gdl.Node, name string, def float64) float64 {
	if t := n.Value(name); t != "" {
		var f float64
		if _, err := fmtSscan(t, &f); err == nil {
			return f
		}
	}
	return def
}

func (l *lay) word(n *gdl.Node, name, def string) string {
	if t := n.Value(name); t != "" {
		return t
	}
	return def
}

func hidden(n *gdl.Node) bool { return n.Value("visible") == "no" }

func (l *lay) grow(n *gdl.Node) float64 {
	def := 0.0
	if n.Kind == "spacer" {
		def = 1
	}
	return l.number(n, "grow", def)
}

func (l *lay) axis(n *gdl.Node) string {
	switch n.Kind {
	case "row":
		return "row"
	case "list":
		if n.Value("axis") == "col" {
			return "col"
		}
		return "row"
	case "stack":
		return "stack"
	}
	return "col"
}

// TextStyle is a text node's font, weight and size in device pixels.
func TextStyle(n *gdl.Node, vars map[string]string, scale float64) (font string, bold bool, size float64) {
	l := &lay{env: Env{Vars: vars, Scale: scale}}
	if scale <= 0 {
		l.env.Scale = 1
	}
	size, ok := l.length(n, "size")
	if !ok {
		size = DefaultTextSize * l.env.Scale
		if v, err := style.ParseLength(strings.TrimSpace(vars["font-size"])); err == nil && v > 0 {
			size = v * l.env.Scale
		}
	}
	return l.word(n, "font", "ui"), n.Value("weight") == "bold", size
}

func (l *lay) textOf(n *gdl.Node) string {
	if l.env.Text != nil {
		return l.env.Text(n)
	}
	t := n.Value("text")
	if len(t) >= 2 && t[0] == '"' {
		t = t[1 : len(t)-1]
	}
	return t
}

// measure computes preferred sizes bottom up.
func (l *lay) measure(n *gdl.Node) *sized {
	s := &sized{n: n}
	if hidden(n) {
		return s
	}
	pad := l.box(n, "padding")
	bw, _ := l.length(n, "border")
	px, py := pad[1]+pad[3]+2*bw, pad[0]+pad[2]+2*bw
	var cw, ch float64 // content size
	switch n.Kind {
	case "text":
		s.text = l.textOf(n)
		if l.env.Measure != nil && s.text != "" {
			font, bold, size := TextStyle(n, l.env.Vars, l.env.Scale)
			cw, ch = l.env.Measure(font, bold, size, s.text)
		}
	case "icon":
		if v, ok := l.length(n, "size"); ok {
			cw, ch = v, v
		} else {
			cw, ch = 16*l.env.Scale, 16*l.env.Scale
		}
	case "row", "col", "stack", "list":
		gap, _ := l.length(n, "gap")
		ax := l.axis(n)
		count := 0
		for _, c := range n.Children {
			k := l.measure(c)
			s.kids = append(s.kids, k)
			if hidden(c) || isItemTemplate(n, c) {
				continue
			}
			mg := l.box(c, "margin")
			w, h := k.w+mg[1]+mg[3], k.h+mg[0]+mg[2]
			switch ax {
			case "row":
				cw += w
				ch = math.Max(ch, h)
			case "col":
				ch += h
				cw = math.Max(cw, w)
			default:
				cw, ch = math.Max(cw, w), math.Max(ch, h)
			}
			count++
		}
		if count > 1 {
			if ax == "row" {
				cw += gap * float64(count-1)
			} else if ax == "col" {
				ch += gap * float64(count-1)
			}
		}
	}
	s.w, s.h = cw+px, ch+py
	if v, ok := l.length(n, "width"); ok {
		s.w = v
	}
	if v, ok := l.length(n, "height"); ok {
		s.h = v
	}
	s.w = l.clamp(n, "width", s.w)
	s.h = l.clamp(n, "height", s.h)
	return s
}

// isItemTemplate: a list's item node is a template, expanded per row
// (Expand) before layout; left in place it takes no space.
func isItemTemplate(list, c *gdl.Node) bool {
	if list.Kind != "list" {
		return false
	}
	item := list.Value("item")
	return len(item) >= 2 && item[1:len(item)-1] == c.ID
}

func (l *lay) clamp(n *gdl.Node, dim string, v float64) float64 {
	if mn, ok := l.length(n, "min-"+dim); ok && v < mn {
		v = mn
	}
	if mx, ok := l.length(n, "max-"+dim); ok && v > mx {
		v = mx
	}
	return math.Max(v, 0)
}

// place gives s the border box (x, y, w, h) and arranges its children.
func (l *lay) place(s *sized, x, y, w, h float64) *Box {
	w, h = math.Max(w, 0), math.Max(h, 0)
	b := &Box{Node: s.n, Rect: rect(x, y, w, h), Text: s.text}
	pad := l.box(s.n, "padding")
	bw, _ := l.length(s.n, "border")
	ix, iy := x+pad[3]+bw, y+pad[0]+bw
	iw, ih := math.Max(w-pad[1]-pad[3]-2*bw, 0), math.Max(h-pad[0]-pad[2]-2*bw, 0)
	b.Inner = rect(ix, iy, iw, ih)
	if len(s.kids) == 0 {
		return b
	}
	ax := l.axis(s.n)
	align := l.word(s.n, "align", "stretch")
	if ax == "stack" {
		for _, k := range s.kids {
			if hidden(k.n) || isItemTemplate(s.n, k.n) {
				continue
			}
			mg := l.box(k.n, "margin")
			a := l.word(k.n, "align-self", align)
			cw, cx := cross(a, k.w, iw-mg[1]-mg[3], l.hasLen(k.n, "width"))
			ch, cy := cross(a, k.h, ih-mg[0]-mg[2], l.hasLen(k.n, "height"))
			b.Children = append(b.Children, l.place(k, ix+mg[3]+cx, iy+mg[0]+cy, cw, ch))
		}
		return b
	}
	row := ax == "row"
	main, crossSize := iw, ih
	if !row {
		main, crossSize = ih, iw
	}
	gap, _ := l.length(s.n, "gap")
	var shown []*sized
	var used, grows, shrinkable float64
	for _, k := range s.kids {
		if hidden(k.n) || isItemTemplate(s.n, k.n) {
			continue
		}
		shown = append(shown, k)
		mg := l.box(k.n, "margin")
		if row {
			used += k.w + mg[1] + mg[3]
			if !l.hasLen(k.n, "width") {
				shrinkable += k.w * l.number(k.n, "shrink", 1)
			}
		} else {
			used += k.h + mg[0] + mg[2]
			if !l.hasLen(k.n, "height") {
				shrinkable += k.h * l.number(k.n, "shrink", 1)
			}
		}
		grows += l.grow(k.n)
	}
	if len(shown) > 1 {
		used += gap * float64(len(shown)-1)
	}
	free := main - used
	lead, between := 0.0, gap
	if free > 0 && grows == 0 {
		switch l.word(s.n, "justify", "start") {
		case "center":
			lead = free / 2
		case "end":
			lead = free
		case "space-between":
			if len(shown) > 1 {
				between += free / float64(len(shown)-1)
			}
		case "space-around":
			between += free / float64(len(shown))
			lead = free / float64(len(shown)) / 2
		}
	}
	pos := lead
	for _, k := range shown {
		mg := l.box(k.n, "margin")
		size := k.w
		fixed := l.hasLen(k.n, "width")
		if !row {
			size, fixed = k.h, l.hasLen(k.n, "height")
		}
		switch {
		case free > 0 && grows > 0:
			size += free * l.grow(k.n) / grows
		case free < 0 && !fixed && shrinkable > 0:
			size = math.Max(size+free*size*l.number(k.n, "shrink", 1)/shrinkable, 0)
		}
		dim := "width"
		if !row {
			dim = "height"
		}
		size = l.clamp(k.n, dim, size)
		a := l.word(k.n, "align-self", align)
		if row {
			pos += mg[3]
			ch, cy := cross(a, k.h, crossSize-mg[0]-mg[2], l.hasLen(k.n, "height"))
			b.Children = append(b.Children, l.place(k, ix+pos, iy+mg[0]+cy, size, ch))
			pos += size + mg[1] + between
		} else {
			pos += mg[0]
			cw, cx := cross(a, k.w, crossSize-mg[1]-mg[3], l.hasLen(k.n, "width"))
			b.Children = append(b.Children, l.place(k, ix+mg[3]+cx, iy+pos, cw, size))
			pos += size + mg[2] + between
		}
	}
	return b
}

func (l *lay) hasLen(n *gdl.Node, name string) bool { _, ok := l.length(n, name); return ok }

// cross sizes and offsets a child across the axis.
func cross(align string, pref, avail float64, fixed bool) (size, off float64) {
	avail = math.Max(avail, 0)
	if align == "stretch" && !fixed {
		return avail, 0
	}
	size = math.Min(pref, avail)
	switch align {
	case "center":
		off = (avail - size) / 2
	case "end":
		off = avail - size
	}
	return size, off
}

// rect rounds a float box to pixels, edges rounded so neighbours meet.
func rect(x, y, w, h float64) image.Rectangle {
	return image.Rect(int(math.Round(x)), int(math.Round(y)), int(math.Round(x+w)), int(math.Round(y+h)))
}

// Walk calls f on b and every box under it, parents first.
func (b *Box) Walk(f func(*Box)) {
	f(b)
	for _, c := range b.Children {
		c.Walk(f)
	}
}

// Find is the box of node id, or nil.
func (b *Box) Find(id string) *Box {
	var out *Box
	b.Walk(func(x *Box) {
		if out == nil && x.Node.ID == id {
			out = x
		}
	})
	return out
}

// Hit is the deepest box containing p, or nil.
func (b *Box) Hit(p image.Point) *Box {
	if !p.In(b.Rect) {
		return nil
	}
	for i := len(b.Children) - 1; i >= 0; i-- {
		if h := b.Children[i].Hit(p); h != nil {
			return h
		}
	}
	return b
}

func fmtSscan(s string, f *float64) (int, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	*f = v
	return 1, nil
}
