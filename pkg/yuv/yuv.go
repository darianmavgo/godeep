// Package yuv draws video pictures: from luma and half-size chroma to the
// BGRA of surfaces, scaled and turned on the way. Every target uses it.
package yuv

import (
	"encoding/binary"
	"image"
	"sync"
	"time"
)

// Image is a picture as video decoders give it: rows of luma, then rows of
// Cb and Cr pairs for every other row and column (NV12), each 8 bits, or 16
// little-endian with the value in the upper ones (P010).
type Image struct {
	Width, Height int
	Depth         int
	Stride        int // the luma's; the chroma's is ChromaStride
	Y, CbCr       []byte
	Wide, Tall    bool  // the chroma has all columns, all rows: 4:4:4 with both
	RGB           bool  // Y is green, Cb blue and Cr red
	Full          bool  // samples use the whole range, not 16 to 235
	Matrix        uint8 // ISO/IEC 23091-2: 1 BT.709, 5 and 6 BT.601, 9 BT.2020; 0 and 2: not said
	At            time.Duration
	lent          bool // by NewImage
}

// ChromaStride is the bytes from a row of chroma to the next.
func (im *Image) ChromaStride() int {
	if im.Wide {
		return 2 * im.Stride
	}
	return im.Stride
}

// ChromaColumns is how many pairs of chroma samples a row has.
func (im *Image) ChromaColumns() int {
	if im.Wide {
		return im.Width
	}
	return (im.Width + 1) / 2
}

// Make gives im room for samples of this kind, which it may have already.
func (im *Image) Make(width, height, depth int, wide, tall bool) {
	im.Width, im.Height, im.Depth, im.Wide, im.Tall = width, height, depth, wide, tall
	im.Stride = (width + 1) &^ 1
	if depth > 8 {
		im.Stride *= 2
	}
	if n := im.Stride * height; len(im.Y) != n {
		im.Y = make([]byte, n)
	}
	if n := im.ChromaStride() * im.ChromaRows(); len(im.CbCr) != n {
		im.CbCr = make([]byte, n)
	}
}

// ChromaRows is how many rows of chroma there are.
func (im *Image) ChromaRows() int {
	if im.Tall {
		return im.Height
	}
	return (im.Height + 1) / 2
}

var spare sync.Pool // of *Image that were given back

// NewImage is an 8 or 16 bit picture of these lines, whose samples are not
// cleared: they may be of a picture that was given back (Free).
func NewImage(height, stride int) *Image {
	im, _ := spare.Get().(*Image)
	if im == nil {
		im = &Image{}
	}
	y, c := stride*height, stride*((height+1)/2)
	if cap(im.Y) < y || cap(im.CbCr) < c {
		im.Y, im.CbCr = make([]byte, y), make([]byte, c)
	}
	*im = Image{Height: height, Stride: stride, Y: im.Y[:y], CbCr: im.CbCr[:c], lent: true}
	return im
}

// Free gives back a picture of NewImage, for the next one: nobody may use it any
// more. It does nothing to others, which the collector takes, as it does
// pictures that nobody gives back.
func (im *Image) Free() {
	if im.lent {
		im.lent = false
		spare.Put(im)
	}
}

// Size is the picture's size once turned clockwise by rotation (0, 90, 180
// or 270 degrees).
func (im *Image) Size(rotation int) image.Point {
	if rotation%180 != 0 {
		return image.Pt(im.Height, im.Width)
	}
	return image.Pt(im.Width, im.Height)
}

// Fit is the largest rectangle of the proportions of size inside r, in its
// middle.
func Fit(size image.Point, r image.Rectangle) image.Rectangle {
	if size.X <= 0 || size.Y <= 0 || r.Empty() {
		return image.Rectangle{}
	}
	w, h := r.Dx(), r.Dx()*size.Y/size.X
	if h > r.Dy() {
		w, h = r.Dy()*size.X/size.Y, r.Dy()
	}
	w, h = max(w, 1), max(h, 1)
	at := r.Min.Add(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
}

// Table converts one kind of picture's samples, in 16.16.
type Table struct {
	RGBA       bool  // pixels are RGBA, not the BGRA of surfaces
	luma       int32 // for a luma sample with 8 bits of fraction, less black
	black      int32
	crR, cbB   [256]int32
	crG, cbG   [256]int32
	full       bool
	matrix     uint8
	calculated bool
}

// For fills in t for im, if it isn't already.
func (t *Table) For(im *Image) {
	matrix := im.Matrix
	if matrix != 1 && matrix != 5 && matrix != 6 && matrix != 9 {
		if matrix = 1; max(im.Width, im.Height) < 1024 { // what players guess
			matrix = 6
		}
	}
	if t.calculated && t.full == im.Full && t.matrix == matrix {
		return
	}
	*t = Table{RGBA: t.RGBA, full: im.Full, matrix: matrix, calculated: true}
	kr, kb := 0.2126, 0.0722
	switch matrix {
	case 5, 6:
		kr, kb = 0.299, 0.114
	case 9:
		kr, kb = 0.2627, 0.0593
	}
	kg := 1 - kr - kb
	y, c := 255.0/219, 255.0/224
	t.black = 16 << 8
	if im.Full {
		y, c, t.black = 1, 1, 0
	}
	t.luma = int32(y*256 + 0.5) // of 24.8 to 16.16
	round := func(v float64) int32 {
		if v < 0 {
			return int32(v - 0.5)
		}
		return int32(v + 0.5)
	}
	for i := range t.crR {
		v := (float64(i) - 128) * c * 65536
		t.crR[i] = round(v * 2 * (1 - kr))
		t.cbB[i] = round(v * 2 * (1 - kb))
		t.crG[i] = round(-v * 2 * (1 - kr) * kr / kg)
		t.cbG[i] = round(-v * 2 * (1 - kb) * kb / kg)
	}
}

func clamp(v int32) uint8 {
	if v = (v + 1<<15) >> 16; uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return uint8(v)
}

// clamped is what the low 10 bits of a value from -384 to 639 are as a sample.
var clamped = func() (out [1024]uint8) {
	for i := range out {
		v := i
		if v >= 640 {
			v -= 1024
		}
		out[i] = uint8(min(max(v, 0), 255))
	}
	return out
}()

// row is what Draw makes one row of; all of it is written before it is read.
type row struct {
	line  []int
	tints []tint
}

var rows sync.Pool // of *row: strips are many, and each needs one

// tint is what the chroma samples add to the luma, for the bytes of a pixel.
type tint [3]int

func (c *tint) set(t *Table, cb, cr byte) {
	blue, red := 0, 2
	if t.RGBA {
		blue, red = 2, 0
	}
	c[blue], c[1], c[red] = int(t.cbB[cb]), int(t.cbG[cb]+t.crG[cr]), int(t.crR[cr])
}

// Draw draws im, turned clockwise by rotation, to fill r of the pixels
// dst. Only the rows y0 to y1 of r are drawn, so that several goroutines
// can share a picture. Luma is interpolated. r must lie within dst.
func (t *Table) Draw(dst []byte, stride int, r image.Rectangle, im *Image, rotation, y0, y1 int) {
	if r.Empty() || im.Width < 1 || im.Height < 1 {
		return
	}
	size := im.Size(rotation)
	stepX, stepY := size.X<<16/r.Dx(), size.Y<<16/r.Dy()
	// Each axis of the target walks one of the source.
	type point struct{ at, next, frac int32 }
	walk := func(n, step, limit int, backwards bool, from, to int) []point {
		out := make([]point, to-from)
		for i := range out {
			p := (from+i)*step + step/2 - 1<<15
			p = min(max(p, 0), (limit-1)<<16)
			if backwards {
				p = (limit-1)<<16 - p
			}
			at := p >> 16
			out[i] = point{int32(at), int32(min(at+1, limit-1)), int32(p >> 8 & 255)}
		}
		return out
	}
	turned := rotation%180 != 0
	// 90: the source's x goes down, its y to the left.
	ys := walk(r.Dy(), stepY, size.Y, rotation == 180 || rotation == 270, y0, y1)
	bytes, high := int32(1), 0
	if im.Depth > 8 {
		bytes, high = 2, 1
	}
	if !turned && im.Depth <= 8 && !im.Wide && !im.Tall && !im.RGB {
		// Each row of the target is made of one that blends two of the source,
		// ready but for the colour. Two more samples on each side spare the
		// loop a look at where it is.
		s, _ := rows.Get().(*row)
		if s == nil {
			s = &row{}
		}
		defer rows.Put(s)
		if cap(s.line) < size.X+4 {
			s.line, s.tints = make([]int, size.X+4), make([]tint, (size.X+1)/2+2)
		}
		line, tints := s.line[:size.X+4], s.tints[:(size.X+1)/2+2]
		tinted := int32(-1)
		from, step := stepX/2-1<<15, stepX
		if rotation == 180 {
			from, step = (size.X-1)<<16-from, -step
		}
		from += 2 << 16
		for i, v := range ys {
			above, below := im.Y[int(v.at)*im.Stride:][:size.X], im.Y[int(v.next)*im.Stride:][:size.X]
			ready := line[2:][:size.X]
			black, luma, frac := int(t.black), int(t.luma), int(v.frac)
			for x, a := range above {
				ready[x] = (int(a)<<8+(int(below[x])-int(a))*frac-black)*luma + 1<<15
			}
			line[1], line[size.X+2] = ready[0], ready[size.X-1]
			if c := v.at / 2; c != tinted {
				tinted = c
				own := tints[1 : len(tints)-1]
				pairs := im.CbCr[int(c)*im.Stride:][:2*len(own)]
				for x := range own {
					own[x].set(t, pairs[2*x], pairs[2*x+1])
				}
				tints[0], tints[len(tints)-1] = own[0], own[len(own)-1]
			}
			o := (r.Min.Y+y0+i)*stride + 4*r.Min.X
			to := dst[o : o+4*r.Dx()]
			for p := from; len(to) >= 4; p += step {
				two := line[p>>16:][:2]
				l := two[0] + (two[1]-two[0])*(p>>8&255)>>8
				c := &tints[p>>17]
				binary.LittleEndian.PutUint32(to, uint32(clamped[uint(l+c[0])>>16&1023])|uint32(clamped[uint(l+c[1])>>16&1023])<<8|uint32(clamped[uint(l+c[2])>>16&1023])<<16|255<<24)
				to = to[4:]
			}
		}
		return
	}
	blue, red := 0, 2
	if t.RGBA {
		blue, red = 2, 0
	}
	xs := walk(r.Dx(), stepX, size.X, rotation == 90 || rotation == 180, 0, r.Dx())
	luma, chroma := im.Y[high:], im.CbCr[high:]
	lines, colors := int32(im.Stride), int32(im.ChromaStride())
	sx, sy := int32(1), int32(1)
	if im.Wide {
		sx = 0
	}
	if im.Tall {
		sy = 0
	}
	// color is a pixel's, l its luma in 16.16.
	color := func(l int32, cb, cr byte) (b, g, r byte) {
		if im.RGB {
			own := func(v byte) byte { return clamp((int32(v)<<8 - t.black) * t.luma) }
			return own(cb), clamp(l), own(cr)
		}
		return clamp(l + t.cbB[cb]), clamp(l + t.cbG[cb] + t.crG[cr]), clamp(l + t.crR[cr])
	}
	for i, v := range ys {
		o := (r.Min.Y+y0+i)*stride + 4*r.Min.X
		row := dst[o : o+4*r.Dx()]
		if !turned {
			above, below := luma[v.at*lines:], luma[v.next*lines:]
			pairs := chroma[v.at>>sy*colors:]
			for x, u := range xs {
				a, b := u.at*bytes, u.next*bytes
				top := int32(above[a])<<8 + (int32(above[b])-int32(above[a]))*u.frac
				bottom := int32(below[a])<<8 + (int32(below[b])-int32(below[a]))*u.frac
				l := (top + (bottom-top)*v.frac>>8 - t.black) * t.luma
				c := u.at >> sx * 2 * bytes
				cb, cr := pairs[c], pairs[c+bytes]
				p := row[4*x : 4*x+4 : 4*x+4]
				p[3] = 255
				p[blue&3], p[1], p[red&3] = color(l, cb, cr)
			}
			continue
		}
		a, b := v.at*bytes, v.next*bytes
		cx := v.at >> sx * 2 * bytes
		for x, u := range xs {
			above, below := u.at*lines, u.next*lines
			top := int32(luma[above+a])<<8 + (int32(luma[above+b])-int32(luma[above+a]))*v.frac
			bottom := int32(luma[below+a])<<8 + (int32(luma[below+b])-int32(luma[below+a]))*v.frac
			l := (top + (bottom-top)*u.frac>>8 - t.black) * t.luma
			c := u.at>>sy*colors + cx
			cb, cr := chroma[c], chroma[c+bytes]
			p := row[4*x : 4*x+4 : 4*x+4]
			p[3] = 255
			p[blue&3], p[1], p[red&3] = color(l, cb, cr)
		}
	}
}
