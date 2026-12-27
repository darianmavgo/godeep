package layout

import (
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// Decor are lines that an element draws along the text in it.
type Decor struct {
	Lines  uint8 // css.Underline and so on
	Style  string
	Color  color.NRGBA
	Thick  float64
	Under  float64 // from the baseline down to the line below the text
	Ascent float64 // of the font of the element
	Skip   bool    // the line below makes room for letters that reach into it
	rise   float64 // of the baseline of the element above that of the line
}

// decorated are the lines along the text in n, whose own baseline is rise
// above that of the line it is on, given those of its parent.
func (e *engine) decorated(n *dom.Node, st *css.Style, inline bool, rise float64) []Decor {
	var lines []Decor
	if up := parent(n); up != nil && up.Type == dom.TypeElement && !floats(st) && !outOfFlow(st) && (inline || n.Tag == "::alt" || !strings.HasPrefix(st.Display, "inline")) {
		if l := e.standing(up).look; l != nil {
			lines = l.decor
		}
	}
	d := &st.Decoration
	if d.Lines == 0 {
		return lines
	}
	return append(lines[:len(lines):len(lines)], decorOf(st, e.styleFace(st), rise))
}

// decorOf are those that st has, along text in face.
func decorOf(st *css.Style, face *skia.Face, rise float64) Decor {
	d := &st.Decoration
	own := Decor{Lines: d.Lines, Style: d.Style, Color: st.Color, Ascent: face.Ascent, Skip: !st.InkThrough, rise: rise}
	if d.HasColor {
		own.Color = d.Color
	}
	own.Thick = st.FontSize / 10
	if v, ok := css.Resolve(d.Thick, st.FontSize, st.FontSize); ok && d.Thick.Unit != css.UnitAuto {
		own.Thick = v
	}
	own.Thick = max(1, own.Thick)
	own.Under = max(1, math.Ceil(own.Thick/2))
	if v, ok := css.Resolve(st.UnderlineOffset, st.FontSize, st.FontSize); ok && st.UnderlineOffset.Unit != css.UnitAuto {
		own.Under = v
	}
	return own
}

// look is how text differs from plain text by the elements it is in.
type look struct {
	decor  []Decor // the lines along it
	faint  float64 // what the opacity of inline elements takes away
	hidden bool    // by visibility
}

func looks(decor []Decor, faint float64, hidden bool) *look {
	if decor == nil && faint == 0 && !hidden {
		return nil
	}
	return &look{decor, faint, hidden}
}

func (l *look) gone() float64 {
	if l == nil {
		return 0
	}
	return l.faint
}

// Decor are the lines along the text of r.
func (r *Run) Decor() []Decor {
	if r.look == nil {
		return nil
	}
	return r.look.decor
}

// DecorRise is how far the baseline that d goes by is above that of the line.
func (r *Run) DecorRise(d *Decor) float64 { return r.Rise + d.rise - r.rise }

// SameDecor reports whether the lines along a go on along b.
func (r *Run) SameDecor(b *Run) bool {
	a, c := r.Decor(), b.Decor()
	return len(a) == len(c) && (len(a) == 0 || &a[0] == &c[0])
}

// unseen reports whether visibility hides what has the style st.
func unseen(st *css.Style) bool { return st.Visibility == "hidden" || st.Visibility == "collapse" }

// Hidden reports whether nothing of it is painted.
func (r *Run) Hidden() bool { return r.look != nil && r.look.hidden }

// Faint is the part of it that the opacity of the inline elements it is in
// takes away.
func (r *Run) Faint() float64 { return r.look.gone() }
