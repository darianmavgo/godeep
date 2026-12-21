package css

import (
	"image/color"
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

func TestRuleSetDarkModeIsolation(t *testing.T) {
	markup := `<html><body><div id="box">hi</div></body></html>`
	doc, err := dom.ParseString(markup)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sheet := `
		#box { color: #111111; background-color: #ffffff; }
		@media (prefers-color-scheme: dark) {
			#box { color: #f0f6fc; background-color: #0d1117; }
		}
		@media screen and (prefers-color-scheme: light) {
			#box { border-color: #cccccc; }
		}
	`
	order := 0
	rules := Parse(sheet, OriginAuthor, &order)

	lightRS := NewRuleSet(rules)
	lightRS.SetDarkMode(false)
	darkRS := NewRuleSet(rules)
	darkRS.SetDarkMode(true)

	box := doc.ByID("box")
	stLight := lightRS.Apply(doc)[box]
	stDark := darkRS.Apply(doc)[box]

	if stLight.Background != (color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}) {
		t.Fatalf("light bg = %+v, want #ffffff", stLight.Background)
	}
	if stLight.BorderColor != (color.NRGBA{R: 0xcc, G: 0xcc, B: 0xcc, A: 0xff}) {
		t.Fatalf("light border = %+v, want #cccccc", stLight.BorderColor)
	}
	if stDark.Background != (color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff}) {
		t.Fatalf("dark bg = %+v, want #0d1117", stDark.Background)
	}
	if stDark.Color != (color.NRGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff}) {
		t.Fatalf("dark color = %+v, want #f0f6fc", stDark.Color)
	}
}

func TestLinearGradientParsing(t *testing.T) {
	markup := `<html><body><div id="a"></div><div id="b"></div><div id="c"></div></body></html>`
	doc, err := dom.ParseString(markup)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sheet := `
		:root { --c1: #ff0000; --c2: #0000ff; }
		#a { background: linear-gradient(to right, #ff0000, #00ff00, #0000ff); }
		#b { background-image: linear-gradient(135deg, #112233 10%, #445566 90%); }
		#c { background: linear-gradient(0.25turn, var(--c1), var(--c2)); }
	`
	order := 0
	styles := Apply(doc, Parse(sheet, OriginAuthor, &order))

	ga := styles[doc.ByID("a")].LinearGrad
	if ga == nil || len(ga.Stops) != 3 {
		t.Fatalf("a LinearGrad = %+v, want 3 stops", ga)
	}
	if math.Abs(ga.AngleDeg-90) > 1e-6 {
		t.Fatalf("a angle = %v, want 90", ga.AngleDeg)
	}
	if math.Abs(ga.Stops[0].Pos-0) > 1e-6 || math.Abs(ga.Stops[1].Pos-0.5) > 1e-6 || math.Abs(ga.Stops[2].Pos-1) > 1e-6 {
		t.Fatalf("a stop positions = %v, %v, %v, want 0, 0.5, 1", ga.Stops[0].Pos, ga.Stops[1].Pos, ga.Stops[2].Pos)
	}

	gb := styles[doc.ByID("b")].LinearGrad
	if gb == nil || len(gb.Stops) != 2 {
		t.Fatalf("b LinearGrad = %+v, want 2 stops", gb)
	}
	if math.Abs(gb.AngleDeg-135) > 1e-6 || math.Abs(gb.Stops[0].Pos-0.1) > 1e-6 || math.Abs(gb.Stops[1].Pos-0.9) > 1e-6 {
		t.Fatalf("b grad = %+v", gb)
	}

	gc := styles[doc.ByID("c")].LinearGrad
	if gc == nil || len(gc.Stops) != 2 {
		t.Fatalf("c LinearGrad = %+v, want 2 stops", gc)
	}
	if math.Abs(gc.AngleDeg-90) > 1e-6 {
		t.Fatalf("c angle = %v, want 90 (0.25turn)", gc.AngleDeg)
	}
	if gc.Stops[0].Color != (color.NRGBA{R: 255, A: 255}) || gc.Stops[1].Color != (color.NRGBA{B: 255, A: 255}) {
		t.Fatalf("c var stops = %+v", gc.Stops)
	}
}

func TestBoxShadowParsing(t *testing.T) {
	markup := `<html><body><div id="a"></div><div id="b"></div><div id="c"></div></body></html>`
	doc, err := dom.ParseString(markup)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sheet := `
		#a { color: #123456; box-shadow: 0 2px 8px 1px rgba(0, 0, 0, 0.5), inset 0 1px 0 #ffffff; }
		#b { color: #224466; box-shadow: 0 0 0 2px; }
		#c { box-shadow: 0 2px -4px #000; }
	`
	order := 0
	styles := Apply(doc, Parse(sheet, OriginAuthor, &order))

	sa := styles[doc.ByID("a")].BoxShadows
	if len(sa) != 2 {
		t.Fatalf("a BoxShadows len = %d, want 2", len(sa))
	}
	if sa[0].OffsetX != 0 || sa[0].OffsetY != 2 || sa[0].Blur != 8 || sa[0].Spread != 1 || sa[0].Inset {
		t.Fatalf("a shadow[0] = %+v", sa[0])
	}
	if !sa[1].Inset || sa[1].OffsetY != 1 || sa[1].Color != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("a shadow[1] = %+v", sa[1])
	}

	sb := styles[doc.ByID("b")].BoxShadows
	if len(sb) != 1 || sb[0].Color != (color.NRGBA{R: 0x22, G: 0x44, B: 0x66, A: 255}) || sb[0].Spread != 2 {
		t.Fatalf("b shadow = %+v, want currentcolor #224466 spread 2", sb)
	}

	sc := styles[doc.ByID("c")].BoxShadows
	if len(sc) != 0 {
		t.Fatalf("c negative blur should be rejected, got %+v", sc)
	}
}
