package css

import (
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

func TestLazyCalcAndViewportUnits(t *testing.T) {
	defer SetViewport(DefaultViewportW, DefaultViewportH)

	l, ok := ParseLength("calc(100% - 32px)")
	if !ok {
		t.Fatal("ParseLength(calc(100% - 32px)) failed")
	}
	if l.Unit != UnitCalc {
		t.Fatalf("unit = %v, want UnitCalc (lazy)", l.Unit)
	}
	got, ok := Resolve(l, 16, 360)
	if !ok || math.Abs(got-328) > 0.01 {
		t.Fatalf("Resolve(calc(100%% - 32px), cb=360) = %v, %v; want 328", got, ok)
	}
	got2, ok := Resolve(l, 16, 800)
	if !ok || math.Abs(got2-768) > 0.01 {
		t.Fatalf("Resolve(calc(100%% - 32px), cb=800) = %v, %v; want 768", got2, ok)
	}

	SetViewport(1000, 600)
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{"50dvh", 300},
		{"25svw", 250},
		{"10vmin", 60},
		{"10vmax", 100},
		{"4ch", 32},
		{"min(100%, 400px)", 360},
		{"clamp(100px, 50%, 300px)", 180},
	} {
		ln, ok := ParseLength(tc.raw)
		if !ok {
			t.Fatalf("ParseLength(%q) failed", tc.raw)
		}
		v, ok := Resolve(ln, 16, 360)
		if !ok || math.Abs(v-tc.want) > 0.01 {
			t.Errorf("Resolve(%q) = %v, %v; want %v", tc.raw, v, ok, tc.want)
		}
	}
}

func TestDynamicMediaViewportAndFontFallback(t *testing.T) {
	defer SetViewport(DefaultViewportW, DefaultViewportH)

	doc, err := dom.ParseString(`<html><body><div id="box">hi</div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules := Parse(`
		#box { width: 1000px; font-family: "NonExistentFont", "Inter", system-ui, sans-serif; }
		@media (max-width: 600px) {
			#box { width: 320px; }
		}
	`, OriginAuthor, nil)
	rs := NewRuleSet(rules)

	SetViewport(1280, 800)
	stylesWide := rs.Apply(doc)
	box := doc.First("div")
	if stylesWide[box].Width.Value != 1000 {
		t.Fatalf("wide viewport width = %+v, want 1000px", stylesWide[box].Width)
	}
	if got := stylesWide[box].FontFamily; got != "nonexistentfont, inter, system-ui, sans-serif" {
		t.Fatalf("FontFamily = %q, want full fallback list", got)
	}

	SetViewport(500, 800)
	stylesNarrow := rs.Apply(doc)
	if stylesNarrow[box].Width.Value != 320 {
		t.Fatalf("narrow viewport width = %+v, want 320px from @media (max-width: 600px)", stylesNarrow[box].Width)
	}
}
