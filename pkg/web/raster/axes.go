package skia

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"strconv"
	"strings"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"

	"godeep/pkg/woff2"
)

// The axes of variable web fonts, after ResolveVariations in Chromium's
// platform/fonts/font_custom_platform_data.cc.

// italicSlope is how far an italic leans, in degrees (kItalicSlopeValue).
const italicSlope = 14

// maxFaces bounds the faces of a document: an animated axis makes one a frame.
const maxFaces = 4000

// Varied is the same font with the axes that settings gives, written as
// font-variation-settings, wide percent wider than normal, and plain if it isn't
// to be cut for its size. Only web fonts have axes here.
func (f *Face) Varied(settings string, wide float64, plain bool) *Face {
	if f == nil || f.fonts == nil || f.key.axes == settings && f.key.wide == wide && f.key.plain == plain || !strings.HasPrefix(f.key.family, webPrefix) {
		return f
	}
	key := f.key
	key.axes, key.wide, key.plain = settings, wide, plain
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

type axisRange struct{ min, max float64 }

// axesIn are the axes that a font file has.
func axesIn(file []byte) map[string]axisRange {
	l, err := opentype.NewLoader(bytes.NewReader(file))
	if err != nil {
		return nil
	}
	t, err := l.RawTable(opentype.MustNewTag("fvar"))
	if err != nil || len(t) < 16 {
		return nil
	}
	at, n, size := int(binary.BigEndian.Uint16(t[4:])), int(binary.BigEndian.Uint16(t[8:])), int(binary.BigEndian.Uint16(t[10:]))
	fixed := func(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }
	out := map[string]axisRange{}
	for i := range n {
		if size < 16 || at+i*size+16 > len(t) {
			break
		}
		a := t[at+i*size:]
		if _, twice := out[string(a[:4])]; !twice {
			out[string(a[:4])] = axisRange{fixed(a[4:]), fixed(a[12:])}
		}
	}
	return out
}

// settingsOf reads font-variation-settings as styles give them.
func settingsOf(s string) (out []gotext.Variation) {
	for len(s) >= 8 && s[0] == '"' && s[5] == '"' {
		num, rest, _ := strings.Cut(s[6:], ",")
		if v, err := strconv.ParseFloat(strings.TrimSpace(num), 32); err == nil {
			out = append(out, gotext.Variation{Tag: opentype.MustNewTag(s[1:5]), Value: float32(v)})
		}
		s = strings.TrimSpace(rest)
	}
	return out
}

// vary sets the axes of p's face for key, and says in p what is to be made
// up: p.bold and p.slant have been set for a font without axes.
func (p *webPart) vary(key fontKey) {
	w := p.web
	if len(w.axes) == 0 {
		return
	}
	var all []gotext.Variation
	set := func(tag string, v float64) {
		if _, ok := w.axes[tag]; ok {
			all = append(all, gotext.Variation{Tag: opentype.MustNewTag(tag), Value: float32(v)})
		}
	}
	weight := float64(key.weight)
	if a, ok := w.axes["wght"]; !w.AnyWeight {
		weight = min(max(weight, float64(w.MinWeight)), float64(w.MaxWeight))
	} else if ok && a.max > 400 {
		p.bold = 0
	}
	set("wght", weight)
	wide := key.wide + 100
	if w.MaxWide > 0 {
		wide = min(max(wide, w.MinWide), w.MaxWide)
	}
	set("wdth", wide)
	slope := 0.0
	if key.italic {
		slope = italicSlope
	}
	ital, hasItal := w.axes["ital"]
	lean, hasLean := w.axes["slnt"]
	switch {
	case key.italic && hasItal && ital.min <= 1 && ital.max >= 1:
		set("ital", 1)
		p.slant = 0
	case !w.AnyStyle:
		set("ital", 0)
		set("slnt", -min(max(slope, w.MinSlope), w.MaxSlope))
	default:
		set("ital", 0)
		set("slnt", -slope)
		if hasLean && lean.min < 0 {
			p.slant = 0
		}
	}
	if !key.plain {
		set("opsz", cmp.Or(key.optical, key.size))
	}
	p.face.SetVariations(append(append(all, settingsOf(w.Axes)...), settingsOf(key.axes)...))
}

// FontAxis is an axis of a variable font as its file names it.
type FontAxis struct {
	Tag, Name         string
	Min, Max, Default float64
}

// AboutFont is the family that a font's file says it is of, and its axes in their order.
func AboutFont(file []byte) (family string, axes []FontAxis) {
	defer func() { _ = recover() }() // it may be damaged
	if woff2.Is(file) {
		b, err := woff2.Decode(file)
		if err != nil {
			return "", nil
		}
		file = b
	}
	family = strings.TrimSpace(fontNames(file, 0)[0])
	l, err := opentype.NewLoader(bytes.NewReader(file))
	if err != nil {
		return family, nil
	}
	t, err := l.RawTable(opentype.MustNewTag("fvar"))
	if err != nil || len(t) < 16 {
		return family, nil
	}
	names := tables.Name{}
	if b, err := l.RawTable(opentype.MustNewTag("name")); err == nil {
		names, _, _ = tables.ParseName(b)
	}
	at, n, size := int(binary.BigEndian.Uint16(t[4:])), int(binary.BigEndian.Uint16(t[8:])), int(binary.BigEndian.Uint16(t[10:]))
	fixed := func(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }
	for i := range n {
		if size < 20 || at+i*size+20 > len(t) {
			break
		}
		a := t[at+i*size:]
		axes = append(axes, FontAxis{string(a[:4]), names.Name(tables.NameID(binary.BigEndian.Uint16(a[18:]))), fixed(a[4:]), fixed(a[12:]), fixed(a[8:])})
	}
	return family, axes
}
