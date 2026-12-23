package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// inherit, initial, unset and revert, as Chrome computes them.
func TestWideKeywords(t *testing.T) {
	for _, c := range []struct {
		css  string
		get  func(*Style) any
		want any
	}{
		{`button { font-family: inherit }`, func(s *Style) any { return s.FontFamily }, "georgia"},
		{`button { font-family: unset }`, func(s *Style) any { return s.FontFamily }, "georgia"},
		{`button { font-family: revert }`, func(s *Style) any { return s.FontFamily }, "arial"},
		{`button { font-family: initial }`, func(s *Style) any { return s.FontFamily }, "sans-serif"},
		{`button { font: inherit }`, func(s *Style) any { return [3]any{s.FontSize, s.FontWeight, s.FontStyle} }, [3]any{20.0, 700, "italic"}},
		{`button { font: inherit; font-size: 12px }`, func(s *Style) any { return s.FontSize }, 12.0},
		{`button { font-size: 12px; all: unset }`, func(s *Style) any { return [3]any{s.FontSize, s.Display, s.BorderWidth[0]} }, [3]any{20.0, "inline", 0.0}},
		{`button { font-size: initial }`, func(s *Style) any { return s.FontSize }, 16.0},
		{`button { font-size: INHERIT !important; font-size: 3px }`, func(s *Style) any { return s.FontSize }, 20.0},
		{`button { width: inherit; padding: inherit; border: inherit }`, func(s *Style) any { return [3]any{s.Width.Value, s.Padding[2].Value, s.BorderWidth[3]} }, [3]any{50.0, 7.0, 3.0}},
		{`button { border-radius: inherit; background: inherit }`, func(s *Style) any { return [2]any{s.BorderRadius.Value, s.Background.G} }, [2]any{5.0, uint8(255)}},
		{`button { width: 9px } button { width: unset }`, func(s *Style) any { return s.Width.Unit }, UnitAuto},
		{`button { display: revert }`, func(s *Style) any { return s.Display }, "inline-block"},
		{`button { --a: 4px; width: var(--a, 6px) }`, func(s *Style) any { return s.Width.Value }, 4.0},
		{`button { --a: initial; width: var(--a, 6px) }`, func(s *Style) any { return s.Width.Value }, 6.0},
		{`div { --a: 5px } button { --a: inherit; width: var(--a, 6px) }`, func(s *Style) any { return s.Width.Value }, 5.0},
	} {
		doc, err := dom.ParseString(`<!doctype html><div><button>x</button></div>`)
		if err != nil {
			t.Fatal(err)
		}
		order := 0
		rules := Parse(UserAgent, OriginUA, &order)
		rules = append(rules, Parse(`div { font: italic 700 20px/30px Georgia; width: 50px; padding: 7px; border: 3px solid; border-radius: 5px; background: #0f0 }`+c.css, OriginAuthor, &order)...)
		if got := c.get(Apply(doc, rules)[doc.First("button")]); got != c.want {
			t.Errorf("%s: %v, want %v", c.css, got, c.want)
		}
	}
}
