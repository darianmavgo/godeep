package layout

import (
	"image"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// Inline is the part of an inline element (a link, code, a badge) that is on
// one line: its border box.
type Inline struct {
	Node       *dom.Node
	Style      *css.Style
	X, Y, W, H float64
	BorderW    [4]float64 // top right bottom left
	Cut        [2]bool    // it goes on: from the line before, on the line after
	Faint      float64    // what the opacity of those it is in takes away
	taller     bool       // it is as high as an element in it
}

// Painted reports whether there is anything to paint for it but its content.
func (in *Inline) Painted() bool {
	st := in.Style
	return st != nil && (st.HasBG && st.Background.A > 0 || st.Pictured() || len(st.BoxShadows) > 0 ||
		in.BorderW != [4]float64{} || st.Outline.Width > 0 && st.Outline.Style != "" && st.Outline.Style != "none")
}

// Box is the box to paint for it.
func (in *Inline) Box() *Box {
	b := &Box{Node: in.Node, Style: in.Style, X: in.X, Y: in.Y, W: in.W, H: in.H, BorderW: in.BorderW}
	if st := in.Style; st != nil {
		if in.Cut[0] || in.Cut[1] { // where it goes on there are no round corners
			c := *st
			if !c.CornersDiffer {
				c.CornerRadius, c.CornersDiffer = [4]css.Length{c.BorderRadius, c.BorderRadius, c.BorderRadius, c.BorderRadius}, true
			}
			if in.Cut[0] {
				c.CornerRadius[0], c.CornerRadius[3] = css.Length{Unit: css.UnitPx}, css.Length{Unit: css.UnitPx}
				c.CornerTall[0], c.CornerTall[3] = c.CornerRadius[0], c.CornerRadius[3]
			}
			if in.Cut[1] {
				c.CornerRadius[1], c.CornerRadius[2] = css.Length{Unit: css.UnitPx}, css.Length{Unit: css.UnitPx}
				c.CornerTall[1], c.CornerTall[2] = c.CornerRadius[1], c.CornerRadius[2]
			}
			c.BorderRadius = c.CornerRadius[0]
			b.Style = &c
		}
	}
	return b
}

// upright is how something stands on a line: how far it goes up and down from
// its own baseline, and how far that is above the line's. With an edge, "top"
// or "bottom", it goes to that edge of the line instead.
type upright struct {
	up, down, rise float64
	edge           string
	moved          [2]float64 // how far position: relative takes it from its place
	look           *look      // how it differs from plain text, nil if it doesn't
}

func (e *engine) styleFace(st *css.Style) *skia.Face {
	return e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic").Spaced(st.LetterSpacing).Varied(st.FontAxes.Settings, st.FontAxes.Wide, st.FontAxes.Plain).Featured(st.Features())
}

// align sets the rise of u, which has style st in an element with style
// parent, as CSS's vertical-align says.
func (e *engine) align(u upright, st, parent *css.Style) upright {
	switch st.VerticalAlign {
	case "", "baseline", "inherit":
	case "sub":
		u.rise = -(parent.FontSize/5 + e.styleFace(parent).Pixel())
	case "super":
		u.rise = parent.FontSize/3 + e.styleFace(parent).Pixel()
	case "middle":
		x := parent.FontSize / 2
		if m := e.styleFace(parent).Face.Metrics(); m.XHeight > 0 {
			x = float64(m.XHeight) / 64
		}
		u.rise = (x - u.up + u.down) / 2
	case "text-top":
		u.rise = e.styleFace(parent).Ascent - u.up
	case "text-bottom":
		u.rise = u.down - e.styleFace(parent).Descent
	case "top", "bottom":
		u.edge = st.VerticalAlign
	default:
		if l, ok := css.ParseLength(st.VerticalAlign); ok {
			lineH, _, _ := e.strut(st)
			u.rise, _ = css.Resolve(l, st.FontSize, lineH)
		}
	}
	return u
}

// isInline reports whether n is on lines with what is around it. Whatever its
// display says, that isn't so for what floats, is out of the flow, or is in a
// flex or grid container.
func (e *engine) isInline(n *dom.Node) bool {
	st := e.style(n)
	if st.Display != "inline" || st.Float == "left" || st.Float == "right" || outOfFlow(st) {
		return false
	}
	p := parent(n)
	for p != nil && p.Type == dom.TypeElement && e.style(p).Display == "contents" {
		p = parent(p)
	}
	if p == nil {
		return false
	}
	switch e.style(p).Display {
	case "flex", "inline-flex", "grid", "inline-grid":
		return false
	}
	return true
}

// standing is how the text in n stands on its line.
func (e *engine) standing(n *dom.Node) upright {
	if u, ok := e.stands[n]; ok {
		return u
	}
	u := e.findStanding(n)
	e.stands[n] = u
	return u
}

func (e *engine) findStanding(n *dom.Node) upright {
	st := e.style(n)
	_, up, down := e.strut(st)
	u := upright{up: up, down: down, look: looks(nil, 0, unseen(st))}
	if n == nil {
		return u
	}
	if up := parent(n); up != nil && st.Display == "contents" { // there is no box of its own
		p := e.standing(up)
		u.rise, u.edge = p.rise, p.edge
		var lines []Decor
		if p.look != nil {
			lines = p.look.decor
		}
		u.look = looks(lines, p.look.gone(), unseen(st))
		return u
	}
	if parent(n) == nil || !e.isInline(n) {
		if d := e.decorated(n, st, false, 0); d != nil {
			u.look = looks(d, 0, unseen(st))
		}
		return u
	}
	p := e.standing(parent(n))
	u = e.align(u, st, e.style(parent(n)))
	u.rise += p.rise
	if u.edge == "" {
		u.edge = p.edge
	}
	if d, f := e.decorated(n, st, true, u.rise), 1-(1-p.look.gone())*st.Opacity; d != nil || f > 0 {
		u.look = looks(d, f, unseen(st))
	}
	return u
}

// standingBox is how a box or picture of n stands on its line: up and down
// are from its baseline to the edges of its margin.
func (e *engine) standingBox(n *dom.Node, st *css.Style, up, down float64) upright {
	p := e.standing(parent(n))
	u := e.align(upright{up: up, down: down}, st, e.style(parent(n)))
	u.rise += p.rise
	if f := p.look.gone(); f > 0 || unseen(st) {
		u.look = looks(nil, f, unseen(st))
	}
	if u.edge == "" {
		u.edge = p.edge
	}
	return u
}

// baseline is how far below its top the baseline of an inline box is.
func baseline(b *Box, st *css.Style) (float64, bool) {
	if st.Contains(css.ContainLayout) {
		return 0, false
	}
	if b.base != 0 && (b.Node == nil || b.Node.Tag != "textarea" || st.OverflowY == "clip") {
		return b.base - b.Y, true
	}
	if n := b.Node; n != nil {
		if n.Tag == "input" && strings.EqualFold(n.Get("type"), "color") { // below its color
			return b.H - b.BorderW[2] - b.Pad[2] - 4, true
		}
		if n.Tag == "input" { // a check box stands on the line
			return b.H, true
		}
		if n.Tag == "select" && !IsMenu(n) { // a list
			return b.H - 3, true
		}
		if n.Tag == "textarea" || n.Tag != "button" && st.Display == "inline-block" && scrolls(st) && st.BaselineSource == "" {
			return 0, false
		}
	}
	last := st.Display == "inline-block"
	if st.BaselineSource != "" {
		last = st.BaselineSource == "last"
	}
	y, ok := lineBaseline(b, last)
	if !ok && b.Node != nil && b.Node.Tag == "button" { // an empty one stands on the bottom of its content
		return b.H - b.BorderW[2] - b.Pad[2], true
	}
	return y - b.Y, ok
}

// lineBaseline is the baseline of the last, or first, line in b.
func lineBaseline(b *Box, last bool) (y float64, ok bool) {
	y, ok = lineBaselineIn(b, last)
	if b.from == nil || b.from.like1 == nil {
		return y, ok
	}
	l := &b.from.like1.leans[0]
	if last {
		l = &b.from.like1.leans[1]
	}
	if *l = (lean{asked: true, ok: ok}); ok {
		l.at = y - b.Y
	}
	return y, ok
}

func lineBaselineIn(b *Box, last bool) (float64, bool) {
	b.open()
	if b.base != 0 {
		return b.base, true
	}
	if n := len(b.Lines); n > 0 {
		if last {
			return b.Lines[n-1].Baseline, true
		}
		return b.Lines[0].Baseline, true
	}
	for i := range b.Children {
		c := b.Children[i]
		if last {
			c = b.Children[len(b.Children)-1-i]
		}
		if c == nil || c.Style != nil && !c.Anon && (outOfFlow(c.Style) || c.Style.Float == "left" || c.Style.Float == "right") {
			continue
		}
		end := last
		if last && c.Style != nil && !c.Anon && (b.Style == nil || asBlock(b.Style.Display)) {
			switch d := c.Style.Display; { // BlockLayoutAlgorithm::PropagateBaselineFromBlockChild
			case strings.HasSuffix(d, "table"):
				continue
			case strings.HasSuffix(d, "flex"), strings.HasSuffix(d, "grid"):
				end = false // it stands on its first line, if it scrolls too
			case c.Style.Overflow == "hidden" && c.Style.OverflowY != "clip":
				return c.Y + c.H + c.Margin[2], true // what scrolls stands on its bottom edge
			}
		}
		if y, ok := lineBaseline(c, end); ok {
			return y, true
		}
		if b.Style != nil && !b.Anon && (strings.HasSuffix(b.Style.Display, "flex") || strings.HasSuffix(b.Style.Display, "grid")) {
			return c.Y + c.H, true // its first item stands on its bottom edge
		}
	}
	return 0, false
}

// inlines finds the parts of inline elements that are on lines, whose runs
// have their places.
func (e *engine) inlines(lines []Line) {
	type place struct{ line, i int }
	seen := map[*dom.Node]place{}
	var chain []int
	var up []*dom.Node
	for li := range lines {
		ln := &lines[li]
		var last *dom.Node
		for ri := range ln.Runs {
			r := &ln.Runs[ri]
			n := r.Node
			if n != nil && (r.Box != nil || r.picture() || n.Tag == "br") {
				n = parent(n)
			}
			if n == nil {
				continue
			}
			if n != last {
				last, chain, up = n, chain[:0], up[:0]
				for ; n != nil && n.Type == dom.TypeElement; n = parent(n) {
					st := e.style(n)
					if st.Display == "contents" {
						continue
					}
					if !e.isInline(n) {
						break
					}
					up = append(up, n)
				}
				down := 0.0 // how far position: relative takes n
				for i := len(up) - 1; i >= 0; i-- {
					n := up[i]
					if st := e.style(n); st.Position == "relative" {
						down += relativeOffset(st, 0, 0)[1]
					}
					at, ok := seen[n]
					if !ok || at.line != li {
						st := e.style(n)
						u := e.standing(n)
						rise := u.rise - down
						if u.edge != "" {
							rise = r.Rise
						}
						face := e.styleFace(st)
						pad := resolveSides(st.Padding, st.FontSize, 0)
						in := Inline{Node: n, Style: st, X: r.X, BorderW: st.BorderWidth, Faint: e.standing(parent(n)).look.gone()}
						in.Y = ln.Baseline - rise - face.Ascent - pad[0] - in.BorderW[0]
						in.H = face.Ascent + face.Descent + pad[0] + pad[2] + in.BorderW[0] + in.BorderW[2]
						if ok && !st.Cloned {
							in.Cut[0], in.BorderW[3] = true, 0
							before := &lines[at.line].Inlines[at.i]
							before.Cut[1], before.BorderW[1] = true, 0
						}
						at = place{li, len(ln.Inlines)}
						seen[n] = at
						ln.Inlines = append(ln.Inlines, in)
					}
					chain = append(chain, at.i)
				}
			}
			x0, x1 := r.X, r.X+r.W
			if r.Box != nil {
				x0, x1 = r.Box.X-r.Box.Margin[3], r.Box.X+r.Box.W+r.Box.Margin[1]
			}
			for _, i := range chain {
				in := &ln.Inlines[i]
				end := max(in.X+in.W, x1)
				in.X = min(in.X, x0)
				in.W = end - in.X
			}
		}
		e.takeIn(ln.Inlines)
	}
}

// rect is where r is, on ln.
func (r *Run) rect(ln *Line) (x0, y0, x1, y1 float64) {
	switch {
	case r.Box != nil:
		return r.Box.X, r.Box.Y, r.Box.X + r.Box.W, r.Box.Y + r.Box.H
	case r.picture():
		return r.X, r.Y, r.X + r.ImgW, r.Y + r.ImgH
	case r.Face != nil:
		y := ln.Baseline - r.Rise
		return r.X, y - r.Face.Ascent, r.X + r.W, y + r.Face.Descent
	}
	return r.X, ln.Y, r.X + r.W, ln.Y + ln.H
}

// shift moves the lines of a box.
func shiftLines(lines []Line, dx, dy float64) {
	for i := range lines {
		ln := &lines[i]
		ln.Y += dy
		ln.Baseline += dy
		for j := range ln.Runs {
			ln.Runs[j].X += dx
			ln.Runs[j].Y += dy
			if ln.Runs[j].Box != nil {
				shiftBox(ln.Runs[j].Box, dx, dy)
			}
		}
		for j := range ln.Inlines {
			ln.Inlines[j].X += dx
			ln.Inlines[j].Y += dy
		}
	}
}

// framed reports whether a picture has more to it than the picture.
func framed(st *css.Style) bool {
	if transformed(st) || st.HasBG || st.Filters != nil || st.Masked() || st.Opacity < 1 || st.Outline.Width > 0 || len(st.BoxShadows) > 0 || st.BorderWidth != [4]float64{} {
		return true
	}
	for _, p := range st.Padding {
		if p.Value != 0 || p.Unit == css.UnitCalc {
			return true
		}
	}
	return false
}

// pictureRun is the run of a picture with margins m.
func pictureRun(img image.Image, w, h float64, m [4]float64, n *dom.Node, st *css.Style) Run {
	return Run{Img: img, ImgW: w, ImgH: h, W: m[3] + w + m[1], lead: m[3], drop: m[0], Node: n, Style: st}
}

// picture reports whether r is a picture, which may have no size.
func (r *Run) picture() bool { return r.Box == nil && r.Style != nil }

// halfLeading is what a line's height puts above its text.
func halfLeading(face *skia.Face, extra float64) float64 { return face.Floor(extra / 2) }

// trimLines takes from the first and the last line of b what text-box says,
// and returns how high they are then.
func (e *engine) trimLines(b *Box, st *css.Style, y float64) float64 {
	first, last := &b.Lines[0], &b.Lines[len(b.Lines)-1]
	face := e.styleFace(st)
	end := last.Y + last.H
	switch st.TrimUnder {
	case "text":
		end = last.Baseline + face.Descent
	case "alphabetic":
		end = last.Baseline
	}
	m := face.Face.Metrics()
	top := first.Y
	switch st.TrimOver {
	case "text":
		top = first.Baseline - face.Ascent
	case "cap":
		top = first.Baseline - float64(m.CapHeight)/64
	case "ex":
		top = first.Baseline - float64(m.XHeight)/64
	}
	shiftLines(b.Lines, 0, y-top)
	for _, c := range b.Children {
		shiftBox(c, 0, y-top)
	}
	return max(0, end-top)
}

// parent is what n is in: its slot if it is in one, and for what is at the top
// of a shadow tree the host.
func parent(n *dom.Node) *dom.Node {
	p := n.Parent
	if p != nil && p.ShadowRoot != nil {
		if slot := n.AssignedSlot(); slot != nil {
			return slot
		}
	}
	if p != nil && p.ShadowHost != nil {
		return p.ShadowHost
	}
	return p
}
