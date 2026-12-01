package engine

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"net/url"
	"strings"
	"sync"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// fontFile is one parsed font file and the variant it provides.
type fontFile struct {
	f      *opentype.Font
	weight int
	italic bool
}

var (
	builtinOnce  sync.Once
	builtinFiles map[string][]*fontFile
	registered   = map[string][]*fontFile{} // RegisterFont: host "installed" fonts
	registeredMu sync.Mutex
)

func loadBuiltins() {
	builtinOnce.Do(func() {
		builtinFiles = map[string][]*fontFile{}
		add := func(fam string, ttf []byte, w int, it bool) {
			f, err := opentype.Parse(ttf)
			if err != nil {
				return
			}
			builtinFiles[fam] = append(builtinFiles[fam], &fontFile{f, w, it})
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

// RegisterFont makes a TrueType/OpenType font available under family, as
// if installed on the system (the WPT harness registers Ahem this way).
func RegisterFont(family string, ttf []byte, weight int, italic bool) error {
	f, err := opentype.Parse(ttf)
	if err != nil {
		return err
	}
	registeredMu.Lock()
	defer registeredMu.Unlock()
	k := strings.ToLower(family)
	registered[k] = append(registered[k], &fontFile{f, weight, italic})
	return nil
}

var genericFamilies = map[string]string{
	"serif": "go", "sans-serif": "go", "monospace": "go mono", "cursive": "go", "fantasy": "go",
	"system-ui": "go", "ui-serif": "go", "ui-sans-serif": "go", "ui-monospace": "go mono",
	"-apple-system": "go", "blinkmacsystemfont": "go", "math": "go", "emoji": "go",
	// Common real-world names mapped to the closest built-in.
	"courier": "go mono", "courier new": "go mono", "menlo": "go mono", "monaco": "go mono", "consolas": "go mono",
	"helvetica": "go", "arial": "go", "times": "go", "times new roman": "go", "verdana": "go", "georgia": "go",
}

// fontSet resolves families to faces for one document.
type fontSet struct {
	faces    map[faceKey]*Face
	families map[string][]*fontFile // from @font-face
}

type faceKey struct {
	file *fontFile
	size float64
}

func newFontSet() *fontSet {
	loadBuiltins()
	return &fontSet{faces: map[faceKey]*Face{}, families: map[string][]*fontFile{}}
}

// Face is a font file at a size, with layout metrics in pixels.
type Face struct {
	xf       xfont.Face
	file     *fontFile
	Size     float64
	Ascent   float64
	Descent  float64
	LineGap  float64
	XHeight  float64
	advCache map[rune]float64
	buf      sfnt.Buffer
	synBold  bool
	synItal  bool
}

// variants returns the font files for a family name (already lower-cased
// unless quoted). Quoted names (prefixed with NUL) never match generics.
func (fs *fontSet) variants(name string) []*fontFile {
	quoted := strings.HasPrefix(name, "\x00")
	k := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\x00")))
	if v := fs.families[k]; len(v) > 0 {
		return v
	}
	registeredMu.Lock()
	v := registered[k]
	registeredMu.Unlock()
	if len(v) > 0 {
		return v
	}
	if !quoted {
		if g, ok := genericFamilies[k]; ok {
			return builtinFiles[g]
		}
	} else if g, ok := genericFamilies[k]; ok && k != "serif" && k != "sans-serif" && k != "monospace" && k != "cursive" && k != "fantasy" {
		return builtinFiles[g]
	}
	return nil
}

func pickVariant(vs []*fontFile, weight int, italic bool) *fontFile {
	var best *fontFile
	bestScore := math.MaxInt
	for _, v := range vs {
		score := 0
		if v.italic != italic {
			score += 10000
		}
		dw := v.weight - weight
		if dw < 0 {
			dw = -dw
		}
		// Prefer heavier for weights > 500 and lighter otherwise.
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

// faceFor returns the first available face in families.
func (fs *fontSet) faceFor(families []string, size float64, weight int, italic bool) *Face {
	for _, fam := range families {
		if vs := fs.variants(fam); len(vs) > 0 {
			return fs.face(pickVariant(vs, weight, italic), size, weight, italic)
		}
	}
	return fs.face(pickVariant(builtinFiles["go"], weight, italic), size, weight, italic)
}

// fallbackFaces returns faces for all families (for per-character fallback).
func (fs *fontSet) fallbackFaces(families []string, size float64, weight int, italic bool) []*Face {
	var out []*Face
	for _, fam := range families {
		if vs := fs.variants(fam); len(vs) > 0 {
			out = append(out, fs.face(pickVariant(vs, weight, italic), size, weight, italic))
		}
	}
	out = append(out, fs.face(pickVariant(builtinFiles["go"], weight, italic), size, weight, italic))
	return out
}

func (fs *fontSet) face(ff *fontFile, size float64, weight int, italic bool) *Face {
	if size <= 0 {
		size = 0.001
	}
	k := faceKey{ff, size}
	if f, ok := fs.faces[k]; ok {
		return f
	}
	xf, err := opentype.NewFace(ff.f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: xfont.HintingNone})
	if err != nil {
		xf, _ = opentype.NewFace(builtinFiles["go"][0].f, &opentype.FaceOptions{Size: size, DPI: 72})
	}
	m := xf.Metrics()
	f := &Face{
		xf: xf, file: ff, Size: size,
		Ascent:   float64(m.Ascent) / 64,
		Descent:  float64(m.Descent) / 64,
		XHeight:  float64(m.XHeight) / 64,
		advCache: map[rune]float64{},
		synBold:  weight >= 600 && ff.weight < 600,
		synItal:  italic && !ff.italic,
	}
	// Browsers round ascent and descent separately.
	f.Ascent = math.Round(f.Ascent)
	f.Descent = math.Round(f.Descent)
	f.LineGap = math.Max(0, math.Round(float64(m.Height)/64-float64(m.Ascent+m.Descent)/64))
	if f.XHeight <= 0 {
		f.XHeight = size * 0.5
	}
	fs.faces[k] = f
	return f
}

// Has reports whether the face's font has a glyph for r.
func (f *Face) Has(r rune) bool {
	i, err := f.file.f.GlyphIndex(&f.buf, r)
	return err == nil && i != 0
}

// Advance returns the advance width of r in pixels.
func (f *Face) Advance(r rune) float64 {
	if a, ok := f.advCache[r]; ok {
		return a
	}
	adv, ok := f.xf.GlyphAdvance(r)
	a := 0.0
	if ok {
		a = float64(adv) / 64
	}
	f.advCache[r] = a
	return a
}

// NormalLineHeight is line-height: normal for this face.
func (f *Face) NormalLineHeight() float64 { return f.Ascent + f.Descent + f.LineGap }

// draw draws s with its baseline origin at (x, y) into dst, clipped to clip.
// spacing adds letter-spacing after every character.
func (f *Face) draw(dst *image.RGBA, clip image.Rectangle, x, y float64, s string, c color.NRGBA, spacing float64) {
	if c.A == 0 {
		return
	}
	clip = clip.Intersect(dst.Bounds())
	if clip.Empty() {
		return
	}
	sub := dst.SubImage(clip).(*image.RGBA)
	src := image.NewUniform(c)
	pen := x
	for _, r := range s {
		if r == ' ' || r == ' ' || r == '\t' || r == '\n' {
			pen += f.Advance(r) + spacing
			continue
		}
		dot := fixed.Point26_6{X: fixed.Int26_6(math.Round(pen * 64)), Y: fixed.Int26_6(math.Round(y * 64))}
		dr, mask, mp, _, ok := f.xf.Glyph(dot, r)
		if ok {
			draw.DrawMask(sub, dr, src, image.Point{}, mask, mp, draw.Over)
			if f.synBold {
				draw.DrawMask(sub, dr.Add(image.Pt(1, 0)), src, image.Point{}, mask, mp, draw.Over)
			}
		}
		pen += f.Advance(r) + spacing
	}
}

// addFontFace registers an @font-face rule.
func (d *Document) addFontFace(decls []declaration, base *url.URL) {
	var family string
	var srcs []string
	weight, italic := 400, false
	for _, dc := range decls {
		switch dc.Name {
		case "font-family":
			if f, ok := parseFontFamily(dc.Value); ok && len(f) == 1 {
				family = strings.TrimPrefix(f[0], "\x00")
			}
		case "src":
			for _, v := range dc.Value {
				if u, ok := parseURL(v); ok {
					srcs = append(srcs, resolveURL(base, string(u)))
				}
				if v.isFunc("local") {
					a := nonWS(v.Children)
					if len(a) > 0 {
						srcs = append(srcs, "local:"+strings.Trim(cvString(a), "\""))
					}
				}
			}
		case "font-weight":
			if w, ok := parseFontWeight(dc.Value); ok {
				switch x := w.(type) {
				case kw:
					if x == "bold" {
						weight = 700
					}
				case dim:
					weight = int(x.V)
				}
			}
		case "font-style":
			if v, ok := single(dc.Value); ok {
				k, _ := kwOf(v)
				italic = k == "italic" || k == "oblique"
			}
		}
	}
	if family == "" {
		return
	}
	k := strings.ToLower(family)
	for _, s := range srcs {
		if strings.HasPrefix(s, "local:") {
			if vs := d.fonts.variants(strings.TrimPrefix(s, "local:")); len(vs) > 0 {
				d.fonts.families[k] = append(d.fonts.families[k], &fontFile{vs[0].f, weight, italic})
				return
			}
			continue
		}
		b, err := d.fetch(s)
		if err != nil {
			continue
		}
		f, err := opentype.Parse(b)
		if err != nil {
			continue // WOFF/WOFF2 are not supported yet
		}
		d.fonts.families[k] = append(d.fonts.families[k], &fontFile{f, weight, italic})
		return
	}
}
