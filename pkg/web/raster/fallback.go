package skia

import (
	"image"
	"math"
	"sync"
	"unicode"

	gotext "github.com/go-text/typesetting/font"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	jet "godeep/kernel/font"
)

// fallback is a font for the characters that a page's own fonts lack.
type fallback struct {
	load func(bold bool) ([]byte, error)
	only *unicode.RangeTable // the characters it is for, nil for all
	once [2]sync.Once
	font [2]*opentype.Font // regular and bold, nil if there is none
	file [2]*fontData
}

func (fb *fallback) get(bold bool) (*opentype.Font, *fontData) {
	i := 0
	if bold {
		i = 1
	}
	fb.once[i].Do(func() {
		b, err := fb.load(bold)
		if err != nil {
			return
		}
		if c, err := opentype.ParseCollection(b); err == nil { // also takes a single font
			if f, err := c.Font(0); err == nil {
				fb.font[i], fb.file[i] = f, &fontData{raw: b}
			}
		}
	})
	return fb.font[i], fb.file[i]
}

// fallbacks are tried in order: the system's (added by sysfont_*.go), then
// the terminals' font, which every godeep has and which knows many symbols.
var fallbacks = []*fallback{{load: func(bold bool) ([]byte, error) {
	r, b := jet.DefaultTTF()
	if bold {
		r = b
	}
	return r, nil
}}}

// fallbackFace is a font at one size that gets the characters it lacks from
// the fallbacks.
type fallbackFace struct {
	font.Face // the font itself
	own       *opentype.Font
	data      *fontData
	size      float64
	bold      bool
	slanted   bool // the text is italic
	italic    bool // and so is the font

	mu    sync.Mutex
	buf   sfnt.Buffer
	from  map[rune]ownFace // for the characters it was asked for
	faces map[*fallback]font.Face
	lean  map[*fontData]*shapeFont
	pen   vector.Rasterizer
}

// slant is how far Chrome leans the letters of a font without an italic, for
// their height.
const slant = 0.25

// leans reports whether the letters of own are to be leant.
func (f *fallbackFace) leans(own ownFace) bool {
	return f.slanted && (!f.italic || own.data != f.data)
}

// leaning is the leant shape of r, false if the font has none.
func (f *fallbackFace) leaning(own ownFace, dot fixed.Point26_6, r rune) (at image.Rectangle, mask *image.Alpha, ok bool) {
	s := f.lean[own.data]
	if s == nil {
		x := own.data.font()
		if x == nil {
			return at, nil, false
		}
		s = &shapeFont{face: gotext.NewFace(x), scale: float32(f.size) / float32(max(x.Upem(), 1)), slant: slant}
		if f.lean == nil {
			f.lean = map[*fontData]*shapeFont{}
		}
		f.lean[own.data] = s
	}
	gid, ok := s.face.NominalGlyph(r)
	if !ok {
		return at, nil, false
	}
	defer func() {
		if recover() != nil { // a damaged glyph
			ok = false
		}
	}()
	x, y := dot.X.Floor(), dot.Y.Round()
	at, mask = s.mask(&f.pen, gid, float32(dot.X&63)/64)
	return at.Add(image.Pt(x, y)), mask, mask != nil
}

// ignorable reports whether r shows nothing by itself: joiners, direction
// marks and variation selectors.
func ignorable(r rune) bool {
	return r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2060 && r <= 0x206f ||
		r >= 0xfe00 && r <= 0xfe0f || r == 0xfeff || r == 0xad
}

// ownFace is a font at one size and as it is in its file.
type ownFace struct {
	font.Face
	file *opentype.Font
	data *fontData
}

func (f *fallbackFace) face(r rune) font.Face { return f.find(r).Face }

// find is the font that has r, or the font itself if none has.
func (f *fallbackFace) find(r rune) ownFace {
	if r < 0x80 {
		return ownFace{f.Face, f.own, f.data}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got, ok := f.from[r]; ok {
		return got
	}
	got := ownFace{f.Face, f.own, f.data}
	has := func(x *opentype.Font) bool {
		i, err := x.GlyphIndex(&f.buf, r)
		return err == nil && i != 0
	}
	// An icon of a font that didn't come isn't another font's icon.
	if !has(f.own) && !unicode.Is(unicode.Co, r) {
		for _, fb := range fallbacks {
			if fb.only != nil && !unicode.Is(fb.only, r) {
				continue
			}
			x, data := fb.get(f.bold)
			if x == nil || !has(x) {
				continue
			}
			if f.faces[fb] == nil {
				nf, err := opentype.NewFace(x, &opentype.FaceOptions{Size: f.size, DPI: 72, Hinting: font.HintingNone})
				if err != nil {
					continue
				}
				if f.faces == nil {
					f.faces = map[*fallback]font.Face{}
				}
				f.faces[fb] = nf
			}
			got = ownFace{f.faces[fb], x, data}
			break
		}
	}
	if f.from == nil || len(f.from) > 20000 {
		f.from = map[rune]ownFace{}
	}
	f.from[r] = got
	return got
}

func (f *fallbackFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	if ignorable(r) {
		return image.Rectangle{}, image.Transparent, image.Point{}, 0, true
	}
	own := f.find(r)
	if f.leans(own) {
		if at, mask, ok := f.leaning(own, dot, r); ok {
			adv, _ := own.GlyphAdvance(r)
			return at, mask, image.Point{}, adv, true
		}
	}
	return own.Glyph(dot, r)
}

func (f *fallbackFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	if ignorable(r) {
		return fixed.Rectangle26_6{}, 0, true
	}
	return f.face(r).GlyphBounds(r)
}

func (f *fallbackFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	if ignorable(r) {
		return 0, true
	}
	return f.face(r).GlyphAdvance(r)
}

func (f *fallbackFace) Kern(a, b rune) fixed.Int26_6 { return to26(f.pair(a, b).kern) }

func (f *fallbackFace) pair(a, b rune) pair {
	if f.face(a) != f.Face || f.face(b) != f.Face {
		return pair{}
	}
	if k, ok := f.data.pair(a, b); ok {
		k.kern *= f.size
		return k
	}
	// opentype.Face.Kern gives font units, whatever the size of the font.
	return pair{kern: float64(f.Face.Kern(a, b)) * f.size / float64(f.own.UnitsPerEm())}
}

// fineAdvance is the width of r as the font has it. Fixed point numbers are
// off by half a pixel after a hundred characters.
func (f *fallbackFace) fineAdvance(r rune) float64 {
	if ignorable(r) {
		return 0
	}
	x := f.find(r).file
	em := x.UnitsPerEm()
	f.mu.Lock()
	defer f.mu.Unlock()
	i, err := x.GlyphIndex(&f.buf, r)
	if err != nil {
		return 0
	}
	adv, err := x.GlyphAdvance(&f.buf, i, fixed.Int26_6(em)<<6, font.HintingNone)
	if err != nil {
		return 0
	}
	return float64(adv) / 64 * f.size / float64(em)
}

func to26(v float64) fixed.Int26_6 { return fixed.Int26_6(math.Round(v * 64)) }

// fineFace is a font that knows widths better than in 64ths of a pixel.
type fineFace interface {
	font.Face
	fineAdvance(r rune) float64
	pair(a, b rune) pair
}
