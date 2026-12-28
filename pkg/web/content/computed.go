package content

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// ComputedStyle is what getComputedStyle says of a property of n: "" if n is
// not in the document.
func (p *Page) ComputedStyle(n *dom.Node, prop string) string {
	return p.computedStyle(n, prop, true)
}

// ComputedValue is the computed value of a property of n, as computedStyleMap()
// has it: what ComputedStyle says, but for what the layout made of it, so that a
// width of 50% is that and no pixels.
func (p *Page) ComputedValue(n *dom.Node, prop string) string {
	return p.computedStyle(n, prop, false)
}

// computedStyle is both. laid is whether the layout counts.
func (p *Page) computedStyle(n *dom.Node, prop string, laid bool) string {
	for up := n; ; up = up.Up() {
		if up == nil {
			return ""
		}
		if up == p.Doc {
			break
		}
	}
	in := n.Parent
	if in == nil {
		in = n
	}
	p.settleStyles(in)
	st := p.Styles[n]
	if st == nil {
		st = css.Initial()
	}
	if prop == "--*" {
		return strings.Join(st.Vars.Names(), " ")
	}
	if strings.HasPrefix(prop, "--") {
		return st.Computed(prop, nil)
	}
	name := strings.ToLower(prop)
	name = css.Unaliased(name)
	if v, ok := css.ComputedShorthand(name, func(one string) string { return p.computedStyle(n, one, laid) }); ok {
		return v
	}
	if strings.HasPrefix(name, "border-") && strings.HasSuffix(name, "-radius") && n.Tag == "input" && st.Appearance != "none" && layout.FieldType(n) == "radio" {
		return "50%" // whatever its style says (LayoutTheme::AdjustRadioStyle)
	}
	if !laid {
		name = css.PhysicalName(name, st.RTL)
		return p.wholeURLs(p.styler.Unlaid(n, st, name))
	}
	// Only these depend on layout, which is not worth doing for the others.
	var used *css.Used
	if strings.HasSuffix(name, "width") && !strings.HasPrefix(name, "m") || strings.HasSuffix(name, "height") && !strings.HasPrefix(name, "m") ||
		strings.HasSuffix(name, "-size") || strings.HasPrefix(name, "transform") || strings.HasPrefix(name, "perspective") ||
		strings.HasPrefix(name, "margin") || strings.HasPrefix(name, "padding") {
		if b := p.boxIndex().Box(n); b != nil {
			used = &css.Used{W: b.W, H: b.H, Pad: b.Pad, Border: b.BorderW, Margin: b.Margin}
			if up := p.boxIndex().Box(n.Parent); up != nil && up.Legend == b { // the layout has raised it by them
				for _, i := range []int{0, 2} {
					used.Margin[i], _ = css.Resolve(st.Margin[i], st.FontSize, up.ContentW)
				}
			}
		}
	}
	if used == nil && (name == "width" || name == "height" || strings.HasSuffix(name, "e-size") || strings.HasSuffix(name, "k-size") || strings.HasSuffix(name, "-origin")) &&
		(n.IsPicture() || slices.Contains([]string{"svg", "canvas", "video", "iframe"}, n.Tag)) && p.boxIndex().Box(n) == nil {
		if _, _, w, h, ok := p.boxIndex().NodeRect(n); ok { // it stands in a line without edges of its own
			used = &css.Used{W: w, H: h}
		}
	}
	if used == nil && st.Display == "inline" && p.boxIndex().Box(n) == nil && strings.HasSuffix(name, "-origin") {
		used = &css.Used{} // a box of a line has none
	}
	name = css.PhysicalName(name, st.RTL)
	if used != nil {
		for _, v := range []*float64{&used.W, &used.H} {
			*v = math.Floor(*v*64+1e-6) / 64
		}
	}
	if used == nil && name == "transform" && p.undrawn(n) {
		return "none"
	}
	v := p.styler.Computed(n, "", st, name, used)
	if strings.Contains(v, `url("`) {
		v = p.wholeURLs(v)
	}
	if n.NS != "" && n.Parent != nil {
		inner := n.Tag == "svg" && n.Parent.NS != ""
		switch {
		case name == "overflow-clip-margin" && n.Tag == "svg" && v == "0px":
			return "content-box"
		case name == "transform-origin" && used == nil && st.TransformOrigin == "" && (n.Tag != "svg" || inner && n.Parent.Tag != "foreignObject"):
			return "0px 0px"
		case inner && (name == "width" || name == "height") && n.HasAttr(name): // its attributes are no declarations
			return "auto"
		case name == "display" && v == "none" && (n.Tag == "style" || n.Tag == "script" || n.Tag == "title"):
			return "inline"
		case name == "display" && v == "inline" && (n.Tag == "text" || n.Tag == "foreignObject"):
			return "block"
		}
	}
	switch name {
	case "grid-template-columns", "grid-template-rows":
		if !strings.HasSuffix(st.Display, "grid") || strings.HasPrefix(v, "subgrid") {
			break
		}
		if b := p.boxIndex().Box(n); b != nil {
			sizes := b.GridCols
			if name == "grid-template-rows" {
				sizes = b.GridRows()
			}
			if len(sizes) == 0 {
				break
			}
			out := make([]string, len(sizes))
			for i, s := range sizes {
				out[i] = pxText(s / st.Zoomed())
			}
			return strings.Join(out, " ")
		}
	case "width", "height":
		if v == "auto" && n.NS != "" && n.Tag != "svg" && n.Tag != "use" && n.HasAttr(name) {
			if f, err := strconv.ParseFloat(n.Get(name), 64); err == nil {
				return pxText(f)
			}
		}
	case "display":
		if strings.HasPrefix(v, "inline") && p.standsAlone(n, st) {
			if v = strings.TrimPrefix(strings.TrimPrefix(v, "inline"), "-"); v == "" {
				return "block"
			}
		}
	case "min-width", "min-height":
		if v == "auto" && (st.Display == "none" || !p.isItem(n) || p.undrawn(n.Above()) || st.Position == "absolute" || st.Position == "fixed") {
			return "0px"
		}
	case "top", "right", "bottom", "left":
		return p.insetText(n, st, name, v)
	case "overflow-x", "overflow-y":
		switch {
		case v == "visible" && n.Tag == "svg" && n.Parent.NS == "":
			return "hidden"
		case v == "hidden" && n.Tag == "textarea":
			return "auto"
		}
	}
	return v
}

// Zoomed is how much larger the lengths of n are than its style says.
func (p *Page) Zoomed(n *dom.Node) float64 { return p.Styles[n].Zoomed() }

// wholeURLs writes each url("...") in v with its whole address.
func (p *Page) wholeURLs(v string) string {
	var out strings.Builder
	for {
		at := strings.Index(v, `url("`)
		if at < 0 {
			return out.String() + v
		}
		at += len(`url("`)
		end := strings.IndexByte(v[at:], '"')
		if end < 0 {
			return out.String() + v
		}
		ref := v[at : at+end]
		if whole, err := p.Resolve(ref); err == nil && !strings.HasPrefix(ref, "#") {
			ref = whole
		}
		out.WriteString(v[:at] + ref)
		v = v[at+end:]
	}
}

// isItem reports whether n is laid out by a flex or grid container.
func (p *Page) isItem(n *dom.Node) bool {
	for up := n.Above(); up != nil; up = up.Above() {
		if up.ShadowHost != nil {
			continue
		}
		st := p.Styles[up]
		if st == nil {
			return false
		}
		if st.Display != "contents" {
			return strings.HasSuffix(st.Display, "flex") || strings.HasSuffix(st.Display, "grid")
		}
	}
	return false
}

// insetText is where an edge of a positioned element is, in pixels. v is what
// its style says, which is all that is known of other elements.
func (p *Page) insetText(n *dom.Node, st *css.Style, side, v string) string {
	if st.Position != "relative" && st.Position != "absolute" && st.Position != "fixed" || strings.HasSuffix(v, "px") {
		return v
	}
	b := p.boxIndex().Box(n)
	if b == nil {
		return v
	}
	z := st.Zoomed()
	x, y := 0.0, 0.0
	w, h, _, _ := p.Viewport()
	if st.Position == "relative" {
		if up := p.boxIndex().Box(n.Up()); up != nil {
			w, h = up.ContentW, up.ContentH
		}
	} else if st.Position == "absolute" {
		for up := n.Up(); up != nil; up = up.Up() {
			ust := p.Styles[up]
			if ust == nil || ust.Position == "" || ust.Position == "static" {
				if ust == nil || ust.Transform == "" || ust.Transform == "none" {
					continue
				}
			}
			if in := p.boxIndex().Box(up); in != nil {
				x, y = in.X+in.BorderW[3], in.Y+in.BorderW[0]
				w, h = in.W-in.BorderW[1]-in.BorderW[3], in.H-in.BorderW[0]-in.BorderW[2]
			}
			break
		}
	}
	dx, dy := b.MovedBy(st)
	near, far, room, size, place := st.Left, st.Right, w, b.W+b.Margin[1]+b.Margin[3], b.X-b.Margin[3]-x-dx
	if side == "top" || side == "bottom" {
		near, far, room, size, place = st.Top, st.Bottom, h, b.H+b.Margin[0]+b.Margin[2], b.Y-b.Margin[0]-y-dy
	}
	from, ok := css.Resolve(near, st.FontSize, room)
	ok = ok && near.Unit != css.UnitAuto
	to, tok := css.Resolve(far, st.FontSize, room)
	tok = tok && far.Unit != css.UnitAuto
	first := side == "top" || side == "left"
	if st.Position == "relative" {
		if !ok && tok {
			from = -to
		}
		if !ok && !tok {
			from = 0
		}
		if to = -from; first {
			to = from
		} else if tok {
			to, _ = css.Resolve(far, st.FontSize, room)
		}
		return pxText(to / z)
	}
	if !ok {
		if from = place; tok {
			from = room - to - size
		}
	}
	if first {
		return pxText(from / z)
	}
	if !tok {
		to = room - from - size
	}
	return pxText(to / z)
}

func pxText(v float64) string {
	v = math.Floor(v*64+1e-6) / 64
	if v == 0 {
		v = 0 // not -0
	}
	return strconv.FormatFloat(v, 'g', 6, 64) + "px"
}

// undrawn reports whether n is in something that isn't displayed.
func (p *Page) undrawn(n *dom.Node) bool {
	for ; n != nil; n = n.Above() {
		if st := p.Styles[n]; st != nil && st.Display == "none" {
			return true
		}
	}
	return false
}
