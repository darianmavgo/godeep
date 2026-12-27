package css

import (
	"image/color"
	"testing"

	"godeep/pkg/web/dom"
)

func TestHighlightStyles(t *testing.T) {
	const sheet = `#out::highlight(a) { color: red; background-color: yellow }
#in::highlight(a) { color: green }
#in::highlight(b) { text-decoration: underline }
#all::highlight(*) { color: red; background-color: yellow }
#all::highlight(a) { color: green }
`
	doc, err := dom.ParseString(`<div id=out><p id=in><b id=deep>x</b></p></div><div id=all><i id=kid>y</i></div><p id=none>z</p>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	s := NewStyler(NewRuleSet(Parse(sheet, OriginAuthor, &order)))
	s.Update(doc)
	red, green, yellow := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 128, 0, 255}, color.NRGBA{255, 255, 0, 255}
	for _, c := range []struct {
		id, name  string
		ink, back color.NRGBA
		lines     uint8
	}{
		{"out", "a", red, yellow, 0}, {"in", "a", green, yellow, 0}, {"deep", "a", green, yellow, 0},
		{"in", "b", color.NRGBA{}, color.NRGBA{}, Underline}, {"deep", "b", color.NRGBA{}, color.NRGBA{}, Underline},
		{"all", "a", green, yellow, 0}, {"all", "x", red, yellow, 0}, {"kid", "a", green, yellow, 0}, {"kid", "x", red, yellow, 0},
	} {
		st := s.Styles[doc.ByID(c.id)].LitBy(c.name)
		if st == nil {
			t.Errorf("%s has no style for %s", c.id, c.name)
			continue
		}
		if st.Background != c.back || st.SetsInk() != (c.ink.A > 0) || st.SetsInk() && st.Color != c.ink || st.Decoration.Lines != c.lines {
			t.Errorf("%s for %s: %v on %v, lines %d", c.name, c.id, st.Color, st.Background, st.Decoration.Lines)
		}
	}
	if s.Styles[doc.ByID("none")].LitBy("a") != nil || s.Styles[doc.ByID("out")].LitBy("b") != nil {
		t.Error("a highlight has a style without a rule")
	}
	for sel, ok := range map[string]bool{
		"::highlight(foo)": true, ".a::highlight(foo)": true, "div ::highlight( foo )": true, "::part(p)::highlight(foo)": true, `::highlight(\*)`: true, "::highlight(*)": true,
		"::highlight": false, "::highlight()": false, "::before::highlight(foo)": false, "::highlight(foo).a": false, "::highlight(foo) div": false,
		"::highlight(foo)::after": false, "::highlight(foo):hover": false, ":not(::highlight(foo))": false, "::highlight(* foo)": false, "::highlight(foo*)": false, "::highlight(**)": false,
	} {
		if _, err := ParseSelectors(sel); (err == nil) != ok {
			t.Errorf("%s: %v", sel, err)
		}
	}
}
