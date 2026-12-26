package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestMinimumFontSize(t *testing.T) {
	order := 0
	rules := Parse(`#tiny { font-size: 8px; } #zero { font-size: 0; } #big { font-size: 20px; }`, OriginAuthor, &order)
	doc, err := dom.ParseString(`<p id="tiny">a</p><p id="zero">b</p><p id="big">c</p><p id="def">d</p>`)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStyler(NewRuleSet(rules))
	s.SetScreen(Screen{W: 800, H: 600, Text: 12, Fixed: 10, MinText: 14})
	s.Update(doc)
	for id, want := range map[string]float64{
		"tiny": 14,
		"zero": 0,
		"big":  20,
		"def":  14,
	} {
		n := doc.ByID(id)
		if got := s.Styles[n].FontSize; got != want {
			t.Errorf("#%s: FontSize = %v, want %v", id, got, want)
		}
	}
}
