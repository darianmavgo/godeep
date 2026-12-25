package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// A layer that is only named in an @media that doesn't match, or in a sheet imported
// for another medium, has no place in the order (Chromium: rule_set.cc).
func TestLayerOrderByMedia(t *testing.T) {
	const css = `@media (min-width: 500px) { @layer b, a; } @layer a { p { width: 1px } } @layer b { p { width: 2px } }`
	doc, err := dom.ParseString("<p>x")
	if err != nil {
		t.Fatal(err)
	}
	p := doc.First("p")
	s := NewStyler(NewRuleSet(Parse(css, OriginAuthor, nil)))
	for _, c := range []struct{ window, want float64 }{{800, 1}, {400, 2}, {800, 1}} {
		s.SetScreen(Screen{W: c.window, H: 600})
		s.Update(doc)
		if got := s.Styles[p].Width.Value; got != c.want {
			t.Errorf("in a window of %v: width %v, want %v", c.window, got, c.want)
		}
	}
}
