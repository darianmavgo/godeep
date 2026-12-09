// Package raster draws a gdl display list (pkg/gdl/paint) on the CPU into
// a gpu.Surface, with kernel/gpu's fills and paths and kernel/font's
// glyphs. It is the first of the rasterizers: the same list is meant for
// the GPU later (docs/os/GDL.md), so this one stays a plain loop over ops.
package raster

import (
	"image"
	"image/color"
	"math"
	"sync"
	"unicode/utf8"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/pkg/gdl/paint"
)

// Faces hands out font faces by family and size, made once and kept.
type Faces struct {
	mu    sync.Mutex
	faces map[faceKey]*font.Face
	data  map[string][2][]byte // family -> TrueType regular, bold (Use)
}

// Use sets family ("ui" or "mono") in the TrueType font regular (and bold,
// nil for synthetic bold) instead of the built-in one; nil regular goes
// back to the built-in. Faces made before are dropped only if the font
// changed, so it is cheap to call on every layout.
func (f *Faces) Use(family string, regular, bold []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.data[family]
	if Same(old[0], regular) && Same(old[1], bold) {
		return
	}
	if f.data == nil {
		f.data = map[string][2][]byte{}
	}
	if regular == nil {
		delete(f.data, family)
	} else {
		f.data[family] = [2][]byte{regular, bold}
	}
	for k := range f.faces {
		if k.family == family {
			delete(f.faces, k)
		}
	}
}

// Same reports whether a and b are the same bytes in memory (not just equal).
func Same(a, b []byte) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

type faceKey struct {
	family string
	size   int
}

// Face is family ("ui" or "mono") at size device pixels, or nil if the
// font can't be made.
func (f *Faces) Face(family string, size float64) *font.Face {
	k := faceKey{family, int(math.Round(size))}
	f.mu.Lock()
	defer f.mu.Unlock()
	if face, ok := f.faces[k]; ok {
		return face
	}
	var face *font.Face
	var err error
	if d, ok := f.data[family]; ok {
		face, err = font.MonoFrom(d[0], d[1], float64(k.size))
	} else if family == "mono" {
		face, err = font.Mono(float64(k.size))
	} else {
		face, err = font.UI(float64(k.size))
	}
	if err != nil {
		face = nil
	}
	if f.faces == nil {
		f.faces = map[faceKey]*font.Face{}
	}
	f.faces[k] = face
	return face
}

// Measure is layout.Env.Measure for these faces.
func (f *Faces) Measure(family string, bold bool, size float64, s string) (float64, float64) {
	face := f.Face(family, size)
	if face == nil {
		return float64(len(s)) * size * 0.6, size * 1.25
	}
	return float64(inkWidth(face, s)), float64(face.Height)
}

// inkWidth is s's advance, widened when its last glyph draws past its own
// advance (a Nerd Font icon is wider than its cell and is meant to spill
// into the space after it), so a label ending in one isn't cut off.
func inkWidth(face *font.Face, s string) int {
	w := face.Width(s)
	if s == "" {
		return w
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	mask, off, adv := face.Raster(r, font.Regular)
	if mask != nil {
		if over := off.X + mask.Bounds().Dx() - adv; over > 0 {
			w += over
		}
	}
	return w
}

// Icons returns the named icon scaled to px by px, or nil.
type Icons func(name string, px int) *image.NRGBA

// clipped is a surface whose bounds are cut to the damage, so the path
// fills (which clip to Bounds) touch nothing outside it.
type clipped struct {
	gpu.Surface
	r image.Rectangle
}

func (c clipped) Bounds() image.Rectangle { return c.r }

// Draw draws ops onto s inside clip and returns the rectangle it changed.
func Draw(s gpu.Surface, ops []paint.Op, clip image.Rectangle, faces *Faces, icons Icons) image.Rectangle {
	clip = clip.Intersect(s.Bounds())
	if clip.Empty() {
		return image.Rectangle{}
	}
	cs := clipped{s, clip}
	var changed image.Rectangle
	for _, op := range ops {
		r := op.Rect
		if op.Kind == paint.Shadow {
			r = r.Inset(-int(op.Blur + 1))
		}
		if !r.Overlaps(clip) {
			continue
		}
		switch op.Kind {
		case paint.Fill:
			fill(cs, op.Rect, op.Radius, op.Color)
		case paint.Shadow:
			shadow(cs, op)
		case paint.Text:
			text(s, op, clip, faces)
		case paint.Icon:
			if icons != nil {
				px := min(op.Rect.Dx(), op.Rect.Dy())
				if img := icons(op.Text, px); img != nil {
					at := op.Rect.Min.Add(image.Pt((op.Rect.Dx()-px)/2, (op.Rect.Dy()-px)/2))
					gpu.DrawImage(s, at, img, clip)
				}
			}
		}
		changed = changed.Union(r.Intersect(clip))
	}
	return changed
}

func fill(s clipped, r image.Rectangle, rad float32, c color.NRGBA) {
	switch {
	case c.A == 0 || r.Empty():
	case rad > 0.5:
		gpu.FillRoundRect(s, r, rad, c)
	case c.A < 0xff:
		gpu.Blend(s, r, c)
	default:
		gpu.Fill(s.Surface, r.Intersect(s.r), color.RGBA{c.R, c.G, c.B, 0xff})
	}
}

// shadow is a soft edge built from a few widening translucent layers,
// dropped by a quarter of the blur.
func shadow(s clipped, op paint.Op) {
	const layers = 4
	drop := image.Pt(0, int(op.Blur/4))
	c := op.Color
	c.A = uint8(int(c.A) / layers)
	if c.A == 0 {
		return
	}
	for i := layers; i >= 1; i-- {
		grow := int(op.Blur * float32(i) / layers)
		fill(s, op.Rect.Add(drop).Inset(-grow), op.Radius+float32(grow), c)
	}
}

// text draws op's run vertically centered in its rect, cut with … when
// it is wider.
func text(s gpu.Surface, op paint.Op, clip image.Rectangle, faces *Faces) {
	if faces == nil {
		return
	}
	face := faces.Face(op.Font, op.Size)
	if face == nil {
		return
	}
	str := Fit(op.Text, op.Rect.Dx(), face.Width)
	if str == "" {
		return
	}
	st := font.Regular
	if op.Bold {
		st = font.Bold
	}
	y := op.Rect.Min.Y + (op.Rect.Dy()-face.Height)/2
	r := op.Rect.Intersect(clip)
	// The line box can be taller than the rect (a tight row): let the
	// glyphs use the rows around it, but not past the clip.
	r.Min.Y, r.Max.Y = max(min(r.Min.Y, y), clip.Min.Y), min(max(r.Max.Y, y+face.Height), clip.Max.Y)
	c := op.Color
	face.String(s.Pix(), s.Stride(), r, op.Rect.Min.X, y, str, st, color.RGBA{c.R, c.G, c.B, c.A})
}

// Fit is s, or as much of it as fits in maxW followed by "…".
func Fit(s string, maxW int, width func(string) int) string {
	if maxW <= 0 {
		return ""
	}
	if width(s) <= maxW {
		return s
	}
	rs := []rune(s)
	for n := len(rs) - 1; n > 0; n-- {
		t := string(rs[:n]) + "…"
		if width(t) <= maxW {
			return t
		}
	}
	return ""
}
