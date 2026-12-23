package skia

import (
	"image"
	"math"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	jet "godeep/kernel/font"
)

// fallback is a font for the characters that a page's own fonts lack.
type fallback struct {
	load func(bold bool) (*opentype.Font, error)
	once [2]sync.Once
	font [2]*opentype.Font // regular and bold, nil if there is none
}

func (fb *fallback) get(bold bool) *opentype.Font {
	i := 0
	if bold {
		i = 1
	}
	fb.once[i].Do(func() {
		if f, err := fb.load(bold); err == nil {
			fb.font[i] = f
		}
	})
	return fb.font[i]
}

// fallbacks are tried in order: the system's (added by sysfont_*.go), then
// the terminals' font, which every godeep has and which knows many symbols.
var fallbacks = []*fallback{{load: func(bold bool) (*opentype.Font, error) {
	r, b := jet.DefaultTTF()
	if bold {
		r = b
	}
	return opentype.Parse(r)
}}}

// fallbackFace is a font at one size that gets the characters it lacks from
// the fallbacks.
type fallbackFace struct {
	font.Face // the font itself
	own       *opentype.Font
	size      float64
	bold      bool

	mu    sync.Mutex
	buf   sfnt.Buffer
	from  map[rune]font.Face // for the characters it was asked for
	faces map[*fallback]font.Face
}

// ignorable reports whether r shows nothing by itself: joiners, direction
// marks and variation selectors.
func ignorable(r rune) bool {
	return r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2060 && r <= 0x206f ||
		r >= 0xfe00 && r <= 0xfe0f || r == 0xfeff || r == 0xad
}

// face is the font that has r, or the font itself if none has.
func (f *fallbackFace) face(r rune) font.Face {
	if r < 0x80 {
		return f.Face
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got, ok := f.from[r]; ok {
		return got
	}
	got := f.Face
	has := func(x *opentype.Font) bool {
		i, err := x.GlyphIndex(&f.buf, r)
		return err == nil && i != 0
	}
	// An icon of a font that didn't come isn't another font's icon.
	if !has(f.own) && !unicode.Is(unicode.Co, r) {
		for _, fb := range fallbacks {
			x := fb.get(f.bold)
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
			got = f.faces[fb]
			break
		}
	}
	if f.from == nil || len(f.from) > 20000 {
		f.from = map[rune]font.Face{}
	}
	f.from[r] = got
	return got
}

func (f *fallbackFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	if ignorable(r) {
		return image.Rectangle{}, image.Transparent, image.Point{}, 0, true
	}
	return f.face(r).Glyph(dot, r)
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

func (f *fallbackFace) Kern(a, b rune) fixed.Int26_6 {
	if f.face(a) != f.Face || f.face(b) != f.Face {
		return 0
	}
	// opentype.Face.Kern gives font units, whatever the size of the font.
	return fixed.Int26_6(math.Round(float64(f.Face.Kern(a, b)) * f.size * 64 / float64(f.own.UnitsPerEm())))
}
