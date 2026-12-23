package css

import (
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestTextPropsAndVariables(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<style>
		#out{line-height:22px;font-weight:500;letter-spacing:.1em;font-size:20px;text-transform:uppercase}
		#in{line-height:var(--none);font-weight:var(--none);letter-spacing:normal;margin-left:var(--none)}
		#kw{text-transform:var(--t,none);font-size:var(--s,inherit)}
		#pad{--p:1px 2px 3px;padding:var(--p);margin:var(--none,4px 5px)}
	</style><div id=out><p id=in></p><p id=kw></p></div><div id=pad></div>`))
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	styles := Apply(doc, Parse(doc.First("style").TextContent(), OriginAuthor, &order))
	get := func(id, prop string) string { return styles[doc.ByID(id)].Computed(prop, nil) }
	for _, c := range [][3]string{
		{"out", "letter-spacing", "2px"}, {"in", "letter-spacing", "normal"},
		{"in", "line-height", "22px"}, {"in", "font-weight", "500"}, {"in", "text-transform", "uppercase"},
		{"kw", "text-transform", "none"}, {"kw", "font-size", "20px"}, {"kw", "letter-spacing", "2px"},
		{"pad", "padding-top", "1px"}, {"pad", "padding-right", "2px"}, {"pad", "padding-bottom", "3px"}, {"pad", "padding-left", "2px"},
		{"pad", "margin-top", "4px"}, {"pad", "margin-left", "5px"},
	} {
		if got := get(c[0], c[1]); got != c[2] {
			t.Errorf("%s %s = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestTransformMatrix(t *testing.T) {
	for in, want := range map[string]Matrix{
		"scaleX(.5)":                               {A: .5, D: 1},
		"translate(10px, 50%) scale(2)":            {A: 2, D: 2, E: 10, F: 20},
		"rotate(90deg)":                            {B: 1, C: -1},
		"matrix(1,2,3,4,5,6)":                      {1, 2, 3, 4, 5, 6},
		"translate3d(1px,2px,3px)":                 {A: 1, D: 1, E: 1, F: 2},
		"rotateY(180deg)":                          {A: -1, D: 1},
		"scale(-1, 1) translateX(calc(5px + 10%))": {A: -1, D: 1, E: -15},
	} {
		st := &Style{Transform: in, FontSize: 16}
		got, ok := st.TransformMatrix(100, 40)
		a, b := [6]float64{got.A, got.B, got.C, got.D, got.E, got.F}, [6]float64{want.A, want.B, want.C, want.D, want.E, want.F}
		for i := range a {
			if !ok || math.Abs(a[i]-b[i]) > 1e-9 {
				t.Errorf("%s: %v %v, want %v", in, got, ok, want)
				break
			}
		}
	}
}
