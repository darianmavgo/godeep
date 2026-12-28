package devtools

import (
	"image/color"

	"github.com/darianmavgo/gomium/web/dom"
)

// heldConfig is Overlay.ImcbHighlightConfig.
type heldConfig struct {
	ImcbBorderColor, ImcbBackgroundColor, InsetsBackgroundColor, InsetsHatchColor *rgba
	AnchorBorderColor, AnchorBackgroundColor                                      *rgba
	ShowPositionAreaGrid                                                          bool
	PositionAreaGridLineColor, PositionAreaActiveRegionColor                      *rgba
}

func (c *heldConfig) text() obj {
	out := obj{}
	line := func(name string, ink *rgba, pattern string) { (&lineStyle{ink, pattern}).put(out, name) }
	fill := func(name string, ink *rgba) {
		if ink.color() != (color.NRGBA{}) && ink.color().A != 0 {
			out[name] = ink.text()
		}
	}
	line("imcbBorder", c.ImcbBorderColor, "dashed")
	fill("imcbFillColor", c.ImcbBackgroundColor)
	fill("insetsFillColor", c.InsetsBackgroundColor)
	fill("insetsHatchColor", c.InsetsHatchColor)
	line("anchorBorder", c.AnchorBorderColor, "solid")
	fill("anchorFillColor", c.AnchorBackgroundColor)
	if c.ShowPositionAreaGrid {
		out["showPositionAreaGrid"] = true
	}
	line("positionAreaGridLineColor", c.PositionAreaGridLineColor, "dashed")
	fill("positionAreaActiveRegionColor", c.PositionAreaActiveRegionColor)
	return out
}

// heldBy is the box that n goes by, which is out of the flow: what its insets leave of
// that, its anchor and the lines of its position-area.
func (h highlighter) heldBy(n *dom.Node, c *heldConfig) obj {
	p := h.t.Page(n)
	by, put := p.HeldBy(n)
	if by == nil {
		return nil
	}
	// at is where a line or a rectangle is: its corners from the top left on.
	at := func(x0, y0, x1, y1 float64) (q quad) {
		for i, v := range [4][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
			q[2*i], q[2*i+1] = put(v[0], v[1])
		}
		h.t.out(p, &q)
		h.larger(&q)
		return q
	}
	box := func(r [4]float64) []any { return outlineOf(at(r[0], r[1], r[2], r[3])) }
	line := func(x0, y0, x1, y1 float64) []any {
		q := at(x0, y0, x1, y1)
		return points("M", q[0], q[1], "L", q[4], q[5])
	}
	out := obj{"imcbBorder": box(by.Room), "containingBlockBorder": box(by.Block), "imcbHighlightConfig": c.text()}
	if by.Anchor == nil {
		return out
	}
	target := obj{"name": p.AnchorName(n, by.Anchor)}
	if q, ok := h.quads(by.Anchor); ok {
		target["anchorBorder"] = outlineOf(q.Border)
	} else {
		target["anchorBorder"] = box(by.AnchorInside)
	}
	out["anchorTargets"] = []obj{target}
	if c.ShowPositionAreaGrid && by.HasArea {
		b, a := by.Block, by.AnchorInside
		out["positionAreaGrid"] = obj{"gridBorder": box(b), "activeRegion": box(by.Area), "gridLines": []any{
			line(a[0], b[1], a[0], b[3]), line(a[2], b[1], a[2], b[3]), line(b[0], a[1], b[2], a[1]), line(b[0], a[3], b[2], a[3])}}
	}
	return out
}
