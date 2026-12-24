package skia

import (
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
)

// An icon font such as Material Symbols draws a whole word, "search", as one
// glyph. GoFar draws text character by character, so such a word becomes one
// character of a private range that stands for the glyph.

// firstLigature is the first of these characters: the last private plane of
// Unicode, which pages have no use for.
const (
	firstLigature = 0x100000
	maxLigatures  = 0xfffd
	maxLigaText   = 48
)

// ligature is what the character firstLigature+i stands for.
type ligature struct {
	web *webFont
	gid gotext.GID
}

type ligaName struct {
	web  *webFont
	text string
}

// Ligature returns the character that draws text, a word in lower case, as
// the one glyph that the face's web font has for all of it. It reports false
// if there is none.
func (f *Face) Ligature(text string) (string, bool) {
	if f == nil || len(text) < 2 || len(text) > maxLigaText {
		return "", false
	}
	wf, ok := f.Face.(*webFace)
	if !ok {
		return "", false
	}
	for i := range len(text) {
		if c := text[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return "", false
		}
	}
	for i := range wf.parts {
		p := &wf.parts[i]
		if !p.covers(rune(text[0])) {
			continue
		}
		if p.face == nil {
			return "", false // not here yet
		}
		r := wf.fs.findLigature(p, text)
		return string(r), r != 0
	}
	return "", false
}

func (fs *Fonts) ligature(r rune) (ligature, bool) {
	fs.ligaMu.Lock()
	defer fs.ligaMu.Unlock()
	if i := int(r - firstLigature); i < len(fs.ligas) {
		return fs.ligas[i], true
	}
	return ligature{}, false
}

func (fs *Fonts) findLigature(p *webPart, text string) rune {
	fs.ligaMu.Lock()
	defer fs.ligaMu.Unlock()
	key := ligaName{p.web, text}
	if r, ok := fs.ligaByName[key]; ok {
		return r
	}
	if len(fs.ligaByName) >= maxLigatures {
		return 0
	}
	if fs.ligaByName == nil {
		fs.ligaByName = map[ligaName]rune{}
	}
	r := rune(0)
	if gid := shapeWord(p.face, text); gid != 0 {
		r = firstLigature + rune(len(fs.ligas))
		fs.ligas = append(fs.ligas, ligature{p.web, gid})
	}
	fs.ligaByName[key] = r
	return r
}

// shapeWord is the glyph that face has for the whole of text, 0 if none.
func shapeWord(face *gotext.Face, text string) (gid gotext.GID) {
	defer func() {
		if recover() != nil { // the font comes from the network
			gid = 0
		}
	}()
	buf := harfbuzz.NewBuffer()
	buf.AddRunes([]rune(text), 0, -1)
	buf.Props = harfbuzz.SegmentProperties{Direction: harfbuzz.LeftToRight, Script: language.Latin, Language: "en"}
	buf.Shape(harfbuzz.NewFont(face), nil)
	if len(buf.Info) == 1 {
		return buf.Info[0].Glyph
	}
	return 0
}

// pairKern is how much the font changes the distance from a to b, in its units.
func pairKern(font *harfbuzz.Font, a, b rune) (k float32) {
	defer func() {
		if recover() != nil { // the font comes from the network
			k = 0
		}
	}()
	buf := harfbuzz.NewBuffer()
	buf.AddRunes([]rune{a, b}, 0, -1)
	buf.GuessSegmentProperties()
	if buf.Props.Direction != harfbuzz.LeftToRight {
		return 0
	}
	off := func(tag string) harfbuzz.Feature {
		return harfbuzz.Feature{Tag: opentype.MustNewTag(tag), End: harfbuzz.FeatureGlobalEnd}
	}
	face := font.Face()
	buf.Shape(font, []harfbuzz.Feature{off("liga"), off("clig"), off("calt")})
	if len(buf.Pos) != 2 {
		return 0
	}
	return float32(buf.Pos[0].XAdvance+buf.Pos[1].XAdvance) - face.HorizontalAdvance(buf.Info[0].Glyph) - face.HorizontalAdvance(buf.Info[1].Glyph)
}
