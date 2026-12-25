package gomiumgio

// The window's icons are Chromium's own shapes, copied from its .icon files
// (components/vector_icons, chrome/app/vector_icons):
// Copyright The Chromium Authors, BSD-style license.

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// iconSeg is one absolute path step: 'M', 'L', 'C' or 'Z'.
type iconSeg struct {
	op byte
	p  [3]f32.Point
}

type iconPath struct {
	size float32 // the square canvas the steps are in
	segs []iconSeg
}

// chromeIcon is the parsed icon called name.
var chromeIcon = func() func(string) iconPath {
	var mu sync.Mutex
	done := map[string]iconPath{}
	return func(name string) iconPath {
		mu.Lock()
		defer mu.Unlock()
		p, ok := done[name]
		if !ok {
			p = parseIcon(iconSource[name])
			done[name] = p
		}
		return p
	}
}()

// parseIcon reads Chromium's .icon commands ("R_LINE_TO, 1, 2, CLOSE").
func parseIcon(src string) iconPath {
	out := iconPath{size: 48}
	var at, start, ctl f32.Point
	f := strings.Split(src, ",")
	for i := 0; i < len(f); {
		cmd := strings.TrimSpace(f[i])
		i++
		var n []float32
		for i < len(f) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[i]), "f"), 32)
			if err != nil {
				break
			}
			n = append(n, float32(v))
			i++
		}
		var base f32.Point
		if rest, ok := strings.CutPrefix(cmd, "R_"); ok {
			cmd, base = rest, at
		}
		pt := func(k int) f32.Point { return base.Add(f32.Pt(n[k], n[k+1])) }
		cubic := func(a, b, c f32.Point) {
			out.segs = append(out.segs, iconSeg{'C', [3]f32.Point{a, b, c}})
			ctl, at = b, c
		}
		line := func(p f32.Point) {
			out.segs = append(out.segs, iconSeg{'L', [3]f32.Point{p}})
			at = p
		}
		switch cmd {
		case "CANVAS_DIMENSIONS":
			out.size = n[0]
		case "MOVE_TO":
			at = pt(0)
			start = at
			out.segs = append(out.segs, iconSeg{'M', [3]f32.Point{at}})
		case "LINE_TO":
			line(pt(0))
		case "H_LINE_TO":
			line(f32.Pt(base.X+n[0], at.Y))
		case "V_LINE_TO":
			line(f32.Pt(at.X, base.Y+n[0]))
		case "CUBIC_TO":
			cubic(pt(0), pt(2), pt(4))
		case "CUBIC_TO_SHORTHAND":
			cubic(at.Mul(2).Sub(ctl), pt(0), pt(2))
		case "QUADRATIC_TO":
			q, e := pt(0), pt(2)
			cubic(at.Add(q.Sub(at).Mul(2./3)), e.Add(q.Sub(e).Mul(2./3)), e)
		case "ARC_TO":
			for _, c := range arcCubics(at, pt(5), n[0], n[1], n[3] != 0, n[4] != 0) {
				cubic(c[0], c[1], c[2])
			}
		case "CLOSE":
			out.segs = append(out.segs, iconSeg{op: 'Z'})
			at = start
		}
	}
	return out
}

// arcCubics is SVG's elliptical arc (unrotated) from a to b as cubics.
func arcCubics(a, b f32.Point, rx32, ry32 float32, large, sweep bool) [][3]f32.Point {
	rx, ry := float64(rx32), float64(ry32)
	x1, y1 := float64(a.X-b.X)/2, float64(a.Y-b.Y)/2
	if rx == 0 || ry == 0 || x1 == 0 && y1 == 0 {
		return [][3]f32.Point{{a, b, b}}
	}
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	d := rx*rx*y1*y1 + ry*ry*x1*x1
	k := math.Sqrt(max(0, (rx*rx*ry*ry-d)/d))
	if large == sweep {
		k = -k
	}
	cx1, cy1 := k*rx*y1/ry, -k*ry*x1/rx
	cx, cy := cx1+float64(a.X+b.X)/2, cy1+float64(a.Y+b.Y)/2
	t0 := math.Atan2((y1-cy1)/ry, (x1-cx1)/rx)
	dt := math.Atan2((-y1-cy1)/ry, (-x1-cx1)/rx) - t0
	if sweep && dt < 0 {
		dt += 2 * math.Pi
	} else if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dt) / (math.Pi / 2)))
	step := dt / float64(n)
	h := 4. / 3 * math.Tan(step/4)
	at := func(t, k float64) f32.Point { // the point at t, moved k along its tangent
		return f32.Pt(float32(cx+rx*(math.Cos(t)-k*math.Sin(t))), float32(cy+ry*(math.Sin(t)+k*math.Cos(t))))
	}
	var out [][3]f32.Point
	for i := range n {
		t := t0 + float64(i)*step
		out = append(out, [3]f32.Point{at(t, h), at(t+step, -h), at(t+step, 0)})
	}
	return out
}

// drawIcon paints an icon px pixels wide centered on c.
func drawIcon(gtx layout.Context, name string, c image.Point, px int, col color.NRGBA) {
	ic := chromeIcon(name)
	if len(ic.segs) == 0 {
		return
	}
	k := float32(px) / ic.size
	defer op.Offset(c.Sub(image.Pt(px/2, px/2))).Push(gtx.Ops).Pop()
	var p clip.Path
	p.Begin(gtx.Ops)
	for _, s := range ic.segs {
		switch s.op {
		case 'M':
			p.MoveTo(s.p[0].Mul(k))
		case 'L':
			p.LineTo(s.p[0].Mul(k))
		case 'C':
			p.CubeTo(s.p[0].Mul(k), s.p[1].Mul(k), s.p[2].Mul(k))
		case 'Z':
			p.Close()
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
}

var iconSource = map[string]string{
	"floatplay":     `CANVAS_DIMENSIONS, 24, MOVE_TO, 8.4f, 16.95f, R_V_LINE_TO, -9.89f, R_ARC_TO, 0.86f, 0.86f, 0, 0, 1, 0.27f, -0.66f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, 0.64f, -0.25f, R_CUBIC_TO, 0.08f, 0, 0.15f, 0.02f, 0.24f, 0.04f, R_CUBIC_TO, 0.08f, 0.02f, 0.16f, 0.06f, 0.24f, 0.11f, R_LINE_TO, 7.63f, 4.95f, R_CUBIC_TO, 0.13f, 0.09f, 0.24f, 0.2f, 0.31f, 0.33f, R_ARC_TO, 0.85f, 0.85f, 0, 0, 1, 0.11f, 0.42f, R_ARC_TO, 0.89f, 0.89f, 0, 0, 1, -0.43f, 0.75f, R_LINE_TO, -7.63f, 4.96f, R_ARC_TO, 0.98f, 0.98f, 0, 0, 1, -0.25f, 0.11f, R_ARC_TO, 0.81f, 0.81f, 0, 0, 1, -0.25f, 0.04f, R_ARC_TO, 0.9f, 0.9f, 0, 0, 1, -0.63f, -0.25f, R_ARC_TO, 0.85f, 0.85f, 0, 0, 1, -0.27f, -0.66f, CLOSE`,
	"floatpause":    `CANVAS_DIMENSIONS, 24, MOVE_TO, 15.9f, 18.3f, R_CUBIC_TO, -0.49f, 0, -0.92f, -0.17f, -1.27f, -0.53f, R_ARC_TO, 1.73f, 1.73f, 0, 0, 1, -0.53f, -1.27f, R_V_LINE_TO, -9, R_CUBIC_TO, 0, -0.5f, 0.18f, -0.92f, 0.53f, -1.27f, R_ARC_TO, 1.72f, 1.72f, 0, 0, 1, 1.27f, -0.53f, R_H_LINE_TO, 0.6f, R_CUBIC_TO, 0.5f, 0, 0.92f, 0.18f, 1.27f, 0.53f, R_CUBIC_TO, 0.36f, 0.35f, 0.53f, 0.77f, 0.53f, 1.27f, R_V_LINE_TO, 9, R_CUBIC_TO, 0, 0.5f, -0.17f, 0.92f, -0.53f, 1.27f, R_ARC_TO, 1.72f, 1.72f, 0, 0, 1, -1.27f, 0.53f, CLOSE, R_MOVE_TO, -8.4f, 0, R_CUBIC_TO, -0.5f, 0, -0.92f, -0.17f, -1.27f, -0.53f, R_ARC_TO, 1.72f, 1.72f, 0, 0, 1, -0.53f, -1.27f, R_V_LINE_TO, -9, R_CUBIC_TO, 0, -0.5f, 0.18f, -0.92f, 0.53f, -1.27f, ARC_TO, 1.72f, 1.72f, 0, 0, 1, 7.5f, 5.7f, R_H_LINE_TO, 0.6f, R_CUBIC_TO, 0.49f, 0, 0.92f, 0.18f, 1.27f, 0.53f, R_CUBIC_TO, 0.35f, 0.35f, 0.53f, 0.77f, 0.53f, 1.27f, R_V_LINE_TO, 9, R_CUBIC_TO, 0, 0.5f, -0.17f, 0.92f, -0.53f, 1.27f, R_ARC_TO, 1.72f, 1.72f, 0, 0, 1, -1.27f, 0.53f, CLOSE`,
	"floatreplay":   `CANVAS_DIMENSIONS, 24, MOVE_TO, 8.49f, 21.29f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, -1.93f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, -2.85f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 3, 13, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 4, 12, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_CUBIC_TO, 0, 1.95f, 0.68f, 3.61f, 2.04f, 4.96f, CUBIC_TO, 8.39f, 19.32f, 10.05f, 20, 12, 20, R_CUBIC_TO, 1.95f, 0, 3.61f, -0.68f, 4.96f, -2.04f, CUBIC_TO, 18.32f, 16.61f, 19, 14.95f, 19, 13, R_CUBIC_TO, 0, -1.95f, -0.68f, -3.6f, -2.04f, -4.96f, CUBIC_TO, 15.61f, 6.68f, 13.95f, 6, 12, 6, R_H_LINE_TO, -0.15f, R_LINE_TO, 0.85f, 0.85f, R_CUBIC_TO, 0.2f, 0.2f, 0.3f, 0.43f, 0.29f, 0.7f, R_CUBIC_TO, -0.01f, 0.27f, -0.11f, 0.5f, -0.29f, 0.7f, R_CUBIC_TO, -0.2f, 0.2f, -0.44f, 0.31f, -0.71f, 0.31f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, -0.72f, -0.29f, LINE_TO, 8.7f, 5.7f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, 0, -1.4f, R_LINE_TO, 2.57f, -2.57f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, 0.72f, -0.29f, R_CUBIC_TO, 0.27f, 0.01f, 0.51f, 0.11f, 0.71f, 0.31f, R_CUBIC_TO, 0.18f, 0.2f, 0.28f, 0.43f, 0.29f, 0.7f, R_CUBIC_TO, 0.01f, 0.27f, -0.09f, 0.5f, -0.29f, 0.7f, LINE_TO, 11.85f, 4, H_LINE_TO, 12, R_CUBIC_TO, 1.25f, 0, 2.42f, 0.24f, 3.51f, 0.71f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, 2.85f, 1.93f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, 1.93f, 2.85f, CUBIC_TO, 20.76f, 10.58f, 21, 11.75f, 21, 13, R_CUBIC_TO, 0, 1.25f, -0.24f, 2.42f, -0.71f, 3.51f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, 2.85f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, 1.93f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 12, 22, R_ARC_TO, 8.74f, 8.74f, 0, 0, 1, -3.51f, -0.71f, CLOSE`,
	"back10":        `CANVAS_DIMENSIONS, 24, MOVE_TO, 9, 11.5f, R_H_LINE_TO, -0.75f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, -0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.21f, -0.54f, R_CUBIC_TO, 0, -0.21f, 0.07f, -0.39f, 0.21f, -0.54f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, 0.54f, -0.21f, R_H_LINE_TO, 1.5f, R_CUBIC_TO, 0.22f, 0, 0.4f, 0.07f, 0.54f, 0.21f, R_CUBIC_TO, 0.14f, 0.14f, 0.21f, 0.33f, 0.21f, 0.54f, R_V_LINE_TO, 4.5f, R_CUBIC_TO, 0, 0.22f, -0.07f, 0.4f, -0.21f, 0.54f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, 0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, -0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.21f, -0.54f, CLOSE, R_MOVE_TO, 3.5f, 4.5f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.71f, -0.29f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.29f, -0.71f, R_V_LINE_TO, -4, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, 0.71f, -0.29f, R_H_LINE_TO, 2, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_V_LINE_TO, 4, R_CUBIC_TO, 0, 0.28f, -0.1f, 0.52f, -0.29f, 0.71f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.71f, 0.29f, CLOSE, R_MOVE_TO, 0.5f, -1.5f, R_H_LINE_TO, 1, R_V_LINE_TO, -3, R_H_LINE_TO, -1, CLOSE, R_MOVE_TO, -4.51f, 6.79f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, -1.93f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, -2.85f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 3, 13, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 4, 12, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_CUBIC_TO, 0, 1.95f, 0.68f, 3.61f, 2.04f, 4.96f, CUBIC_TO, 8.39f, 19.32f, 10.05f, 20, 12, 20, R_CUBIC_TO, 1.95f, 0, 3.61f, -0.68f, 4.96f, -2.04f, CUBIC_TO, 18.32f, 16.61f, 19, 14.95f, 19, 13, R_CUBIC_TO, 0, -1.95f, -0.68f, -3.6f, -2.04f, -4.96f, CUBIC_TO, 15.61f, 6.68f, 13.95f, 6, 12, 6, R_H_LINE_TO, -0.15f, R_LINE_TO, 0.85f, 0.85f, R_CUBIC_TO, 0.2f, 0.2f, 0.3f, 0.43f, 0.29f, 0.7f, R_CUBIC_TO, -0.01f, 0.27f, -0.11f, 0.5f, -0.29f, 0.7f, R_CUBIC_TO, -0.2f, 0.2f, -0.44f, 0.31f, -0.71f, 0.31f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, -0.72f, -0.29f, LINE_TO, 8.7f, 5.7f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, 0, -1.4f, R_LINE_TO, 2.57f, -2.57f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, 0.72f, -0.29f, R_CUBIC_TO, 0.27f, 0.01f, 0.51f, 0.11f, 0.71f, 0.31f, R_CUBIC_TO, 0.18f, 0.2f, 0.28f, 0.43f, 0.29f, 0.7f, R_CUBIC_TO, 0.01f, 0.27f, -0.09f, 0.5f, -0.29f, 0.7f, LINE_TO, 11.85f, 4, H_LINE_TO, 12, R_CUBIC_TO, 1.25f, 0, 2.42f, 0.24f, 3.51f, 0.71f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, 2.85f, 1.93f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, 1.93f, 2.85f, CUBIC_TO, 20.76f, 10.58f, 21, 11.75f, 21, 13, R_CUBIC_TO, 0, 1.25f, -0.24f, 2.42f, -0.71f, 3.51f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, 2.85f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, 1.93f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 12, 22, R_ARC_TO, 8.74f, 8.74f, 0, 0, 1, -3.51f, -0.71f, CLOSE`,
	"forward10":     `CANVAS_DIMENSIONS, 24, MOVE_TO, 8.49f, 21.29f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, -1.93f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, -2.85f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 3, 13, R_CUBIC_TO, 0, -1.25f, 0.24f, -2.42f, 0.71f, -3.51f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, 1.93f, -2.85f, ARC_TO, 9.16f, 9.16f, 0, 0, 1, 8.49f, 4.71f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 12, 4, R_H_LINE_TO, 0.15f, R_LINE_TO, -0.85f, -0.85f, R_ARC_TO, 0.92f, 0.92f, 0, 0, 1, -0.29f, -0.7f, R_CUBIC_TO, 0.01f, -0.26f, 0.11f, -0.5f, 0.29f, -0.7f, R_CUBIC_TO, 0.2f, -0.2f, 0.44f, -0.3f, 0.71f, -0.31f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, 0.72f, 0.29f, LINE_TO, 15.3f, 4.3f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, 0, 1.4f, R_LINE_TO, -2.57f, 2.57f, R_ARC_TO, 0.93f, 0.93f, 0, 0, 1, -0.71f, 0.29f, R_ARC_TO, 1.02f, 1.02f, 0, 0, 1, -0.71f, -0.31f, R_ARC_TO, 1.05f, 1.05f, 0, 0, 1, -0.29f, -0.7f, R_ARC_TO, 0.92f, 0.92f, 0, 0, 1, 0.29f, -0.7f, LINE_TO, 12.15f, 6, H_LINE_TO, 12, R_CUBIC_TO, -1.95f, 0, -3.6f, 0.68f, -4.96f, 2.04f, CUBIC_TO, 5.68f, 9.39f, 5, 11.05f, 5, 13, R_CUBIC_TO, 0, 1.95f, 0.68f, 3.61f, 2.04f, 4.96f, CUBIC_TO, 8.39f, 19.32f, 10.05f, 20, 12, 20, R_CUBIC_TO, 1.95f, 0, 3.61f, -0.68f, 4.96f, -2.04f, CUBIC_TO, 18.32f, 16.61f, 19, 14.95f, 19, 13, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 20, 12, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_CUBIC_TO, 0, 1.25f, -0.24f, 2.42f, -0.71f, 3.51f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -1.93f, 2.85f, R_ARC_TO, 9.16f, 9.16f, 0, 0, 1, -2.85f, 1.93f, ARC_TO, 8.74f, 8.74f, 0, 0, 1, 12, 22, R_ARC_TO, 8.74f, 8.74f, 0, 0, 1, -3.51f, -0.71f, CLOSE, MOVE_TO, 9, 11.5f, R_H_LINE_TO, -0.75f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, -0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.21f, -0.54f, R_CUBIC_TO, 0, -0.21f, 0.07f, -0.39f, 0.21f, -0.54f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, 0.54f, -0.21f, R_H_LINE_TO, 1.5f, R_CUBIC_TO, 0.22f, 0, 0.4f, 0.07f, 0.54f, 0.21f, R_CUBIC_TO, 0.14f, 0.14f, 0.21f, 0.33f, 0.21f, 0.54f, R_V_LINE_TO, 4.5f, R_CUBIC_TO, 0, 0.22f, -0.07f, 0.4f, -0.21f, 0.54f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, 0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.54f, -0.21f, R_ARC_TO, 0.74f, 0.74f, 0, 0, 1, -0.21f, -0.54f, CLOSE, R_MOVE_TO, 3.5f, 4.5f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.71f, -0.29f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.29f, -0.71f, R_V_LINE_TO, -4, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, 0.71f, -0.29f, R_H_LINE_TO, 2, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_V_LINE_TO, 4, R_CUBIC_TO, 0, 0.28f, -0.1f, 0.52f, -0.29f, 0.71f, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.71f, 0.29f, CLOSE, R_MOVE_TO, 0.5f, -1.5f, R_H_LINE_TO, 1, R_V_LINE_TO, -3, R_H_LINE_TO, -1, CLOSE`,
	"backtotab":     `CANVAS_DIMENSIONS, 16, MOVE_TO, 2.85f, 5.43f, R_V_LINE_TO, 1.87f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, -0.2f, 0.49f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, 0.2f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, -0.2f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, -0.2f, -0.49f, V_LINE_TO, 3.76f, R_CUBIC_TO, 0, -0.2f, 0.07f, -0.36f, 0.2f, -0.49f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, 0.49f, -0.2f, R_H_LINE_TO, 3.54f, R_CUBIC_TO, 0.2f, 0, 0.36f, 0.07f, 0.49f, 0.2f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, 0.2f, 0.49f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, -0.2f, 0.49f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, 0.2f, H_LINE_TO, 3.83f, R_LINE_TO, 2.61f, 2.62f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, 0, 0.96f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, -0.48f, 0.21f, R_CUBIC_TO, -0.18f, 0, -0.34f, -0.07f, -0.48f, -0.21f, CLOSE, R_MOVE_TO, 0, 7.51f, R_CUBIC_TO, -0.38f, 0, -0.71f, -0.13f, -0.98f, -0.4f, R_ARC_TO, 1.34f, 1.34f, 0, 0, 1, -0.4f, -0.98f, V_LINE_TO, 9.88f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, 0.69f, -0.69f, R_CUBIC_TO, 0.19f, 0, 0.36f, 0.07f, 0.49f, 0.2f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, 0.2f, 0.49f, R_V_LINE_TO, 1.68f, R_H_LINE_TO, 4.98f, R_CUBIC_TO, 0.2f, 0, 0.36f, 0.07f, 0.49f, 0.2f, R_CUBIC_TO, 0.13f, 0.13f, 0.2f, 0.3f, 0.2f, 0.49f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, -0.69f, 0.69f, CLOSE, R_MOVE_TO, 10.51f, -4.58f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, -0.2f, -0.49f, V_LINE_TO, 4.45f, H_LINE_TO, 8.28f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, -0.2f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.2f, -0.49f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, 0.69f, -0.69f, R_H_LINE_TO, 4.88f, R_CUBIC_TO, 0.38f, 0, 0.71f, 0.13f, 0.98f, 0.4f, R_CUBIC_TO, 0.27f, 0.27f, 0.4f, 0.6f, 0.4f, 0.98f, R_V_LINE_TO, 3.41f, R_CUBIC_TO, 0, 0.2f, -0.07f, 0.36f, -0.2f, 0.49f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, 0.2f, R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, -0.49f, -0.2f, CLOSE, R_MOVE_TO, -2.93f, 4.59f, R_ARC_TO, 0.69f, 0.69f, 0, 0, 1, -0.5f, -0.2f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.2f, -0.49f, R_V_LINE_TO, -1.8f, R_CUBIC_TO, 0, -0.19f, 0.07f, -0.35f, 0.2f, -0.49f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, 0.49f, -0.2f, R_H_LINE_TO, 3.43f, R_CUBIC_TO, 0.19f, 0, 0.36f, 0.07f, 0.49f, 0.2f, R_ARC_TO, 0.66f, 0.66f, 0, 0, 1, 0.2f, 0.49f, R_V_LINE_TO, 1.81f, R_CUBIC_TO, 0, 0.2f, -0.07f, 0.36f, -0.2f, 0.49f, R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.49f, 0.2f, CLOSE`,
	"floatclose":    `CANVAS_DIMENSIONS, 20, MOVE_TO, 10, 11.06f, LINE_TO, 6.58f, 14.48f, R_ARC_TO, 0.69f, 0.69f, 0, 0, 1, -0.52f, 0.22f, R_ARC_TO, 0.76f, 0.76f, 0, 0, 1, -0.52f, -0.24f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, 0, -1.06f, LINE_TO, 8.94f, 10, LINE_TO, 5.52f, 6.58f, R_ARC_TO, 0.7f, 0.7f, 0, 0, 1, -0.22f, -0.53f, R_ARC_TO, 0.78f, 0.78f, 0, 0, 1, 0.24f, -0.53f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, 0.53f, -0.23f, R_CUBIC_TO, 0.2f, 0, 0.38f, 0.07f, 0.53f, 0.23f, LINE_TO, 10, 8.94f, R_LINE_TO, 3.42f, -3.42f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, 0.53f, -0.23f, R_CUBIC_TO, 0.2f, 0, 0.38f, 0.07f, 0.53f, 0.23f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, 0.23f, 0.53f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, -0.23f, 0.53f, LINE_TO, 11.06f, 10, R_LINE_TO, 3.42f, 3.42f, R_ARC_TO, 0.71f, 0.71f, 0, 0, 1, 0.23f, 0.52f, R_ARC_TO, 0.71f, 0.71f, 0, 0, 1, -0.23f, 0.52f, R_ARC_TO, 0.73f, 0.73f, 0, 0, 1, -1.06f, 0, CLOSE`,
	"floatminimize": `CANVAS_DIMENSIONS, 24, MOVE_TO, 5, 20, R_ARC_TO, 0.96f, 0.96f, 0, 0, 1, -0.71f, -0.29f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 4, 19, R_CUBIC_TO, 0, -0.28f, 0.1f, -0.52f, 0.29f, -0.71f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 5, 18, R_H_LINE_TO, 14, R_CUBIC_TO, 0.28f, 0, 0.52f, 0.1f, 0.71f, 0.29f, R_CUBIC_TO, 0.19f, 0.19f, 0.29f, 0.43f, 0.29f, 0.71f, R_CUBIC_TO, 0, 0.28f, -0.1f, 0.52f, -0.29f, 0.71f, ARC_TO, 0.96f, 0.96f, 0, 0, 1, 19, 20, CLOSE`,
	"overflow":      `CANVAS_DIMENSIONS,16,MOVE_TO,6.2,8,LINE_TO,3.05,4.85,R_LINE_TO,0.98,-0.98,LINE_TO,8.15,8,R_LINE_TO,-4.12,4.13,R_LINE_TO,-0.98,-0.98,CLOSE,MOVE_TO,11,8,LINE_TO,7.85,4.85,R_LINE_TO,0.98,-0.98,LINE_TO,12.95,8,R_LINE_TO,-4.13,4.13,R_LINE_TO,-0.98,-0.98,CLOSE`,
	"home":          `CANVAS_DIMENSIONS,20,FILL_RULE_NONZERO,MOVE_TO,5.5,15.5,R_H_LINE_TO,2,R_V_LINE_TO,-4.25,R_CUBIC_TO,0,-0.21,0.07,-0.39,0.22,-0.53,R_ARC_TO,0.73,0.73,0,0,1,0.54,-0.21,R_H_LINE_TO,3.5,R_CUBIC_TO,0.21,0,0.39,0.07,0.54,0.22,R_ARC_TO,0.73,0.73,0,0,1,0.22,0.54,R_V_LINE_TO,4.25,R_H_LINE_TO,2,V_LINE_TO,8.25,LINE_TO,10,4.88,LINE_TO,5.5,8.25,CLOSE,MOVE_TO,4,15.25,R_V_LINE_TO,-7,R_CUBIC_TO,0,-0.23,0.05,-0.46,0.16,-0.66,R_CUBIC_TO,0.11,-0.21,0.25,-0.39,0.45,-0.54,R_LINE_TO,4.5,-3.37,R_CUBIC_TO,0.28,-0.19,0.57,-0.29,0.89,-0.29,R_CUBIC_TO,0.32,0,0.62,0.1,0.9,0.29,R_LINE_TO,4.5,3.38,R_CUBIC_TO,0.2,0.15,0.34,0.33,0.45,0.54,R_CUBIC_TO,0.11,0.21,0.16,0.43,0.16,0.66,R_V_LINE_TO,7,R_CUBIC_TO,0,0.48,-0.17,0.9,-0.52,1.23,R_CUBIC_TO,-0.34,0.34,-0.75,0.52,-1.23,0.52,R_H_LINE_TO,-2.5,R_CUBIC_TO,-0.21,0,-0.39,-0.07,-0.53,-0.21,ARC_TO,0.73,0.73,0,0,1,11,16.25,V_LINE_TO,12,H_LINE_TO,9,R_V_LINE_TO,4.25,R_CUBIC_TO,0,0.21,-0.07,0.39,-0.21,0.54,ARC_TO,0.73,0.73,0,0,1,8.25,17,R_H_LINE_TO,-2.5,R_CUBIC_TO,-0.48,0,-0.89,-0.17,-1.23,-0.52,ARC_TO,1.68,1.68,0,0,1,4,15.25,CLOSE,R_MOVE_TO,6,-5.06,CLOSE`,
	"check":         `CANVAS_DIMENSIONS,16,MOVE_TO,2,9.22,R_LINE_TO,1.36,-1.38,R_LINE_TO,2.4,2.48,R_LINE_TO,7.2,-7.4,R_LINE_TO,1.35,1.39,R_LINE_TO,-8.55,8.78,LINE_TO,2,9.22,CLOSE`,
	"history":       `CANVAS_DIMENSIONS,20,MOVE_TO,10,17,R_CUBIC_TO,-1.83f,0,-3.41f,-0.61f,-4.72f,-1.82f,R_CUBIC_TO,-1.31f,-1.22f,-2.06f,-2.71f,-2.24f,-4.49f,R_ARC_TO,0.52f,0.52f,0,0,1,0.18f,-0.49f,ARC_TO,0.76f,0.76f,0,0,1,3.75f,10,R_CUBIC_TO,0.2f,0,0.37f,0.06f,0.52f,0.17f,R_CUBIC_TO,0.15f,0.11f,0.25f,0.26f,0.27f,0.46f,R_CUBIC_TO,0.15f,1.38f,0.75f,2.53f,1.78f,3.47f,CUBIC_TO,7.36f,15.03f,8.58f,15.5f,10,15.5f,R_CUBIC_TO,1.52f,0,2.81f,-0.54f,3.89f,-1.61f,CUBIC_TO,14.96f,12.81f,15.5f,11.52f,15.5f,10,R_CUBIC_TO,0,-1.52f,-0.54f,-2.81f,-1.61f,-3.89f,CUBIC_TO,12.81f,5.04f,11.52f,4.5f,10,4.5f,R_CUBIC_TO,-0.86f,0,-1.66f,0.18f,-2.39f,0.54f,ARC_TO,5.33f,5.33f,0,0,0,5.77f,6.5f,R_H_LINE_TO,1.48f,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_CUBIC_TO,0.14f,0.14f,0.22f,0.32f,0.22f,0.53f,R_CUBIC_TO,0,0.21f,-0.07f,0.39f,-0.21f,0.54f,ARC_TO,0.73f,0.73f,0,0,1,7.25f,8,R_H_LINE_TO,-3.5f,R_CUBIC_TO,-0.21f,0,-0.39f,-0.07f,-0.53f,-0.21f,ARC_TO,0.73f,0.73f,0,0,1,3,7.25f,R_V_LINE_TO,-3.5f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,ARC_TO,0.71f,0.71f,0,0,1,3.75f,3,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,R_V_LINE_TO,1.96f,ARC_TO,6.94f,6.94f,0,0,1,6.89f,3.73f,CUBIC_TO,7.84f,3.24f,8.88f,3,10,3,R_CUBIC_TO,0.97f,0,1.88f,0.18f,2.73f,0.56f,R_CUBIC_TO,0.85f,0.37f,1.59f,0.87f,2.22f,1.5f,R_ARC_TO,7.05f,7.05f,0,0,1,1.5f,2.22f,R_CUBIC_TO,0.37f,0.85f,0.56f,1.76f,0.56f,2.73f,R_CUBIC_TO,0,0.97f,-0.18f,1.88f,-0.56f,2.73f,R_ARC_TO,7.05f,7.05f,0,0,1,-1.5f,2.22f,R_ARC_TO,7.05f,7.05f,0,0,1,-2.22f,1.5f,ARC_TO,6.73f,6.73f,0,0,1,10,17,CLOSE,R_MOVE_TO,0.75f,-7.62f,R_LINE_TO,1.88f,1.88f,R_ARC_TO,0.68f,0.68f,0,0,1,0.22f,0.52f,R_ARC_TO,0.77f,0.77f,0,0,1,-0.24f,0.52f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.53f,0.23f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.53f,-0.23f,R_LINE_TO,-2.06f,-2.06f,R_ARC_TO,0.84f,0.84f,0,0,1,-0.17f,-0.25f,R_ARC_TO,0.66f,0.66f,0,0,1,-0.06f,-0.28f,V_LINE_TO,6.74f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,ARC_TO,0.73f,0.73f,0,0,1,10,6,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.53f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,CLOSE`,
	"back":          `CANVAS_DIMENSIONS, 20,R_MOVE_TO, 6.88, 10.75,R_LINE_TO, 4.19, 4.19,LINE_TO, 10, 16,R_LINE_TO, -6, -6,R_LINE_TO, 6, -6,R_LINE_TO, 1.06, 1.06,LINE_TO, 6.88, 9.25,H_LINE_TO, 16,R_V_LINE_TO, 1.5,CLOSE`,
	"forward":       `CANVAS_DIMENSIONS, 20,MOVE_TO, 13.13, 10.75,H_LINE_TO, 4,R_V_LINE_TO, -1.5,R_H_LINE_TO, 9.13,LINE_TO, 8.94, 5.06,LINE_TO, 10, 4,R_LINE_TO, 6, 6,R_LINE_TO, -6, 6,R_LINE_TO, -1.06, -1.06,CLOSE`,
	"reload":        `CANVAS_DIMENSIONS, 20,MOVE_TO, 10, 16,R_CUBIC_TO, -1.67, 0, -3.08, -0.58, -4.25, -1.75,CUBIC_TO, 4.58, 13.08, 4, 11.67, 4, 10,R_CUBIC_TO, 0, -1.67, 0.58, -3.08, 1.75, -4.25,CUBIC_TO, 6.92, 4.58, 8.33, 4, 10, 4,R_CUBIC_TO, 0.9, 0, 1.74, 0.19, 2.51, 0.56,R_CUBIC_TO, 0.77, 0.38, 1.43, 0.88, 1.99, 1.5,V_LINE_TO, 4,H_LINE_TO, 16,R_V_LINE_TO, 5,R_H_LINE_TO, -5,V_LINE_TO, 7.5,R_H_LINE_TO, 2.73,R_ARC_TO, 4.44, 4.44, 0, 0, 0, -1.58, -1.46,ARC_TO, 4.33, 4.33, 0, 0, 0, 10, 5.5,R_CUBIC_TO, -1.25, 0, -2.31, 0.44, -3.19, 1.31,CUBIC_TO_SHORTHAND, 5.5, 8.75, 5.5, 10,R_CUBIC_TO, 0, 1.25, 0.44, 2.31, 1.31, 3.19,CUBIC_TO, 7.69, 14.06, 8.75, 14.5, 10, 14.5,R_CUBIC_TO, 1.17, 0, 2.17, -0.39, 3, -1.16,R_ARC_TO, 4.43, 4.43, 0, 0, 0, 1.44, -2.84,R_H_LINE_TO, 1.54,R_CUBIC_TO, -0.12, 1.56, -0.76, 2.86, -1.9, 3.92,CUBIC_TO, 12.95, 15.47, 11.58, 16, 10, 16,CLOSE`,
	"close":         `CANVAS_DIMENSIONS, 20,MOVE_TO, 6.06, 15,LINE_TO, 5, 13.94,LINE_TO, 8.94, 10,LINE_TO, 5, 6.06,LINE_TO, 6.06, 5,LINE_TO, 10, 8.94,LINE_TO, 13.94, 5,LINE_TO, 15, 6.06,LINE_TO, 11.06, 10,LINE_TO, 15, 13.94,LINE_TO, 13.94, 15,LINE_TO, 10, 11.06,CLOSE`,
	"search":        `CANVAS_DIMENSIONS, 20,R_MOVE_TO, 15.94, 17,R_LINE_TO, -4.98, -4.98,R_ARC_TO, 4.99, 4.99, 0, 0, 1, -1.37, 0.72,ARC_TO, 4.71, 4.71, 0, 0, 1, 8, 13,R_CUBIC_TO, -1.39, 0, -2.57, -0.48, -3.54, -1.46,CUBIC_TO, 3.48, 10.57, 3, 9.39, 3, 8,R_CUBIC_TO, 0, -1.39, 0.48, -2.57, 1.46, -3.54,CUBIC_TO, 5.43, 3.48, 6.61, 3, 8, 3,R_CUBIC_TO, 1.39, 0, 2.57, 0.48, 3.54, 1.46,CUBIC_TO, 12.52, 5.43, 13, 6.61, 13, 8,R_CUBIC_TO, 0, 0.56, -0.09, 1.09, -0.26, 1.59,R_CUBIC_TO, -0.17, 0.5, -0.41, 0.96, -0.72, 1.37,R_LINE_TO, 4.98, 4.98,CLOSE,MOVE_TO, 8, 11.5,R_CUBIC_TO, 0.97, 0, 1.8, -0.34, 2.48, -1.02,R_CUBIC_TO, 0.68, -0.68, 1.02, -1.51, 1.02, -2.48,R_CUBIC_TO, 0, -0.97, -0.34, -1.8, -1.02, -2.48,CUBIC_TO, 9.8, 4.84, 8.97, 4.5, 8, 4.5,R_CUBIC_TO, -0.97, 0, -1.8, 0.34, -2.48, 1.02,CUBIC_TO, 4.84, 6.2, 4.5, 7.03, 4.5, 8,R_CUBIC_TO, 0, 0.97, 0.34, 1.8, 1.02, 2.48,R_CUBIC_TO, 0.68, 0.68, 1.51, 1.02, 2.48, 1.02,CLOSE`,
	"more":          `CANVAS_DIMENSIONS, 20,MOVE_TO, 10, 16,R_CUBIC_TO, -0.41f, 0, -0.77f, -0.15f, -1.06f, -0.44f,R_ARC_TO, 1.45f, 1.45f, 0, 0, 1, -0.44f, -1.06f,R_CUBIC_TO, 0, -0.41f, 0.15f, -0.77f, 0.44f, -1.06f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 10, 13,R_CUBIC_TO, 0.41f, 0, 0.77f, 0.15f, 1.06f, 0.44f,R_CUBIC_TO, 0.29f, 0.3f, 0.44f, 0.65f, 0.44f, 1.06f,R_CUBIC_TO, 0, 0.41f, -0.15f, 0.77f, -0.44f, 1.06f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 10, 16,CLOSE,R_MOVE_TO, 0, -4.5f,R_CUBIC_TO, -0.41f, 0, -0.77f, -0.15f, -1.06f, -0.44f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 8.5f, 10,R_CUBIC_TO, 0, -0.41f, 0.15f, -0.77f, 0.44f, -1.06f,R_ARC_TO, 1.45f, 1.45f, 0, 0, 1, 1.06f, -0.44f,R_CUBIC_TO, 0.41f, 0, 0.77f, 0.15f, 1.06f, 0.44f,R_CUBIC_TO, 0.29f, 0.3f, 0.44f, 0.65f, 0.44f, 1.06f,R_CUBIC_TO, 0, 0.41f, -0.15f, 0.77f, -0.44f, 1.06f,R_ARC_TO, 1.45f, 1.45f, 0, 0, 1, -1.06f, 0.44f,CLOSE,R_MOVE_TO, 0, -4.5f,R_CUBIC_TO, -0.41f, 0, -0.77f, -0.15f, -1.06f, -0.44f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 8.5f, 5.5f,R_CUBIC_TO, 0, -0.41f, 0.15f, -0.77f, 0.44f, -1.06f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 10, 4,R_CUBIC_TO, 0.41f, 0, 0.77f, 0.15f, 1.06f, 0.44f,R_CUBIC_TO, 0.29f, 0.3f, 0.44f, 0.65f, 0.44f, 1.06f,R_CUBIC_TO, 0, 0.41f, -0.15f, 0.77f, -0.44f, 1.06f,ARC_TO, 1.45f, 1.45f, 0, 0, 1, 10, 7,CLOSE`,
	"account":       `CANVAS_DIMENSIONS, 24,MOVE_TO, 5.85, 17.1,R_ARC_TO, 10.32, 10.32, 0, 0, 1, 2.85, -1.54,ARC_TO, 9.75, 9.75, 0, 0, 1, 12, 15,R_CUBIC_TO, 1.15, 0, 2.25, 0.19, 3.3, 0.56,R_CUBIC_TO, 1.05, 0.37, 2, 0.89, 2.85, 1.54,R_ARC_TO, 7.67, 7.67, 0, 0, 0, 1.36, -2.33,ARC_TO, 7.83, 7.83, 0, 0, 0, 20, 12,R_CUBIC_TO, 0, -2.21, -0.78, -4.11, -2.34, -5.66,CUBIC_TO, 16.11, 4.78, 14.21, 4, 12, 4,R_CUBIC_TO, -2.21, 0, -4.11, 0.78, -5.66, 2.34,CUBIC_TO, 4.78, 7.9, 4, 9.79, 4, 12,R_CUBIC_TO, 0, 0.98, 0.16, 1.91, 0.49, 2.77,R_ARC_TO, 7.67, 7.67, 0, 0, 0, 1.36, 2.33,CLOSE,MOVE_TO, 12, 13,R_CUBIC_TO, -0.98, 0, -1.81, -0.34, -2.49, -1.01,CUBIC_TO, 8.84, 11.31, 8.5, 10.48, 8.5, 9.5,R_CUBIC_TO, 0, -0.98, 0.34, -1.81, 1.01, -2.49,CUBIC_TO, 10.19, 6.34, 11.02, 6, 12, 6,R_CUBIC_TO, 0.98, 0, 1.81, 0.34, 2.49, 1.01,R_CUBIC_TO, 0.68, 0.68, 1.01, 1.5, 1.01, 2.49,R_CUBIC_TO, 0, 0.99, -0.34, 1.81, -1.01, 2.49,CUBIC_TO, 13.81, 12.66, 12.98, 13, 12, 13,CLOSE,R_MOVE_TO, 0, 9,R_ARC_TO, 9.69, 9.69, 0, 0, 1, -3.9, -0.79,R_ARC_TO, 9.99, 9.99, 0, 0, 1, -3.18, -2.14,R_ARC_TO, 9.99, 9.99, 0, 0, 1, -2.14, -3.18,ARC_TO, 9.69, 9.69, 0, 0, 1, 2, 12,R_CUBIC_TO, 0, -1.38, 0.26, -2.68, 0.79, -3.9,R_ARC_TO, 9.99, 9.99, 0, 0, 1, 2.14, -3.18,R_ARC_TO, 9.99, 9.99, 0, 0, 1, 3.18, -2.14,ARC_TO, 9.69, 9.69, 0, 0, 1, 12, 2,R_CUBIC_TO, 1.38, 0, 2.68, 0.26, 3.9, 0.79,R_ARC_TO, 9.99, 9.99, 0, 0, 1, 3.18, 2.14,R_ARC_TO, 9.99, 9.99, 0, 0, 1, 2.14, 3.18,ARC_TO, 9.69, 9.69, 0, 0, 1, 22, 12,R_ARC_TO, 9.69, 9.69, 0, 0, 1, -0.79, 3.9,R_ARC_TO, 9.99, 9.99, 0, 0, 1, -2.14, 3.18,R_ARC_TO, 9.99, 9.99, 0, 0, 1, -3.18, 2.14,ARC_TO, 9.69, 9.69, 0, 0, 1, 12, 22,CLOSE,R_MOVE_TO, 0, -2,R_CUBIC_TO, 0.88, 0, 1.72, -0.13, 2.5, -0.39,R_ARC_TO, 7.44, 7.44, 0, 0, 0, 2.15, -1.11,R_ARC_TO, 7.44, 7.44, 0, 0, 0, -2.15, -1.11,ARC_TO, 7.96, 7.96, 0, 0, 0, 12, 17,R_CUBIC_TO, -0.88, 0, -1.71, 0.13, -2.5, 0.39,ARC_TO, 7.44, 7.44, 0, 0, 0, 7.35, 18.5,ARC_TO, 7.44, 7.44, 0, 0, 0, 9.5, 19.61,ARC_TO, 7.96, 7.96, 0, 0, 0, 12, 20,CLOSE,R_MOVE_TO, 0, -9,R_CUBIC_TO, 0.43, 0, 0.79, -0.14, 1.07, -0.43,R_CUBIC_TO, 0.28, -0.28, 0.43, -0.64, 0.43, -1.07,R_CUBIC_TO, 0, -0.43, -0.14, -0.79, -0.43, -1.07,CUBIC_TO, 12.79, 8.14, 12.43, 8, 12, 8,R_CUBIC_TO, -0.43, 0, -0.79, 0.14, -1.07, 0.43,R_CUBIC_TO, -0.28, 0.28, -0.43, 0.64, -0.43, 1.07,R_CUBIC_TO, 0, 0.43, 0.14, 0.79, 0.43, 1.07,R_CUBIC_TO, 0.28, 0.28, 0.64, 0.43, 1.07, 0.43,CLOSE,R_MOVE_TO, 0, -1.5,CLOSE,R_MOVE_TO, 0, 9,CLOSE`,
	"add":           `CANVAS_DIMENSIONS, 16,MOVE_TO, 13, 7.2,H_LINE_TO, 8.8,V_LINE_TO, 3,H_LINE_TO, 7.2,R_V_LINE_TO, 4.2,H_LINE_TO, 3,R_V_LINE_TO, 1.7,R_H_LINE_TO, 4.2,V_LINE_TO, 13,R_H_LINE_TO, 1.7,V_LINE_TO, 8.8,H_LINE_TO, 13,V_LINE_TO, 7.2,CLOSE`,
	"tabsearch":     `CANVAS_DIMENSIONS, 24,MOVE_TO, 2, 19,R_V_LINE_TO, -2,R_H_LINE_TO, 10,R_V_LINE_TO, 2,CLOSE,R_MOVE_TO, 0, -5,R_V_LINE_TO, -2,R_H_LINE_TO, 5,R_V_LINE_TO, 2,CLOSE,R_MOVE_TO, 0, -5,V_LINE_TO, 7,R_H_LINE_TO, 5,R_V_LINE_TO, 2,CLOSE,R_MOVE_TO, 18.6f, 10,R_LINE_TO, -3.85f, -3.85f,R_ARC_TO, 4.5f, 4.5f, 0, 0, 1, -1.31f, 0.64f,QUADRATIC_TO, 14.72f, 16, 14, 16,R_QUADRATIC_TO, -2.07f, 0, -3.54f, -1.46f,QUADRATIC_TO, 9, 13.07f, 9, 11,R_QUADRATIC_TO, 0, -2.07f, 1.46f, -3.54f,QUADRATIC_TO, 11.93f, 6, 14, 6,R_QUADRATIC_TO, 2.08f, 0, 3.54f, 1.46f,QUADRATIC_TO, 19, 8.93f, 19, 11,R_CUBIC_TO, 0, 0.48f, -0.07f, 0.96f, -0.21f, 1.44f,R_ARC_TO, 4.5f, 4.5f, 0, 0, 1, -0.64f, 1.31f,LINE_TO, 22, 17.6f,CLOSE,MOVE_TO, 14, 14,R_QUADRATIC_TO, 1.25f, 0, 2.13f, -0.87f,ARC_TO, 2.9f, 2.9f, 0, 0, 0, 17, 11,R_QUADRATIC_TO, 0, -1.25f, -0.87f, -2.12f,ARC_TO, 2.9f, 2.9f, 0, 0, 0, 14, 8,R_QUADRATIC_TO, -1.25f, 0, -2.12f, 0.88f,ARC_TO, 2.9f, 2.9f, 0, 0, 0, 11, 11,R_QUADRATIC_TO, 0, 1.25f, 0.88f, 2.13f,ARC_TO, 2.9f, 2.9f, 0, 0, 0, 14, 14,R_MOVE_TO, 0, 0,CLOSE`,
	"product":       `CANVAS_DIMENSIONS, 16,MOVE_TO, 6.23f, 9.79f,R_ARC_TO, 2.41f, 2.41f, 0, 0, 0, 1.77f, 0.73f,R_CUBIC_TO, 0.7f, 0, 1.29f, -0.24f, 1.77f, -0.73f,R_ARC_TO, 2.41f, 2.41f, 0, 0, 0, 0.73f, -1.77f,R_CUBIC_TO, 0, -0.69f, -0.24f, -1.28f, -0.73f, -1.77f,ARC_TO, 2.41f, 2.41f, 0, 0, 0, 8, 5.52f,R_CUBIC_TO, -0.69f, 0, -1.28f, 0.24f, -1.77f, 0.73f,R_ARC_TO, 2.41f, 2.41f, 0, 0, 0, -0.73f, 1.77f,R_CUBIC_TO, 0, 0.7f, 0.24f, 1.29f, 0.73f, 1.77f,CLOSE,MOVE_TO, 8, 11.77f,R_CUBIC_TO, 0.13f, 0, 0.25f, 0, 0.39f, -0.01f,R_CUBIC_TO, 0.14f, -0.01f, 0.26f, -0.03f, 0.39f, -0.06f,LINE_TO, 7.09f, 14.59f,R_CUBIC_TO, -1.66f, -0.18f, -3.03f, -0.9f, -4.11f, -2.16f,R_CUBIC_TO, -1.08f, -1.26f, -1.62f, -2.73f, -1.62f, -4.42f,R_ARC_TO, 6.54f, 6.54f, 0, 0, 1, 0.66f, -2.86f,R_LINE_TO, 2.77f, 4.73f,R_CUBIC_TO, 0.33f, 0.59f, 0.77f, 1.05f, 1.35f, 1.38f,R_CUBIC_TO, 0.58f, 0.33f, 1.2f, 0.5f, 1.87f, 0.5f,CLOSE,MOVE_TO, 8, 4.27f,R_ARC_TO, 3.56f, 3.56f, 0, 0, 0, -2.2f, 0.73f,R_ARC_TO, 3.81f, 3.81f, 0, 0, 0, -1.34f, 1.88f,R_LINE_TO, -1.69f, -2.93f,R_ARC_TO, 6.2f, 6.2f, 0, 0, 1, 2.29f, -1.9f,ARC_TO, 6.65f, 6.65f, 0, 0, 1, 8, 1.38f,R_CUBIC_TO, 1.09f, 0, 2.13f, 0.26f, 3.09f, 0.77f,R_ARC_TO, 6.72f, 6.72f, 0, 0, 1, 2.38f, 2.12f,CLOSE,R_MOVE_TO, 6.16f, 1.25f,R_CUBIC_TO, 0.17f, 0.41f, 0.3f, 0.82f, 0.37f, 1.23f,R_ARC_TO, 6.8f, 6.8f, 0, 0, 1, 0.12f, 1.26f,R_CUBIC_TO, 0, 1.79f, -0.58f, 3.29f, -1.73f, 4.5f,R_CUBIC_TO, -1.15f, 1.22f, -2.62f, 1.93f, -4.41f, 2.12f,R_LINE_TO, 2.71f, -4.75f,R_CUBIC_TO, 0.16f, -0.29f, 0.29f, -0.59f, 0.38f, -0.9f,R_ARC_TO, 3.32f, 3.32f, 0, 0, 0, 0.14f, -0.97f,R_CUBIC_TO, 0, -0.46f, -0.09f, -0.91f, -0.26f, -1.34f,R_ARC_TO, 4.21f, 4.21f, 0, 0, 0, -0.71f, -1.16f,CLOSE`,
	"star":          `CANVAS_DIMENSIONS, 16,MOVE_TO, 5.94f, 11.01f,LINE_TO, 8, 9.79f,R_LINE_TO, 2.07f, 1.22f,R_LINE_TO, -0.55f, -2.31f,R_LINE_TO, 1.79f, -1.53f,R_LINE_TO, -2.36f, -0.21f,LINE_TO, 8, 4.76f,LINE_TO, 7.05f, 6.97f,R_LINE_TO, -2.36f, 0.2f,R_LINE_TO, 1.8f, 1.52f,CLOSE,MOVE_TO, 8, 11.4f,R_LINE_TO, -2.75f, 1.64f,R_ARC_TO, 0.71f, 0.71f, 0, 0, 1, -0.41f, 0.1f,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.36f, -0.14f,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.23f, -0.32f,R_ARC_TO, 0.64f, 0.64f, 0, 0, 1, -0.02f, -0.41f,R_LINE_TO, 0.72f, -3.06f,R_LINE_TO, -2.43f, -2.06f,R_ARC_TO, 0.6f, 0.6f, 0, 0, 1, -0.21f, -0.35f,R_ARC_TO, 0.83f, 0.83f, 0, 0, 1, 0.01f, -0.39f,R_ARC_TO, 0.63f, 0.63f, 0, 0, 1, 0.22f, -0.32f,R_ARC_TO, 0.68f, 0.68f, 0, 0, 1, 0.39f, -0.15f,R_LINE_TO, 3.18f, -0.28f,R_LINE_TO, 1.26f, -2.92f,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, 0.27f, -0.32f,R_ARC_TO, 0.7f, 0.7f, 0, 0, 1, 0.73f, 0,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, 0.27f, 0.32f,LINE_TO, 9.89f, 5.68f,R_LINE_TO, 3.18f, 0.27f,R_ARC_TO, 0.64f, 0.64f, 0, 0, 1, 0.39f, 0.16f,R_CUBIC_TO, 0.11f, 0.09f, 0.18f, 0.2f, 0.22f, 0.32f,R_ARC_TO, 0.69f, 0.69f, 0, 0, 1, -0.21f, 0.73f,R_LINE_TO, -2.41f, 2.06f,R_LINE_TO, 0.72f, 3.06f,R_ARC_TO, 0.64f, 0.64f, 0, 0, 1, -0.02f, 0.41f,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.23f, 0.32f,R_ARC_TO, 0.67f, 0.67f, 0, 0, 1, -0.36f, 0.14f,R_ARC_TO, 0.71f, 0.71f, 0, 0, 1, -0.41f, -0.1f,CLOSE,R_MOVE_TO, 0, -3.34f,CLOSE`,
	"starred":       `CANVAS_DIMENSIONS, 24,R_MOVE_TO, 12, 16.88f,R_LINE_TO, -4.1f, 2.45f,R_ARC_TO, 0.89f, 0.89f, 0, 0, 1, -1, -0.05f,R_ARC_TO, 0.88f, 0.88f, 0, 0, 1, -0.3f, -0.41f,R_ARC_TO, 0.85f, 0.85f, 0, 0, 1, -0.03f, -0.54f,R_LINE_TO, 1.07f, -4.57f,R_LINE_TO, -3.62f, -3.07f,R_ARC_TO, 0.83f, 0.83f, 0, 0, 1, -0.27f, -0.46f,R_ARC_TO, 1.08f, 1.08f, 0, 0, 1, 0.02f, -0.51f,R_ARC_TO, 0.83f, 0.83f, 0, 0, 1, 0.28f, -0.41f,R_CUBIC_TO, 0.13f, -0.11f, 0.3f, -0.17f, 0.5f, -0.19f,R_LINE_TO, 4.75f, -0.43f,R_LINE_TO, 1.88f, -4.35f,R_CUBIC_TO, 0.08f, -0.18f, 0.2f, -0.32f, 0.35f, -0.41f,R_ARC_TO, 0.89f, 0.89f, 0, 0, 1, 0.48f, -0.14f,R_ARC_TO, 0.89f, 0.89f, 0, 0, 1, 0.48f, 0.14f,R_CUBIC_TO, 0.15f, 0.09f, 0.27f, 0.23f, 0.35f, 0.41f,LINE_TO, 14.7f, 8.7f,R_LINE_TO, 4.75f, 0.4f,R_CUBIC_TO, 0.2f, 0.02f, 0.37f, 0.08f, 0.5f, 0.2f,R_ARC_TO, 0.91f, 0.91f, 0, 0, 1, 0.28f, 0.43f,R_CUBIC_TO, 0.05f, 0.16f, 0.05f, 0.33f, 0.01f, 0.5f,R_ARC_TO, 0.89f, 0.89f, 0, 0, 1, -0.29f, 0.45f,R_LINE_TO, -3.6f, 3.07f,R_LINE_TO, 1.07f, 4.57f,R_CUBIC_TO, 0.05f, 0.18f, 0.04f, 0.36f, -0.03f, 0.54f,R_ARC_TO, 0.88f, 0.88f, 0, 0, 1, -0.76f, 0.59f,R_ARC_TO, 0.92f, 0.92f, 0, 0, 1, -0.53f, -0.12f,CLOSE`,
	"router":        `CANVAS_DIMENSIONS,20,MOVE_TO,4.5f,17,R_CUBIC_TO,-0.41f,0,-0.77f,-0.15f,-1.06f,-0.44f,ARC_TO,1.45f,1.45f,0,0,1,3,15.5f,R_V_LINE_TO,-3,R_CUBIC_TO,0,-0.41f,0.15f,-0.77f,0.44f,-1.06f,ARC_TO,1.44f,1.44f,0,0,1,4.5f,11,R_H_LINE_TO,8,V_LINE_TO,8.75f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,ARC_TO,0.72f,0.72f,0,0,1,13.25f,8,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.53f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,V_LINE_TO,11,H_LINE_TO,15.5f,R_CUBIC_TO,0.43f,0,0.79f,0.14f,1.09f,0.44f,R_CUBIC_TO,0.3f,0.29f,0.44f,0.64f,0.41f,1.06f,R_V_LINE_TO,3,R_ARC_TO,1.64f,1.64f,0,0,1,-0.47f,1.05f,R_CUBIC_TO,-0.28f,0.3f,-0.63f,0.45f,-1.03f,0.45f,CLOSE,R_MOVE_TO,0,-1.5f,R_H_LINE_TO,11,R_V_LINE_TO,-3,R_H_LINE_TO,-11,CLOSE,R_MOVE_TO,2.28f,-0.96f,ARC_TO,0.72f,0.72f,0,0,0,7,14,R_CUBIC_TO,0,-0.21f,-0.07f,-0.39f,-0.21f,-0.53f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.53f,-0.22f,R_CUBIC_TO,-0.21f,0,-0.39f,0.07f,-0.53f,0.22f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.22f,0.53f,R_CUBIC_TO,0,0.21f,0.07f,0.39f,0.22f,0.54f,R_CUBIC_TO,0.14f,0.14f,0.32f,0.22f,0.53f,0.22f,R_CUBIC_TO,0.21f,0,0.39f,-0.07f,0.54f,-0.21f,CLOSE,R_MOVE_TO,2.75f,0,R_ARC_TO,0.72f,0.72f,0,0,0,0.22f,-0.53f,R_CUBIC_TO,0,-0.21f,-0.07f,-0.39f,-0.21f,-0.53f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.53f,-0.22f,R_CUBIC_TO,-0.21f,0,-0.39f,0.07f,-0.53f,0.22f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.22f,0.53f,R_CUBIC_TO,0,0.21f,0.07f,0.39f,0.22f,0.54f,R_CUBIC_TO,0.14f,0.14f,0.32f,0.22f,0.53f,0.22f,R_CUBIC_TO,0.21f,0,0.39f,-0.07f,0.54f,-0.21f,CLOSE,R_MOVE_TO,2.75f,0,R_ARC_TO,0.72f,0.72f,0,0,0,0.22f,-0.53f,R_CUBIC_TO,0,-0.21f,-0.07f,-0.39f,-0.21f,-0.53f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.53f,-0.22f,R_CUBIC_TO,-0.21f,0,-0.39f,0.07f,-0.53f,0.22f,R_ARC_TO,0.72f,0.72f,0,0,0,-0.22f,0.53f,R_CUBIC_TO,0,0.21f,0.07f,0.39f,0.22f,0.54f,R_CUBIC_TO,0.14f,0.14f,0.32f,0.22f,0.53f,0.22f,R_CUBIC_TO,0.21f,0,0.39f,-0.07f,0.54f,-0.21f,CLOSE,MOVE_TO,13.25f,6.5f,R_H_LINE_TO,-0.26f,R_ARC_TO,0.81f,0.81f,0,0,0,-0.26f,0.04f,R_ARC_TO,2.2f,2.2f,0,0,1,-0.62f,0.03f,R_ARC_TO,0.88f,0.88f,0,0,1,-0.53f,-0.26f,R_ARC_TO,0.67f,0.67f,0,0,1,-0.22f,-0.52f,R_ARC_TO,0.47f,0.47f,0,0,1,0.26f,-0.42f,R_ARC_TO,3.48f,3.48f,0,0,1,0.79f,-0.28f,R_ARC_TO,3.87f,3.87f,0,0,1,1.69f,0,R_CUBIC_TO,0.28f,0.06f,0.54f,0.16f,0.79f,0.3f,R_ARC_TO,0.44f,0.44f,0,0,1,0.26f,0.41f,R_CUBIC_TO,0.01f,0.19f,-0.07f,0.36f,-0.22f,0.51f,R_ARC_TO,0.87f,0.87f,0,0,1,-0.53f,0.26f,R_CUBIC_TO,-0.2f,0.02f,-0.41f,0.01f,-0.61f,-0.03f,R_ARC_TO,0.85f,0.85f,0,0,0,-0.26f,-0.04f,CLOSE,R_MOVE_TO,-1.41f,-2.81f,R_ARC_TO,4.32f,4.32f,0,0,0,-1.26f,0.57f,R_ARC_TO,1.07f,1.07f,0,0,1,-0.59f,0.18f,R_ARC_TO,0.75f,0.75f,0,0,1,-0.54f,-0.23f,R_ARC_TO,0.71f,0.71f,0,0,1,-0.22f,-0.54f,R_ARC_TO,0.63f,0.63f,0,0,1,0.26f,-0.5f,R_ARC_TO,5.3f,5.3f,0,0,1,1.76f,-0.88f,ARC_TO,7.09f,7.09f,0,0,1,13.25f,2,R_CUBIC_TO,0.68f,0,1.34f,0.09f,1.99f,0.28f,ARC_TO,5.3f,5.3f,0,0,1,17,3.16f,R_ARC_TO,0.63f,0.63f,0,0,1,0.26f,0.5f,R_ARC_TO,0.71f,0.71f,0,0,1,-0.22f,0.54f,R_ARC_TO,0.75f,0.75f,0,0,1,-0.54f,0.23f,R_ARC_TO,1.07f,1.07f,0,0,1,-0.59f,-0.17f,R_ARC_TO,4.32f,4.32f,0,0,0,-1.26f,-0.57f,ARC_TO,5.26f,5.26f,0,0,0,13.25f,3.5f,R_CUBIC_TO,-0.48f,0,-0.95f,0.06f,-1.41f,0.19f,CLOSE,MOVE_TO,4.5f,15.5f,R_V_LINE_TO,-3,CLOSE`,
	"download":      `CANVAS_DIMENSIONS,20,FILL_RULE_NONZERO,MOVE_TO,9.72f,12.64f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.23f,-0.16f,LINE_TO,6.52f,9.52f,R_ARC_TO,0.69f,0.69f,0,0,1,-0.22f,-0.53f,R_ARC_TO,0.8f,0.8f,0,0,1,0.23f,-0.53f,R_ARC_TO,0.76f,0.76f,0,0,1,0.54f,-0.23f,R_CUBIC_TO,0.2f,0,0.38f,0.08f,0.53f,0.23f,R_LINE_TO,1.65f,1.67f,V_LINE_TO,3.75f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,ARC_TO,0.71f,0.71f,0,0,1,10,3,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,R_V_LINE_TO,6.38f,R_LINE_TO,1.67f,-1.67f,R_ARC_TO,0.69f,0.69f,0,0,1,0.53f,-0.22f,R_CUBIC_TO,0.2f,0.01f,0.38f,0.09f,0.54f,0.24f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.53f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.23f,0.53f,R_LINE_TO,-2.96f,2.94f,R_ARC_TO,0.74f,0.74f,0,0,1,-0.52f,0.21f,R_ARC_TO,0.74f,0.74f,0,0,1,-0.28f,-0.05f,CLOSE,MOVE_TO,5.5f,16,R_CUBIC_TO,-0.41f,0,-0.77f,-0.15f,-1.06f,-0.44f,ARC_TO,1.44f,1.44f,0,0,1,4,14.5f,R_V_LINE_TO,-0.75f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,ARC_TO,0.71f,0.71f,0,0,1,4.75f,13,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,R_V_LINE_TO,0.75f,R_H_LINE_TO,9,R_V_LINE_TO,-0.75f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,R_ARC_TO,0.71f,0.71f,0,0,1,0.53f,-0.21f,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_ARC_TO,0.73f,0.73f,0,0,1,0.22f,0.54f,R_V_LINE_TO,0.75f,R_CUBIC_TO,0,0.41f,-0.15f,0.77f,-0.44f,1.06f,ARC_TO,1.45f,1.45f,0,0,1,14.5f,16,CLOSE`,
	"desktop":       `CANVAS_DIMENSIONS,20,MOVE_TO,8.5f,15.48f,V_LINE_TO,13.98f,R_H_LINE_TO,-5,R_CUBIC_TO,-0.41f,0,-0.77f,-0.15f,-1.06f,-0.44f,ARC_TO,1.45f,1.45f,0,0,1,2,12.48f,R_V_LINE_TO,-8,R_CUBIC_TO,0,-0.41f,0.15f,-0.76f,0.44f,-1.06f,ARC_TO,1.44f,1.44f,0,0,1,3.5f,2.98f,R_H_LINE_TO,13,R_CUBIC_TO,0.41f,0,0.77f,0.14f,1.06f,0.44f,R_CUBIC_TO,0.29f,0.3f,0.44f,0.65f,0.44f,1.06f,R_V_LINE_TO,8,R_CUBIC_TO,0,0.41f,-0.15f,0.77f,-0.44f,1.06f,R_ARC_TO,1.44f,1.44f,0,0,1,-1.06f,0.44f,R_H_LINE_TO,-5,R_V_LINE_TO,1.5f,R_H_LINE_TO,0.75f,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.54f,0.22f,R_CUBIC_TO,0.14f,0.14f,0.22f,0.32f,0.22f,0.53f,R_CUBIC_TO,0,0.21f,-0.07f,0.39f,-0.21f,0.54f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.53f,0.22f,H_LINE_TO,7.75f,ARC_TO,0.74f,0.74f,0,0,1,7,16.23f,R_CUBIC_TO,0,-0.21f,0.07f,-0.39f,0.22f,-0.53f,R_ARC_TO,0.73f,0.73f,0,0,1,0.54f,-0.21f,CLOSE,R_MOVE_TO,-5,-3,R_H_LINE_TO,13,R_V_LINE_TO,-8,R_H_LINE_TO,-13,CLOSE,R_MOVE_TO,0,0,R_V_LINE_TO,-8,CLOSE`,
	"mic":           `CANVAS_DIMENSIONS,20,MOVE_TO,8.23f,11.27f,ARC_TO,2.4f,2.4f,0,0,1,7.5f,9.5f,R_V_LINE_TO,-5,R_CUBIC_TO,0,-0.69f,0.24f,-1.28f,0.73f,-1.77f,ARC_TO,2.4f,2.4f,0,0,1,10,2,R_CUBIC_TO,0.7f,0,1.29f,0.24f,1.77f,0.73f,R_CUBIC_TO,0.49f,0.49f,0.73f,1.08f,0.73f,1.77f,R_V_LINE_TO,5,R_CUBIC_TO,0,0.7f,-0.24f,1.29f,-0.73f,1.77f,ARC_TO,2.4f,2.4f,0,0,1,10,12,R_ARC_TO,2.4f,2.4f,0,0,1,-1.77f,-0.73f,CLOSE,MOVE_TO,10,7,CLOSE,R_MOVE_TO,-0.75f,9.25f,R_V_LINE_TO,-1.31f,R_ARC_TO,5.25f,5.25f,0,0,1,-3.14f,-1.53f,R_ARC_TO,5.35f,5.35f,0,0,1,-1.55f,-3.14f,R_ARC_TO,0.65f,0.65f,0,0,1,0.16f,-0.54f,R_ARC_TO,0.67f,0.67f,0,0,1,0.52f,-0.23f,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.53f,0.22f,R_CUBIC_TO,0.14f,0.14f,0.24f,0.32f,0.28f,0.53f,R_CUBIC_TO,0.18f,0.96f,0.64f,1.74f,1.39f,2.34f,R_ARC_TO,3.91f,3.91f,0,0,0,2.54f,0.91f,R_CUBIC_TO,0.97f,0,1.82f,-0.3f,2.56f,-0.92f,R_ARC_TO,3.85f,3.85f,0,0,0,1.39f,-2.33f,R_CUBIC_TO,0.04f,-0.21f,0.13f,-0.39f,0.28f,-0.53f,R_ARC_TO,0.72f,0.72f,0,0,1,0.53f,-0.22f,R_CUBIC_TO,0.21f,0,0.39f,0.07f,0.52f,0.23f,R_CUBIC_TO,0.14f,0.15f,0.2f,0.33f,0.17f,0.54f,R_ARC_TO,5.35f,5.35f,0,0,1,-1.55f,3.14f,R_ARC_TO,5.25f,5.25f,0,0,1,-3.14f,1.53f,R_V_LINE_TO,1.31f,R_CUBIC_TO,0,0.21f,-0.07f,0.39f,-0.21f,0.54f,R_ARC_TO,0.71f,0.71f,0,0,1,-0.53f,0.22f,R_CUBIC_TO,-0.21f,0,-0.39f,-0.07f,-0.53f,-0.21f,R_ARC_TO,0.73f,0.73f,0,0,1,-0.22f,-0.53f,CLOSE,R_MOVE_TO,1.46f,-6.04f,ARC_TO,0.95f,0.95f,0,0,0,11,9.5f,R_V_LINE_TO,-5,R_ARC_TO,0.95f,0.95f,0,0,0,-0.29f,-0.71f,ARC_TO,0.97f,0.97f,0,0,0,10,3.5f,R_ARC_TO,0.97f,0.97f,0,0,0,-0.71f,0.29f,ARC_TO,0.95f,0.95f,0,0,0,9,4.5f,R_V_LINE_TO,5,R_CUBIC_TO,0,0.28f,0.1f,0.52f,0.29f,0.71f,R_CUBIC_TO,0.19f,0.19f,0.43f,0.29f,0.71f,0.29f,R_ARC_TO,0.97f,0.97f,0,0,0,0.71f,-0.29f,CLOSE`,
	"videocam":      `CANVAS_DIMENSIONS,20,MOVE_TO,4.5f,16,R_CUBIC_TO,-0.4f,0,-0.75f,-0.15f,-1.05f,-0.45f,R_CUBIC_TO,-0.3f,-0.3f,-0.45f,-0.65f,-0.45f,-1.05f,R_V_LINE_TO,-9,R_CUBIC_TO,0,-0.41f,0.15f,-0.77f,0.45f,-1.06f,ARC_TO,1.45f,1.45f,0,0,1,4.5f,4,R_H_LINE_TO,9,R_CUBIC_TO,0.41f,0,0.77f,0.15f,1.06f,0.44f,R_CUBIC_TO,0.29f,0.29f,0.44f,0.65f,0.44f,1.06f,V_LINE_TO,9,R_LINE_TO,2.36f,-2.35f,R_CUBIC_TO,0.11f,-0.11f,0.25f,-0.14f,0.41f,-0.08f,R_CUBIC_TO,0.16f,0.06f,0.24f,0.17f,0.24f,0.33f,R_V_LINE_TO,6.21f,R_CUBIC_TO,0,0.17f,-0.08f,0.28f,-0.24f,0.34f,R_CUBIC_TO,-0.16f,0.06f,-0.3f,0.03f,-0.41f,-0.08f,LINE_TO,15,11,R_V_LINE_TO,3.5f,R_CUBIC_TO,0,0.4f,-0.15f,0.75f,-0.44f,1.05f,R_CUBIC_TO,-0.29f,0.3f,-0.64f,0.45f,-1.06f,0.45f,CLOSE,R_MOVE_TO,0,-1.5f,R_H_LINE_TO,9,R_V_LINE_TO,-9,R_H_LINE_TO,-9,CLOSE,R_MOVE_TO,0,0,R_V_LINE_TO,-9,CLOSE`,
}
