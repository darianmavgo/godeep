package content

import (
	"cmp"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// What the developer tools show of an element beside its rules.

// UsedFonts are the fonts of the text in n and in its children, the most used first.
func (p *Page) UsedFonts(n *dom.Node) (l []skia.FontUse) {
	if n.Type == dom.TypeText {
		n = n.Parent
	}
	own := func(b *layout.Box, n *dom.Node) bool {
		if n.Type == dom.TypeText {
			n = n.Parent
		}
		return b != nil && n != nil
	}
	in := func(of *dom.Node) bool { // two layers deep, as in Chromium
		return of == n || of != nil && of.Up() == n
	}
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		if b == nil {
			return
		}
		for i := range b.Lines {
			for _, r := range b.Lines[i].Runs {
				if r.Box != nil {
					walk(r.Box)
				} else if r.Face != nil && r.Node != nil && own(b, r.Node) && in(r.Node) {
					l = r.Face.Uses(l, r.Text)
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(p.ensureBox())
	slices.SortStableFunc(l, func(a, b skia.FontUse) int { return cmp.Compare(b.Glyphs, a.Glyphs) })
	return l
}

// Painted are elements of a page, the first painted first, and where they are.
type Painted struct {
	p  *Page
	of []*dom.Node
	at [][4]float64
}

func (p *Page) Painted(l []*dom.Node) *Painted {
	w := &Painted{p: p}
	for _, n := range l {
		if x, y, r, b, ok := p.Rect(n); ok {
			w.of, w.at = append(w.of, n), append(w.at, [4]float64{x, y, x + r, y + b})
		}
	}
	return w
}

// Behind are the colors that may be behind the text of n, which has nothing else in it,
// and how opaque the text is by the opacity of what it is in. There are none if they
// can't be told. As in Chromium what counts is every element painted before n that the
// text overlaps.
func (w *Painted) Behind(n *dom.Node) (l []color.NRGBA, opacity float64) {
	p := w.p
	opacity = 1
	if len(n.Children) != 1 || n.Children[0].Type != dom.TypeText {
		return nil, opacity
	}
	l = []color.NRGBA{{255, 255, 255, 255}}
	if p.DarkMode() && strings.Contains(p.ComputedStyle(n, "color-scheme"), "dark") {
		l[0] = color.NRGBA{18, 18, 18, 255}
	}
	if st := p.Styles[n]; st.Forced() {
		l[0] = st.Canvas()
	}
	x, y, r, b, ok := p.Rect(n)
	if !ok {
		return l, opacity
	}
	r, b = x+r, y+b
	// Blink rounds the place of the text to whole pixels around it.
	if q, ok := p.QuadsOf(n.Children[0]); ok {
		x, y = math.Floor(q.Border[0]), math.Floor(q.Border[1])
		r, b = math.Ceil(q.Border[4]), math.Ceil(q.Border[5])
	}
	for i, e := range w.of {
		st, at := p.Styles[e], w.at[i]
		if e != n && (math.Round(at[0]) >= r || math.Round(at[1]) >= b || math.Round(at[2]) <= x || math.Round(at[3]) <= y) {
			continue
		}
		switch {
		case st == nil:
			continue
		case e.NS != "" || slices.Contains([]string{"canvas", "embed", "img", "object", "picture", "video"}, e.Tag):
			l = nil
			continue
		case e != n && st.Visibility == "hidden":
			continue
		}
		if st.Opacity < 1 {
			for up := n; up != nil; up = up.Above() {
				if up == e {
					opacity *= st.Opacity
				}
			}
		}
		c := st.Background
		c.A = uint8(float64(c.A)*st.Opacity + .5)
		found := c.A > 0
		if c.A == 255 {
			l = []color.NRGBA{c}
		} else if found && len(l) == 0 {
			l = append(l, c)
		} else if found {
			for i := range l {
				l[i] = over(c, l[i])
			}
		}
		if v := p.ComputedStyle(e, "background-image"); v != "none" && v != "" {
			stops := css.GradientColors(v)
			switch {
			case strings.Contains(v, "url(") || len(stops) == 0 || len(l) > 1: // one gradient on another is too much
				l = nil
			case len(l) == 0:
				l = stops
			default:
				on := l[0]
				l = nil
				for _, s := range stops {
					found = found || s.A > 0
					l = append(l, over(s, on))
				}
			}
		}
		if e == n {
			break
		}
		if found && (at[0] > x || at[1] > y || at[2] < r || at[3] < b) {
			l = nil // only what is behind all of it counts
		}
	}
	return l, opacity
}

func over(c, on color.NRGBA) color.NRGBA {
	a, b := float64(c.A)/255, float64(on.A)/255
	all := a + b*(1-a)
	if all == 0 {
		return color.NRGBA{}
	}
	mix := func(x, y uint8) uint8 { return uint8((float64(x)*a+float64(y)*b*(1-a))/all + .5) }
	return color.NRGBA{mix(c.R, on.R), mix(c.G, on.G), mix(c.B, on.B), uint8(all*255 + .5)}
}

// Animated is an animation and what it sets.
type Animated struct {
	Name  string // of its keyframes, "" if a script made it
	Props [][2]string
}

// AnimatedStyles are the values that animations, the strongest first, and transitions
// give n now.
func (p *Page) AnimatedStyles(n *dom.Node) (animations []Animated, transitions [][2]string) {
	p.settleStyles(n)
	runs := slices.Clone(p.motions.of[mover{n, ""}])
	slices.Reverse(runs)
	for _, run := range runs {
		if !run.key.animation {
			if !run.ended && !run.quiet {
				transitions = append(transitions, [2]string{run.key.name, p.ComputedStyle(n, run.key.name)})
			}
			continue
		}
		a := Animated{}
		if run.key.ofCSS() {
			a.Name = run.key.name
		}
		props := slices.Clone(p.motions.covers[mover{n, ""}])
		slices.Sort(props)
		for _, name := range slices.Compact(props) {
			a.Props = append(a.Props, [2]string{name, p.ComputedStyle(n, name)})
		}
		if len(a.Props) > 0 {
			animations = append(animations, a)
		}
	}
	return animations, transitions
}

// ResolveValue is what a value comes to for n in the property prop, or in none if prop
// is "". A value that can't be told is given back.
func (p *Page) ResolveValue(n *dom.Node, prop, value string) string {
	p.settleStyles(n)
	st := p.Styles[n]
	if st == nil || p.styler == nil {
		return value
	}
	v := css.WithVars(value, st)
	if prop != "" && !strings.HasPrefix(prop, "--") && css.ValueText != nil {
		if said, ok := css.ValueText(prop, v); ok {
			v = said
		} else {
			prop = ""
		}
	}
	base, percent := 0.0, strings.Contains(v, "%")
	if percent {
		up := n.Up()
		if up == nil || prop == "" || p.boxIndex().Box(n) == nil {
			return value
		}
		b := p.boxIndex().Box(up)
		if b == nil {
			return v
		}
		switch prop {
		case "height", "min-height", "max-height", "top", "bottom":
			base = b.ContentH
		case "width", "min-width", "max-width", "left", "right", "margin-top", "margin-right", "margin-bottom", "margin-left",
			"padding-top", "padding-right", "padding-bottom", "padding-left":
			base = b.ContentW
		case "font-size":
			base = p.Styles[up].FontSize
		default:
			return v
		}
	}
	if c, current, ok := css.ParseColor(v); ok && !current {
		return css.RGBText(c)
	}
	if v == "" || prop == "" && strings.IndexByte("0123456789.+-cm", v[0]) < 0 {
		return v
	}
	if strings.Trim(v, "0123456789.+-") == "" {
		return v // a number
	}
	of := st
	if prop == "font-size" && n.Up() != nil && p.Styles[n.Up()] != nil {
		of = p.Styles[n.Up()]
	}
	if px, ok := p.styler.ToPx(v, of, base); ok {
		return css.PxText(px)
	}
	return v
}

// Styled counts how often the styles of p were brought up to date.
func (p *Page) Styled() int { return p.motions.born }

// RefreshStylesIfDue brings the styles up to date if something changed.
func (p *Page) RefreshStylesIfDue() { p.settleStyles(nil) }
