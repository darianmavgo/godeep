package skia

import (
	"image"
	"image/color"
)

// FillPath fills the shape d, the path data of an SVG, drawn k times its size
// with its origin at x, y.
func FillPath(dst *image.NRGBA, d string, x, y, k float64, c color.NRGBA) {
	fillPolygons(dst, flattenSVGPath(d, func(v float64) float64 { return x + v*k }, func(v float64) float64 { return y + v*k }), c)
}

// FillPolygon fills the shape that pts go around.
func FillPolygon(dst *image.NRGBA, pts [][2]float64, c color.NRGBA) {
	fillPolygons(dst, [][][2]float64{pts}, c)
}
