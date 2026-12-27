package js

// Canvas 2D pixel backing (HTML Living Standard §4.12.5): every
// CanvasRenderingContext2D the prelude makes owns a Go RGBA bitmap here.
// The prelude batches drawing commands and sends them with
// __canvas2d("run", id, cmds); reads (getImageData, toDataURL) flush first,
// so script always sees the pixels its own drawing produced.
//
// The bitmap is premultiplied (image.RGBA) so source-over compositing is
// exact; getImageData unpremultiplies, as the spec's ImageData is
// non-premultiplied sRGB. Paths are flattened in device space (the current
// transform applies when each point is added, as the spec says) and filled
// with a scanline rasterizer: 4 sub-scanlines per pixel row and exact
// horizontal span coverage, so axis-aligned integer rectangles are exact.

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/deepteams/webp"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"godeep/pkg/web/css"
	skia "godeep/pkg/web/raster"
)

// cmdSep separates the tokens of a command batch. It is a control
// character no CSS colour, font or number contains; text drawn with
// fillText has it replaced by a space in the prelude.
const cmdSep = "\x1f"

// maxCanvasPixels caps one bitmap (Chromium's limit is 268M pixels; this
// keeps a hostile page from asking for gigabytes).
const maxCanvasPixels = 16384 * 16384 / 4

type pt struct{ x, y float64 }

type canvasState struct {
	m    [6]float64
	clip []float32 // nil: no clip; else coverage 0..1 per pixel
	comp string    // globalCompositeOperation ("" == "source-over")
}

type canvas2d struct {
	// Buffers of coverage, kept for the next shape.
	edges  []edge
	active []int32
	starts []int32
	xs     []xing

	img    *image.RGBA
	taint  bool // it has a picture of another origin: scripts may not read it
	opaque bool // its context has no alpha
	wide   bool // its colors are Display P3, not sRGB
	st     canvasState
	stack  []canvasState

	subs   [][]pt // current path, device space
	closed []bool
	shadow shadow
	dash   []float64 // the lengths of dashes and gaps in turn, nil: a whole line
	dashAt float64

	last    pt // last point, user space (for arcTo)
	hasLast bool
}

type canvasHost struct {
	mu    sync.Mutex
	next  int
	m     map[int]*canvas2d
	fonts *skia.Fonts
	page  func() *skia.Fonts // those of the page, nil: none

	// picture is what an element shows, and whether scripts may read it.
	picture func(node int) (img image.Image, readable bool)
}

func (r *Runtime) initCanvasHost() {
	h := &canvasHost{m: map[int]*canvas2d{}}
	r.canvases = h
	_ = r.Register("__canvas2d", h.call)
}

// SetFonts sets where canvases get the web fonts of the page from.
func (r *Runtime) SetFonts(f func() *skia.Fonts) { r.canvases.page = f }

// SetPictures sets where canvases get the pictures of elements from, by id:
// what the element shows (nil: nothing), and whether scripts may read it.
func (r *Runtime) SetPictures(f func(node int) (img image.Image, readable bool)) {
	r.canvases.picture = f
}

// CanvasTainted reports whether the bitmap has a picture that scripts may not
// read.
func (r *Runtime) CanvasTainted(gid int) bool {
	if r == nil || r.canvases == nil {
		return false
	}
	r.canvases.mu.Lock()
	defer r.canvases.mu.Unlock()
	c := r.canvases.m[gid]
	return c != nil && c.taint
}

// CanvasImage returns the backing unpremultiplied NRGBA image for a __canvas2d bitmap id, or nil.
func (r *Runtime) CanvasImage(gid int) image.Image {
	if r == nil || r.canvases == nil || gid == 0 {
		return nil
	}
	r.canvases.mu.Lock()
	c := r.canvases.m[gid]
	r.canvases.mu.Unlock()
	if c == nil || c.img == nil || c.img.Bounds().Empty() {
		return nil
	}
	pic := c.img
	if c.wide {
		pic = inSpace(pic, true, false)
	}
	b := pic.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	src := pic.Pix
	dst := out.Pix
	for i := 0; i < len(src); i += 4 {
		a := src[i+3]
		if a == 0 {
			continue
		}
		if a == 255 {
			dst[i] = src[i]
			dst[i+1] = src[i+1]
			dst[i+2] = src[i+2]
			dst[i+3] = 255
			continue
		}
		af := 255.0 / float64(a)
		dst[i] = uint8(min(255, int(math.Round(float64(src[i])*af))))
		dst[i+1] = uint8(min(255, int(math.Round(float64(src[i+1])*af))))
		dst[i+2] = uint8(min(255, int(math.Round(float64(src[i+2])*af))))
		dst[i+3] = a
	}
	return out
}

var identity = [6]float64{1, 0, 0, 1, 0, 0}

func newCanvas2d(w, h int) *canvas2d {
	c := &canvas2d{st: canvasState{m: identity}}
	c.resize(w, h)
	return c
}

func (c *canvas2d) resize(w, h int) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	if w*h > maxCanvasPixels {
		w, h = 0, 0
	}
	c.img = image.NewRGBA(image.Rect(0, 0, w, h))
	c.st = canvasState{m: identity}
	c.stack = nil
	c.shadow, c.dash, c.dashAt = shadow{}, nil, 0
	if c.opaque {
		c.fillAlpha()
	}
	c.beginPath()
}

// call is the prelude's bridge:
//
//	__canvas2d("new", w, h, flags)               → id; 1: opaque, 2: Display P3
//	__canvas2d("hit", id, x, y, rule)            whether the path has a point
//	__canvas2d("hitline", id, x, y, width, join, cap, miter)   or its line
//	__canvas2d("free", id)
//	__canvas2d("size", id, w, h)                 clears the bitmap and state
//	__canvas2d("run", id, cmds)                  draw a command batch
//	__canvas2d("get", id, x, y, w, h, wide)      → base64 of w*h*4 RGBA bytes, false if tainted
//	__canvas2d("put", id, dx, dy, w, h, b64, dirtyX, dirtyY, dirtyW, dirtyH, wide)
//	__canvas2d("encode", id, type, quality)      → [mime, base64], false if tainted
//	__canvas2d("measure", font, text, align, baseline) → TextMetrics values
//	__canvas2d("color", css)                     → serialized colour, or null
func (h *canvasHost) call(a []any) (any, error) {
	op := ""
	if len(a) > 0 {
		op = toStr(a[0])
	}
	num := func(i int) float64 {
		if i < len(a) {
			return toFloat(a[i])
		}
		return 0
	}
	str := func(i int) string {
		if i < len(a) {
			return toStr(a[i])
		}
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	get := func() *canvas2d { return h.m[int(num(1))] }
	switch op {
	case "new":
		c := newCanvas2d(h.fit(int(num(1)), int(num(2))))
		c.wide = int(num(3))&2 != 0
		if c.opaque = int(num(3))&1 != 0; c.opaque {
			c.fillAlpha()
		}
		return h.add(c), nil
	case "hit":
		c := get()
		return c != nil && inside(c.subs, str(4) == "evenodd", pt{num(2), num(3)}), nil
	case "hitline":
		c := get()
		if c == nil {
			return false, nil
		}
		return inside(c.strokeShape(c.subs, c.closed, strokeStyle{lw: num(4), join: str(5), cap: str(6), miter: num(7)}), false, pt{num(2), num(3)}), nil
	case "composite":
		return knownComposite(str(1)), nil
	case "draw":
		c := get()
		if c == nil || len(a) < 6 {
			return nil, nil
		}
		var r []float64
		for i := 6; i < len(a); i++ {
			r = append(r, num(i))
		}
		h.draw(c, str(2), int(num(3)), num(4), num(5) != 0, r)
	case "grab":
		img, size, readable := h.source(str(1), int(num(2)))
		if img == nil {
			return nil, nil
		}
		return h.grab(img, size, readable, h.wide(str(1), int(num(2)))), nil
	case "decode":
		return h.decode(str(1)), nil
	case "free":
		delete(h.m, int(num(1)))
	case "size":
		if c := get(); c != nil {
			c.resize(0, 0)
			c.resize(h.fit(int(num(2)), int(num(3))))
		}
	case "run":
		if c := get(); c != nil {
			h.run(c, str(2))
		}
	case "get":
		if c := get(); c != nil {
			if c.taint {
				return false, nil
			}
			pix := c.getImageData(int(num(2)), int(num(3)), int(num(4)), int(num(5)))
			changeSpace(pix, c.wide, num(6) != 0)
			return base64.StdEncoding.EncodeToString(pix), nil
		}
	case "put":
		if c := get(); c != nil {
			data, err := base64.StdEncoding.DecodeString(str(6))
			if err != nil {
				return nil, err
			}
			changeSpace(data, num(11) != 0, c.wide)
			c.putImageData(data, int(num(4)), int(num(5)), int(num(2)), int(num(3)),
				int(num(7)), int(num(8)), int(num(9)), int(num(10)))
		}
	case "encode":
		if c := get(); c != nil {
			if c.taint {
				return false, nil
			}
			mime, b, err := c.encode(str(2), num(3))
			if err != nil {
				return nil, err
			}
			return []any{mime, base64.StdEncoding.EncodeToString(b)}, nil
		}
	case "measure":
		return h.measure(str(1), str(2), str(3), str(4)), nil
	case "color":
		col, cur, ok := css.ParseColor(str(1))
		if !ok {
			return nil, nil
		}
		if cur {
			col = color.NRGBA{0, 0, 0, 255}
		}
		return serializeColor(col), nil
	}
	return nil, nil
}

// serializeColor is the canvas "serialization of a color": #rrggbb when
// opaque, else rgba(r, g, b, a). The 8-bit alpha is written with the
// fewest decimals (2, else 3) that read back as the same byte (CSS Color 4
// §15.2), so 0.5 stays "0.5" rather than 128/255.
func serializeColor(c color.NRGBA) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	f := float64(c.A) / 255
	v := math.Round(f*100) / 100
	if uint8(math.Round(v*255)) != c.A {
		v = math.Round(f*1000) / 1000
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %s)", c.R, c.G, c.B, strconv.FormatFloat(v, 'f', -1, 64))
}

func parseColor(s string) color.NRGBA {
	c, cur, ok := css.ParseColor(s)
	if !ok || cur {
		return color.NRGBA{0, 0, 0, 255}
	}
	return c
}

// color is what the CSS color s is on c.
func (c *canvas2d) color(s string) color.NRGBA {
	col := parseColor(s)
	if c.wide {
		p := [4]byte{col.R, col.G, col.B}
		ToP3(p[:])
		col.R, col.G, col.B = p[0], p[1], p[2]
	}
	return col
}

// ---- command batches ------------------------------------------------------

func (h *canvasHost) run(c *canvas2d, cmds string) {
	toks := strings.Split(cmds, cmdSep)
	i := 0
	f := func() float64 {
		if i >= len(toks) {
			return 0
		}
		v, err := strconv.ParseFloat(toks[i], 64)
		i++
		if err != nil {
			return math.NaN()
		}
		return v
	}
	s := func() string {
		if i >= len(toks) {
			return ""
		}
		i++
		return toks[i-1]
	}
	for i < len(toks) {
		op := toks[i]
		i++
		switch op {
		case "":
		case "T":
			for k := 0; k < 6; k++ {
				c.st.m[k] = f()
			}
		case "save":
			saved := c.st
			if saved.clip != nil {
				saved.clip = append([]float32(nil), saved.clip...)
			}
			c.stack = append(c.stack, saved)
		case "restore":
			if n := len(c.stack); n > 0 {
				c.st = c.stack[n-1]
				c.stack = c.stack[:n-1]
			}
		case "op":
			c.st.comp = s()
		case "reset":
			c.resize(c.img.Rect.Dx(), c.img.Rect.Dy())
		case "fr":
			x, y, w, hh := f(), f(), f(), f()
			p, al := h.paint(c, s()), f()
			if finite(x, y, w, hh) && w != 0 && hh != 0 {
				c.draw(c.polyShape([][]pt{c.rectPoly(x, y, w, hh)}, false), p, al)
			}
		case "cr":
			x, y, w, hh := f(), f(), f(), f()
			if finite(x, y, w, hh) {
				c.clearPolys([][]pt{c.rectPoly(x, y, w, hh)})
			}
		case "sr":
			x, y, w, hh := f(), f(), f(), f()
			p, al := h.paint(c, s()), f()
			sty := strokeStyle{lw: f(), join: s(), cap: s(), miter: f()}
			if finite(x, y, w, hh) && (w != 0 || hh != 0) {
				subs, closed := [][]pt{c.rectPoly(x, y, w, hh)}, []bool{true}
				if w == 0 || hh == 0 {
					subs, closed = [][]pt{{c.tr(x, y), c.tr(x+w, y+hh)}}, []bool{true}
				}
				c.draw(c.polyShape(c.strokeShape(subs, closed, sty), false), p, al)
			}
		case "sh":
			c.shadow = shadow{col: c.color(s()), blur: f(), x: f(), y: f()}
		case "ds":
			c.dashAt, c.dash = f(), nil
			for n := int(f()); n > 0 && i < len(toks); n-- {
				c.dash = append(c.dash, f())
			}
		case "bp":
			c.beginPath()
		case "M":
			x, y := f(), f()
			c.moveTo(x, y)
		case "L":
			x, y := f(), f()
			c.lineTo(x, y)
		case "Q":
			cx, cy, x, y := f(), f(), f(), f()
			c.quadTo(cx, cy, x, y)
		case "C":
			c1x, c1y, c2x, c2y, x, y := f(), f(), f(), f(), f(), f()
			c.cubicTo(c1x, c1y, c2x, c2y, x, y)
		case "A":
			cx, cy, r, a0, a1, ccw := f(), f(), f(), f(), f(), f()
			c.ellipse(cx, cy, r, r, 0, a0, a1, ccw != 0)
		case "E":
			cx, cy, rx, ry, rot, a0, a1, ccw := f(), f(), f(), f(), f(), f(), f(), f()
			c.ellipse(cx, cy, rx, ry, rot, a0, a1, ccw != 0)
		case "AT":
			x1, y1, x2, y2, r := f(), f(), f(), f(), f()
			c.arcTo(x1, y1, x2, y2, r)
		case "R":
			x, y, w, hh := f(), f(), f(), f()
			c.rect(x, y, w, hh)
		case "RR":
			x, y, w, hh := f(), f(), f(), f()
			var r [8]float64
			for k := range r {
				r[k] = f()
			}
			c.roundRect(x, y, w, hh, r)
		case "Z":
			c.closePath()
		case "f":
			p, al, rule := h.paint(c, s()), f(), s()
			c.draw(c.polyShape(c.subs, rule == "evenodd"), p, al)
		case "s":
			p, al := h.paint(c, s()), f()
			sty := strokeStyle{lw: f(), join: s(), cap: s(), miter: f()}
			c.draw(c.polyShape(c.strokeShape(c.subs, c.closed, sty), false), p, al)
		case "clip":
			c.clip(s() == "evenodd")
		case "ft", "st":
			text, x, y := s(), f(), f()
			p, al := h.paint(c, s()), f()
			fnt, align, base, maxW, line := s(), s(), s(), f(), f()
			if op == "ft" {
				line = 0
			}
			h.text(c, text, x, y, p, al, fnt, align, base, maxW, line)
		default:
			return // unknown command: the rest of the batch is out of step
		}
	}
}

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// ---- paths ----------------------------------------------------------------

func (c *canvas2d) tr(x, y float64) pt {
	m := c.st.m
	return pt{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
}

// scale is the transform's mean linear scale, for flattening tolerance and
// stroke widths.
func (c *canvas2d) scale() float64 {
	m := c.st.m
	return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
}

func (c *canvas2d) rectPoly(x, y, w, h float64) []pt {
	return []pt{c.tr(x, y), c.tr(x+w, y), c.tr(x+w, y+h), c.tr(x, y+h)}
}

func (c *canvas2d) beginPath() {
	c.subs, c.closed, c.hasLast = nil, nil, false
}

func (c *canvas2d) moveTo(x, y float64) {
	if !finite(x, y) {
		return
	}
	c.subs = append(c.subs, []pt{c.tr(x, y)})
	c.closed = append(c.closed, false)
	c.last, c.hasLast = pt{x, y}, true
}

// ensure is the spec's "ensure there is a subpath for (x, y)".
func (c *canvas2d) ensure(x, y float64) {
	if len(c.subs) == 0 {
		c.moveTo(x, y)
	}
}

func (c *canvas2d) addDevice(p pt) {
	n := len(c.subs) - 1
	c.subs[n] = append(c.subs[n], p)
}

func (c *canvas2d) lineTo(x, y float64) {
	if !finite(x, y) {
		return
	}
	if len(c.subs) == 0 {
		c.moveTo(x, y)
		return
	}
	c.addDevice(c.tr(x, y))
	c.last, c.hasLast = pt{x, y}, true
}

func (c *canvas2d) segs(chord float64) int {
	n := int(math.Ceil(math.Sqrt(chord*c.scale()) * 1.5))
	return max(2, min(n, 512))
}

func (c *canvas2d) quadTo(cx, cy, x, y float64) {
	if !finite(cx, cy, x, y) {
		return
	}
	c.ensure(cx, cy)
	p0 := c.last
	n := c.segs(math.Hypot(cx-p0.x, cy-p0.y) + math.Hypot(x-cx, y-cy))
	for k := 1; k <= n; k++ {
		t := float64(k) / float64(n)
		u := 1 - t
		c.addDevice(c.tr(u*u*p0.x+2*u*t*cx+t*t*x, u*u*p0.y+2*u*t*cy+t*t*y))
	}
	c.last = pt{x, y}
}

func (c *canvas2d) cubicTo(c1x, c1y, c2x, c2y, x, y float64) {
	if !finite(c1x, c1y, c2x, c2y, x, y) {
		return
	}
	c.ensure(c1x, c1y)
	p0 := c.last
	n := c.segs(math.Hypot(c1x-p0.x, c1y-p0.y) + math.Hypot(c2x-c1x, c2y-c1y) + math.Hypot(x-c2x, y-c2y))
	for k := 1; k <= n; k++ {
		t := float64(k) / float64(n)
		u := 1 - t
		a, b, cc, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
		c.addDevice(c.tr(a*p0.x+b*c1x+cc*c2x+d*x, a*p0.y+b*c1y+cc*c2y+d*y))
	}
	c.last = pt{x, y}
}

// ellipse follows the spec's arc/ellipse angle rules: a clockwise sweep of
// 2π or more is a full turn, otherwise the sweep is reduced modulo 2π.
func (c *canvas2d) ellipse(cx, cy, rx, ry, rot, a0, a1 float64, ccw bool) {
	if !finite(cx, cy, rx, ry, rot, a0, a1) || rx < 0 || ry < 0 {
		return
	}
	const tau = 2 * math.Pi
	var sweep float64
	if !ccw {
		if a1-a0 >= tau {
			sweep = tau
		} else {
			sweep = math.Mod(a1-a0, tau)
			if sweep < 0 {
				sweep += tau
			}
		}
	} else {
		if a0-a1 >= tau {
			sweep = -tau
		} else {
			sweep = -math.Mod(a0-a1, tau)
			if sweep > 0 || sweep == 0 && a0 < a1 { // whole turns: as Chromium, a circle
				sweep -= tau
			}
		}
	}
	cr, sr := math.Cos(rot), math.Sin(rot)
	at := func(a float64) pt {
		ex, ey := rx*math.Cos(a), ry*math.Sin(a)
		return pt{cx + ex*cr - ey*sr, cy + ex*sr + ey*cr}
	}
	start := at(a0)
	if len(c.subs) == 0 {
		c.moveTo(start.x, start.y)
	} else {
		c.lineTo(start.x, start.y)
	}
	n := c.segs(math.Abs(sweep) * max(rx, ry) * 2)
	n = max(n, int(math.Ceil(math.Abs(sweep)/tau*64)))
	for k := 1; k <= n; k++ {
		p := at(a0 + sweep*float64(k)/float64(n))
		c.addDevice(c.tr(p.x, p.y))
	}
	end := at(a0 + sweep)
	c.last = end
}

// arcTo is the spec's tangent arc, computed in user space against the
// current transform.
func (c *canvas2d) arcTo(x1, y1, x2, y2, r float64) {
	if !finite(x1, y1, x2, y2, r) || r < 0 {
		return
	}
	c.ensure(x1, y1)
	p0 := c.last
	d0x, d0y := p0.x-x1, p0.y-y1
	d2x, d2y := x2-x1, y2-y1
	l0, l2 := math.Hypot(d0x, d0y), math.Hypot(d2x, d2y)
	cross := d0x*d2y - d0y*d2x
	if (p0.x == x1 && p0.y == y1) || (x1 == x2 && y1 == y2) || r == 0 || l0 == 0 || l2 == 0 || math.Abs(cross) < 1e-12 {
		c.lineTo(x1, y1)
		return
	}
	d0x, d0y, d2x, d2y = d0x/l0, d0y/l0, d2x/l2, d2y/l2
	cosT := d0x*d2x + d0y*d2y
	theta := math.Acos(max(-1, min(1, cosT)))
	dist := r / math.Tan(theta/2)
	t0 := pt{x1 + d0x*dist, y1 + d0y*dist}
	t2 := pt{x1 + d2x*dist, y1 + d2y*dist}
	bx, by := d0x+d2x, d0y+d2y
	bl := math.Hypot(bx, by)
	cd := r / math.Sin(theta/2)
	ctr := pt{x1 + bx/bl*cd, y1 + by/bl*cd}
	a0 := math.Atan2(t0.y-ctr.y, t0.x-ctr.x)
	a1 := math.Atan2(t2.y-ctr.y, t2.x-ctr.x)
	c.lineTo(t0.x, t0.y)
	c.ellipse(ctr.x, ctr.y, r, r, 0, a0, a1, cross > 0)
}

func (c *canvas2d) rect(x, y, w, h float64) {
	if !finite(x, y, w, h) {
		return
	}
	c.moveTo(x, y)
	c.lineTo(x+w, y)
	c.lineTo(x+w, y+h)
	c.lineTo(x, y+h)
	c.closePath()
}

func (c *canvas2d) closePath() {
	n := len(c.subs)
	if n == 0 {
		return
	}
	c.closed[n-1] = true
	start := c.subs[n-1][0]
	// A new subpath starts at the closed one's first point.
	m := c.st.m
	det := m[0]*m[3] - m[1]*m[2]
	if det != 0 {
		dx, dy := start.x-m[4], start.y-m[5]
		c.last = pt{(m[3]*dx - m[2]*dy) / det, (-m[1]*dx + m[0]*dy) / det}
	}
	c.subs = append(c.subs, []pt{start})
	c.closed = append(c.closed, false)
}

// ---- rasterizer -----------------------------------------------------------

const subY = 4

// mask is per-pixel coverage (0..1) over the bitmap rectangle
// [x0, x0+w) × [y0, y0+h).
type mask struct {
	x0, y0, w, h int
	cov          []float32
}

// coverage rasterizes polys (implicitly closed) with the nonzero or
// even-odd rule, clipped to the bitmap; nil when nothing is covered.
func (c *canvas2d) coverage(polys [][]pt, evenOdd bool) *mask {
	return c.polyShape(polys, evenOdd)(0, 0, c.img.Rect)
}

func (c *canvas2d) polyShape(polys [][]pt, evenOdd bool) shape {
	return func(dx, dy float64, area image.Rectangle) *mask { return c.covered(polys, evenOdd, pt{dx, dy}, area) }
}

// covered is coverage in area, of polys moved by off.
func (c *canvas2d) covered(polys [][]pt, evenOdd bool, off pt, area image.Rectangle) *mask {
	if area.Empty() {
		return nil
	}
	edges := c.edges[:0]
	defer func() { c.edges = edges }()
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, p := range polys {
		if len(p) < 3 {
			continue
		}
		for k := range p {
			a, b := p[k], p[(k+1)%len(p)]
			if !finite(a.x, a.y, b.x, b.y) {
				continue
			}
			a, b = pt{a.x + off.x, a.y + off.y}, pt{b.x + off.x, b.y + off.y}
			minX, maxX = min(minX, a.x, b.x), max(maxX, a.x, b.x)
			if a.y == b.y {
				continue
			}
			e := edge{a.x, a.y, b.x, b.y, 1, 0}
			if a.y > b.y {
				e = edge{b.x, b.y, a.x, a.y, -1, 0}
			}
			edges = append(edges, e)
			minY, maxY = min(minY, e.y0), max(maxY, e.y1)
		}
	}
	if len(edges) == 0 {
		return nil
	}
	y0, y1 := int(max(float64(area.Min.Y), math.Floor(minY))), int(min(float64(area.Max.Y), math.Ceil(maxY)))
	x0, x1 := int(max(float64(area.Min.X), math.Floor(minX))), int(min(float64(area.Max.X), math.Ceil(maxX)))
	if y0 >= y1 || x0 >= x1 {
		return nil
	}
	m := &mask{x0: x0, y0: y0, w: x1 - x0, h: y1 - y0}
	m.cov = make([]float32, m.w*m.h)
	// starts has, for each line, the first of the edges that begin there or just
	// below it, plus 1. The others follow in edge.next.
	starts := slices.Grow(c.starts[:0], (y1-y0)*subY)[:(y1-y0)*subY]
	c.starts = starts
	clear(starts)
	for i := range edges {
		if l := max(0, math.Floor((edges[i].y0-float64(y0))*subY-0.5)); l < float64(len(starts)) {
			edges[i].next, starts[int(l)] = starts[int(l)], int32(i+1)
		}
	}
	active, xs := c.active[:0], c.xs[:0]
	defer func() { c.active, c.xs = active, xs }()
	for py := y0; py < y1; py++ {
		row := m.cov[(py-y0)*m.w : (py-y0+1)*m.w]
		for sub := 0; sub < subY; sub++ {
			sy := float64(py) + (float64(sub)+0.5)/subY
			for i := starts[(py-y0)*subY+sub]; i > 0; i = edges[i-1].next {
				active = append(active, i-1)
			}
			xs = xs[:0]
			live := active[:0]
			for _, i := range active {
				e := &edges[i]
				if sy >= e.y1 {
					continue
				}
				live = append(live, i)
				if sy < e.y0 {
					continue
				}
				xs = append(xs, xing{e.x0 + (sy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0) - float64(x0), e.dir})
			}
			active = live
			if len(xs) < 2 {
				continue
			}
			sortXings(xs)
			wind := 0
			for k := 0; k < len(xs)-1; k++ {
				wind += xs[k].dir
				in := wind != 0
				if evenOdd {
					in = wind%2 != 0
				}
				if in {
					spanCover(row, xs[k].x, xs[k+1].x, 1.0/subY)
				}
			}
		}
	}
	return m
}

// edge is a side of a polygon, from top to bottom. dir is -1 if it was drawn
// upwards.
type edge struct {
	x0, y0, x1, y1 float64
	dir            int
	next           int32
}

// xing is where an edge crosses the line that is being filled.
type xing struct {
	x   float64
	dir int
}

func sortXings(xs []xing) {
	if len(xs) > 24 {
		slices.SortFunc(xs, func(a, b xing) int { return cmp.Compare(a.x, b.x) })
		return
	}
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j].x < xs[j-1].x; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

// spanCover adds w times the exact horizontal coverage of [x0, x1) to row.
func spanCover(row []float32, x0, x1, w float64) {
	x0, x1 = max(x0, 0), min(x1, float64(len(row)))
	if x0 >= x1 {
		return
	}
	first, last := int(x0), min(int(x1), len(row)-1)
	if first == last {
		row[first] += float32((x1 - x0) * w)
		return
	}
	row[first] += float32((float64(first+1) - x0) * w)
	full := float32(w)
	for i := first + 1; i < last; i++ {
		row[i] += full
	}
	row[last] += float32((x1 - float64(last)) * w)
}

// at is the clipped coverage of bitmap pixel (x, y), mask index k.
func (c *canvas2d) at(m *mask, k, x, y int) float64 {
	cv := float64(min(m.cov[k], 1))
	if c.st.clip != nil {
		cv *= float64(c.st.clip[y*c.img.Rect.Dx()+x])
	}
	return cv
}

// clearPolys sets the covered pixels to transparent black (clearRect).
func (c *canvas2d) clearPolys(polys [][]pt) {
	m := c.coverage(polys, false)
	if m == nil {
		return
	}
	pix := c.img.Pix
	for j := 0; j < m.h; j++ {
		y := m.y0 + j
		for i := 0; i < m.w; i++ {
			x := m.x0 + i
			cv := c.at(m, j*m.w+i, x, y)
			if cv <= 0 {
				continue
			}
			o := y*c.img.Stride + x*4
			for k := 0; k < 4; k++ {
				pix[o+k] = uint8(math.Round(float64(pix[o+k]) * (1 - cv)))
			}
		}
	}
	if c.opaque {
		c.fillAlpha()
	}
}

// clip intersects the clipping region with the current path.
func (c *canvas2d) clip(evenOdd bool) {
	W, H := c.img.Rect.Dx(), c.img.Rect.Dy()
	full := make([]float32, W*H)
	if m := c.coverage(c.subs, evenOdd); m != nil {
		for j := 0; j < m.h; j++ {
			for i := 0; i < m.w; i++ {
				full[(m.y0+j)*W+m.x0+i] = min(m.cov[j*m.w+i], 1)
			}
		}
	}
	if c.st.clip != nil {
		for k := range full {
			full[k] *= c.st.clip[k]
		}
	}
	c.st.clip = full
}

// ---- strokes --------------------------------------------------------------

type strokeStyle struct {
	lw        float64
	join, cap string
	miter     float64
}

// strokePolys turns path segments into polygons whose union (nonzero, all
// wound the same way) is the stroke: one quad per segment, plus joins and
// caps. scale is how much larger they are seen.
func strokePolys(subs [][]pt, closed []bool, s strokeStyle, scale float64) [][]pt {
	if !(s.lw > 0) || !finite(s.lw) {
		return nil
	}
	hw := s.lw / 2
	var out [][]pt
	add := func(p []pt) {
		var area float64
		for k := range p {
			a, b := p[k], p[(k+1)%len(p)]
			area += a.x*b.y - b.x*a.y
		}
		if area < 0 {
			for i, j := 0, len(p)-1; i < j; i, j = i+1, j-1 {
				p[i], p[j] = p[j], p[i]
			}
		}
		out = append(out, p)
	}
	circle := func(p pt) {
		n := max(8, min(64, int(hw*scale*4)))
		poly := make([]pt, n)
		for k := range poly {
			a := 2 * math.Pi * float64(k) / float64(n)
			poly[k] = pt{p.x + hw*math.Cos(a), p.y + hw*math.Sin(a)}
		}
		add(poly)
	}
	for si, sub := range subs {
		// Drop repeated points.
		pts := make([]pt, 0, len(sub))
		for _, p := range sub {
			if len(pts) == 0 || p != pts[len(pts)-1] {
				pts = append(pts, p)
			}
		}
		isClosed := si < len(closed) && closed[si]
		if isClosed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
			pts = pts[:len(pts)-1]
		}
		if len(pts) < 2 {
			continue
		}
		nseg := len(pts) - 1
		if isClosed {
			nseg = len(pts)
		}
		dir := func(k int) (pt, pt) { // unit direction and normal of segment k
			a, b := pts[k], pts[(k+1)%len(pts)]
			l := math.Hypot(b.x-a.x, b.y-a.y)
			d := pt{(b.x - a.x) / l, (b.y - a.y) / l}
			return d, pt{-d.y, d.x}
		}
		for k := 0; k < nseg; k++ {
			a, b := pts[k], pts[(k+1)%len(pts)]
			_, n := dir(k)
			add([]pt{
				{a.x + n.x*hw, a.y + n.y*hw}, {b.x + n.x*hw, b.y + n.y*hw},
				{b.x - n.x*hw, b.y - n.y*hw}, {a.x - n.x*hw, a.y - n.y*hw},
			})
		}
		// Joins at interior vertices (all vertices when closed).
		for v := 0; v < len(pts); v++ {
			var k1, k2 int
			if isClosed {
				k1, k2 = (v-1+len(pts))%len(pts), v
			} else {
				if v == 0 || v == len(pts)-1 {
					continue
				}
				k1, k2 = v-1, v
			}
			d1, n1 := dir(k1)
			d2, n2 := dir(k2)
			cross := d1.x*d2.y - d1.y*d2.x
			if math.Abs(cross) < 1e-9 && d1.x*d2.x+d1.y*d2.y > 0 {
				continue
			}
			p := pts[v]
			side := 1.0
			if cross > 0 {
				side = -1
			}
			o1 := pt{p.x + side*n1.x*hw, p.y + side*n1.y*hw}
			o2 := pt{p.x + side*n2.x*hw, p.y + side*n2.y*hw}
			switch s.join {
			case "round":
				circle(p)
			case "bevel":
				add([]pt{p, o1, o2})
			default:
				sx, sy := n1.x+n2.x, n1.y+n2.y
				l2 := sx*sx + sy*sy
				lim := s.miter
				if !(lim > 0) {
					lim = 10
				}
				if l2 > 1e-12 && 2/math.Sqrt(l2) <= lim {
					m := pt{p.x + side*hw*2*sx/l2, p.y + side*hw*2*sy/l2}
					add([]pt{p, o1, m, o2})
				} else {
					add([]pt{p, o1, o2})
				}
			}
		}
		if !isClosed {
			for _, end := range []struct {
				p    pt
				k    int
				sign float64
			}{{pts[0], 0, -1}, {pts[len(pts)-1], nseg - 1, 1}} {
				d, n := dir(end.k)
				switch s.cap {
				case "round":
					circle(end.p)
				case "square":
					e := pt{end.p.x + d.x*hw*end.sign, end.p.y + d.y*hw*end.sign}
					add([]pt{
						{end.p.x + n.x*hw, end.p.y + n.y*hw}, {e.x + n.x*hw, e.y + n.y*hw},
						{e.x - n.x*hw, e.y - n.y*hw}, {end.p.x - n.x*hw, end.p.y - n.y*hw},
					})
				}
			}
		}
	}
	return out
}

// ---- text -----------------------------------------------------------------

type canvasFont struct {
	family string
	size   float64
	weight int
	italic bool

	// What the font shorthand doesn't say: see _face in prelude/30_bom.js.
	axes  string
	wide  float64
	plain bool
}

// fontRe splits a CSS font shorthand into its leading keywords, size,
// optional line height and family list.
var fontRe = regexp.MustCompile(`^\s*((?:[a-zA-Z0-9-]+\s+)*?)([0-9]*\.?[0-9]+(?:px|pt|pc|rem|em|in|cm|mm|%))(?:\s*/\s*\S+)?\s+(.+?)\s*$`)

// parseCanvasFont reads a CSS font shorthand ("italic bold 16px/1.2 Arial,
// sans-serif"). Relative sizes resolve against the 10px canvas default.
func parseCanvasFont(s string) canvasFont {
	f := canvasFont{family: "sans-serif", size: 10, weight: 400}
	if font, more, ok := strings.Cut(s, "\x1e"); ok {
		s = font
		part := append(strings.Split(more, "\x1e"), "", "")
		f.wide, f.axes, f.plain = css.FontStretch(part[0])-100, part[1], part[2] != ""
	}
	m := fontRe.FindStringSubmatch(s)
	if m == nil {
		return f
	}
	for _, tok := range strings.Fields(strings.ToLower(m[1])) {
		switch tok {
		case "italic", "oblique":
			f.italic = true
		case "bold", "bolder":
			f.weight = 700
		case "lighter":
			f.weight = 300
		default:
			if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= 1000 {
				f.weight = n
			}
		}
	}
	if px, ok := cssLength(strings.ToLower(m[2])); ok {
		f.size = px
	}
	f.family = m[3]
	return f
}

func cssLength(s string) (float64, bool) {
	units := []struct {
		u string
		k float64
	}{{"px", 1}, {"pt", 4.0 / 3}, {"pc", 16}, {"rem", 16}, {"em", 10}, {"in", 96}, {"cm", 96 / 2.54}, {"mm", 96 / 25.4}, {"%", 0.1}}
	for _, u := range units {
		if strings.HasSuffix(s, u.u) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, u.u), 64)
			if err != nil || v < 0 {
				return 0, false
			}
			return v * u.k, true
		}
	}
	return 0, false
}

func (h *canvasHost) face(fnt string, scale float64) *skia.Face {
	if h.fonts == nil {
		h.fonts = skia.NewFonts()
	}
	f := parseCanvasFont(fnt)
	if h.page != nil {
		if fs := h.page(); fs != nil && fs.HasWeb(f.family) {
			return fs.Face(f.family, f.size, f.weight, f.italic).Varied(f.axes, f.wide, f.plain).Scaled(scale)
		}
	}
	return h.fonts.Face(f.family, f.size*scale, f.weight, f.italic)
}

// baselineOffset is how far below the textBaseline line the alphabetic
// baseline lies, for a face with ascent a and descent d.
func baselineOffset(base string, a, d float64) float64 {
	switch base {
	case "top":
		return a
	case "hanging":
		return a * 0.8
	case "middle":
		return (a - d) / 2
	case "bottom", "ideographic":
		return -d
	}
	return 0
}

func alignShift(align string, w float64) float64 {
	switch align {
	case "right", "end":
		return w
	case "center":
		return w / 2
	}
	return 0
}

// measure returns TextMetrics in CSS pixels (untransformed, as the spec
// says): width, actualBoundingBox{Left,Right,Ascent,Descent},
// fontBoundingBox{Ascent,Descent}, emHeight{Ascent,Descent},
// {hanging,alphabetic,ideographic}Baseline.
func (h *canvasHost) measure(fnt, text, align, base string) []any {
	f := h.face(fnt, 1)
	w := f.Measure(text)
	b, _ := font.BoundString(f.Face, text)
	minX, maxX := fx(b.Min.X), fx(b.Max.X)
	asc, desc := -fx(b.Min.Y), fx(b.Max.Y)
	if text == "" || b.Empty() {
		minX, maxX, asc, desc = 0, 0, 0, 0
	}
	A, D := f.Ascent, f.Descent
	off := baselineOffset(base, A, D)
	sh := alignShift(align, w)
	emA := f.Size * A / max(A+D, 1e-9)
	vals := []float64{
		w,
		sh - minX, maxX - sh,
		asc - off, desc + off,
		A - off, D + off,
		emA - off, f.Size - emA + off,
		0.8*A - off, -off, -D - off,
	}
	out := make([]any, len(vals))
	for i, v := range vals {
		out[i] = v
	}
	return out
}

func fx(v fixed.Int26_6) float64 { return float64(v) / 64 }

// text draws text, or a line of the width line around its letters if that isn't 0.
func (h *canvasHost) text(c *canvas2d, text string, x, y float64, p paint, alpha float64, fnt, align, base string, maxW, line float64) {
	if text == "" || !finite(x, y) {
		return
	}
	text = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || r == '\f' {
			return ' '
		}
		return r
	}, text)
	sc := c.scale()
	if !(sc > 0) {
		return
	}
	f := h.face(fnt, 1)
	w := f.Measure(text)
	shrink := 1.0
	if maxW > 0 && w > maxW {
		shrink = maxW / w
	}
	x -= alignShift(align, w*shrink)
	y += baselineOffset(base, f.Ascent, f.Descent)
	m := c.st.m
	upright := shrink == 1 && m[1] == 0 && m[2] == 0 && m[0] > 0 && m[0] == m[3]
	if !upright {
		sc = min(sc, 1024/max(f.Size, 1))
	}
	df := h.face(fnt, sc)
	letters := func(at pt, area image.Rectangle) *mask {
		if line > 0 {
			area = area.Inset(-int(min(line*sc, 80)) - 2)
		}
		cov := glyphs(df, text, at, area)
		if cov != nil && line > 0 {
			cov = cov.outlined(line * sc / 2)
		}
		return cov
	}
	if upright {
		o := c.tr(x, y)
		c.draw(func(dx, dy float64, area image.Rectangle) *mask { return letters(pt{o.x + dx, o.y + dy}, area) }, p, alpha)
		return
	}
	inv, ok := invert(m)
	if !ok {
		return
	}
	flat := letters(pt{}, image.Rect(-1<<13, -1<<13, 1<<14, 1<<13)) // the text before the transform
	inv = mul([6]float64{sc / shrink, 0, 0, sc, -x * sc / shrink, -y * sc}, inv)
	c.draw(func(dx, dy float64, area image.Rectangle) *mask {
		return flat.turned(mul(inv, [6]float64{1, 0, 0, 1, -dx, -dy}), area)
	}, p, alpha)
}

// glyphs is what text covers in area, with its baseline at o.
func glyphs(df *skia.Face, text string, o pt, area image.Rectangle) *mask {
	if math.Abs(o.x) > 1<<24 || math.Abs(o.y) > 1<<24 {
		return nil
	}
	type glyph struct {
		dr  image.Rectangle
		cov []float32
	}
	var gs []glyph
	var bounds image.Rectangle
	dot := fixed.Point26_6{X: fixed.Int26_6(math.Round(o.x * 64)), Y: fixed.Int26_6(math.Round(o.y * 64))}
	for _, r := range text {
		dr, gm, mp, adv, ok := df.Face.Glyph(dot, r)
		if ok && gm != nil && !dr.Empty() {
			g := glyph{dr: dr}
			if dr.Overlaps(area) { // copied: the face draws the next one in the same mask
				g.cov = make([]float32, 0, dr.Dx()*dr.Dy())
				for y := range dr.Dy() {
					for x := range dr.Dx() {
						_, _, _, a := gm.At(mp.X+x, mp.Y+y).RGBA()
						g.cov = append(g.cov, float32(a)/0xffff)
					}
				}
				gs = append(gs, g)
			}
			bounds = bounds.Union(dr)
		}
		dot.X += adv
	}
	bounds = bounds.Intersect(area)
	if bounds.Empty() {
		return nil
	}
	m := &mask{x0: bounds.Min.X, y0: bounds.Min.Y, w: bounds.Dx(), h: bounds.Dy()}
	m.cov = make([]float32, m.w*m.h)
	for _, g := range gs {
		r := g.dr.Intersect(bounds)
		for py := r.Min.Y; py < r.Max.Y; py++ {
			for px := r.Min.X; px < r.Max.X; px++ {
				m.cov[(py-m.y0)*m.w+px-m.x0] += g.cov[(py-g.dr.Min.Y)*g.dr.Dx()+px-g.dr.Min.X]
			}
		}
	}
	return m
}

// ---- pixel access ---------------------------------------------------------

// getImageData returns the (non-premultiplied) RGBA of the w×h rectangle at
// (sx, sy); pixels outside the bitmap are transparent black.
func (c *canvas2d) getImageData(sx, sy, w, h int) []byte {
	if w <= 0 || h <= 0 || w*h > maxCanvasPixels {
		return nil
	}
	out := make([]byte, w*h*4)
	b := c.img.Rect
	for y := 0; y < h; y++ {
		yy := sy + y
		if yy < b.Min.Y || yy >= b.Max.Y {
			continue
		}
		for x := 0; x < w; x++ {
			xx := sx + x
			if xx < b.Min.X || xx >= b.Max.X {
				continue
			}
			o := c.img.PixOffset(xx, yy)
			r, g, bl, a := c.img.Pix[o], c.img.Pix[o+1], c.img.Pix[o+2], c.img.Pix[o+3]
			d := (y*w + x) * 4
			if a == 0 {
				continue
			}
			if a < 255 {
				r = unpremul(r, a)
				g = unpremul(g, a)
				bl = unpremul(bl, a)
			}
			out[d], out[d+1], out[d+2], out[d+3] = r, g, bl, a
		}
	}
	return out
}

func unpremul(v, a uint8) uint8 {
	return uint8(min(255, math.Round(float64(v)*255/float64(a))))
}

// putImageData writes the iw×ih non-premultiplied data at (dx, dy),
// limited to the dirty rectangle (in image coordinates). It replaces
// pixels: no globalAlpha, compositing, clip or transform.
func (c *canvas2d) putImageData(data []byte, iw, ih, dx, dy, dirtyX, dirtyY, dirtyW, dirtyH int) {
	if iw <= 0 || ih <= 0 || len(data) < iw*ih*4 {
		return
	}
	if dirtyW < 0 {
		dirtyX, dirtyW = dirtyX+dirtyW, -dirtyW
	}
	if dirtyH < 0 {
		dirtyY, dirtyH = dirtyY+dirtyH, -dirtyH
	}
	x0, y0 := max(dirtyX, 0), max(dirtyY, 0)
	x1, y1 := min(dirtyX+dirtyW, iw), min(dirtyY+dirtyH, ih)
	b := c.img.Rect
	for y := y0; y < y1; y++ {
		cy := dy + y
		if cy < b.Min.Y || cy >= b.Max.Y {
			continue
		}
		for x := x0; x < x1; x++ {
			cx := dx + x
			if cx < b.Min.X || cx >= b.Max.X {
				continue
			}
			s := (y*iw + x) * 4
			r, g, bl, a := data[s], data[s+1], data[s+2], data[s+3]
			o := c.img.PixOffset(cx, cy)
			if a < 255 {
				r = uint8(math.Round(float64(r) * float64(a) / 255))
				g = uint8(math.Round(float64(g) * float64(a) / 255))
				bl = uint8(math.Round(float64(bl) * float64(a) / 255))
			}
			c.img.Pix[o], c.img.Pix[o+1], c.img.Pix[o+2], c.img.Pix[o+3] = r, g, bl, a
		}
	}
	if c.opaque {
		c.fillAlpha()
	}
}

// encode serializes the bitmap: image/jpeg (quality 0..1, default 0.92) or
// image/webp (default 0.8, 1 loses nothing) when asked, image/png for every other
// type (blink's image_encoder.cc).
func (c *canvas2d) encode(mime string, quality float64) (string, []byte, error) {
	b := c.img.Rect
	img := c.img
	if c.wide { // files have no color profile
		c = &canvas2d{img: inSpace(img, true, false)}
		img = c.img
	}
	return encodePicture(img, &image.NRGBA{Pix: c.getImageData(b.Min.X, b.Min.Y, b.Dx(), b.Dy()), Stride: b.Dx() * 4, Rect: image.Rect(0, 0, b.Dx(), b.Dy())}, mime, quality)
}

// EncodePicture is img as a file of type mime, as a canvas writes it.
func EncodePicture(img image.Image, mime string, quality float64) ([]byte, error) {
	b := img.Bounds()
	on, plain := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy())), image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(on, on.Rect, img, b.Min, draw.Src)
	draw.Draw(plain, plain.Rect, img, b.Min, draw.Src)
	_, file, err := encodePicture(on, plain, mime, quality)
	return file, err
}

// encodePicture writes img, which nrgba is too.
func encodePicture(img *image.RGBA, nrgba *image.NRGBA, mime string, quality float64) (string, []byte, error) {
	b := img.Rect
	var buf bytes.Buffer
	if strings.EqualFold(mime, "image/jpeg") {
		q := 92
		if quality >= 0 && quality <= 1 {
			q = int(quality*100 + 0.5)
		}
		// JPEG has no alpha: composite over black, as browsers do.
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: max(q, 1)}); err != nil {
			return "", nil, err
		}
		return "image/jpeg", buf.Bytes(), nil
	}
	if strings.EqualFold(mime, "image/webp") {
		o := webp.DefaultOptions()
		o.Quality = 80
		if quality == 1 {
			o.Lossless, o.Quality = true, 75
		} else if quality >= 0 && quality < 1 {
			o.Quality = float32(quality * 100)
		}
		if max(b.Dx(), b.Dy()) > 16383 { // a file holds no more
			return "", nil, errors.New("canvas: too large for WebP")
		}
		if err := webp.Encode(&buf, nrgba, o); err != nil {
			return "", nil, err
		}
		return "image/webp", buf.Bytes(), nil
	}
	if err := png.Encode(&buf, nrgba); err != nil {
		return "", nil, err
	}
	return "image/png", buf.Bytes(), nil
}
