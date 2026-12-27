package skia

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"sync"
	"unicode"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"
	"golang.org/x/image/font"
	"golang.org/x/image/vector"
)

// Most text is drawn character by character. That isn't enough for scripts
// whose letters join, carry marks or run from right to left, nor for emoji
// made of several characters: such text is shaped as a whole.

// fontData is the file of a font, for shaping.
type fontData struct {
	raw    []byte
	index  int // in a collection
	once   sync.Once
	read   *gotext.Font
	shaper *shaper

	metric sync.Once
	line   *lineMetrics

	named  sync.Once
	called [2]string // see fontNames

	mu    sync.Mutex
	face  *gotext.Face
	pairs map[[2]rune]pair // in units of the font
}

// pair is what the font does with a before b, the distance in parts of its
// size. It is false if the font can't be read.
func (d *fontData) pair(a, b rune) (pair, bool) {
	font := d.font()
	if font == nil {
		return pair{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	k, ok := d.pairs[[2]rune{a, b}]
	if !ok {
		if d.face == nil {
			d.face = gotext.NewFace(font)
		}
		k = pairOf(d.shaper, d.face, a, b)
		if d.pairs == nil || len(d.pairs) > 20000 {
			d.pairs = map[[2]rune]pair{}
		}
		d.pairs[[2]rune{a, b}] = k
	}
	k.kern /= float64(max(font.Upem(), 1))
	return k, true
}

// font is what is in the file, nil if it can't be read.
func (d *fontData) font() *gotext.Font {
	if d == nil {
		return nil
	}
	d.once.Do(func() {
		defer func() { _ = recover() }() // a damaged font is no font
		if faces, err := gotext.ParseTTC(bytes.NewReader(d.raw)); err == nil && d.index < len(faces) {
			d.shaper = newShaper(faces[d.index].Font)
			d.read = faces[d.index].Font
		}
	})
	return d.read
}

// lines are the heights of a line of the font, nil if they aren't known.
func (d *fontData) lines() *lineMetrics {
	d.metric.Do(func() {
		if windowsMetrics {
			d.line = readLineMetrics(d.raw)
		} else if font := d.font(); font != nil {
			if e, ok := gotext.NewFace(font).FontHExtents(); ok {
				em := float64(max(font.Upem(), 1))
				d.line = &lineMetrics{ascent: float64(e.Ascender) / em, descent: -float64(e.Descender) / em, gap: float64(e.LineGap) / em}
			}
		}
	})
	return d.line
}

// emojiFont has the pictures. Only the init functions of this package set it.
var emojiFont *fallback

// showsPicture reports whether r is an emoji also where nothing asks for one.
func showsPicture(r rune) bool {
	if r >= 0x1f000 {
		return r <= 0x1faff && unicode.Is(pictures, r)
	}
	return r >= 0x231a && r <= 0x2b55 && unicode.Is(pictures, r)
}

// pictures are the characters with Emoji_Presentation (emoji-data.txt).
var pictures = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x231a, 0x231b, 1}, {0x23e9, 0x23ec, 1}, {0x23f0, 0x23f3, 3}, {0x25fd, 0x25fe, 1}, {0x2614, 0x2615, 1},
		{0x2648, 0x2653, 1}, {0x267f, 0x2693, 0x14}, {0x26a1, 0x26aa, 9}, {0x26ab, 0x26bd, 0x12}, {0x26be, 0x26c4, 6},
		{0x26c5, 0x26ce, 9}, {0x26d4, 0x26ea, 0x16}, {0x26f2, 0x26f3, 1}, {0x26f5, 0x26fa, 5}, {0x26fd, 0x2705, 8},
		{0x270a, 0x270b, 1}, {0x2728, 0x274c, 0x24}, {0x274e, 0x2753, 5}, {0x2754, 0x2755, 1}, {0x2757, 0x2795, 0x3e},
		{0x2796, 0x2797, 1}, {0x27b0, 0x27bf, 0xf}, {0x2b1b, 0x2b1c, 1}, {0x2b50, 0x2b55, 5},
	},
	R32: []unicode.Range32{
		{0x1f004, 0x1f004, 1}, {0x1f0cf, 0x1f0cf, 1}, {0x1f18e, 0x1f18e, 1}, {0x1f191, 0x1f19a, 1}, {0x1f1e6, 0x1f1ff, 1},
		{0x1f201, 0x1f201, 1}, {0x1f21a, 0x1f21a, 1}, {0x1f22f, 0x1f22f, 1}, {0x1f232, 0x1f236, 1}, {0x1f238, 0x1f23a, 1},
		{0x1f250, 0x1f251, 1}, {0x1f300, 0x1f320, 1}, {0x1f32d, 0x1f335, 1}, {0x1f337, 0x1f37c, 1}, {0x1f37e, 0x1f393, 1},
		{0x1f3a0, 0x1f3ca, 1}, {0x1f3cf, 0x1f3d3, 1}, {0x1f3e0, 0x1f3f0, 1}, {0x1f3f4, 0x1f3f4, 1}, {0x1f3f8, 0x1f43e, 1},
		{0x1f440, 0x1f440, 1}, {0x1f442, 0x1f4fc, 1}, {0x1f4ff, 0x1f53d, 1}, {0x1f54b, 0x1f54e, 1}, {0x1f550, 0x1f567, 1},
		{0x1f57a, 0x1f57a, 1}, {0x1f595, 0x1f596, 1}, {0x1f5a4, 0x1f5a4, 1}, {0x1f5fb, 0x1f64f, 1}, {0x1f680, 0x1f6c5, 1},
		{0x1f6cc, 0x1f6cc, 1}, {0x1f6d0, 0x1f6d2, 1}, {0x1f6d5, 0x1f6d8, 1}, {0x1f6dc, 0x1f6df, 1}, {0x1f6eb, 0x1f6ec, 1},
		{0x1f6f4, 0x1f6fc, 1}, {0x1f7e0, 0x1f7eb, 1}, {0x1f7f0, 0x1f7f0, 1}, {0x1f90c, 0x1f93a, 1}, {0x1f93c, 0x1f945, 1},
		{0x1f947, 0x1f9ff, 1}, {0x1fa70, 0x1faff, 1},
	},
}

const (
	joiner      = 0x200d
	asPicture   = 0xfe0f // the character before it is an emoji
	asText      = 0xfe0e
	keycap      = 0x20e3
	firstSkin   = 0x1f3fb
	lastSkin    = 0x1f3ff
	firstRegion = 0x1f1e6 // two of them are a flag
	lastRegion  = 0x1f1ff
)

// shaped reports whether s is shaped as a whole.
func (f *Face) shaped(s string) bool {
	return f.key.way != 0 || f.key.caps != 0 || f.key.features != "" || needsShaping(s)
}

// has reports whether the font has a feature.
func (f *Face) has(tag string) bool {
	switch x := f.Face.(type) {
	case *fallbackFace:
		return hasFeature(x.data.font(), tag)
	case *webFace:
		return slices.ContainsFunc(x.parts, func(p webPart) bool { return p.face != nil && hasFeature(p.face.Font, tag) })
	}
	return false
}

// OtherLines calls add with the heights of a line of each other font that has
// a character of s: how far it goes up and down, and the gap between lines.
func (f *Face) OtherLines(s string, add func(ascent, descent, gap float64)) {
	fall, _ := f.Face.(*fallbackFace)
	if wf, ok := f.Face.(*webFace); ok {
		fall, _ = wf.fall.(*fallbackFace)
	}
	var last *fontData
	for _, r := range s {
		if r < 0x80 || ignorable(r) {
			continue
		}
		var d *fontData
		if showsPicture(r) && emojiFont != nil {
			_, d = emojiFont.get(false)
		}
		if wf, ok := f.Face.(*webFace); d == nil && ok && wf.glyph(r).part >= 0 {
			continue
		}
		if d == nil && fall != nil {
			d = fall.find(r).data
		}
		if d == nil || d == last || fall != nil && d == fall.data && f.Face == font.Face(fall) {
			continue
		}
		last = d
		if l := d.lines(); l != nil {
			add(f.Round(l.ascent*f.Size), f.Round(l.descent*f.Size), f.Round(l.gap*f.Size))
		}
	}
}

func needsShaping(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			for _, r := range s[i:] {
				if shaping1(r) {
					return true
				}
			}
			return false
		}
	}
	return false
}

func shaping1(r rune) bool {
	switch {
	case r < 0x300:
		return false
	case r < 0x370, r >= 0x590 && r < 0x10a0, r >= 0x1100 && r < 0x1200, r >= 0x1700 && r < 0x1ab0, r >= 0x1ab0 && r < 0x1cd0,
		r == joiner, r == asPicture, r == keycap, r >= 0xa800 && r < 0xac00, r >= 0xfb1d && r < 0xfe00, r >= 0xfe70 && r < 0xfeff, r >= 0x10800 && r < 0x12000:
		return true
	}
	return showsPicture(r)
}

// shapes are the texts that a face has shaped.
type shapes struct {
	mu       sync.Mutex
	texts    map[string]*shaped
	fonts    map[any]*shapeFont
	glyphs   map[shapeKey]shapeGlyph
	featured map[string]*Face
	buf      vector.Rasterizer
}

type shapeFont struct {
	face        *gotext.Face
	scale, bold float32
	slant       float32
	shaper      *shaper
}

type shaped struct {
	glyphs []placedGlyph
	width  float64
}

type placedGlyph struct {
	font *shapeFont
	gid  gotext.GID
	x, y float64
}

type shapeKey struct {
	font    *shapeFont
	gid     gotext.GID
	quarter uint8
}

// shapeGlyph is a glyph that is ready to draw: a mask, or a picture.
type shapeGlyph struct {
	glyph
	picture *image.RGBA
	byInk   bool // the picture has something in the colour of the text
}

// shape shapes s, which may run in both directions.
func (f *Face) shape(s string) *shaped {
	f.shapes.mu.Lock()
	defer f.shapes.mu.Unlock()
	if out, ok := f.shapes.texts[s]; ok {
		return out
	}
	text := []rune(s)
	out := &shaped{}
	var levels []uint8
	switch f.key.way {
	case -1:
		levels = slices.Repeat([]uint8{1}, len(text))
	case 0:
		levels = Levels(text, false)
	}
	var from []int // where the runs of one level begin
	var of []uint8
	for i := range text {
		l := uint8(0)
		if levels != nil {
			l = levels[i]
		}
		if len(of) == 0 || of[len(of)-1] != l {
			from, of = append(from, i), append(of, l)
		}
	}
	for _, i := range VisualOrder(of) {
		end := len(text)
		if i+1 < len(from) {
			end = from[i+1]
		}
		f.shapeRun(out, text[from[i]:end], of[i]%2 == 1)
	}
	if !f.waits() {
		if f.shapes.texts == nil || len(f.shapes.texts) > 5000 {
			f.shapes.texts = map[string]*shaped{}
		}
		f.shapes.texts[s] = out
	}
	return out
}

// waits reports whether a font of the face hasn't come yet.
func (f *Face) waits() bool {
	wf, ok := f.Face.(*webFace)
	return ok && slices.ContainsFunc(wf.parts, func(p webPart) bool { return p.face == nil })
}

// shapeRun shapes text of one direction.
func (f *Face) shapeRun(out *shaped, text []rune, left bool) {
	type item struct {
		from, to int
		font     *shapeFont
		script   language.Script
	}
	var items []item
	for i := 0; i < len(text); {
		n := cluster(text[i:])
		font := f.shapeFont(text[i : i+n])
		script := language.LookupScript(text[i])
		if last := len(items) - 1; last >= 0 && items[last].font == font && (script == items[last].script || !script.Strong() || !items[last].script.Strong()) {
			items[last].to = i + n
			if script.Strong() {
				items[last].script = script
			}
		} else {
			items = append(items, item{i, i + n, font, script})
		}
		i += n
	}
	if left {
		slices.Reverse(items)
	}
	for _, it := range items {
		if it.font == nil {
			for _, r := range text[it.from:it.to] {
				out.width += f.advance(r)
			}
			continue
		}
		f.shapeItem(out, text[it.from:it.to], it.font, it.script, left)
	}
}

// capitals are the features for each value of fontKey.caps.
var capitals = [3][]harfbuzz.Feature{1: {allOf("smcp")}, 2: {allOf("smcp"), allOf("c2sc")}}

func allOf(tag string) harfbuzz.Feature {
	return harfbuzz.Feature{Tag: opentype.MustNewTag(tag), Value: 1, Start: harfbuzz.FeatureGlobalStart, End: harfbuzz.FeatureGlobalEnd}
}

func (f *Face) shapeItem(out *shaped, text []rune, font *shapeFont, script language.Script, left bool) {
	defer func() { _ = recover() }() // the font may come from the network
	spare := font.shaper.buffer(font.face)
	buf := spare.buf
	buf.AddRunes(text, 0, -1)
	buf.Props = harfbuzz.SegmentProperties{Direction: harfbuzz.LeftToRight, Script: script, Language: "en"}
	if left {
		buf.Props.Direction = harfbuzz.RightToLeft
	}
	gap := float64(f.key.gap) / 64
	features := capitals[f.key.caps]
	if gap != 0 { // letters that stand apart don't join
		features = slices.Concat(features, notJoined)
	}
	features = slices.Concat(features, featuresOf(f.key.features))
	font.shaper.shape(buf, font.face, features)
	for i := range buf.Info {
		p := &buf.Pos[i]
		out.glyphs = append(out.glyphs, placedGlyph{font, buf.Info[i].Glyph, out.width + float64(float32(p.XOffset)*font.scale), -float64(float32(p.YOffset) * font.scale)})
		out.width += float64(float32(p.XAdvance) * font.scale)
		if i == len(buf.Info)-1 || buf.Info[i+1].Cluster != buf.Info[i].Cluster {
			out.width += gap
		}
	}
	font.shaper.done(spare)
}

// cluster is how many characters at the start of text belong together.
func cluster(text []rune) int {
	region := func(r rune) bool { return r >= firstRegion && r <= lastRegion }
	n := 1
	if region(text[0]) && len(text) > 1 && region(text[1]) {
		n = 2
	}
	for n < len(text) {
		switch r := text[n]; {
		case r == joiner && n+1 < len(text) && !unicode.IsLetter(text[n+1]) && !unicode.IsSpace(text[n+1]):
			n += 2
		case r == joiner || r == 0x200c || r == asPicture || r == asText || r == keycap || r >= firstSkin && r <= lastSkin || unicode.Is(unicode.M, r) || r >= 0xe0020 && r <= 0xe007f:
			n++
		default:
			return n
		}
	}
	return n
}

// shapeFont is the font for a cluster, nil if it isn't to be seen yet.
func (f *Face) shapeFont(text []rune) *shapeFont {
	r := text[0]
	if r < 0x80 && len(text) > 1 && text[1] == joiner {
		text = text[:1]
	}
	picture := showsPicture(r)
	for _, x := range text[1:] {
		picture = (picture || x == asPicture || x == keycap || x >= firstSkin && x <= lastSkin) && x != asText
	}
	if picture && emojiFont != nil {
		if _, d := emojiFont.get(false); d.font() != nil {
			if s := f.shapeFontOf(d, d); s != nil {
				if _, ok := s.face.NominalGlyph(r); ok {
					return s
				}
			}
		}
	}
	fall, ok := f.Face.(*fallbackFace)
	if wf, is := f.Face.(*webFace); is {
		g := wf.glyph(r)
		switch {
		case g.blank:
			return nil
		case g.part >= 0:
			p := &wf.parts[g.part]
			s := f.shapes.fonts[p]
			if s == nil {
				s = &shapeFont{face: p.face, scale: p.scale, bold: p.bold, slant: p.slant, shaper: p.web.shaper}
				f.shapes.keep(p, s)
			}
			return s
		}
		fall, ok = wf.fall.(*fallbackFace)
	}
	if !ok {
		return nil
	}
	own := fall.find(r)
	s := f.shapeFontOf(own.data, own.data)
	if s != nil && fall.leans(own) {
		s.slant = slant
	}
	return s
}

func (s *shapes) keep(key any, font *shapeFont) {
	if s.fonts == nil {
		s.fonts = map[any]*shapeFont{}
	}
	s.fonts[key] = font
}

func (f *Face) shapeFontOf(key any, d *fontData) *shapeFont {
	if s := f.shapes.fonts[key]; s != nil {
		return s
	}
	font := d.font()
	if font == nil {
		return nil
	}
	s := &shapeFont{face: gotext.NewFace(font), scale: float32(f.Size) / float32(max(font.Upem(), 1)), shaper: d.shaper}
	f.shapes.keep(key, s)
	return s
}

// drawShaped draws what shape made.
func (f *Face) drawShaped(dst *image.NRGBA, s *shaped, x, baseline float64, col color.NRGBA) {
	f.shapes.mu.Lock()
	defer f.shapes.mu.Unlock()
	base := math.Round(baseline)
	for _, p := range s.glyphs {
		at := to26(x+p.x) + 8
		g := f.shapeGlyph(shapeKey{p.font, p.gid, uint8(at&63) >> 4}, col)
		to := g.at.Add(image.Pt(at.Floor(), int(math.Round(base+p.y))))
		switch {
		case g.picture != nil:
			if col.A == 255 {
				draw.Draw(dst, to, g.picture, image.Point{}, draw.Over)
			} else {
				draw.DrawMask(dst, to, g.picture, image.Point{}, image.NewUniform(color.Alpha{A: col.A}), image.Point{}, draw.Over)
			}
		case g.mask != nil:
			fillMask(dst, to.Min, g.mask, col)
		}
	}
}

func (f *Face) shapeGlyph(key shapeKey, ink color.NRGBA) shapeGlyph {
	if g, ok := f.shapes.glyphs[key]; ok {
		return g
	}
	var g shapeGlyph
	func() {
		defer func() { _ = recover() }() // a damaged glyph is none
		if g.at, g.picture, g.byInk = key.font.picture(key.gid, ink); g.picture == nil {
			g.at, g.mask = key.font.mask(&f.shapes.buf, key.gid, float32(key.quarter)/4)
		}
	}()
	if g.byInk {
		return g
	}
	if f.shapes.glyphs == nil || len(f.shapes.glyphs) > 2000 {
		f.shapes.glyphs = map[shapeKey]shapeGlyph{}
	}
	f.shapes.glyphs[key] = g
	return g
}

func (s *shapeFont) mask(z *vector.Rasterizer, gid gotext.GID, x float32) (image.Rectangle, *image.Alpha) {
	return fillGlyph(z, s.face, gid, affine{s.scale, 0, s.scale * s.slant, -s.scale, x, 0}, s.bold, image.Rectangle{})
}
