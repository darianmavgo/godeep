package skia

import (
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Faces are the Go fonts GoFar's engine/fonts.go registers (goregular and
// the bold, italic, and mono companions), opened with the same
// opentype.FaceOptions: Size is the CSS pixel size, DPI is 72, hinting is
// off. Generic families map the way GoFar maps them.

type fontFile struct {
	f      *opentype.Font
	weight int
	italic bool
}

var (
	builtinOnce sync.Once
	builtin     map[string][]*fontFile
)

func loadBuiltins() {
	builtinOnce.Do(func() {
		builtin = map[string][]*fontFile{}
		add := func(fam string, ttf []byte, w int, it bool) {
			f, err := opentype.Parse(ttf)
			if err != nil {
				return
			}
			builtin[fam] = append(builtin[fam], &fontFile{f, w, it})
		}
		add("go", goregular.TTF, 400, false)
		add("go", gobold.TTF, 700, false)
		add("go", goitalic.TTF, 400, true)
		add("go", gobolditalic.TTF, 700, true)
		add("go mono", gomono.TTF, 400, false)
		add("go mono", gomonobold.TTF, 700, false)
		add("go mono", gomonoitalic.TTF, 400, true)
		add("go mono", gomonobolditalic.TTF, 700, true)
	})
}

// genericFamilies matches GoFar's engine/fonts.go map.
var genericFamilies = map[string]string{
	"serif": "go", "sans-serif": "go", "monospace": "go mono", "cursive": "go", "fantasy": "go",
	"system-ui": "go", "ui-serif": "go", "ui-sans-serif": "go", "ui-monospace": "go mono",
	"-apple-system": "go", "blinkmacsystemfont": "go",
	"courier": "go mono", "courier new": "go mono", "menlo": "go mono", "monaco": "go mono", "consolas": "go mono",
	"helvetica": "go", "arial": "go", "times": "go", "times new roman": "go", "verdana": "go", "georgia": "go",
	"go": "go", "go mono": "go mono",
}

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
	return f.fonts.face(f.key.family, f.Size*s, f.key.weight, f.key.italic)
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
}

// NewFonts returns an empty face cache.
func NewFonts() *Fonts {
	loadBuiltins()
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

func resolveFontFamily(list string) string {
	for _, part := range strings.Split(list, ",") {
		name := strings.ToLower(strings.Trim(strings.TrimSpace(part), `"' `))
		if name == "" {
			continue
		}
		if fam := genericFamilies[name]; fam != "" {
			return fam
		}
		if len(builtin[name]) > 0 {
			return name
		}
	}
	if fam := genericFamilies["sans-serif"]; fam != "" {
		return fam
	}
	return "go"
}

func (fs *Fonts) face(fam string, sizePx float64, weight int, italic bool) *Face {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.faceLocked(fontKey{fam, sizePx, weight, italic})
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
			f.asciiAdv[r] = g.adv
		}
		fs.cache[key] = f
		return f
	}
	fam, sizePx, weight, italic := key.family, key.size, key.weight, key.italic
	ff := pickVariant(builtin[fam], weight, italic)
	if ff == nil {
		ff = pickVariant(builtin["go"], weight, italic)
	}
	xf, err := opentype.NewFace(ff.f, &opentype.FaceOptions{
		Size:    sizePx,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		ff = builtin["go"][0]
		xf, _ = opentype.NewFace(builtin["go"][0].f, &opentype.FaceOptions{Size: sizePx, DPI: 72, Hinting: font.HintingNone})
	}
	m := xf.Metrics()
	f := &Face{
		Face:     kernedFace{xf, sizePx * 64 / float64(ff.f.UnitsPerEm())},
		Size:     sizePx,
		Ascent:   math.Round(float64(m.Ascent) / 64),
		Descent:  math.Round(float64(m.Descent) / 64),
		fonts:    fs,
		key:      key,
		hasASCII: true,
	}
	for r := rune(0); r < 128; r++ {
		if a, ok := xf.GlyphAdvance(r); ok {
			f.asciiAdv[r] = a
		}
	}
	gap := math.Round(float64(m.Height)/64 - float64(m.Ascent+m.Descent)/64)
	if gap > 0 {
		f.LineGap = gap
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
		adv += a
	}
	return float64(adv) / 64
}

// kernedFace corrects opentype.Face.Kern, which gives font units, whatever the
// size of the font.
type kernedFace struct {
	font.Face
	scale float64 // from font units to 1/64 pixels
}

func (f kernedFace) Kern(a, b rune) fixed.Int26_6 {
	return fixed.Int26_6(math.Round(float64(f.Face.Kern(a, b)) * f.scale))
}
