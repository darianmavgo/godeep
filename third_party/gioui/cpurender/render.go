// SPDX-License-Identifier: Unlicense OR MIT

// Package cpurender draws a Gio frame (op.Ops) on the CPU into an
// *image.RGBA, with no GPU API. It is godeep's addition to its Gio fork
// (third_party/gioui): bare-metal godeep has no Metal, Vulkan or OpenGL, so
// Gio apps there are drawn by this package into a window's surface.
//
// It walks the op list the way gpu.drawOps.collectOps does (transforms,
// clips, opacity, colors, linear gradients, images, save/load) and uses
// Gio's own path and stroke decoding, then fills with golang.org/x/image/
// vector (anti-aliased, nonzero). Differences from the GPU renderer, kept
// on purpose for now: blending is in sRGB rather than linear light, and an
// opacity layer scales each paint inside it instead of compositing the
// group (they differ only where paints in one layer overlap).
package cpurender

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/vector"

	"gioui.org/internal/f32"
	"gioui.org/internal/ops"
	"gioui.org/internal/scene"
	"gioui.org/internal/stroke"
	"gioui.org/op"
)

// Renderer draws frames. Its zero value is ready; keep one per window so
// its buffers are reused between frames. It is not safe for concurrent use.
type Renderer struct {
	reader      ops.Reader
	z           vector.Rasterizer
	trans       []f32.Affine2D
	states      []f32.Affine2D
	opac        []float32
	rgbaScratch *image.RGBA
	contours    [][]stroke.QuadSegment // of the last path

	// what Damage knows of the last frame (damage.go)
	items, was []item
	clips      []itemClip
	lcs        []uint16
	bounds     image.Rectangle
	known      bool
}

func (r *Renderer) scratchRGBA(area image.Rectangle) *image.RGBA {
	w, h := area.Dx(), area.Dy()
	need := w * h * 4
	if r.rgbaScratch == nil || cap(r.rgbaScratch.Pix) < need {
		r.rgbaScratch = image.NewRGBA(area)
		return r.rgbaScratch
	}
	r.rgbaScratch.Pix = r.rgbaScratch.Pix[:need]
	r.rgbaScratch.Stride = w * 4
	r.rgbaScratch.Rect = area
	return r.rgbaScratch
}

// clipState is the current clip: a pixel rectangle and, unless the clip is
// rectangular, a coverage mask over exactly that rectangle.
type clipState struct {
	parent *clipState
	rect   image.Rectangle
	mask   *image.Alpha // nil: all of rect
}

type materialKind uint8

const (
	matColor materialKind = iota
	matGradient
	matImage
)

type state struct {
	t     f32.Affine2D
	clip  *clipState
	kind  materialKind
	color color.NRGBA
	// linear gradient
	stop1, stop2   f32.Point
	color1, color2 color.NRGBA
	// image
	img    *image.RGBA
	filter byte
}

// Render draws frame over dst (it does not clear dst first: fill it with
// the background, or let the frame paint one).
func (r *Renderer) Render(dst *image.RGBA, frame *op.Ops) {
	if frame == nil {
		return
	}
	r.reader.Reset(&frame.Internal)
	r.trans, r.opac = r.trans[:0], r.opac[:0]
	root := &clipState{rect: dst.Bounds()}
	st := state{t: f32.AffineId(), clip: root, color: color.NRGBA{A: 0xff}}
	reset := func() { st = state{t: f32.AffineId(), clip: root, color: color.NRGBA{A: 0xff}} }
	var pathData []byte
	var strokeWidth float32
loop:
	for enc, ok := r.reader.Decode(); ok; enc, ok = r.reader.Decode() {
		switch ops.OpType(enc.Data[0]) {
		case ops.TypeTransform:
			t, push := ops.DecodeTransform(enc.Data)
			if push {
				r.trans = append(r.trans, st.t)
			}
			st.t = st.t.Mul(t)
		case ops.TypePopTransform:
			n := len(r.trans)
			st.t, r.trans = r.trans[n-1], r.trans[:n-1]
		case ops.TypePushOpacity:
			o := ops.DecodeOpacity(enc.Data)
			if n := len(r.opac); n > 0 {
				o *= r.opac[n-1]
			}
			r.opac = append(r.opac, o)
		case ops.TypePopOpacity:
			r.opac = r.opac[:len(r.opac)-1]
		case ops.TypeStroke:
			strokeWidth = math.Float32frombits(binary.LittleEndian.Uint32(enc.Data[1:]))
		case ops.TypePath:
			enc, ok = r.reader.Decode()
			if !ok {
				break loop
			}
			pathData = enc.Data[ops.TypeAuxLen:]
		case ops.TypeClip:
			var c ops.ClipOp
			c.Decode(enc.Data)
			st.clip = r.pushClip(st.clip, st.t, c, pathData, strokeWidth)
			pathData, strokeWidth = nil, 0
		case ops.TypePopClip:
			st.clip = st.clip.parent
		case ops.TypeColor:
			d := enc.Data
			st.kind, st.color = matColor, color.NRGBA{R: d[1], G: d[2], B: d[3], A: d[4]}
		case ops.TypeLinearGradient:
			d, bo := enc.Data, binary.LittleEndian
			f := func(i int) float32 { return math.Float32frombits(bo.Uint32(d[i:])) }
			st.kind = matGradient
			st.stop1, st.stop2 = f32.Pt(f(1), f(5)), f32.Pt(f(9), f(13))
			st.color1 = color.NRGBA{R: d[17], G: d[18], B: d[19], A: d[20]}
			st.color2 = color.NRGBA{R: d[21], G: d[22], B: d[23], A: d[24]}
		case ops.TypeImage:
			st.kind, st.img, st.filter = matImage, nil, enc.Data[1]
			if enc.Refs[1] != nil {
				st.img = enc.Refs[0].(*image.RGBA)
			}
		case ops.TypePaint:
			opacity := float32(1)
			if n := len(r.opac); n > 0 {
				opacity = r.opac[n-1]
			}
			r.paint(dst, &st, opacity)
		case ops.TypeSave:
			id := ops.DecodeSave(enc.Data)
			for len(r.states) <= id {
				r.states = append(r.states, f32.AffineId())
			}
			r.states[id] = st.t
		case ops.TypeLoad:
			reset()
			st.t = r.states[ops.DecodeLoad(enc.Data)]
		}
	}
}

// pushClip intersects parent with a clip op: a path (filled or stroked) or
// a rectangle, under transform t.
func (r *Renderer) pushClip(parent *clipState, t f32.Affine2D, c ops.ClipOp, path []byte, width float32) *clipState {
	if len(path) == 0 {
		b := f32.FRect(c.Bounds)
		if axisAligned(t) {
			// A rectangle stays one: snap it to pixels, as the GPU path does
			// for integer offsets.
			p0, p1 := t.Transform(b.Min), t.Transform(b.Max)
			rr := image.Rect(round(p0.X), round(p0.Y), round(p1.X), round(p1.Y)).Canon()
			return r.intersect(parent, rr, nil)
		}
		corners := [4]f32.Point{b.Min, f32.Pt(b.Max.X, b.Min.Y), b.Max, f32.Pt(b.Min.X, b.Max.Y)}
		var qs []stroke.QuadSegment
		for i := range corners {
			from, to := corners[i], corners[(i+1)%4]
			qs = append(qs, stroke.QuadSegment{From: from, Ctrl: from.Add(to).Mul(.5), To: to}.Transform(t))
		}
		return r.fillClip(parent, [][]stroke.QuadSegment{qs})
	}
	if apart(t, c.Bounds, width, parent.rect) {
		return &clipState{parent: parent}
	}
	contours := r.contours[:0]
	add := func(id uint32, q stroke.QuadSegment, last *uint32) {
		if len(contours) == 0 || id != *last {
			if n := len(contours); n < cap(contours) {
				contours = contours[:n+1]
				contours[n] = contours[n][:0]
			} else {
				contours = append(contours, nil)
			}
			*last = id
		}
		contours[len(contours)-1] = append(contours[len(contours)-1], q)
	}
	var last uint32
	if width > 0 {
		for _, q := range stroke.StrokePathCommands(stroke.StrokeStyle{Width: width}, path) {
			add(q.Contour, q.Quad.Transform(t), &last)
		}
	} else if c.Outline {
		var scratch []stroke.QuadSegment
		for len(path) >= scene.CommandSize+4 {
			id := binary.LittleEndian.Uint32(path)
			cmd := ops.DecodeCommand(path[4:])
			switch cmd.Op() {
			case scene.OpLine, scene.OpGap:
				var q stroke.QuadSegment
				if cmd.Op() == scene.OpLine {
					q.From, q.To = scene.DecodeLine(cmd)
				} else {
					q.From, q.To = scene.DecodeGap(cmd)
				}
				q.Ctrl = q.From.Add(q.To).Mul(.5)
				add(id, q.Transform(t), &last)
			case scene.OpQuad:
				var q stroke.QuadSegment
				q.From, q.Ctrl, q.To = scene.DecodeQuad(cmd)
				add(id, q.Transform(t), &last)
			case scene.OpCubic:
				from, c0, c1, to := scene.DecodeCubic(cmd)
				scratch = stroke.SplitCubic(from, c0, c1, to, scratch[:0])
				for _, q := range scratch {
					add(id, q.Transform(t), &last)
				}
			}
			path = path[scene.CommandSize+4:]
		}
	}
	r.contours = contours
	return r.fillClip(parent, contours)
}

// apart reports whether a path with these bounds, under t, is surely outside
// area. Windows are drawn in strips by several cores, each of which gets every
// path: most are of other strips, and need not be read then.
func apart(t f32.Affine2D, bounds image.Rectangle, width float32, area image.Rectangle) bool {
	if area.Empty() {
		return true
	}
	b := f32.FRect(bounds)
	b.Min, b.Max = b.Min.Sub(f32.Pt(1+width, 1+width)), b.Max.Add(f32.Pt(1+width, 1+width)) // they are rounded
	a := f32.FRect(area)
	var left, right, above, below int
	for _, p := range [4]f32.Point{b.Min, f32.Pt(b.Max.X, b.Min.Y), b.Max, f32.Pt(b.Min.X, b.Max.Y)} {
		p = t.Transform(p)
		if p.X < a.Min.X-1 {
			left++
		}
		if p.X > a.Max.X+1 {
			right++
		}
		if p.Y < a.Min.Y-1 {
			above++
		}
		if p.Y > a.Max.Y+1 {
			below++
		}
	}
	return left == 4 || right == 4 || above == 4 || below == 4
}

// fillClip rasterizes contours (each closed) and intersects parent with them.
func (r *Renderer) fillClip(parent *clipState, contours [][]stroke.QuadSegment) *clipState {
	inf := float32(math.Inf(1))
	minP, maxP := f32.Pt(inf, inf), f32.Pt(-inf, -inf)
	for _, c := range contours {
		for _, q := range c {
			for _, p := range [3]f32.Point{q.From, q.Ctrl, q.To} {
				minP.X, minP.Y = min(minP.X, p.X), min(minP.Y, p.Y)
				maxP.X, maxP.Y = max(maxP.X, p.X), max(maxP.Y, p.Y)
			}
		}
	}
	if minP.X > maxP.X {
		return &clipState{parent: parent} // nothing: an empty clip
	}
	bounds := image.Rect(int(math.Floor(float64(minP.X))), int(math.Floor(float64(minP.Y))),
		int(math.Ceil(float64(maxP.X))), int(math.Ceil(float64(maxP.Y)))).Intersect(parent.rect)
	if bounds.Empty() {
		return &clipState{parent: parent}
	}
	r.z.Reset(bounds.Dx(), bounds.Dy())
	r.z.DrawOp = draw.Src
	ox, oy := float32(bounds.Min.X), float32(bounds.Min.Y)
	for _, c := range contours {
		r.z.MoveTo(c[0].From.X-ox, c[0].From.Y-oy)
		for _, q := range c {
			r.z.QuadTo(q.Ctrl.X-ox, q.Ctrl.Y-oy, q.To.X-ox, q.To.Y-oy)
		}
		r.z.ClosePath()
	}
	mask := image.NewAlpha(bounds)
	r.z.Draw(mask, bounds, image.Opaque, image.Point{})
	return r.intersect(parent, bounds, mask)
}

// intersect is parent ∩ (rect, mask): masks multiply.
func (r *Renderer) intersect(parent *clipState, rect image.Rectangle, mask *image.Alpha) *clipState {
	b := parent.rect.Intersect(rect)
	c := &clipState{parent: parent, rect: b}
	if b.Empty() || (parent.mask == nil && mask == nil) {
		return c
	}
	m := image.NewAlpha(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := uint32(0xff)
			if parent.mask != nil {
				a = uint32(parent.mask.Pix[parent.mask.PixOffset(x, y)])
			}
			if mask != nil {
				a = a * uint32(mask.Pix[mask.PixOffset(x, y)]) / 0xff
			}
			m.Pix[m.PixOffset(x, y)] = uint8(a)
		}
	}
	c.mask = m
	return c
}

// paint fills the current clip with the current material.
func (r *Renderer) paint(dst *image.RGBA, st *state, opacity float32) {
	area := st.clip.rect.Intersect(dst.Bounds())
	if st.kind == matImage {
		if st.img == nil {
			return
		}
		// An image paints only its own (transformed) rectangle.
		b := f32.FRect(st.img.Rect.Sub(st.img.Rect.Min))
		var lo, hi f32.Point
		for i, p := range [4]f32.Point{b.Min, f32.Pt(b.Max.X, b.Min.Y), b.Max, f32.Pt(b.Min.X, b.Max.Y)} {
			p = st.t.Transform(p)
			if i == 0 {
				lo, hi = p, p
			}
			lo.X, lo.Y, hi.X, hi.Y = min(lo.X, p.X), min(lo.Y, p.Y), max(hi.X, p.X), max(hi.Y, p.Y)
		}
		area = area.Intersect(image.Rect(int(math.Floor(float64(lo.X))), int(math.Floor(float64(lo.Y))),
			int(math.Ceil(float64(hi.X))), int(math.Ceil(float64(hi.Y)))))
	}
	if area.Empty() {
		return
	}
	var mask image.Image
	if st.clip.mask != nil {
		mask = st.clip.mask
	}
	if opacity < 1 {
		mask = scaledMask(st.clip.mask, area, opacity)
	}
	switch st.kind {
	case matColor:
		draw.DrawMask(dst, area, image.NewUniform(st.color), image.Point{}, mask, area.Min, draw.Over)
	case matGradient:
		src := r.scratchRGBA(area)
		gradient(src, st)
		draw.DrawMask(dst, area, src, area.Min, mask, area.Min, draw.Over)
	case matImage:
		a, b, c, d, e, f := st.t.Elems()
		if a == 1 && b == 0 && d == 0 && e == 1 && c == float32(int(c)) && f == float32(int(f)) && mask == nil {
			blit(dst, area, st.img, image.Pt(int(c), int(f)))
			return
		}
		src := r.scratchRGBA(area)
		clear(src.Pix) // Transform leaves what the image does not cover
		s2d := f64.Aff3{float64(a), float64(b), float64(c), float64(d), float64(e), float64(f)}
		sr := st.img.Rect
		s2d[2] -= float64(sr.Min.X)*s2d[0] + float64(sr.Min.Y)*s2d[1]
		s2d[5] -= float64(sr.Min.X)*s2d[3] + float64(sr.Min.Y)*s2d[4]
		var k xdraw.Transformer = xdraw.ApproxBiLinear
		if st.filter == 1 { // paint.FilterNearest
			k = xdraw.NearestNeighbor
		}
		k.Transform(src, s2d, st.img, sr, xdraw.Src, nil)
		draw.DrawMask(dst, area, src, area.Min, mask, area.Min, draw.Over)
	}
}

// gradient fills src with st's linear gradient: color1 at stop1, color2 at
// stop2 (both in the paint's coordinates), clamped beyond them.
func gradient(src *image.RGBA, st *state) {
	inv := st.t.Invert()
	d := st.stop2.Sub(st.stop1)
	l2 := d.X*d.X + d.Y*d.Y
	c1, c2 := st.color1, st.color2
	for y := src.Rect.Min.Y; y < src.Rect.Max.Y; y++ {
		for x := src.Rect.Min.X; x < src.Rect.Max.X; x++ {
			p := inv.Transform(f32.Pt(float32(x)+.5, float32(y)+.5)).Sub(st.stop1)
			t := float32(0)
			if l2 > 0 {
				t = min(1, max(0, (p.X*d.X+p.Y*d.Y)/l2))
			}
			lerp := func(a, b uint8) float32 { return float32(a) + (float32(b)-float32(a))*t }
			al := lerp(c1.A, c2.A)
			i := src.PixOffset(x, y)
			src.Pix[i+0] = uint8(lerp(c1.R, c2.R)*al/255 + .5)
			src.Pix[i+1] = uint8(lerp(c1.G, c2.G)*al/255 + .5)
			src.Pix[i+2] = uint8(lerp(c1.B, c2.B)*al/255 + .5)
			src.Pix[i+3] = uint8(al + .5)
		}
	}
}

// scaledMask is m (nil: full coverage) over area, times opacity.
func scaledMask(m *image.Alpha, area image.Rectangle, opacity float32) *image.Alpha {
	out := image.NewAlpha(area)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			a := float32(0xff)
			if m != nil {
				a = float32(m.Pix[m.PixOffset(x, y)])
			}
			out.Pix[out.PixOffset(x, y)] = uint8(a*opacity + .5)
		}
	}
	return out
}

func axisAligned(t f32.Affine2D) bool {
	_, hx, _, hy, _, _ := t.Elems()
	return hx == 0 && hy == 0
}

func round(v float32) int { return int(math.Floor(float64(v) + .5)) }
