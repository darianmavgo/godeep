// Package paint turns laid-out gdl boxes into a display list: fills,
// rounded rectangles, lines, text runs and icons in device pixels, with
// colors, states (:hover, :active, …) and opacity resolved. A rasterizer
// (pkg/gdl/raster on the CPU, later the GPU) draws the list; nothing here
// touches pixels, so the list is pinned by host tests as plain data.
package paint

import (
	"image"
	"image/color"
	"strconv"
	"strings"

	"godeep/kernel/style"
	"godeep/pkg/gdl"
	"godeep/pkg/gdl/layout"
)

// Kind is what an Op draws.
type Kind int

const (
	Fill   Kind = iota // Rect in Color, corners rounded by Radius
	Shadow             // a soft shadow under Rect: Radius corners, Blur spread
	Text               // Text in Rect (clipped to it, cut with … if too wide), vertically centered
	Icon               // the icon named Text, scaled to Rect
)

// Op is one drawing operation.
type Op struct {
	Kind   Kind
	Node   string // the node it came from
	Rect   image.Rectangle
	Color  color.NRGBA
	Radius float32
	Blur   float32
	Text   string
	Font   string // "ui" or "mono"
	Bold   bool
	Size   float64 // font size in device pixels
}

// Env is what painting needs from outside: the style sheet's variables,
// the scale, and which node the pointer is over or pressing.
type Env struct {
	Vars  map[string]string
	Scale float64
	Hover string // the id of the node under the pointer ("" none); its ancestors hover too
	Press string // the id of the node being pressed
}

// DefaultText is the text color when a node has none and the sheet has no --fg.
var DefaultText = color.NRGBA{0xc0, 0xca, 0xf5, 0xff}

// Paint is the display list for b and everything under it, back to front.
func Paint(b *layout.Box, env Env) []Op {
	if env.Scale <= 0 {
		env.Scale = 1
	}
	p := &painter{env: env, hover: map[string]bool{}, press: map[string]bool{}}
	mark(b, env.Hover, p.hover)
	mark(b, env.Press, p.press)
	p.box(b, 1)
	return p.ops
}

// mark sets id and its ancestors in set.
func mark(b *layout.Box, id string, set map[string]bool) bool {
	if id == "" {
		return false
	}
	in := b.Node.ID == id
	for _, c := range b.Children {
		if mark(c, id, set) {
			in = true
		}
	}
	if in {
		set[b.Node.ID] = true
	}
	return in
}

type painter struct {
	env          Env
	hover, press map[string]bool
	ops          []Op
}

// value is n's property for its current states: the last matching state
// in gdl.States order (weakest first: a workspace that is occupied and
// active looks active, and hover shows over both) wins over the plain value.
func (p *painter) value(n *gdl.Node, prop string) []string {
	v := n.Props[prop]
	for _, st := range gdl.States {
		sv, ok := n.Props[prop+":"+st]
		if !ok {
			continue
		}
		on := false
		switch st {
		case "hover":
			on = p.hover[n.ID]
		case "press":
			on = p.press[n.ID]
		default:
			on = gdl.Truthy(n.Item[st])
		}
		if on {
			v = sv
		}
	}
	return v
}

func (p *painter) tok(t string) string {
	for i := 0; i < 16 && gdl.IsVar(t); i++ {
		v, ok := p.env.Vars[t[len("var(--"):len(t)-1]]
		if !ok {
			return ""
		}
		t = strings.TrimSpace(v)
	}
	return t
}

func (p *painter) color(n *gdl.Node, prop string) (color.NRGBA, bool) {
	v := p.value(n, prop)
	if len(v) != 1 {
		return color.NRGBA{}, false
	}
	c, err := style.ParseColor(p.tok(v[0]))
	return c, err == nil
}

func (p *painter) length(n *gdl.Node, prop string) float64 {
	v := p.value(n, prop)
	if len(v) != 1 {
		return 0
	}
	l, err := style.ParseLength(p.tok(v[0]))
	if err != nil {
		return 0
	}
	return l * p.env.Scale
}

func (p *painter) number(n *gdl.Node, prop string, def float64) float64 {
	v := p.value(n, prop)
	if len(v) != 1 {
		return def
	}
	var f float64
	if _, err := parseFloat(v[0], &f); err != nil {
		return def
	}
	return f
}

func fade(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(float64(c.A)*a + 0.5)
	return c
}

func (p *painter) box(b *layout.Box, alpha float64) {
	n := b.Node
	if strings.Join(p.value(n, "visible"), "") == "no" {
		return
	}
	alpha *= clamp01(p.number(n, "opacity", 1))
	if alpha <= 0 {
		return
	}
	rad := float32(p.length(n, "radius"))
	if blur := p.length(n, "shadow"); blur > 0 {
		sc, ok := p.color(n, "shadow-color")
		if !ok {
			sc = color.NRGBA{0, 0, 0, 0x60}
		}
		p.ops = append(p.ops, Op{Kind: Shadow, Node: n.ID, Rect: b.Rect, Color: fade(sc, alpha), Radius: rad, Blur: float32(blur)})
	}
	bg, hasBG := p.color(n, "background")
	if bw := p.length(n, "border"); bw > 0 {
		if bc, ok := p.color(n, "border-color"); ok && bc.A > 0 {
			w := max(int(bw+0.5), 1)
			if hasBG && bg.A > 0 {
				// The border color under the whole box, the background inset.
				p.ops = append(p.ops,
					Op{Kind: Fill, Node: n.ID, Rect: b.Rect, Color: fade(bc, alpha), Radius: rad},
					Op{Kind: Fill, Node: n.ID, Rect: b.Rect.Inset(w), Color: fade(bg, alpha), Radius: max(rad-float32(w), 0)})
			} else {
				// Only the frame (square corners: the CPU rasterizer has no stroke).
				p.frame(n.ID, b.Rect, w, fade(bc, alpha))
			}
			hasBG = false
		}
	}
	if hasBG && bg.A > 0 {
		p.ops = append(p.ops, Op{Kind: Fill, Node: n.ID, Rect: b.Rect, Color: fade(bg, alpha), Radius: rad})
	}
	if bb := p.length(n, "border-bottom"); bb > 0 {
		if bc, ok := p.color(n, "border-color"); ok && bc.A > 0 {
			h := max(int(bb+0.5), 1)
			p.ops = append(p.ops, Op{Kind: Fill, Node: n.ID, Rect: image.Rect(b.Rect.Min.X, b.Rect.Max.Y-h, b.Rect.Max.X, b.Rect.Max.Y), Color: fade(bc, alpha)})
		}
	}
	switch n.Kind {
	case "text":
		if b.Text != "" && !b.Inner.Empty() {
			fg, ok := p.color(n, "color")
			if !ok {
				fg = DefaultText
				if c, err := style.ParseColor(strings.TrimSpace(p.env.Vars["fg"])); err == nil {
					fg = c
				}
			}
			font, bold, size := layout.TextStyle(n, p.env.Vars, p.env.Scale)
			if w := p.value(n, "weight"); len(w) == 1 {
				bold = w[0] == "bold"
			}
			p.ops = append(p.ops, Op{Kind: Text, Node: n.ID, Rect: b.Inner, Color: fade(fg, alpha), Text: b.Text, Font: font, Bold: bold, Size: size})
		}
	case "icon":
		if src := n.Value("src"); len(src) >= 2 && !b.Inner.Empty() {
			c, _ := p.color(n, "color")
			p.ops = append(p.ops, Op{Kind: Icon, Node: n.ID, Rect: b.Inner, Text: src[1 : len(src)-1], Color: fade(c, alpha)})
		}
	}
	for _, c := range b.Children {
		p.box(c, alpha)
	}
}

// frame appends four fills around the inside edge of r.
func (p *painter) frame(id string, r image.Rectangle, w int, c color.NRGBA) {
	p.ops = append(p.ops,
		Op{Kind: Fill, Node: id, Rect: image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w), Color: c},
		Op{Kind: Fill, Node: id, Rect: image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y), Color: c},
		Op{Kind: Fill, Node: id, Rect: image.Rect(r.Min.X, r.Min.Y+w, r.Min.X+w, r.Max.Y-w), Color: c},
		Op{Kind: Fill, Node: id, Rect: image.Rect(r.Max.X-w, r.Min.Y+w, r.Max.X, r.Max.Y-w), Color: c},
	)
}

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

func parseFloat(s string, f *float64) (int, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	*f = v
	return 1, nil
}
