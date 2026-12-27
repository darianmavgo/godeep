package paint

import (
	"image"
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// theme is the colors of what the browser draws itself, as Chromium has them.
type theme struct {
	edge, accent, back, track, rim color.NRGBA
}

func gray(v, a uint8) color.NRGBA { return color.NRGBA{R: v, G: v, B: v, A: a} }

// theme is that for the control b.
func (p painter) theme(b *layout.Box) theme {
	t := theme{edge: gray(118, 255), accent: color.NRGBA{0, 117, 255, 255}, back: gray(255, 255), track: gray(239, 255), rim: gray(118, 128)}
	dark := b.Style.UsedDarkScheme
	accent := b.Style.Accent
	if accent.A > 0 && b.Node.Tag != "meter" {
		// One that white can't be seen on has the marks of the dark theme.
		dark = dark || luminance(accent) > 0.3
	}
	if dark {
		t = theme{edge: gray(133, 255), accent: color.NRGBA{153, 200, 255, 255}, back: gray(59, 255), track: gray(59, 255), rim: gray(133, 255)}
	}
	if accent.A > 0 {
		t.accent = accent
	}
	if b.Node.Tag == "input" {
		switch over := mouse(b.Node); {
		case over == 0:
		case dark:
			t.edge = either(over, gray(172, 255), gray(110, 255))
			t.rim = t.edge
			t.accent = either(over, color.NRGBA{209, 230, 255, 255}, color.NRGBA{97, 169, 255, 255})
		default:
			t.edge = either(over, gray(79, 255), gray(141, 255))
			t.rim = t.edge
			t.rim.A = 128
			t.accent = either(over, color.NRGBA{0, 92, 200, 255}, color.NRGBA{55, 147, 255, 255})
			t.track = either(over, gray(229, 255), gray(245, 255))
		}
		if over := mouse(b.Node); over != 0 && accent.A > 0 {
			if by := 0.11; dark == (over == dom.Active) {
				t.accent = css.Lighter(accent, -by)
			} else {
				t.accent = css.Lighter(accent, by)
			}
		}
	}
	if b.Node.HasAttr("disabled") {
		t.edge.A, t.rim.A = 77, 77
		t.accent, t.track, t.back = gray(203, 255), gray(239, 77), gray(248, 255)
		if dark {
			t.accent, t.back = gray(117, 255), gray(59, 77)
		}
	}
	if edge, ok := b.Style.System("buttontext"); ok {
		accent, _ := b.Style.System("highlight")
		if b.Node.HasAttr("disabled") {
			edge, _ = b.Style.System("graytext")
			accent = edge
		}
		canvas, _ := b.Style.System("canvas")
		t = theme{edge: edge, accent: accent, back: canvas, track: canvas, rim: edge}
	}
	for _, c := range []*color.NRGBA{&t.edge, &t.accent, &t.back, &t.track, &t.rim} {
		*c = p.applyOpacity(*c)
	}
	return t
}

// mouse is Active for a control that the mouse button is held on, Hover for one
// that the mouse is over, and else 0. One that is disabled shows neither.
func mouse(n *dom.Node) dom.State {
	switch {
	case n.HasAttr("disabled"):
		return 0
	case n.State&dom.Active != 0:
		return dom.Active
	}
	return n.State & dom.Hover
}

func either(over dom.State, hover, active color.NRGBA) color.NRGBA {
	if over == dom.Active {
		return active
	}
	return hover
}

// Shades reports whether n is a control that the browser draws in other colors
// under the mouse.
func Shades(n *dom.Node, st *css.Style) bool {
	switch n.Tag {
	case "input", "button", "select", "textarea":
		return st != nil && st.Appearance != "none" && !n.HasAttr("disabled")
	}
	return false
}

func luminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// fill draws a rounded rectangle where it is, not on whole pixels.
func (p painter) fill(x, y, w, h float64, rad float64, c color.NRGBA) {
	skia.FillRoundedRect(p.dst, x*p.s, (y+p.offY)*p.s, w*p.s, h*p.s, skia.Round(rad*p.s), c)
}

func (p painter) ring(x, y, w, h, rad float64, c color.NRGBA) {
	p.line(x, y, w, h, rad, max(1, math.Floor(p.s)), c)
}

// line is ring with a line of wide pixels of the screen.
func (p painter) line(x, y, w, h, rad, wide float64, c color.NRGBA) {
	skia.StrokeRoundedRect(p.dst, x*p.s, (y+p.offY)*p.s, w*p.s, h*p.s, skia.Round(rad*p.s), wide, c)
}

// part draws, inside x0 to x1, what draw does.
func (p painter) part(x0, x1 float64, draw func(painter)) {
	r := p.dst.Bounds()
	r.Min.X, r.Max.X = max(r.Min.X, int(math.Round(x0*p.s))), min(r.Max.X, int(math.Round(x1*p.s)))
	if r.Empty() {
		return
	}
	in := p
	in.dst = p.dst.SubImage(r).(*image.NRGBA)
	draw(in)
}

// control draws what the browser itself puts in a form field: the arrow of a
// drop-down, check boxes, sliders and so on.
func (p painter) control(b *layout.Box) {
	if b.Node == nil || b.Style == nil || b.Anon {
		return
	}
	if layout.Resizable(b.Style) {
		p.grip(b)
	}
	switch b.Node.Tag {
	case "img", "::broken":
		p.broken(b)
		return
	case "::marker":
		if b.Image == nil {
			p.disclosure(b)
		}
		return

	case "progress", "meter", "select", "input":
	default:
		return
	}
	cx, cy := b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0]
	if b.Style.FieldParts != nil && p.fieldParts(b, cx, cy) || b.Style.Appearance == "none" {
		return
	}
	switch {
	case layout.IsMenu(b.Node):
		// Whole pixels of the screen, and the line is as wide on every screen.
		x0, y0, x1, y1 := p.onPixels(b.X, b.Y, b.W, b.H)
		w := math.Floor(8 * p.s)
		h := math.Floor(w / 2)
		x := math.Floor(x1*p.s - math.Floor(b.BorderW[1]*p.s) - 13*p.s)
		if b.Style.RTL {
			x = math.Floor(x0*p.s + math.Floor(b.BorderW[3]*p.s) + 5*p.s)
		}
		y := math.Round(y0*p.s) + math.Floor(math.Round((y1-y0)*p.s)/2) - math.Floor(h/2)
		p.stroke(p.applyOpacity(b.Style.Color), 2/p.s, [][2]float64{{x / p.s, y / p.s}, {(x + math.Floor(w/2)) / p.s, (y + h) / p.s}, {(x + w) / p.s, y / p.s}})
	case b.Node.Tag == "progress":
		p.progress(b, cx, cy)
	case b.Node.Tag == "meter":
		p.meter(b, cx, cy)
	case layout.IsDate(b.Node):
		p.dateIcon(b)
	}
	switch layout.FieldType(b.Node) {
	case "checkbox":
		p.check(b)
	case "radio":
		p.radio(b)
	case "range":
		p.slider(b, cx, cy)
	case "color":
		c, _, ok := css.ParseColor(b.Node.Get("value"))
		if !ok {
			c = gray(0, 255)
		}
		x, y, w, h := cx+2, cy+4, b.ContentW-4, b.ContentH-8
		p.rect(x, y, w, h, p.applyOpacity(gray(119, 255)))
		p.rect(x+1, y+1, w-2, h-2, p.applyOpacity(c))
	}
}

// square is where a check box or radio button is drawn in b: as Chrome does, on
// whole pixels of the screen, and of a size in whole pixels of the page.
func (p painter) square(b *layout.Box) (x, y, size float64) {
	x, y, x1, y1 := p.onPixels(b.X, b.Y, b.W, b.H)
	w, h := math.Floor(x1-x+1e-6), math.Floor(y1-y+1e-6)
	size = math.Min(w, h)
	return x + (w-size)/2, y + (h-size)/2, size
}

func (p painter) check(b *layout.Box) {
	t := p.theme(b)
	x, y, size := p.square(b)
	some := b.Node.State&dom.Mixed != 0
	if !some && !b.Node.HasAttr("checked") {
		p.fill(x+0.2, y+0.2, size-0.4, size-0.4, 2, t.back)
		p.line(x, y, size, size, 2.5, p.s, t.edge)
		return
	}
	p.fill(x, y, size, size, 2, t.accent)
	if some {
		p.fill(x+size*2.5/13, y+size*5.5/13, size*8/13, size*2/13, 2, t.back)
		return
	}
	mid := [2]float64{x + 0.4*size, y + 0.7*size}
	p.stroke(t.back, 0.16*size, [][2]float64{{x + 0.2*size, y + 0.5*size}, mid, {x + 0.8*size, y + 0.2*size}})
}

func (p painter) radio(b *layout.Box) {
	t := p.theme(b)
	x, y, size := p.square(b)
	on := b.Node.HasAttr("checked")
	edge := t.edge
	if on {
		edge = t.accent
	}
	p.fill(x+0.2, y+0.2, size-0.4, size-0.4, size/2, t.back)
	p.line(x, y, size, size, size/2, p.s, edge)
	if on {
		p.fill(x+0.2*size, y+0.2*size, 0.6*size, 0.6*size, size/2, t.accent)
	}
}

const (
	sliderTrack = 8.0
)

func (p painter) slider(b *layout.Box, x, y float64) {
	t := p.theme(b)
	w := b.ContentW
	at, mid := p.thumbAt(b, x, y)
	top := mid - sliderTrack/2
	p.fill(x+1, top, w-2, sliderTrack, sliderTrack/2, t.track)
	p.part(x, at+layout.SliderThumb/2+sliderTrack/2, func(in painter) {
		in.fill(x+1, top, w-2, sliderTrack, sliderTrack/2, t.accent)
	})
	p.ring(x+1, top, w-2, sliderTrack, sliderTrack/2, t.rim)
	p.thumb(b, x, y, t)
}

// thumbAt is the left edge and the middle of the thumb of the slider b.
func (p painter) thumbAt(b *layout.Box, x, y float64) (left, mid float64) {
	_, part := layout.RangeValue(b.Node)
	left = math.Round((x+part*max(0, b.ContentW-layout.SliderThumb))*p.s) / p.s
	return left, math.Round((y+b.ContentH/2+p.offY)*p.s)/p.s - p.offY
}

func (p painter) thumb(b *layout.Box, x, y float64, t theme) {
	at, mid := p.thumbAt(b, x, y)
	p.fill(at+0.5, mid-layout.SliderThumb/2+0.5, layout.SliderThumb-1, layout.SliderThumb-1, layout.SliderThumb/2, t.accent)
}

func (p painter) progress(b *layout.Box, x, y float64) {
	t := p.theme(b)
	x, y, w, h := math.Round(x*p.s)/p.s, math.Round((y+p.offY)*p.s)/p.s-p.offY, b.ContentW, b.ContentH
	part, known := layout.ProgressPart(b.Node)
	top, thick := y+h/4, h/2
	p.fill(x, top, w, thick, thick/2, t.track)
	if done := part * w; done > 0 {
		p.part(x, x+max(2, done), func(in painter) { in.fill(x, top, w, thick, thick/2, t.accent) })
	} else if !known {
		p.fill(x, top, w/5, thick, thick/2, t.accent)
	}
	p.ring(x, top, w, thick, thick/2, t.rim)
}

func (p painter) meter(b *layout.Box, x, y float64) {
	x, y, w, h := math.Round(x*p.s)/p.s, math.Round((y+p.offY)*p.s)/p.s-p.offY, b.ContentW, b.ContentH
	part, worse := layout.MeterPart(b.Node)
	top, thick := y+h/4, h/2
	back, rim := gray(239, 255), gray(118, 77)
	fill := [3]color.NRGBA{{16, 124, 16, 255}, {255, 185, 0, 255}, {216, 59, 1, 255}}[worse]
	if b.Style.UsedDarkScheme {
		back, rim = gray(59, 255), gray(133, 255)
		fill = [3]color.NRGBA{{116, 179, 116, 255}, {242, 200, 18, 255}, {233, 143, 109, 255}}[worse]
	}
	if c, ok := b.Style.System("highlight"); ok {
		fill = c
		back, _ = b.Style.System("canvas")
		rim, _ = b.Style.System("buttontext")
	}
	p.fill(x, top, w, thick, thick/2, p.applyOpacity(back))
	p.ring(x, top, w, thick, thick/2, p.applyOpacity(rim))
	p.part(x+1, x+1+part*(w-2), func(in painter) {
		in.fill(x+1, top+1, w-2, thick-2, thick/2-1, p.applyOpacity(fill))
	})
}

const (
	calendarPath = "M20 3h-1V1h-2v2H7V1H5v2H4c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zm0 18H4V8h16v13z"
	clockPath    = "M11.99 2C6.47 2 2 6.48 2 12s4.47 10 9.99 10C17.52 22 22 17.52 22 12S17.52 2 11.99 2zM12 20c-4.42 0-8-3.58-8-8s3.58-8 8-8 8 3.58 8 8-3.58 8-8 8z"
	handsPath    = "M12.5 7H11v6l5.25 3.15.75-1.23-4.5-2.67z"
)

// dateIcon draws the calendar or the clock at the end of a date or time field.
func (p painter) dateIcon(b *layout.Box) {
	size := b.Style.FontSize
	x, y := b.X+b.W-b.BorderW[1]-b.Pad[1], b.Y+b.BorderW[0]+b.Pad[0]+p.offY
	col := gray(0, 255)
	if b.Style.UsedDarkScheme {
		col = gray(255, 255)
	}
	if c, ok := b.Style.System("canvastext"); ok {
		col = c
	}
	col = p.applyOpacity(col)
	if layout.FieldType(b.Node) == "time" {
		size *= 1.05
		x, y = x-3-size, y+(b.ContentH-size)/2
		skia.FillPath(p.dst, clockPath, x*p.s, y*p.s, size/24*p.s, col)
		skia.FillPath(p.dst, handsPath, x*p.s, y*p.s, size/24*p.s, col)
		return
	}
	high := size * 15 / 16
	x, y = x-2-size+(size-high)/2, y+(b.ContentH-size)/2
	skia.FillPath(p.dst, calendarPath, x*p.s, y*p.s, high/24*p.s, col)
}

// fileButton draws the button of a file field, which its text goes on.
func (p painter) fileButton(b *layout.Box) {
	if b.Button <= 0 || b.Anon || len(b.Lines) == 0 {
		return
	}
	if box, own := layout.FileButtonBox(b); box != nil {
		in, undo, ok := p, func() {}, true
		if b.Style.Overflow == "hidden" {
			in, undo, ok = p.into(b)
		}
		if ok {
			if own {
				in.ownButton(b, box.X, box.Y, box.W, box.H)
			} else {
				in.box(box)
			}
		}
		if undo != nil {
			undo()
		}
		return
	}
	p.ownButton(b, b.X+b.BorderW[3]+b.Pad[3], b.Lines[0].Y-3, b.Button, b.Lines[0].H+6)
}

// ownButton draws a button of the file field b as the browser does.
func (p painter) ownButton(b *layout.Box, x, y, w, h float64) {
	face, edge := gray(239, 255), gray(118, 255)
	if b.Node.HasAttr("disabled") {
		face.A, edge.A = 77, 77
	} else if over := mouse(b.Node); over != 0 {
		face, edge = either(over, gray(229, 255), gray(245, 255)), either(over, gray(79, 255), gray(141, 255))
	}
	if c, ok := b.Style.System("buttonface"); ok {
		face = c
		edge, _ = b.Style.System(map[bool]string{true: "graytext", false: "buttonborder"}[b.Node.HasAttr("disabled")])
	}
	p.roundedRect(x, y, w, h, skia.Round(3), p.applyOpacity(face))
	x0, y0, x1, y1 := p.onPixels(x, y, w, h)
	skia.StrokeRoundedRect(p.dst, x0*p.s, (y0+p.offY)*p.s, (x1-x0)*p.s, (y1-y0)*p.s, skia.Round(3*p.s), max(1, math.Floor(p.s)), p.applyOpacity(edge))
}

// disclosure draws the triangle of a <summary>.
func (p painter) disclosure(b *layout.Box) {
	x, y := b.X*p.s, (b.Y+p.offY)*p.s
	size := b.W * p.s
	var pts [][2]float64
	switch layout.Disclosure(b) {
	case "disclosure-closed":
		pts = [][2]float64{{x, y}, {x, y + size}, {x + 0.86*size, y + 0.5*size}}
	case "disclosure-open":
		pts = [][2]float64{{x, y + 0.07*size}, {x + size, y + 0.07*size}, {x + 0.5*size, y + 0.93*size}}
	default:
		return
	}
	skia.FillPolygon(p.dst, pts, p.applyOpacity(b.Style.Color))
}

// grip draws the corner that a box is resized by.
func (p painter) grip(b *layout.Box) {
	if b.W < 15 || b.H < 15 {
		return
	}
	x, y := b.X+b.W-b.BorderW[1], b.Y+b.H-b.BorderW[2]+p.offY
	x, y = math.Round(x*p.s), math.Round(y*p.s)
	c := p.applyOpacity(gray(102, 255))
	if p.s != 1 {
		gap, long := math.Round(2*p.s), math.Round(7*p.s)
		for _, size := range [2]float64{long, math.Floor(long / 2)} {
			p.stroke(c, math.Ceil(p.s)/p.s, [][2]float64{{(x - gap) / p.s, (y-gap-size)/p.s - p.offY}, {(x - gap - size) / p.s, (y-gap)/p.s - p.offY}})
		}
		return
	}
	for i := range 7 {
		skia.FillRect(p.dst, x-float64(3+i), y-float64(9-i), 1, 1, c)
		if i < 3 {
			skia.FillRect(p.dst, x-float64(3+i), y-float64(5-i), 1, 1, c)
		}
	}
}

// stroke draws a line of width w through three points of the page or more,
// with square ends and corners.
func (p painter) stroke(c color.NRGBA, w float64, pts [][2]float64) {
	n := len(pts)
	side := func(sign float64) [][2]float64 {
		out := make([][2]float64, n)
		for i, pt := range pts {
			var nx, ny float64
			a, z := max(0, i-1), min(n-1, i+1)
			dir := func(f, t int) (float64, float64) {
				dx, dy := pts[t][0]-pts[f][0], pts[t][1]-pts[f][1]
				l := math.Hypot(dx, dy)
				return -dy / l, dx / l
			}
			if a == i || z == i {
				nx, ny = dir(a, z)
			} else {
				ax, ay := dir(a, i)
				bx, by := dir(i, z)
				k := 1 + ax*bx + ay*by
				nx, ny = (ax+bx)/k, (ay+by)/k
			}
			out[i] = [2]float64{(pt[0] + sign*nx*w/2) * p.s, (pt[1] + p.offY + sign*ny*w/2) * p.s}
		}
		return out
	}
	shape := side(1)
	back := side(-1)
	for i := n - 1; i >= 0; i-- {
		shape = append(shape, back[i])
	}
	skia.FillPolygon(p.dst, shape, c)
}

// ownField reports whether b is a field with the border the browser gives it:
// as Chromium, one of which the page has set neither background nor border.
func ownField(b *layout.Box) bool {
	if b.Node == nil || b.Style == nil || b.Anon || b.Style.Appearance == "none" || b.Style.Restyled {
		return false
	}
	switch b.Node.Tag {
	case "textarea", "select":
	case "input":
		switch layout.FieldType(b.Node) {
		case "checkbox", "radio", "range", "file", "image":
			return false
		}
	case "button":
	default:
		return false
	}
	return len(b.Style.BoxShadows) == 0 || isButton(b)
}

// nativeField is b with the colors that Chrome draws a button or a disabled
// field in, which aren't quite those of its style sheet.
func nativeField(b *layout.Box) *layout.Box {
	dark, off := b.Style.UsedDarkScheme, b.Node.HasAttr("disabled")
	if dark && off && !b.Style.Forced() {
		return b
	}
	st := *b.Style
	if c, ok := b.Style.System("graytext"); ok {
		if !off {
			return b
		}
		st.BorderColors = [4]color.NRGBA{c, c, c, c}
		cp := *b
		cp.Style = &st
		return &cp
	}
	switch {
	case !off:
		over := mouse(b.Node)
		button := isButton(b) || layout.FieldType(b.Node) == "color"
		if !button && over == 0 {
			return b
		}
		face, edge := gray(239, 255), gray(118, 255)
		switch {
		case dark && over == 0:
			face, edge = gray(107, 255), gray(107, 255)
		case dark && button:
			face = either(over, gray(123, 255), gray(97, 255))
			edge = face
		case dark:
			edge = either(over, gray(172, 255), gray(110, 255))
		case over != 0:
			face, edge = either(over, gray(229, 255), gray(245, 255)), either(over, gray(79, 255), gray(141, 255))
		}
		if button {
			st.Background = face
		}
		for i := range st.BorderColors {
			st.BorderColors[i] = edge
		}
	case isButton(b):
		if st.Background != gray(239, 77) {
			return b
		}
		st.Background = gray(238, 255)
		for i := range st.BorderColors {
			st.BorderColors[i].A = 64
		}
	case st.Background == gray(239, 77) || b.Node.Tag == "select" && st.Background == gray(255, 255):
		st.Background = gray(248, 255)
	default:
		return b
	}
	cp := *b
	cp.Style = &st
	return &cp
}

// corners keeps the pixels at the corners of b, which has a border that is a
// little round, and puts them back.
func (p painter) corners(b *layout.Box) (restore func()) {
	r := snapped(b.X*p.s, (b.Y+p.offY)*p.s, (b.X+b.W)*p.s, (b.Y+p.offY+b.H)*p.s)
	n := max(1, int(math.Round(p.s)))
	type pixel struct {
		at image.Point
		c  color.NRGBA
	}
	var kept []pixel
	for i := range n {
		for j := range n - i {
			for _, at := range [4]image.Point{{r.Min.X + i, r.Min.Y + j}, {r.Max.X - 1 - i, r.Min.Y + j}, {r.Min.X + i, r.Max.Y - 1 - j}, {r.Max.X - 1 - i, r.Max.Y - 1 - j}} {
				if at.In(p.dst.Bounds()) {
					kept = append(kept, pixel{at, p.dst.NRGBAAt(at.X, at.Y)})
				}
			}
		}
	}
	return func() {
		for _, k := range kept {
			p.dst.SetNRGBA(k.at.X, k.at.Y, k.c)
		}
	}
}

// withLegend draws a fieldset without the piece of its border that its
// legend is on: its box starts in the middle of the legend.
func (p painter) withLegend(b *layout.Box, draw func(*layout.Box)) {
	leg := b.Legend
	if leg == nil || b.Anon {
		draw(b)
		return
	}
	cp := *b
	if down := (leg.H - b.BorderW[0]) / 2; down > 0 {
		cp.Y += down
		cp.H -= down
	}
	r := snapped(leg.X*p.s, (cp.Y+p.offY)*p.s, (leg.X+leg.W)*p.s, (cp.Y+p.offY+b.BorderW[0])*p.s).Intersect(p.dst.Bounds())
	if r.Empty() || b.BorderW[0] <= 0 {
		draw(&cp)
		return
	}
	kept := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(kept.Pix[kept.PixOffset(r.Min.X, y):], p.dst.Pix[p.dst.PixOffset(r.Min.X, y):][:4*r.Dx()])
	}
	draw(&cp)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(p.dst.Pix[p.dst.PixOffset(r.Min.X, y):][:4*r.Dx()], kept.Pix[kept.PixOffset(r.Min.X, y):])
	}
}

// plainField reports whether b is a text field or button whose border is the
// browser's own, which it draws as a thin line.
func plainField(b *layout.Box) bool {
	return ownField(b) && (b.Node.Tag == "input" || b.Node.Tag == "button") && layout.FieldType(b.Node) != "color"
}

// isButton reports whether b is a button, of either element.
func isButton(b *layout.Box) bool {
	if b.Node == nil {
		return false
	}
	switch strings.ToLower(b.Node.Get("type")) {
	case "button", "submit", "reset":
		return b.Node.Tag == "input" || b.Node.Tag == "button"
	}
	return b.Node.Tag == "button"
}
