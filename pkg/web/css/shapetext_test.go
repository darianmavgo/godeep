package css

import "testing"

// What Chromium 162 says of the same values.
func TestShapeText(t *testing.T) {
	for _, c := range [][3]string{
		{"circle(closest-side)", "circle()", "circle()"},
		{"circle(5px at right 5% bottom 15px)", "circle(5px at right 5% bottom 15px)", "circle(5px at 95% calc(100% - 15px))"},
		{"circle(at top)", "circle(at center top)", "circle(at 50% 0%)"},
		{"circle(at bottom left)", "circle(at left bottom)", "circle(at 0% 100%)"},
		{"ellipse(closest-side farthest-side at 10px 20px)", "ellipse(closest-side farthest-side at 10px 20px)", "ellipse(closest-side farthest-side at 10px 20px)"},
		{"inset(10px 10px 10px 10px)", "inset(10px)", "inset(10px)"},
		{"inset(0 round 0)", "inset(0px)", "inset(0px)"},
		{"inset(0 round 1px 2px / 1px 2px)", "inset(0px round 1px 2px)", "inset(0px round 1px 2px)"},
		{"inset(0 round 1px / 2px)", "inset(0px round 1px / 2px)", "inset(0px round 1px / 2px)"},
		{"inset(calc((12.5%*6 + 10in) / 4))", "inset(calc(18.75% + 240px))", "inset(calc(18.75% + 240px))"},
		{"inset(calc(100%/4))", "inset(calc(25%))", "inset(25%)"},
		{"rect(0 10px 10% auto)", "rect(0px 10px 10% auto)", "inset(0px calc(100% - 10px) 90% 0%)"},
		{"xywh(0 1px 10% 20px round 3px)", "xywh(0px 1px 10% 20px round 3px)", "inset(1px 90% calc(100% - 21px) 0px round 3px)"},
		{"polygon(nonzero, 0 0, 50% 10px, 0% 0)", "polygon(0px 0px, 50% 10px, 0% 0px)", "polygon(0px 0px, 50% 10px, 0% 0px)"},
		{"polygon(evenodd, 0 0, 50% 10px, 0% 0)", "polygon(evenodd, 0px 0px, 50% 10px, 0% 0px)", "polygon(evenodd, 0px 0px, 50% 10px, 0% 0px)"},
		{"padding-box circle(5px)", "circle(5px) padding-box", "circle(5px) padding-box"},
		{"circle(5px) border-box", "circle(5px)", "circle(5px)"},
		{`path("M10 10H90")`, `path("M 10 10 H 90")`, `path("M 10 10 H 90")`},
		{`path("m1,2 3-4z")`, `path("m 1 2 l 3 -4 z")`, `path("m 1 2 l 3 -4 z")`},
		{"none", "none", "none"}, {"url(#a)", "url(#a)", "url(#a)"}, {"circle(", "circle(", "circle("}, {"inset()", "inset()", "inset()"},
	} {
		for i, computed := range []bool{false, true} {
			if got := ShapeText("clip-path", c[0], computed); got != c[i+1] {
				t.Errorf("%s (computed: %v) is %s, want %s", c[0], computed, got, c[i+1])
			}
		}
	}
}

func FuzzShapeText(f *testing.F) {
	for _, s := range []string{"circle(5px at right 5% bottom 15px)", "inset(1px round 2px / 3px)", `path("M1 1a1 1 0 01 2 3")`, "polygon(evenodd, 0 0)", "xywh(0 1px 10% 20px)", "polYgon()"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ShapeText("clip-path", s, true)
		wholeShape(ShapeText("clip-path", s, false))
	})
}
