package skia

import (
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Face is a font at one size. Metrics are in CSS pixels, in whole
// pixels of the screen.
type Face struct {
	Face    font.Face
	Ascent  float64
	Descent float64
	LineGap float64
	// Widest is the room any letter needs, 0 if that isn't known.
	Widest float64
	Size   float64

	fonts    *Fonts
	key      fontKey
	asciiAdv [128]float64
	hasASCII bool
	advances map[rune]float64 // of other characters
	kernMu   sync.Mutex
	pairs    map[[2]rune]pair

	glyphMu    sync.Mutex
	glyphs     map[glyphKey]glyph
	glyphBytes int

	shapes shapes
}

// kern is how much closer b stands to a than their widths say.
func (f *Face) kern(a, b rune) float64 { return f.pair(a, b).kern }

func (f *Face) pair(a, b rune) pair {
	if a == ' ' && b == ' ' || ignorable(a) || ignorable(b) {
		return pair{}
	}
	f.kernMu.Lock()
	defer f.kernMu.Unlock()
	key := [2]rune{a, b}
	k, ok := f.pairs[key]
	if !ok {
		if x, fine := f.Face.(fineFace); fine {
			k = x.pair(a, b)
		} else {
			k.kern = float64(f.Face.Kern(a, b)) / 64
		}
		k.joins = k.joins && f.key.gap == 0
		if f.pairs == nil || len(f.pairs) > 20000 {
			f.pairs = map[[2]rune]pair{}
		}
		f.pairs[key] = k
	}
	return k
}

// Scaled is the same font at s times the size, for drawing on a display
// with s device pixels per CSS pixel.
func (f *Face) Scaled(s float64) *Face {
	if f == nil || s == 1 || f.fonts == nil {
		return f
	}
	key := f.key
	if key.optical == 0 && strings.HasPrefix(key.family, webPrefix) {
		key.optical = key.size
	}
	key.size, key.gap = f.Size*s, fixed.Int26_6(math.Round(float64(key.gap)*s))
	key.grid = 0
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

// Fonts caches faces for a document.
type Fonts struct {
	mu    sync.Mutex
	ratio float64
	cache map[fontKey]*Face

	web    []*webFont
	other  map[string]string // see SetGeneric
	wanted bool              // one of web is
	lists  map[string]string // font-family lists that were resolved

	ligaMu     sync.Mutex
	ligas      []ligature
	ligaByName map[ligaName]rune // 0: the font has none for the text
}

// SetPixelRatio says how many pixels of the screen make a CSS pixel, for the
// metrics of the faces that are asked for from now on.
func (fs *Fonts) SetPixelRatio(r float64) {
	if fs == nil {
		return
	}
	if r == 1 || r < 0 {
		r = 0
	}
	fs.mu.Lock()
	fs.ratio = r
	fs.mu.Unlock()
}

// Round is v to the nearest pixel of the screen that the metrics of f are for.
func (f *Face) Round(v float64) float64 { return f.key.round(v) }

// Floor is Round down.
func (f *Face) Floor(v float64) float64 {
	if g := f.key.grid; g > 0 {
		return math.Floor(v*g) / g
	}
	return math.Floor(v)
}

// Ceil is Round up.
func (f *Face) Ceil(v float64) float64 { return -f.Floor(-v) }

// Pixel is the size of a pixel of that screen.
func (f *Face) Pixel() float64 {
	if g := f.key.grid; g > 0 {
		return 1 / g
	}
	return 1
}

func (k fontKey) round(v float64) float64 {
	if k.grid > 0 {
		return math.Round(v*k.grid) / k.grid
	}
	return math.Round(v)
}

type fontKey struct {
	family   string
	size     float64
	optical  float64 // the size in CSS pixels that a font with an opsz axis is cut for, 0 is size
	weight   int
	italic   bool
	gap      fixed.Int26_6 // what letter-spacing adds after each character
	caps     uint8         // 1: small letters are small capitals of the font, 2: all letters are
	way      int8          // of the text: -1 all to the left, 1 all to the right, 0 as it says itself
	axes     string        // of a web font, as in font-variation-settings
	wide     float64       // how many percent wider than normal a web font is
	plain    bool          // a web font isn't cut for its size
	features string        // that are on or off, as in CSS
	grid     float64       // pixels of the screen for one of the font's, 0 is 1
}

// Spaced is the same font with px more after each character.
func (f *Face) Spaced(px float64) *Face {
	gap := fixed.Int26_6(math.Round(px * 64))
	if f == nil || gap == f.key.gap || f.fonts == nil {
		return f
	}
	key := f.key
	key.gap = gap
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

// Running is the same font for text that runs from right to left, all of it
// (-1), or from left to right (1). With 0 the text says it.
func (f *Face) Running(way int8) *Face {
	if f == nil || f.key.way == way || f.fonts == nil {
		return f
	}
	key := f.key
	key.way = way
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

// SmallCaps is the same font with its own small capitals for small letters,
// or for all letters. It is nil if the font has none.
func (f *Face) SmallCaps(all bool) *Face {
	if f == nil || f.fonts == nil || !f.has("smcp") || all && !f.has("c2sc") {
		return nil
	}
	key := f.key
	if key.caps = 1; all {
		key.caps = 2
	}
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

// NewFonts returns an empty face cache.
func NewFonts() *Fonts {
	return &Fonts{cache: map[fontKey]*Face{}}
}

// Face resolves a CSS family (or comma-separated fallback list), weight, and
// style to the best matching system or built-in font face.
func (fs *Fonts) Face(family string, sizePx float64, weight int, italic bool) *Face {
	if fs == nil {
		fs = NewFonts()
	}
	if sizePx <= 0 {
		sizePx = 0.001
	}
	if weight <= 0 {
		weight = 400
	}
	fam := fs.resolve(family)
	return fs.face(fam, sizePx, weight, italic)
}

func (fs *Fonts) face(fam string, sizePx float64, weight int, italic bool) *Face {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.faceLocked(fontKey{family: fam, size: sizePx, weight: weight, italic: italic, grid: fs.ratio})
}

func (fs *Fonts) faceLocked(key fontKey) *Face {
	if f, ok := fs.cache[key]; ok {
		return f
	}
	if len(fs.cache) >= maxFaces {
		clear(fs.cache)
	}
	if strings.HasPrefix(key.family, webPrefix) {
		wf, ascent, descent, gap := fs.newWebFaceLocked(key)
		f := &Face{Face: wf, Size: key.size, Ascent: ascent, Descent: descent, LineGap: gap, Widest: wf.widest, fonts: fs, key: key, hasASCII: true}
		for r := range rune(len(f.asciiAdv)) {
			g, missing := wf.find(r)
			if missing != nil {
				f.hasASCII = false // measuring it says that it's wanted
				break
			}
			f.asciiAdv[r] = g.adv + float64(key.gap)/64
		}
		fs.cache[key] = f
		return f
	}
	fam, sizePx, weight, italic := key.family, key.size, key.weight, key.italic
	ff := pickVariant(variants(fam), weight, italic)
	if ff == nil || ff.open() == nil {
		ff = pickVariant(variants("go"), weight, italic)
	}
	xf, err := opentype.NewFace(ff.open(), &opentype.FaceOptions{
		Size:    sizePx,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		ff = variants("go")[0]
		xf, _ = opentype.NewFace(ff.open(), &opentype.FaceOptions{Size: sizePx, DPI: 72, Hinting: font.HintingNone})
	}
	m := xf.Metrics()
	f := &Face{
		Face:     &fallbackFace{Face: xf, own: ff.open(), data: ff.file, size: sizePx, bold: weight >= 600, slanted: italic, italic: ff.italic},
		Size:     sizePx,
		Ascent:   key.round(float64(m.Ascent) / 64),
		Descent:  key.round(float64(m.Descent) / 64),
		fonts:    fs,
		key:      key,
		hasASCII: true,
	}
	for r := range f.asciiAdv {
		f.asciiAdv[r] = f.Face.(fineFace).fineAdvance(rune(r)) + float64(key.gap)/64
	}
	gap := key.round(float64(m.Height)/64 - float64(m.Ascent+m.Descent)/64)
	if gap > 0 {
		f.LineGap = gap
	}
	if l := ff.lines; l != nil {
		f.Ascent, f.Descent, f.LineGap = key.round(l.ascent*sizePx), key.round(l.descent*sizePx), key.round(l.gap*sizePx)
		f.Widest = key.round(l.widest * sizePx)
	}
	fs.cache[key] = f
	return f
}

func pickVariant(vs []*fontFile, weight int, italic bool) *fontFile {
	var best *fontFile
	bestScore := int(^uint(0) >> 1)
	for _, v := range vs {
		score := 0
		if v.italic != italic {
			score += 10000
		}
		dw := v.weight - weight
		if dw < 0 {
			dw = -dw
		}
		// The nearest one, and the heavier of two that are as near, as in
		// Chrome with the fonts of Windows.
		score += 2 * dw
		if v.weight < weight {
			score++
		}
		if score < bestScore {
			best, bestScore = v, score
		}
	}
	return best
}

// Measure returns the advance width of s in pixels.
func (f *Face) Measure(s string) float64 {
	if f == nil || f.Face == nil || s == "" {
		return 0
	}
	if f.shaped(s) {
		return f.shape(s).width
	}
	adv := 0.0
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 { // as font.Drawer does
			k := f.pair(prev, r)
			if k.joins {
				return f.shape(s).width
			}
			adv += k.kern
		}
		prev = r
		adv += f.advance(r)
	}
	return adv
}

// advance is the width of r with the letter spacing. The box of a character
// that the font lacks has a width too.
func (f *Face) advance(r rune) float64 {
	if r < 128 && r >= 0 && f.hasASCII {
		return f.asciiAdv[r]
	}
	gap := float64(f.key.gap) / 64
	switch x := f.Face.(type) {
	case *webFace: // it keeps them itself, and what they are changes when it loads
		return x.fineAdvance(r) + gap
	case fineFace:
		f.kernMu.Lock()
		defer f.kernMu.Unlock()
		a, ok := f.advances[r]
		if !ok {
			a = x.fineAdvance(r)
			if f.advances == nil || len(f.advances) > 20000 {
				f.advances = map[rune]float64{}
			}
			f.advances[r] = a
		}
		return a + gap
	}
	a, _ := f.Face.GlyphAdvance(r)
	return float64(a)/64 + gap
}

// SpaceKern is how much closer or further apart the ends of before and after
// are with a space between them than the widths of the three say.
func (f *Face) SpaceKern(before, after string) float64 {
	a, _ := utf8.DecodeLastRuneInString(before)
	b, _ := utf8.DecodeRuneInString(after)
	k := 0.0
	if a != utf8.RuneError && a > ' ' {
		k += f.kern(a, ' ')
	}
	if b != utf8.RuneError && b > ' ' {
		k += f.kern(' ', b)
	}
	return k
}

// PairKern is how much closer b stands to a than their widths say.
func (f *Face) PairKern(a, b rune) float64 { return f.kern(a, b) }
