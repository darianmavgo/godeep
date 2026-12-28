package skia

import (
	"bytes"
	"image"
	"image/draw"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	"godeep/pkg/woff2"
)

// Web fonts: the faces a page's @font-face rules declare. A face is wanted
// once text needs a character of it, and until it is loaded the next family
// in the list draws the text, as browsers do.

// WebFont describes one @font-face rule.
type WebFont struct {
	Family               string // in lower case
	MinWeight, MaxWeight int
	Italic               bool
	Ranges               [][2]rune // none: every character
	AnyWeight            bool      // the rule doesn't say the weight, nor
	AnyStyle             bool      // the style: a variable font has those of its axes
	MinSlope, MaxSlope   float64   // in degrees, unless AnyStyle
	MinWide, MaxWide     float64   // in percent, 0: the rule doesn't say it
	Axes                 string    // font-variation-settings
}

type webFont struct {
	WebFont
	state  int
	font   *gotext.Font
	shaper *shaper
	axes   map[string]axisRange
	local  bool // it is installed
}

const (
	webIdle    = iota
	webWanted  // text needs it
	webLoading // Wanted gave it out
	webReady
	webFailed
)

// webPrefix marks a font key whose family is a whole font-family list that
// names web fonts.
const webPrefix = "web:"

// AddWeb declares fonts and returns the number of the first one. The others
// follow it.
func (fs *Fonts) AddWeb(fonts ...WebFont) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	first := len(fs.web)
	for _, w := range fonts {
		fs.web = append(fs.web, &webFont{WebFont: w})
	}
	if len(fonts) > 0 {
		fs.resetLocked()
	}
	return first
}

// Wanted returns the numbers of the fonts that text laid out since the last
// call needs, each once.
func (fs *Fonts) Wanted() []int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !fs.wanted {
		return nil
	}
	fs.wanted = false
	var out []int
	for i, w := range fs.web {
		if w.state == webWanted {
			w.state = webLoading
			out = append(out, i)
		}
	}
	return out
}

// LoadWeb gives font n its file: WOFF 2, WOFF, TrueType or OpenType. Text
// must be laid out again after it. A nil data says that the font can't be
// had.
func (fs *Fonts) LoadWeb(n int, data []byte) error {
	f, sh, axes, err := parseWebFont(data)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n < 0 || n >= len(fs.web) {
		return err
	}
	fs.web[n].font, fs.web[n].shaper, fs.web[n].axes, fs.web[n].state = f, sh, axes, webReady
	if err != nil {
		fs.web[n].state = webFailed
	}
	fs.resetLocked()
	return err
}

// Want asks for font n, whether or not text needs it.
func (fs *Fonts) Want(n int) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n >= 0 && n < len(fs.web) && fs.web[n].state == webIdle {
		fs.web[n].state, fs.wanted = webWanted, true
	}
}

// DropWeb takes font n away. The others keep their numbers.
func (fs *Fonts) DropWeb(n int) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n >= 0 && n < len(fs.web) {
		fs.web[n] = &webFont{state: webFailed}
		fs.resetLocked()
	}
}

// WebState is how far font n is: "unloaded", "loading", "loaded" or "error".
func (fs *Fonts) WebState(n int) string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n < 0 || n >= len(fs.web) {
		return "error"
	}
	switch fs.web[n].state {
	case webIdle:
		return "unloaded"
	case webReady:
		return "loaded"
	case webFailed:
		return "error"
	}
	return "loading"
}

// WebFor returns the numbers of the web fonts of a font-family list that have
// characters of text to draw.
func (fs *Fonts) WebFor(list string, weight int, italic bool, text string) (out []int) {
	wf, ok := fs.Face(list, 16, weight, italic).Face.(*webFace)
	if !ok {
		return nil
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for i := range wf.parts {
		if n := slices.Index(fs.web, wf.parts[i].web); n >= 0 && strings.ContainsFunc(text, wf.parts[i].covers) {
			out = append(out, n)
		}
	}
	return out
}

// CheckFont reports why data isn't a font that LoadWeb takes.
func CheckFont(data []byte) error {
	_, _, _, err := parseWebFont(data)
	return err
}

// HasWeb reports whether a font-family list names a web font.
func (fs *Fonts) HasWeb(list string) bool { return strings.HasPrefix(fs.resolve(list), webPrefix) }

func parseWebFont(b []byte) (f *gotext.Font, sh *shaper, axes map[string]axisRange, err error) {
	defer func() {
		if r := recover(); r != nil { // a damaged font must not end the page
			f, sh, axes, err = nil, nil, nil, errBadFont
		}
	}()
	if woff2.Is(b) {
		if b, err = woff2.Decode(b); err != nil {
			return nil, nil, nil, err
		}
	}
	if len(b) == 0 {
		return nil, nil, nil, errBadFont
	}
	face, err := gotext.ParseTTF(bytes.NewReader(b))
	if err != nil {
		return nil, nil, nil, err
	}
	sh = newShaper(face.Font)
	if sh != nil {
		sh.names = fontNames(b, 0)
	}
	if l := readLineMetrics(b); l != nil && sh != nil {
		sh.widest = l.widest
	}
	return face.Font, sh, axesIn(b), nil
}

type fontError string

func (e fontError) Error() string { return string(e) }

const errBadFont = fontError("font: not a font that can be read")

func (fs *Fonts) resetLocked() {
	fs.cache = map[fontKey]*Face{}
	fs.lists = map[string]string{}
}

// SetGeneric has words such as "serif" stand for other fonts in this document, and ""
// for the one of text whose own fonts aren't there.
func (fs *Fonts) SetGeneric(is map[string]string) {
	if fs == nil {
		return
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if maps.Equal(is, fs.other) {
		return
	}
	fs.other = is
	clear(fs.lists)
}

// instead is list with the fonts of SetGeneric.
func (fs *Fonts) instead(list string) string {
	var out []string
	for _, name := range familyNames(list) {
		if is, ok := fs.other[name]; ok {
			name = is
		}
		out = append(out, name)
	}
	if is := fs.other[""]; is != "" {
		out = append(out, is)
	}
	return strings.Join(out, ",")
}

// resolve is resolveFontFamily for a document with web fonts.
func (fs *Fonts) resolve(list string) string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.other) > 0 {
		list = fs.instead(list)
	}
	if len(fs.web) == 0 {
		return resolveFontFamily(list)
	}
	if fam, ok := fs.lists[list]; ok {
		return fam
	}
	fam := resolveFontFamily(list)
	for _, name := range familyNames(list) {
		if fs.hasWebLocked(name) {
			fam = webPrefix + list
			break
		}
	}
	fs.lists[list] = fam
	return fam
}

func familyNames(list string) []string {
	var out []string
	for _, p := range strings.Split(list, ",") {
		if name := strings.ToLower(strings.Trim(strings.TrimSpace(p), `"' `)); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func (fs *Fonts) hasWebLocked(name string) bool {
	for _, w := range fs.web {
		if w.Family == name {
			return true
		}
	}
	return false
}

// newWebFaceLocked makes the face for a key with webPrefix.
func (fs *Fonts) newWebFaceLocked(key fontKey) (*webFace, float64, float64, float64) {
	wf := &webFace{fs: fs, size: key.size, glyphs: map[rune]webGlyph{}}
	var before []string // families before the first one built in
	list := strings.TrimPrefix(key.family, webPrefix)
	for _, name := range familyNames(list) {
		if fs.hasWebLocked(name) {
			wf.add(name, key)
			continue
		}
		if _, ok := findFamily(name); ok {
			before = append(before, name)
			break
		}
	}
	fall := fs.faceLocked(fontKey{family: resolveFontFamily(strings.Join(before, ",")), size: key.size, weight: key.weight, italic: key.italic, grid: key.grid})
	wf.fall = fall.Face.(fineFace)
	ascent, descent, gap := fall.Ascent, fall.Descent, fall.LineGap
	// The line's height is that of the first font that has a space.
	for _, p := range wf.parts {
		if p.face == nil || !p.covers(' ') {
			continue
		}
		if _, ok := p.face.NominalGlyph(' '); !ok && len(p.web.Ranges) > 0 {
			continue
		}
		if e, ok := p.face.FontHExtents(); ok {
			ascent = key.round(float64(e.Ascender * p.scale))
			descent = key.round(-float64(e.Descender * p.scale))
			gap = max(key.round(float64(e.LineGap*p.scale)), 0)
		}
		if p.web.shaper != nil {
			wf.widest = key.round(p.web.shaper.widest * key.size)
		}
		wf.x = float64(p.face.LineMetric(gotext.XHeight) * p.scale)
		wf.capital = float64(p.face.LineMetric(gotext.CapHeight) * p.scale)
		if gid, ok := p.face.NominalGlyph('x'); ok && wf.x <= 0 {
			if e, ok := p.face.GlyphExtents(gid); ok {
				wf.x = math.Abs(float64(e.Height * p.scale))
			}
		}
		break
	}
	return wf, ascent, descent, gap
}

// webFace draws text with several fonts: each character with the first that
// has it. It implements font.Face.
type webFace struct {
	fs      *Fonts
	size    float64
	x       float64 // how high the first one's x is, 0 if that is fall's
	capital float64 // its capitals, the same way
	widest  float64 // the room for any letter of it, 0 if that isn't known
	parts   []webPart
	fall    fineFace // when no web font has the character
	glyphs  map[rune]webGlyph
	pairs   map[[2]gotext.GID]pair
	buf     vector.Rasterizer
}

type webPart struct {
	web   *webFont
	face  *gotext.Face // nil: not loaded
	scale float32      // pixels a font unit
	bold  float32      // how much wider to draw a font without a bold, in pixels
	slant float32      // how far to lean one without an italic
}

// webGlyph is what a character is drawn with.
type webGlyph struct {
	part  int // -1: fall
	gid   gotext.GID
	adv   float64
	blank bool // nothing yet: the icon font it belongs to is on its way
}

// add takes the faces of a family that fit the weight and style best. Rules
// that differ only in unicode-range belong together; later ones win.
func (wf *webFace) add(name string, key fontKey) {
	best := math.MaxInt
	score := func(w *webFont) int {
		s := 0
		if w.Italic != key.italic {
			s = 10000
		}
		switch {
		case key.weight < w.MinWeight:
			s += w.MinWeight - key.weight
			if key.weight <= 500 {
				s += 1000
			}
		case key.weight > w.MaxWeight:
			s += key.weight - w.MaxWeight
			if key.weight > 500 {
				s += 1000
			}
		}
		// The width counts for more than all else: of normal and narrow ones
		// the narrower first, else the wider.
		low, high, want := w.MinWide, w.MaxWide, key.wide+100
		if high == 0 {
			low, high = 100, 100
		}
		switch {
		case want < low:
			s += int((low - want) * 1e5)
			if want <= 100 {
				s += 1e9
			}
		case want > high:
			s += int((want - high) * 1e5)
			if want > 100 {
				s += 1e9
			}
		}
		return s
	}
	// The best rule counts even if its file can't be had: the text then goes to
	// the next family, not to this one's other weights.
	for _, w := range wf.fs.web {
		if w.Family == name {
			best = min(best, score(w))
		}
	}
	for i := len(wf.fs.web) - 1; i >= 0; i-- {
		w := wf.fs.web[i]
		if w.Family != name || w.state == webFailed || score(w) != best {
			continue
		}
		p := webPart{web: w}
		if key.italic && !w.Italic {
			p.slant = slant
		}
		if w.font != nil {
			p.face = gotext.NewFace(w.font)
			p.scale = float32(key.size) / float32(max(w.font.Upem(), 1))
			if key.weight >= 600 && w.MaxWeight < 600 {
				p.bold = float32(key.size) / 24
			}
			p.vary(key)
		}
		wf.parts = append(wf.parts, p)
	}
}

func (p *webPart) covers(r rune) bool {
	if len(p.web.Ranges) == 0 {
		return true
	}
	for _, x := range p.web.Ranges {
		if r >= x[0] && r <= x[1] {
			return true
		}
	}
	return false
}

// find is what draws r, and the font that would if it were loaded.
func (wf *webFace) find(r rune) (g webGlyph, missing *webFont) {
	if r >= firstLigature {
		if l, ok := wf.fs.ligature(r); ok {
			for i := range wf.parts {
				if p := &wf.parts[i]; p.web == l.web && p.face != nil {
					adv := p.face.HorizontalAdvance(l.gid) * p.scale
					return webGlyph{part: i, gid: l.gid, adv: float64(adv)}, nil
				}
			}
		}
	}
	for i := range wf.parts {
		p := &wf.parts[i]
		if !p.covers(r) {
			continue
		}
		if p.face == nil {
			if missing == nil {
				missing = p.web
			}
			continue
		}
		if gid, ok := p.face.NominalGlyph(r); ok && gid != 0 {
			adv := p.face.HorizontalAdvance(gid) * p.scale
			return webGlyph{part: i, gid: gid, adv: float64(adv)}, missing
		}
	}
	g.part = -1
	if g.blank = missing != nil && unicode.Is(unicode.Co, r); !g.blank {
		g.adv = wf.fall.fineAdvance(r)
	}
	return g, missing
}

func (wf *webFace) glyph(r rune) webGlyph {
	if g, ok := wf.glyphs[r]; ok {
		return g
	}
	g, missing := wf.find(r)
	if missing != nil {
		wf.fs.mu.Lock()
		if missing.state == webIdle {
			missing.state, wf.fs.wanted = webWanted, true
		}
		wf.fs.mu.Unlock()
	}
	wf.glyphs[r] = g
	return g
}

func (wf *webFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) { return to26(wf.glyph(r).adv), true }

func (wf *webFace) fineAdvance(r rune) float64 { return wf.glyph(r).adv }

func (wf *webFace) Kern(a, b rune) fixed.Int26_6 { return to26(wf.pair(a, b).kern) }

func (wf *webFace) pair(a, b rune) pair {
	x, y := wf.glyph(a), wf.glyph(b)
	if x.part != y.part || x.blank || y.blank {
		return pair{}
	}
	if x.part < 0 {
		return wf.fall.pair(a, b)
	}
	if a >= firstLigature || b >= firstLigature {
		return pair{}
	}
	key := [2]gotext.GID{x.gid, y.gid}
	k, ok := wf.pairs[key]
	if !ok {
		p := &wf.parts[x.part]
		k = pairOf(p.web.shaper, p.face, a, b)
		k.kern *= float64(p.scale)
		if wf.pairs == nil {
			wf.pairs = map[[2]gotext.GID]pair{}
		}
		wf.pairs[key] = k
	}
	return k
}

func (wf *webFace) Close() error { return nil }

func (wf *webFace) Metrics() font.Metrics {
	m := wf.fall.Metrics()
	if wf.x > 0 {
		m.XHeight = to26(wf.x)
	}
	if wf.capital > 0 {
		m.CapHeight = to26(wf.capital)
	}
	return m
}

func (wf *webFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	g := wf.glyph(r)
	if g.blank {
		return fixed.Rectangle26_6{}, 0, true
	}
	if g.part < 0 {
		return wf.fall.GlyphBounds(r)
	}
	b, _ := wf.outline(g)
	fix := func(v float32) fixed.Int26_6 { return fixed.Int26_6(math.Round(float64(v) * 64)) }
	return fixed.Rectangle26_6{Min: fixed.Point26_6{X: fix(b[0]), Y: fix(b[1])}, Max: fixed.Point26_6{X: fix(b[2]), Y: fix(b[3])}}, to26(g.adv), true
}

// outline returns a glyph's shape and its bounds, in pixels with y down.
func (wf *webFace) outline(g webGlyph) (b [4]float32, segs []opentype.Segment) {
	p := &wf.parts[g.part]
	o, ok := p.face.GlyphDataOutline(g.gid)
	if !ok || len(o.Segments) == 0 {
		return b, nil
	}
	b = [4]float32{math.MaxFloat32, math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	segs = make([]opentype.Segment, len(o.Segments))
	for i, s := range o.Segments {
		for j := range s.ArgsSlice() {
			x, y := (s.Args[j].X+s.Args[j].Y*p.slant)*p.scale, -s.Args[j].Y*p.scale
			s.Args[j].X, s.Args[j].Y = x, y
			b = [4]float32{min(b[0], x), min(b[1], y), max(b[2], x+p.bold), max(b[3], y)}
		}
		segs[i] = s
	}
	return b, segs
}

func (wf *webFace) Glyph(dot fixed.Point26_6, r rune) (dr image.Rectangle, mask image.Image, mp image.Point, adv fixed.Int26_6, ok bool) {
	g := wf.glyph(r)
	if g.blank {
		return image.Rectangle{}, image.Transparent, image.Point{}, 0, true
	}
	if g.part < 0 {
		return wf.fall.Glyph(dot, r)
	}
	b, segs := wf.outline(g)
	x, y := float32(dot.X)/64, float32(dot.Y)/64
	if segs == nil { // a space
		return image.Rectangle{}, image.Transparent, image.Point{}, to26(g.adv), true
	}
	floor := func(v float32) int { return int(math.Floor(float64(v))) }
	dr = image.Rect(floor(x+b[0]), floor(y+b[1]), floor(x+b[2])+1, floor(y+b[3])+1)
	if dr.Dx() > 4096 || dr.Dy() > 4096 {
		return image.Rectangle{}, image.Transparent, image.Point{}, to26(g.adv), true
	}
	x, y = x-float32(dr.Min.X), y-float32(dr.Min.Y)
	z := &wf.buf
	z.Reset(dr.Dx(), dr.Dy())
	z.DrawOp = draw.Src
	trace := func(x float32) {
		open := false
		for _, s := range segs {
			a := s.Args
			switch s.Op {
			case opentype.SegmentOpMoveTo:
				if open {
					z.ClosePath()
				}
				open = true
				z.MoveTo(x+a[0].X, y+a[0].Y)
			case opentype.SegmentOpLineTo:
				z.LineTo(x+a[0].X, y+a[0].Y)
			case opentype.SegmentOpQuadTo:
				z.QuadTo(x+a[0].X, y+a[0].Y, x+a[1].X, y+a[1].Y)
			case opentype.SegmentOpCubeTo:
				z.CubeTo(x+a[0].X, y+a[0].Y, x+a[1].X, y+a[1].Y, x+a[2].X, y+a[2].Y)
			}
		}
		z.ClosePath()
	}
	trace(x)
	if bold := wf.parts[g.part].bold; bold > 0 {
		trace(x + bold/2)
		trace(x + bold)
	}
	m := image.NewAlpha(image.Rect(0, 0, dr.Dx(), dr.Dy()))
	z.Draw(m, m.Rect, image.Opaque, image.Point{})
	return dr, m, image.Point{}, to26(g.adv), true
}
