package paint

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
)

// fieldParts draws the parts of the field b that have a style of the page, and
// reports whether that was all of it. x and y are where its content is.
func (p painter) fieldParts(b *layout.Box, x, y float64) bool {
	of := func(i css.Part, at layout.Rect) {
		if at.W > 0 && at.H > 0 {
			p.box(layout.PartBox(b.Node, b.Style.FieldParts[i], at))
		}
	}
	switch {
	case b.Node.Tag == "progress":
		if b.Style.Appearance != "none" {
			return false
		}
		at := layout.Rect{X: x, Y: y, W: b.ContentW, H: b.ContentH}
		of(css.PartBar, at)
		if part, known := layout.ProgressPart(b.Node); known {
			at.W *= part
			of(css.PartDone, at)
		}
		return true
	case layout.FieldType(b.Node) == "range":
		track, thumb := layout.SliderParts(b)
		if b.Style.Appearance != "none" {
			p.slider(b, x, y)
		}
		of(css.PartTrack, track)
		if t := b.Style.FieldParts[css.PartThumb]; t.Appearance == "none" && b.Style.Appearance == "none" {
			of(css.PartThumb, thumb)
		} else {
			p.thumbIn(thumb, p.theme(b))
		}
		return true
	case layout.FieldType(b.Node) == "color":
		c, _, ok := css.ParseColor(b.Node.Get("value"))
		if !ok {
			c = gray(0, 255)
		}
		st := *b.Style.FieldParts[css.PartSwatch]
		st.Background, st.HasBG = c, true
		p.box(layout.PartBox(b.Node, b.Style.FieldParts[css.PartSwatchRoom], layout.Rect{X: x, Y: y, W: b.ContentW, H: b.ContentH}))
		if at := layout.Swatch(b); at.W > 0 && at.H > 0 {
			p.box(layout.PartBox(b.Node, &st, at))
		}
		return true
	}
	return false
}

// thumbIn draws the browser's own thumb of a slider in a place of its own.
func (p painter) thumbIn(at layout.Rect, t theme) {
	d := min(at.W, at.H)
	x, y := at.X+(at.W-d)/2, at.Y+(at.H-d)/2
	p.fill(x+0.5, y+0.5, d-1, d-1, d/2, t.accent)
}
