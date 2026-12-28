package content

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"

	"github.com/darianmavgo/gomium/web/css"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// scriptFont is a FontFace that a script made (css-font-loading).
type scriptFont struct {
	face  css.FontFace
	n     int    // its number in webFonts, -1 while it isn't in document.fonts
	asked bool   // for its file, by its load()
	data  []byte // the file, once it is here
}

// Scripts know a font by its key: their own number for one they made, and
// -1-n for number n of webFonts, which a style sheet declares.
func (f webFontSrc) key(n int) int {
	if f.script > 0 {
		return f.script
	}
	return -1 - n
}

// fontHost answers what scripts ask of FontFace and document.fonts.
func (p *Page) fontHost(op string, a []any) any {
	str := func(i int) string {
		if i < len(a) {
			s, _ := a[i].(string)
			return s
		}
		return ""
	}
	key := 0
	if len(a) > 0 {
		if _, text := a[0].(string); !text {
			key = int(toFloatAny(a[0]))
		}
	}
	if p.fonts == nil {
		return nil
	}
	f := p.scriptFonts[key]
	switch op {
	case "make": // key, family, descriptors, file in base64
		face, ok := css.ParseFontFace(str(1), str(2))
		f := &scriptFont{face: face, n: -1}
		if file := str(3); file != "" {
			data, err := base64.StdEncoding.DecodeString(file)
			if err != nil || skia.CheckFont(data) != nil {
				return false
			}
			f.data, ok = data, true
		}
		if ok {
			if p.scriptFonts == nil {
				p.scriptFonts = map[int]*scriptFont{}
			}
			p.scriptFonts[key] = f
		}
		return ok
	case "load":
		n := -1 - key
		if f != nil {
			n = f.n
		}
		switch {
		case n >= 0 && n < len(p.webFonts):
			p.fonts.Want(n)
			p.loadWanted()
		case f != nil && !f.asked:
			f.asked = true
			p.getFont(webFontSrc{FontFace: f.face, script: key}, -1)
		}
	case "add":
		if f == nil || f.n >= 0 || len(p.webFonts) >= maxWebFonts {
			return nil
		}
		f.n = p.fonts.AddWeb(webFont(f.face))
		p.webFonts = append(p.webFonts, webFontSrc{FontFace: f.face, script: key})
		if f.data != nil {
			_ = p.fonts.LoadWeb(f.n, f.data)
		}
		p.fontsChanged()
	case "drop":
		if f != nil && f.n >= 0 {
			p.fonts.DropWeb(f.n)
			f.n = -1
			p.fontsChanged()
		}
	case "faces": // those of style sheets
		p.settleStyles(nil)
		out := []any{}
		for n, src := range p.webFonts {
			if src.script > 0 {
				continue
			}
			weight, style := fmt.Sprint(src.MinWeight), "normal"
			if src.MaxWeight != src.MinWeight {
				weight += " " + fmt.Sprint(src.MaxWeight)
			}
			if src.AnyWeight {
				weight = "normal"
			}
			if src.Italic {
				style = "italic"
			}
			out = append(out, []any{src.key(n), src.Name, weight, style, p.fonts.WebState(n), cmp.Or(src.Stretch, "normal"), cmp.Or(src.Axes, "normal")})
		}
		return out
	case "match": // font, text: the keys of the fonts for it and whether they are all here
		p.settleStyles(nil)
		family, weight, italic, ok := css.ParseFont(str(0))
		if !ok {
			return nil
		}
		keys, here := []any{}, true
		for _, n := range p.fonts.WebFor(family, weight, italic, str(1)) {
			if n < len(p.webFonts) {
				keys = append(keys, p.webFonts[n].key(n))
				here = here && p.fonts.WebState(n) == "loaded"
			}
		}
		return []any{keys, here}
	}
	return nil
}

func webFont(f css.FontFace) skia.WebFont {
	return skia.WebFont{Family: f.Family, MinWeight: f.MinWeight, MaxWeight: f.MaxWeight, Italic: f.Italic, Ranges: f.Ranges,
		AnyWeight: f.AnyWeight, AnyStyle: f.AnyStyle, MinSlope: f.MinSlope, MaxSlope: f.MaxSlope, Axes: f.Axes, MinWide: f.MinWide, MaxWide: f.MaxWide}
}

// fontNews is that a font has come, or that it can't be had.
type fontNews struct {
	key int
	ok  bool
}

// addScriptFonts declares the fonts of document.fonts to new p.fonts.
func (p *Page) addScriptFonts() {
	for _, key := range slices.Sorted(maps.Keys(p.scriptFonts)) {
		if f := p.scriptFonts[key]; f.n >= 0 {
			f.n = -1
			p.fontHost("add", []any{key})
		}
	}
}
