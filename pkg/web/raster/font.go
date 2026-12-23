package skia

import (
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Face is a font at one size. Metrics are in CSS pixels, rounded the way
// GoFar rounds ascent and descent.
type Face struct {
	Face    font.Face
	Ascent  float64
	Descent float64
	LineGap float64
	Size    float64

	fonts    *Fonts
	key      fontKey
	asciiAdv [128]fixed.Int26_6
	hasASCII bool
	kernMu   sync.Mutex
	kerns    map[[2]rune]fixed.Int26_6

	glyphMu    sync.Mutex
	glyphs     map[glyphKey]glyph
	glyphBytes int
}

// kern is how much closer b stands to a than their widths say.
func (f *Face) kern(a, b rune) fixed.Int26_6 {
	if a == ' ' && b == ' ' {
		return 0
	}
	f.kernMu.Lock()
	defer f.kernMu.Unlock()
	key := [2]rune{a, b}
	k, ok := f.kerns[key]
	if !ok {
		k = f.Face.Kern(a, b)
		if f.kerns == nil || len(f.kerns) > 20000 {
			f.kerns = map[[2]rune]fixed.Int26_6{}
		}
		f.kerns[key] = k
	}
	return k
}

// Scaled is the same font at s times the size, for drawing on a display
// with s device pixels per CSS pixel.
func (f *Face) Scaled(s float64) *Face {
	if f == nil || s == 1 || f.fonts == nil {
		return f
	}
	return f.fonts.face(f.key.family, f.Size*s, f.key.weight, f.key.italic).Spaced(float64(f.key.gap) / 64 * s)
}

// Fonts caches faces for a document.
type Fonts struct {
	mu    sync.Mutex
	cache map[fontKey]*Face

	web    []*webFont
	wanted bool              // one of web is
	lists  map[string]string // font-family lists that were resolved

	ligaMu     sync.Mutex
	ligas      []ligature
	ligaByName map[ligaName]rune // 0: the font has none for the text
}

type fontKey struct {
	family string
	size   float64
	weight int
	italic bool
	gap    fixed.Int26_6 // what letter-spacing adds after each character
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
	return fs.faceLocked(fontKey{family: fam, size: sizePx, weight: weight, italic: italic})
}

func (fs *Fonts) faceLocked(key fontKey) *Face {
	if f, ok := fs.cache[key]; ok {
		return f
	}
	if strings.HasPrefix(key.family, webPrefix) {
		wf, ascent, descent, gap := fs.newWebFaceLocked(key)
		f := &Face{Face: wf, Size: key.size, Ascent: ascent, Descent: descent, LineGap: gap, fonts: fs, key: key, hasASCII: true}
		for r := range rune(len(f.asciiAdv)) {
			g, missing := wf.find(r)
			if missing != nil {
				f.hasASCII = false // measuring it says that it's wanted
				break
			}
			f.asciiAdv[r] = g.adv + key.gap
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
		Face:     &fallbackFace{Face: xf, own: ff.open(), size: sizePx, bold: weight >= 600},
		Size:     sizePx,
		Ascent:   math.Round(float64(m.Ascent) / 64),
		Descent:  math.Round(float64(m.Descent) / 64),
		fonts:    fs,
		key:      key,
		hasASCII: true,
	}
	for r := rune(0); r < 128; r++ {
		if a, ok := xf.GlyphAdvance(r); ok {
			f.asciiAdv[r] = a + key.gap
		}
	}
	gap := math.Round(float64(m.Height)/64 - float64(m.Ascent+m.Descent)/64)
	if gap > 0 {
		f.LineGap = gap
	}
	if l := ff.lines; l != nil {
		f.Ascent, f.Descent, f.LineGap = math.Round(l.ascent*sizePx), math.Round(l.descent*sizePx), math.Round(l.gap*sizePx)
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
		if weight > 500 && v.weight < weight || weight <= 500 && v.weight > weight {
			dw += 500
		}
		score += dw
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
	var adv fixed.Int26_6
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 { // as font.Drawer does
			adv += f.kern(prev, r)
		}
		prev = r
		if r < 128 && f.hasASCII {
			adv += f.asciiAdv[r]
			continue
		}
		a, _ := f.Face.GlyphAdvance(r) // the box of a character the font lacks has a width too
		adv += a + f.key.gap
	}
	return float64(adv) / 64
}
