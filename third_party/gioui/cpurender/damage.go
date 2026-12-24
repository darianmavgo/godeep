// SPDX-License-Identifier: Unlicense OR MIT

package cpurender

import (
	"encoding/binary"
	"image"
	"image/draw"
	"math"

	"gioui.org/internal/f32"
	"gioui.org/internal/ops"
	"gioui.org/op"
)

// item is one paint of a frame: where it can touch pixels, and a hash of all
// that decides what it does to them. An image is known by its ImageOp, as in
// the GPU renderer: a program that changes an image's pixels makes a new
// paint.ImageOp of it, or calls Changed. The item keeps the handle, so its
// address isn't reused.
type item struct {
	hash   uint64
	area   image.Rectangle
	handle any
	n      uint64            // the image's version
	parts  []image.Rectangle // of area, where that differs from the version before
}

// same reports whether b, of the frame after a's, paints what a did but for
// b.parts, if the image is another version.
func (a *item) same(b *item) bool {
	return a.hash == b.hash && a.area == b.area && a.handle == b.handle && (a.n == b.n || a.n+1 == b.n)
}

// news adds where b, which is the same as a, paints something else.
func (a *item) news(b *item, add func(image.Rectangle)) {
	if a.n != b.n {
		for _, r := range b.parts {
			add(r)
		}
	}
}

type itemClip struct {
	parent int
	hash   uint64
	rect   image.Rectangle
}

func mix(h, v uint64) uint64 {
	h = (h ^ v) * 0x9E3779B97F4A7C15
	return h ^ h>>29
}

func mixAffine(h uint64, t f32.Affine2D) uint64 {
	a, b, c, d, e, f := t.Elems()
	for _, v := range [6]float32{a, b, c, d, e, f} {
		h = mix(h, uint64(math.Float32bits(v)))
	}
	return h
}

// Forget makes the next Damage all of its bounds.
func (r *Renderer) Forget() { r.known = false }

// Damage adds what frame changes of bounds since the frame Damage was last
// given: outside that, Render would paint the same pixels again. It draws
// nothing.
func (r *Renderer) Damage(bounds image.Rectangle, frame *op.Ops, add func(image.Rectangle)) {
	r.items, r.was = r.was[:0], r.items
	r.collect(bounds, frame)
	if !r.known || bounds != r.bounds {
		r.known, r.bounds = true, bounds
		add(bounds)
		return
	}
	r.changed(r.was, r.items, add)
}

func (r *Renderer) collect(bounds image.Rectangle, frame *op.Ops) {
	r.reader.Reset(&frame.Internal)
	r.trans, r.opac, r.clips = r.trans[:0], r.opac[:0], append(r.clips[:0], itemClip{rect: bounds})
	black := mix(1, 0xff000000)
	t, at, mat, handle := f32.AffineId(), 0, black, any(nil)
	var img *image.RGBA
	var version ops.ImageVersion
	kind := matColor
	var path uint64
	var width float32
	hasPath := false
	for enc, ok := r.reader.Decode(); ok; enc, ok = r.reader.Decode() {
		d, bo := enc.Data, binary.LittleEndian
		switch ops.OpType(d[0]) {
		case ops.TypeTransform:
			m, push := ops.DecodeTransform(d)
			if push {
				r.trans = append(r.trans, t)
			}
			t = t.Mul(m)
		case ops.TypePopTransform:
			n := len(r.trans)
			t, r.trans = r.trans[n-1], r.trans[:n-1]
		case ops.TypePushOpacity:
			o := ops.DecodeOpacity(d)
			if n := len(r.opac); n > 0 {
				o *= r.opac[n-1]
			}
			r.opac = append(r.opac, o)
		case ops.TypePopOpacity:
			r.opac = r.opac[:len(r.opac)-1]
		case ops.TypeStroke:
			width = math.Float32frombits(bo.Uint32(d[1:]))
		case ops.TypePath:
			path, hasPath = bo.Uint64(d[1:]), true
			if _, ok = r.reader.Decode(); !ok {
				return
			}
		case ops.TypeClip:
			var c ops.ClipOp
			c.Decode(d)
			p := r.clips[at]
			b := f32.FRect(c.Bounds)
			lo, hi := corners(t, b)
			n := itemClip{parent: at}
			if !hasPath && axisAligned(t) {
				n.rect = image.Rect(round(lo.X), round(lo.Y), round(hi.X), round(hi.Y)).Intersect(p.rect)
				n.hash = p.hash
				for _, v := range [4]int{n.rect.Min.X, n.rect.Min.Y, n.rect.Max.X, n.rect.Max.Y} {
					n.hash = mix(n.hash, uint64(v))
				}
			} else {
				n.rect = cover(lo, hi).Inset(-2).Intersect(p.rect)
				n.hash = mix(mix(mixAffine(p.hash, t), path), uint64(math.Float32bits(width)))
				for _, v := range d[1:19] {
					n.hash = mix(n.hash, uint64(v))
				}
			}
			r.clips = append(r.clips, n)
			at = len(r.clips) - 1
			path, width, hasPath = 0, 0, false
		case ops.TypePopClip:
			at = r.clips[at].parent
		case ops.TypeColor:
			kind, handle, img, mat = matColor, nil, nil, mix(1, uint64(bo.Uint32(d[1:])))
		case ops.TypeLinearGradient:
			kind, handle, img, mat = matGradient, nil, nil, 2
			for i := 1; i < 25; i += 4 {
				mat = mix(mat, uint64(bo.Uint32(d[i:])))
			}
		case ops.TypeImage:
			kind, handle, img, mat = matImage, enc.Refs[1], nil, mix(3, uint64(d[1]))
			if handle != nil {
				img = enc.Refs[0].(*image.RGBA)
				version = ops.VersionOf(handle)
				handle = version.Of
			}
		case ops.TypePaint:
			if kind == matImage && img == nil {
				break
			}
			it := item{hash: mix(mat, r.clips[at].hash), area: r.clips[at].rect, handle: handle}
			if n := len(r.opac); n > 0 {
				it.hash = mix(it.hash, uint64(math.Float32bits(r.opac[n-1])))
			}
			if kind != matColor {
				it.hash = mixAffine(it.hash, t)
			}
			if kind == matImage {
				it.area = it.area.Intersect(cover(corners(t, f32.FRect(img.Rect.Sub(img.Rect.Min)))))
				it.n = version.N
				for _, part := range version.Parts {
					// Where it is stretched, a pixel shows in those next to it.
					if part = it.area.Intersect(cover(corners(t, f32.FRect(part.Inset(-1))))); !part.Empty() {
						it.parts = append(it.parts, part)
					}
				}
			}
			if !it.area.Empty() {
				r.items = append(r.items, it)
			}
		case ops.TypeSave:
			id := ops.DecodeSave(d)
			for len(r.states) <= id {
				r.states = append(r.states, f32.AffineId())
			}
			r.states[id] = t
		case ops.TypeLoad:
			t, at, mat, handle, img, kind = r.states[ops.DecodeLoad(d)], 0, black, nil, nil, matColor
		}
	}
}

// corners is the box around b under t.
func corners(t f32.Affine2D, b f32.Rectangle) (lo, hi f32.Point) {
	for i, p := range [4]f32.Point{b.Min, f32.Pt(b.Max.X, b.Min.Y), b.Max, f32.Pt(b.Min.X, b.Max.Y)} {
		p = t.Transform(p)
		if i == 0 {
			lo, hi = p, p
		}
		lo.X, lo.Y, hi.X, hi.Y = min(lo.X, p.X), min(lo.Y, p.Y), max(hi.X, p.X), max(hi.Y, p.Y)
	}
	return lo, hi
}

func cover(lo, hi f32.Point) image.Rectangle {
	return image.Rect(int(math.Floor(float64(lo.X))), int(math.Floor(float64(lo.Y))),
		int(math.Ceil(float64(hi.X))), int(math.Ceil(float64(hi.Y))))
}

// changed adds the areas of the items of a and b that aren't in both, in the
// same order. What the others paint outside it is as it was.
func (r *Renderer) changed(a, b []item, add func(image.Rectangle)) {
	for len(a) > 0 && len(b) > 0 && a[0].same(&b[0]) {
		a[0].news(&b[0], add)
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1].same(&b[len(b)-1]) {
		a[len(a)-1].news(&b[len(b)-1], add)
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	const most = 1 << 18
	if len(a)*len(b) > most {
		if len(a) != len(b) {
			for _, it := range a {
				add(it.area)
			}
			for _, it := range b {
				add(it.area)
			}
			return
		}
		for i := range a {
			if a[i].same(&b[i]) {
				a[i].news(&b[i], add)
			} else {
				add(a[i].area)
				add(b[i].area)
			}
		}
		return
	}
	// The longest common subsequence: row i, column j is that of a[i:], b[j:].
	w := len(b) + 1
	if n := (len(a) + 1) * w; cap(r.lcs) < n {
		r.lcs = make([]uint16, n)
	}
	l := r.lcs[:(len(a)+1)*w]
	clear(l[len(a)*w:])
	for i := len(a) - 1; i >= 0; i-- {
		l[i*w+len(b)] = 0
		for j := len(b) - 1; j >= 0; j-- {
			if a[i].same(&b[j]) {
				l[i*w+j] = l[(i+1)*w+j+1] + 1
			} else {
				l[i*w+j] = max(l[(i+1)*w+j], l[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i].same(&b[j]):
			a[i].news(&b[j], add)
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && l[(i+1)*w+j] >= l[i*w+j+1]:
			add(a[i].area)
			i++
		default:
			add(b[j].area)
			j++
		}
	}
}

// opaque is how many bytes at the start of s, a row of an image, are of pixels
// that hide what is below. It can be a few too low.
func opaque(s []uint8) (n int) {
	const both = 0xff000000ff000000
	for t := s; len(t) >= 32; t = t[32:] {
		if binary.LittleEndian.Uint64(t)&binary.LittleEndian.Uint64(t[8:])&binary.LittleEndian.Uint64(t[16:])&binary.LittleEndian.Uint64(t[24:])&both != both {
			return n
		}
		n += 32
	}
	for ; n+8 <= len(s) && binary.LittleEndian.Uint64(s[n:])&both == both; n += 8 {
	}
	return n
}

// blit draws img over area of dst, unscaled, with its top left at p.
func blit(dst *image.RGBA, area image.Rectangle, img *image.RGBA, p image.Point) {
	sp := area.Min.Sub(p).Add(img.Rect.Min)
	n := 4 * area.Dx()
	for y := 0; y < area.Dy(); y++ {
		d := dst.Pix[dst.PixOffset(area.Min.X, area.Min.Y+y):][:n]
		s := img.Pix[img.PixOffset(sp.X, sp.Y+y):][:n]
		i := opaque(s)
		copy(d, s[:i])
		if i < n { // some of it shows what is below
			x := i / 4
			r := image.Rect(area.Min.X+x, area.Min.Y+y, area.Max.X, area.Min.Y+y+1)
			draw.Draw(dst, r, img, image.Pt(sp.X+x, sp.Y+y), draw.Over)
		}
	}
}
