package paint

import (
	"fmt"
	"image/color"
	"math"

	"godeep/pkg/web/css"
	skia "godeep/pkg/web/raster"
)

// Step is one step of drawing, as Blink's logging_canvas.cc writes it down.
type Step struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

type dict = map[string]any

func (z zone) say() dict { return dict{"left": z.x0, "top": z.y0, "right": z.x1, "bottom": z.y1} }

func colorSay(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X%02X", c.A, c.R, c.G, c.B) }

func inkSay(c color.NRGBA) dict {
	return dict{"color": colorSay(c), "flags": "AntiAlias", "strokeWidth": 0, "strokeMiter": 4, "strokeCap": "Butt", "strokeJoin": "Miter", "styleName": "Fill"}
}

func penSay(c color.NRGBA, wide float64) dict {
	d := inkSay(c)
	d["strokeWidth"], d["styleName"] = wide, "Stroke"
	return d
}

func fillStep(z zone, c color.NRGBA) Step {
	return Step{"drawRect", dict{"paint": inkSay(c), "rect": z.say()}}
}

// roundSay is z with round corners.
func roundSay(z zone, rad skia.Radii) dict {
	d := z.say()
	rad = rad.Fit(z.w(), z.h())
	kind := "Rect"
	for i, n := range [4]string{"upperLeftRadius", "upperRightRadius", "lowerRightRadius", "lowerLeftRadius"} {
		x, y := max(0, rad.R[i]), max(0, rad.R[i+4])
		if x > 0 && y > 0 {
			kind = "Simple"
		}
		d[n] = dict{"xRadius": x, "yRadius": y}
	}
	if r := rad.R; kind == "Simple" && r[0] >= z.w()/2 && r[4] >= z.h()/2 && r == [8]float64{r[0], r[0], r[0], r[0], r[4], r[4], r[4], r[4]} {
		kind = "Oval"
	}
	d["type"] = kind
	return d
}

func shapeStep(z zone, rad skia.Radii, paint dict) Step {
	if rad.Max() <= 0 {
		return Step{"drawRect", dict{"paint": paint, "rect": z.say()}}
	}
	return Step{"drawRRect", dict{"paint": paint, "rrect": roundSay(z, rad)}}
}

func clipStep(z zone, rad skia.Radii, soft, without bool) Step {
	op := "kIntersect_Op"
	if without {
		op = "kDifference_Op"
	}
	if rad.Max() <= 0 {
		return Step{"clipRect", dict{"SkRegion::Op": op, "rect": z.say(), "softClipEdgeStyle": soft}}
	}
	return Step{"clipRRect", dict{"SkRegion::Op": op, "rrect": roundSay(z, rad), "softClipEdgeStyle": soft}}
}

var (
	saveStep    = Step{Method: "save"}
	restoreStep = Step{Method: "restore"}
)

func moveStep(x, y float64) Step { return Step{"translate", dict{"dx": x, "dy": y}} }

// Columns is m as the protocol writes it, column by column.
func Columns(m css.Matrix4) (l []float64) {
	for c := range 4 {
		for r := range 4 {
			l = append(l, m[4*r+c]+0)
		}
	}
	return l
}

func pathSay(points [][2]float64, convex bool) dict {
	z := zone{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	var all []any
	for i, p := range points {
		z = zone{min(z.x0, p[0]), min(z.y0, p[1]), max(z.x1, p[0]), max(z.y1, p[1])}
		verb := "Line"
		if i == 0 {
			verb = "Move"
		}
		all = append(all, dict{"verb": verb, "points": []any{dict{"x": p[0], "y": p[1]}}})
	}
	return dict{"bounds": z.say(), "convex": convex, "fillType": "Winding", "isRect": false, "pathPoints": all}
}

// op is something painted at once, with the steps that Chromium takes for it. draw paints
// all of it, at its place in the layout.
type op struct {
	steps []Step
	draw  func(p painter)
}

// borderOps are those of a border whose sides are w wide: up, right, down and left. z is
// the outside of it.
func borderSteps(z zone, w [4]float64, cols [4]color.NRGBA, styles [4]css.LineStyle, rad skia.Radii) (l []Step) {
	same := true
	for i := range w {
		same = same && w[i] == w[0] && cols[i] == cols[0] && styles[i] == styles[0]
	}
	if same && w[0] > 0 && styles[0] == css.LineSolid {
		in := z.grow(-w[0] / 2)
		return []Step{shapeStep(in, rad.Grow(-w[0]/2), penSay(cols[0], w[0]))}
	}
	if same && w[0] > 0 && styles[0] == css.LineDouble {
		t := math.Ceil(w[0] / 3)
		return []Step{
			{"drawDRRect", dict{"outer": roundSay(z, rad), "inner": roundSay(z.grow(-t), rad.Grow(-t)), "paint": inkSay(cols[0])}},
			{"drawDRRect", dict{"outer": roundSay(z.grow(t-w[0]), rad.Grow(t-w[0])), "inner": roundSay(z.grow(-w[0]), rad.Grow(-w[0])), "paint": inkSay(cols[0])}},
		}
	}
	// Blink paints up, down, left and right; the lines at corners that differ go slanting.
	in := zone{z.x0 + w[3], z.y0 + w[0], z.x1 - w[1], z.y1 - w[2]}
	corner := [4][2][2]float64{ // at the start and the end of a side, clockwise: outside and inside
		{{z.x0, z.y0}, {in.x0, in.y0}}, {{z.x1, z.y0}, {in.x1, in.y0}}, {{z.x1, z.y1}, {in.x1, in.y1}}, {{z.x0, z.y1}, {in.x0, in.y1}},
	}
	seen := func(i int) bool { return w[i] > 0 && cols[i].A > 0 && styles[i] > css.LineHidden }
	for i := range cols {
		if styles[i] == css.LineInset || styles[i] == css.LineOutset {
			cols[i] = beveled(cols[i], (styles[i] == css.LineInset) == (i%3 == 0))
		}
	}
	order := [4]int{0, 2, 1, 3}
	drawn := [4]bool{}
	for _, i := range order {
		if !seen(i) {
			continue
		}
		side := [4]zone{{z.x0, z.y0, z.x1, in.y0}, {in.x1, z.y0, z.x1, z.y1}, {z.x0, in.y1, z.x1, z.y1}, {z.x0, z.y0, in.x0, z.y1}}[i]
		c := cols[i]
		switch styles[i] {
		case css.LineDashed, css.LineDotted:
			a, b := [2]float64{side.x0, (side.y0 + side.y1) / 2}, [2]float64{side.x1, (side.y0 + side.y1) / 2}
			if i%2 == 1 {
				a, b = [2]float64{(side.x0 + side.x1) / 2, side.y0}, [2]float64{(side.x0 + side.x1) / 2, side.y1}
			}
			l = append(l, Step{"drawPoints", dict{"paint": penSay(c, w[i]), "pointMode": "Lines", "points": []any{dict{"x": a[0], "y": a[1]}, dict{"x": b[0], "y": b[1]}}}})
			drawn[i] = true
			continue
		}
		if styles[i] == css.LineDouble && w[(i+1)%4] == 0 && w[(i+3)%4] == 0 {
			t := math.Floor((w[i] + 1) / 3)
			a, b := side, side
			if i%2 == 0 {
				a.y1, b.y0 = a.y0+t, b.y1-t
			} else {
				a.x1, b.x0 = a.x0+t, b.x1-t
			}
			l = append(l, fillStep(a, c), fillStep(b, c))
			drawn[i] = true
			continue
		}
		// A side is slanted at a neighbor that was painted, or that has another color.
		meets := func(j int) bool {
			return seen(j) && (drawn[j] || i%2 == 1) && (cols[j] != cols[i] || styles[j] != styles[i] && !bevel(styles[i], styles[j]))
		}
		from, to := meets((i+3)%4), meets((i+1)%4)
		if !from && !to {
			l = append(l, fillStep(side, c))
		} else {
			a, b := corner[i], corner[(i+1)%4]
			pts := [][2]float64{a[0], a[1], b[1], b[0]}
			flat := func(p [2]float64, out [2]float64) [2]float64 {
				if i%2 == 1 {
					return [2]float64{p[0], out[1]}
				}
				return [2]float64{out[0], p[1]}
			}
			if !from {
				pts[1] = flat(a[1], a[0])
			}
			if !to {
				pts[2] = flat(b[1], b[0])
			}
			switch i {
			case 0, 3:
				pts = [][2]float64{pts[3], pts[0], pts[1], pts[2]}
			case 1:
				pts = [][2]float64{pts[1], pts[2], pts[3], pts[0]}
			}
			l = append(l, Step{"drawPath", dict{"paint": inkSay(c), "path": pathSay(pts, true)}})
		}
		drawn[i] = true
	}
	return l
}

// beveled is the color of a side of an inset or outset border, a dark one or a light one
// (BoxBorderPainter::CalculateInsetOutsetColor).
func beveled(c color.NRGBA, dark bool) color.NRGBA {
	linear := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	bright := 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
	switch {
	case bright <= 0.014443844 && dark:
		return lighter(c)
	case bright <= 0.014443844:
		return lighter(lighter(c))
	case dark:
		return darker(c)
	case bright > 0.83077:
		return c
	}
	return lighter(c)
}

func lighter(c color.NRGBA) color.NRGBA {
	v := float64(max(c.R, c.G, c.B)) / 255
	if v == 0 {
		return color.NRGBA{0x54, 0x54, 0x54, c.A}
	}
	return scaled(c, min(1, v+0.33)/v)
}

func darker(c color.NRGBA) color.NRGBA {
	if c == (color.NRGBA{255, 255, 255, 255}) {
		return color.NRGBA{171, 171, 171, 255}
	}
	v := float64(max(c.R, c.G, c.B)) / 255
	if v == 0 {
		return c
	}
	return scaled(c, max(0, (v-0.33)/v))
}

func scaled(c color.NRGBA, k float64) color.NRGBA {
	of := func(v uint8) uint8 { return uint8(math.Round(float64(v) * k)) }
	return color.NRGBA{of(c.R), of(c.G), of(c.B), c.A}
}

// bevel reports whether both are styles that differ in their color only.
func bevel(a, b css.LineStyle) bool {
	return (a == css.LineInset || a == css.LineOutset) && (b == css.LineInset || b == css.LineOutset)
}
