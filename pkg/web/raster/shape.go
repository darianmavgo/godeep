package skia

import (
	"image"
	"image/color"
)

// FillPath fills the shape d, the path data of an SVG, drawn k times its size
// with its origin at x, y.
func FillPath(dst *image.NRGBA, d string, x, y, k float64, c color.NRGBA) {
	polys := polygons(flattenSVGPath(d, k))
	for _, p := range polys {
		for i := range p {
			p[i] = [2]float64{x + p[i][0]*k, y + p[i][1]*k}
		}
	}
	fillShape(dst, polys, false, func(_, _ int) color.NRGBA { return c })
}

// FillPolygon fills the shape that pts go around.
func FillPolygon(dst *image.NRGBA, pts [][2]float64, c color.NRGBA) {
	fillPolygons(dst, [][][2]float64{pts}, c)
}
