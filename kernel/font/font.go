// Package font draws anti-aliased TrueType text into godeep surfaces
// (B, G, R, X bytes, gpu.Surface's layout). The built-in font, godeep's one
// face for terminals, the bar, menus and apps, is JetBrains Mono with the
// Nerd Font icons (jetbrains/, SIL Open Font License), and Go Mono (BSD
// licence) is behind it for any rune it lacks. MonoFrom makes a face from a
// font file kept in godeep.db (a style's terminal font), with the built-in
// one behind it. Rasterized by golang.org/x/image/font/opentype: pure Go.
//
// A Face caches each glyph's coverage mask the first time it's drawn, so
// a terminal redrawing a screen of text only blends masks. Faces are safe
// for concurrent use.
package font

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Style selects a face's variant.
type Style uint8

const (
	Regular Style = iota
	Bold
)

// Face is one family at one size, Regular and Bold.
type Face struct {
	Advance int     // monospace cell width (the width of 'M' for proportional faces)
	Ascent  int     // baseline below the top of a line
	Height  int     // line height
	Size    float64 // the size it was made at, in pixels

	mu       sync.Mutex
	faces    [2]xfont.Face // opentype faces aren't safe for concurrent use
	fallback *Face         // for runes faces lacks (the built-in font under a loaded one, Go Mono under that); nil: none
	glyphs   map[glyphKey]*glyph
}

type glyphKey struct {
	r     rune
	style Style
}

// glyph is a coverage mask and where it sits relative to the pen
// (x at the origin, y at the baseline).
type glyph struct {
	mask    *image.Alpha
	off     image.Point
	advance int
	missing bool // no font has r: this is the replacement character
}

// The default font's files (JetBrainsMono Nerd Font 3, ttf-jetbrains-mono-nerd).
//
//go:embed jetbrains/JetBrainsMonoNerdFont-Regular.ttf
var jetRegular []byte

//go:embed jetbrains/JetBrainsMonoNerdFont-Bold.ttf
var jetBold []byte

// DefaultTTF is the built-in font's files, for what sets text itself (Gio,
// the bar). Read-only.
func DefaultTTF() (regular, bold []byte) { return jetRegular, jetBold }

var (
	parseOnce      sync.Once
	mono, monoBold *opentype.Font // JetBrains Mono
	goMono, goBold *opentype.Font // behind it
	parseErr       error
)

func parse() {
	parseOnce.Do(func() {
		for _, f := range []struct {
			dst **opentype.Font
			ttf []byte
		}{{&mono, jetRegular}, {&monoBold, jetBold}, {&goMono, gomono.TTF}, {&goBold, gomonobold.TTF}} {
			if *f.dst, parseErr = opentype.Parse(f.ttf); parseErr != nil {
				return
			}
		}
	})
}

// Mono returns the built-in font (Regular and Bold) at size pixels.
func Mono(size float64) (*Face, error) {
	parse()
	if parseErr != nil {
		return nil, parseErr
	}
	f, err := newFace(size, mono, monoBold)
	if err != nil {
		return nil, err
	}
	f.fallback, err = newFace(size, goMono, goBold)
	return f, err
}

// MonoFrom returns a monospace face made from TrueType or OpenType files
// (a terminal font kept in godeep.db) at size pixels, with Mono behind
// it for any rune the font lacks. bold may be nil: Regular is used for both.
func MonoFrom(regular, bold []byte, size float64) (*Face, error) {
	reg, err := opentype.Parse(regular)
	if err != nil {
		return nil, err
	}
	b := reg
	if len(bold) > 0 {
		if b, err = opentype.Parse(bold); err != nil {
			return nil, err
		}
	}
	f, err := newFace(size, reg, b)
	if err != nil {
		return nil, err
	}
	if f.fallback, err = Mono(size); err != nil {
		return nil, err
	}
	return f, nil
}

// UI returns the UI font at size pixels: title bars, menus and labels. It
// is Mono, so the whole desktop is in one face.
func UI(size float64) (*Face, error) { return Mono(size) }

func newFace(size float64, regular, bold *opentype.Font) (*Face, error) {
	f := &Face{glyphs: map[glyphKey]*glyph{}, Size: size}
	for i, src := range []*opentype.Font{regular, bold} {
		face, err := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: xfont.HintingFull})
		if err != nil {
			return nil, err
		}
		f.faces[i] = face
	}
	m := f.faces[0].Metrics()
	f.Ascent = m.Ascent.Ceil()
	f.Height = int(math.Ceil(size * 1.25)) // a little leading over ascent + descent
	f.Height = max(f.Height, (m.Ascent + m.Descent).Ceil())
	if adv, ok := f.faces[0].GlyphAdvance('M'); ok {
		f.Advance = adv.Round()
	}
	return f, nil
}

// get returns the cached glyph for r, rasterizing it on first use.
func (f *Face) get(r rune, s Style) *glyph {
	k := glyphKey{r, s}
	f.mu.Lock()
	defer f.mu.Unlock()
	if g, ok := f.glyphs[k]; ok {
		return g
	}
	face := f.faces[s&1]
	dr, mask, mp, adv, ok := face.Glyph(fixed.P(0, 0), r)
	if !ok && f.fallback != nil {
		// Not in this font: the fallback's glyph (offsets are from the
		// baseline, so it sits on the same line).
		f.mu.Unlock()
		g := f.fallback.get(r, s) // under the fallback's own lock
		f.mu.Lock()
		if old, ok := f.glyphs[k]; ok {
			return old // another caller got there first
		}
		f.glyphs[k] = g
		return g
	}
	missing := !ok
	if !ok {
		dr, mask, mp, adv, ok = face.Glyph(fixed.P(0, 0), 0xfffd) // replacement character
	}
	g := &glyph{advance: adv.Round(), missing: missing}
	if ok && !dr.Empty() {
		a := image.NewAlpha(image.Rect(0, 0, dr.Dx(), dr.Dy()))
		draw.Draw(a, a.Bounds(), mask, mp, draw.Src)
		g.mask, g.off = a, dr.Min
	}
	f.glyphs[k] = g
	return g
}

// Raster returns the cached anti-aliased coverage mask, offset from the pen
// at (x, y+Ascent), and horizontal advance for r. The mask is read-only.
func (f *Face) Raster(r rune, s Style) (mask *image.Alpha, off image.Point, advance int) {
	g := f.get(r, s)
	return g.mask, g.off, g.advance
}

// Glyph draws r with its pen at x and the line's top at y (the baseline is
// y + Ascent), blending fg over what's there, clipped to clip and to the
// pixel buffer (stride bytes per row, B, G, R, X). It returns the advance.
func (f *Face) Glyph(pix []byte, stride int, clip image.Rectangle, x, y int, r rune, s Style, fg color.RGBA) int {
	if isZeroWidthEmojiMod(r) {
		return 0
	}
	if f.asEmoji(r) {
		return f.drawEmoji(pix, stride, clip, x, y, r)
	}
	g := f.get(r, s)
	if g.mask == nil {
		return g.advance
	}
	at := image.Pt(x, y+f.Ascent).Add(g.off)
	dst := g.mask.Bounds().Add(at).Intersect(clip)
	if stride > 0 {
		dst = dst.Intersect(image.Rect(0, 0, stride/4, len(pix)/stride))
	}
	for py := dst.Min.Y; py < dst.Max.Y; py++ {
		mrow := g.mask.Pix[(py-at.Y)*g.mask.Stride:]
		prow := pix[py*stride:]
		for px := dst.Min.X; px < dst.Max.X; px++ {
			a := uint32(mrow[px-at.X])
			if a == 0 {
				continue
			}
			p := prow[4*px : 4*px+4]
			if a == 0xff {
				p[0], p[1], p[2] = fg.B, fg.G, fg.R
				continue
			}
			p[0] = blend(p[0], fg.B, a)
			p[1] = blend(p[1], fg.G, a)
			p[2] = blend(p[2], fg.R, a)
		}
	}
	return g.advance
}

func blend(dst, src uint8, a uint32) uint8 {
	return uint8((uint32(src)*a + uint32(dst)*(255-a) + 127) / 255)
}

// String draws s from x with the line's top at y; it returns the x after
// the last glyph.
func (f *Face) String(pix []byte, stride int, clip image.Rectangle, x, y int, s string, st Style, fg color.RGBA) int {
	for _, r := range s {
		x += f.Glyph(pix, stride, clip, x, y, r, st, fg)
	}
	return x
}

// Width is how wide s draws.
func (f *Face) Width(s string) int {
	w := 0
	for _, r := range s {
		if isZeroWidthEmojiMod(r) {
			continue
		}
		if f.asEmoji(r) {
			w += max(f.Advance, max(8, f.Height-2))
			continue
		}
		w += f.get(r, Regular).advance
	}
	return w
}

// Has reports whether f (or its fallback) has a glyph for r.
func (f *Face) Has(r rune) bool { return !f.get(r, Regular).missing }

// asEmoji reports whether r draws as a color sprite: an emoji godeep has a
// sprite for, or one no font of f has a glyph for. A symbol the font
// draws itself (✓, ★, ☀ in JetBrains Mono or Go Mono) stays text, in the
// text's color, as terminals show it.
func (f *Face) asEmoji(r rune) bool {
	if !IsEmoji(r) {
		return false
	}
	if _, ok := emojiSprites[r]; ok {
		return true
	}
	return f.get(r, Regular).missing
}
