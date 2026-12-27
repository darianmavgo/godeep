package skia

import (
	"bytes"
	"slices"
	"strings"

	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// FontUse is a font that text is drawn with, and how much.
type FontUse struct {
	Family, PostScript string
	Web                bool // the page brought it
	Glyphs             int
}

// fontNames are the family and the PostScript name in a font's file.
func fontNames(raw []byte, index int) (names [2]string) {
	defer func() { _ = recover() }() // the file may be damaged
	files, err := opentype.NewLoaders(bytes.NewReader(raw))
	if err != nil || index >= len(files) {
		return names
	}
	b, err := files[index].RawTable(opentype.MustNewTag("name"))
	if err != nil {
		return names
	}
	t, _, err := tables.ParseName(b)
	if err != nil {
		return names
	}
	return [2]string{t.Name(1), t.Name(6)}
}

// Uses adds the fonts that s is drawn with to l.
func (f *Face) Uses(l []FontUse, s string) []FontUse {
	if f == nil || f.Face == nil {
		return l
	}
	text := []rune(s)
	for len(text) > 0 {
		n := cluster(text)
		names, web := f.namesFor(text[:n])
		glyphs := 0
		for _, r := range text[:n] {
			if !ignorable(r) {
				glyphs++
			}
		}
		if n > 1 && f.shaped(string(text[:n])) {
			glyphs = len(f.shape(string(text[:n])).glyphs)
		}
		text = text[n:]
		if names == ([2]string{}) || glyphs == 0 {
			continue
		}
		i := slices.IndexFunc(l, func(u FontUse) bool { return u.Web == web && u.PostScript == names[1] && u.Family == names[0] })
		if i < 0 {
			i, l = len(l), append(l, FontUse{Family: names[0], PostScript: names[1], Web: web})
		}
		l[i].Glyphs += glyphs
	}
	return l
}

// namesFor are the names of the font for a cluster.
func (f *Face) namesFor(text []rune) (names [2]string, web bool) {
	fall, _ := f.Face.(*fallbackFace)
	if wf, is := f.Face.(*webFace); is {
		if g := wf.glyph(text[0]); g.part >= 0 {
			if sh := wf.parts[g.part].web.shaper; sh != nil {
				return sh.names, !wf.parts[g.part].web.local
			}
			return names, true
		}
		fall, _ = wf.fall.(*fallbackFace)
	}
	s := f.shapeFont(text)
	if emojiFont != nil && s != nil {
		if _, d := emojiFont.get(false); d != nil && f.shapes.fonts[d] == s {
			return d.names(), false
		}
	}
	if fall == nil {
		return names, false
	}
	return fall.find(text[0]).data.names(), false
}

func (d *fontData) names() [2]string {
	if d == nil {
		return [2]string{}
	}
	d.named.Do(func() {
		d.called = fontNames(d.raw, d.index)
		d.called[0] = strings.TrimSpace(d.called[0])
	})
	return d.called
}
