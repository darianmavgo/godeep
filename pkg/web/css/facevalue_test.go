package css

import (
	"math"
	"testing"
)

// The values are those that Chromium 162 gave for the same declarations, "" for none.
func TestFaceValue(t *testing.T) {
	for _, c := range [][3]string{
		{"font-family", "/*b*/ q ", "q"},
		{"font-family", `a\ b`, `"a b"`},
		{"font-family", "x-y", "x-y"},
		{"font-family", "a, b", ""},
		{"src", `url(a;b.woff2)/*c*/,url("x") format("SVG"),url(y) format(WOFF2) tech(color-COLRv1, palettes)`, `url("a;b.woff2"), url("y") format("woff2") tech(color-colrv1, palettes)`},
		{"src", `local(inherit),local(serif),local("a\"b")`, `local("serif"), local("a\"b")`},
		{"font-weight", "300!important", ""},
		{"font-weight", "1e2 +200.50", "100 200.5"},
		{"font-weight", "calc(100 + 200)", "calc(300)"},
		{"font-weight", "lighter", ""},
		{"font-style", "oblique 0deg", "normal"},
		{"font-style", "oblique -95deg", ""},
		{"font-stretch", "80% 60%", "80% 60%"},
		{"font-variant", "small-caps, normal", "small-caps, normal"},
		{"ascent-override", "calc(5% + 1%)", "calc(6%)"},
		{"unicode-range", "U+5-2", ""},
		{"font-variation-settings", "normal", "normal"},
	} {
		if got, ok := FaceValue(c[0], c[1]); got != c[2] && ok || ok != (c[2] != "") {
			t.Errorf("%s: %s gives %q %v, not %q", c[0], c[1], got, ok, c[2])
		}
	}
	for _, s := range []string{`"`, `\`, "url(", "url(a", `url("a`, "local()", "format(", "u+", "oblique", "-", "calc(", "calc()", ")", "''", ","} {
		for _, name := range FaceDescriptors {
			FaceValue(name, s)
		}
	}
	f := FontFaces(`@font-face{font-family:a;src:url(b);font-style:oblique 10deg 20deg}`, nil)
	if len(f) != 1 || math.Abs(f[0].MinSlope-10) > 1e-9 || math.Abs(f[0].MaxSlope-20) > 1e-9 {
		t.Errorf("it leans %v", f)
	}
}
