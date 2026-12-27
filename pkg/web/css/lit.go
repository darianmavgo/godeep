package css

import (
	"image/color"
	"maps"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// Styles of ::highlight(), for the ranges that a page's scripts have put into
// CSS.highlights (CSS Custom Highlight API 1).

// litAny is Selector.PseudoElem of ::highlight(*). That of ::highlight(NAME) has the
// name after it.
const litAny = "highlight("

// litPlain are the highlights that the browser itself makes. Their styles cascade like
// those of the page's; only ::selection, which Style.Selected is of, is drawn.
var litPlain = [...]string{"target-text", "search-text", "search-text:current", "spelling-error", "grammar-error"}

// isLit reports whether a Selector.PseudoElem is of a highlight in Style.Lit.
func isLit(pseudoElem string) bool {
	return strings.HasPrefix(pseudoElem, litAny) || slices.Contains(litPlain[:], pseudoElem)
}

// litProps are the properties that apply to a highlight.
var litProps = func() (m propMask) {
	for _, id := range [...]propID{propColor, propBackgroundColor, propTextDecoration, propDecorationStyle, propDecorationColor, propDecorationThickness, propUnderlineOffset, propTextShadow, propTextFill, propTextStrokeWidth, propTextStrokeColor} {
		m[id>>6] |= 1 << (id & 63)
	}
	return m
}()

// litApplies is litProps by name.
func litApplies(prop string) bool {
	switch prop {
	case "color", "background-color", "text-shadow", "text-underline-offset":
		return true
	}
	return strings.HasPrefix(prop, "--") || strings.HasPrefix(prop, "text-decoration") || strings.HasPrefix(prop, "-webkit-text-fill") || strings.HasPrefix(prop, "-webkit-text-stroke")
}

// LitPart is Selector.PseudoElem of ::highlight(name).
func LitPart(name string) string { return litAny + name }

// litSet says which properties the rules for a highlight set.
type litSet uint8

const (
	litInk litSet = 1 << iota
	litBack
	litLines
	litShadow
)

// SetsInk reports whether a rule gives the highlight that st is of a color of its own. It
// has that of what is under it if not.
func (st *Style) SetsInk() bool { return st.lit&litInk != 0 }

// SetsShadow is the same for the shadows of the text.
func (st *Style) SetsShadow() bool { return st.lit&litShadow != 0 }

// LitBy is the style of the highlight name for the text of st, nil if no rule is for it.
func (st *Style) LitBy(name string) *Style {
	if of := st.Lit[LitPart(name)]; of != nil {
		return of
	}
	return st.Lit[litAny]
}

// highlight reads what is after ::highlight, a name or *, and gives PseudoElem.
func (p *selParser) highlight() (string, bool) {
	if p.peek() != '(' {
		return "", false
	}
	p.i++
	p.space()
	name := ""
	if p.peek() == '*' {
		p.i++
	} else if name = p.ident(); name == "" {
		return "", false
	}
	p.space()
	if p.peek() != ')' {
		return "", false
	}
	p.i++
	return LitPart(name), p.litEnds()
}

// foundMark reads what may be after ::search-text: whether it's the mark that the
// search is at.
func (p *selParser) foundMark(name string) string {
	if rest := strings.ToLower(p.s[p.i:]); name != "search-text" {
	} else if strings.HasPrefix(rest, ":not(:current)") {
		p.i += len(":not(:current)")
	} else if strings.HasPrefix(rest, ":current") {
		p.i += len(":current")
		return name + ":current"
	}
	return name
}

// litEnds reports whether nothing follows that would be for a part of a highlight.
func (p *selParser) litEnds() bool { return strings.IndexByte(".#[:*", p.peek()) < 0 }

// litPart reads the ::highlight() that a script asks for the style of.
func litPart(pseudo string) (string, bool) {
	p := &selParser{s: strings.TrimPrefix(pseudo, "highlight")}
	name, ok := p.highlight()
	return name, ok && p.i == len(p.s)
}

// lights are the styles of the highlights in n, whose own is st. hits are the rules that
// match n. Each highlight inherits from the same one of the element around n.
func (s *Styler) lights(n *dom.Node, st *Style, hits []*crule, root float64) map[string]*Style {
	from := st.Lit
	all := map[string]*Style{}
	every := false
	for _, c := range hits {
		every = every || c.r.Sel.PseudoElem == litAny
		all[c.r.Sel.PseudoElem] = nil
	}
	for name, of := range from {
		if _, ok := all[name]; !ok && (!every || !strings.HasPrefix(name, litAny)) {
			all[name] = of
		} else {
			all[name] = nil
		}
	}
	for name, of := range all {
		if of != nil {
			continue
		}
		var rules []*Rule
		for _, c := range hits {
			if by := c.r.Sel.PseudoElem; by == name || by == litAny && strings.HasPrefix(name, litAny) {
				rules = append(rules, c.r)
			}
		}
		up := from[name]
		if up == nil && strings.HasPrefix(name, litAny) {
			up = from[litAny]
		}
		all[name] = s.light(n, st, up, rules, root)
	}
	return all
}

// light is the style of a highlight with rules, which inherits from up, or is the first.
// Fonts and lengths are those of the element, whose style is st.
func (s *Styler) light(n *dom.Node, st, up *Style, rules []*Rule, root float64) *Style {
	base := *st
	base.Lit, base.TextShadows, base.UnderlineOffset = nil, nil, Length{Unit: UnitAuto}
	if up != nil {
		if up.SetsInk() && !setsInk(rules) { // currentcolor is that of the element
			base.Color, base.Shades = up.Color, up.inkOnly()
		}
		base.TextShadows, base.UnderlineOffset = up.TextShadows, up.UnderlineOffset
		base.TextFill, base.HasFill, base.TextStroke = up.TextFill, up.HasFill, up.TextStroke
	}
	of := computeStyle(n, &base, rules, "highlight", s.on, root, s.remCache, s.units)
	if up != nil {
		if of.lit&litBack == 0 {
			of.Background = up.Background
		}
		if of.lit&litLines == 0 {
			of.Decoration = up.Decoration
		}
		of.lit |= up.lit
	}
	return of
}

func setsInk(rules []*Rule) bool {
	for _, r := range rules {
		for i := range r.Decls {
			if r.Decls[i].Prop == "color" {
				return true
			}
		}
	}
	return false
}

func litEqual(a, b map[string]*Style) bool {
	return maps.EqualFunc(a, b, func(a, b *Style) bool {
		return a == b || a.lit == b.lit && a.Background == b.Background && a.bakedEqual(b)
	})
}

// Misspelled is the style for a part of the text of st that is marked with kind, which is
// spelling-error or grammar-error. Those have a line of their own if no rule gives another.
func (st *Style) Misspelled(kind string) *Style {
	of := st.Lit[kind]
	if of != nil && of.lit&litLines != 0 {
		return of
	}
	var c Style
	if of != nil {
		c = *of
	} else {
		c = *st
		c.lit, c.Background, c.TextShadows = 0, color.NRGBA{}, nil
	}
	c.UnderlineOffset, c.InkThrough = Length{Unit: UnitAuto}, true
	c.Decoration = Decoration{Lines: Underline, Style: "spelling", HasColor: true, Color: color.NRGBA{255, 0, 0, 255}, Thick: Length{Unit: UnitPx, Value: 1}}
	if kind == "grammar-error" {
		c.Decoration.Color = color.NRGBA{192, 192, 192, 255}
	}
	return &c
}
