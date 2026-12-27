package css

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func styleOf(t *testing.T, decl string) *Style {
	t.Helper()
	n := 0
	doc, err := dom.Parse(strings.NewReader(`<p id=p>`))
	if err != nil {
		t.Fatal(err)
	}
	return Compute(doc.ByID("p"), Initial(), Parse(`p{`+decl+`}`, OriginAuthor, &n))
}

func TestBackgroundShorthand(t *testing.T) {
	px := func(v float64) Length { return Length{Unit: UnitPx, Value: v} }
	pc := func(v float64) Length { return Length{Unit: UnitPercent, Value: v} }
	for v, want := range map[string]BGPlace{ // of the last picture
		`url(a.png)`:                                               {X: pc(0), Y: pc(0)},
		`url(a.png) no-repeat center/cover`:                        {Fit: "cover", X: pc(50), Y: pc(50), OnceX: true, Once: true},
		`#fff url("a b/c.png") right 5px / 10px 20px`:              {W: px(10), H: px(20), Right: true, Y: px(5)},
		`url(a.png) right 4px bottom 6px repeat-x`:                 {X: px(4), Y: px(6), Right: true, Bottom: true, Once: true},
		`url(a.png)0 -20px`:                                        {X: px(0), Y: px(-20)},
		`linear-gradient(red,blue) 5px/calc(10px - 1px) no-repeat`: {W: Length{Unit: UnitCalc, Expr: "calc(10px - 1px)"}, X: px(5), Y: pc(50), OnceX: true, Once: true},
		`url(a.png) top`:                                           {X: pc(50)},
		`linear-gradient(red,blue) 0 100%/50% 2px, #eee`:           {W: pc(50), H: px(2), X: px(0), Y: pc(100)},
		`linear-gradient(red,blue), url(a.png) 7px 8px`:            {X: px(7), Y: px(8)},
	} {
		for _, decl := range []string{"background:" + v, "--v:" + v + ";background:var(--v)"} {
			st := styleOf(t, decl)
			var got BGPlace
			for _, l := range st.BG {
				if l.URL != "" || l.Grad != nil {
					got = l.BGPlace
				}
			}
			if got != want {
				t.Errorf("%s:\n%+v, want\n%+v", decl, got, want)
			}
		}
	}
	st := styleOf(t, `background:url(a.png) red;background:#0f0`)
	if st.Pictured() || st.Background.G != 255 {
		t.Errorf("a later background keeps the picture %+v", st.BG)
	}
	st = styleOf(t, `background:#0f0;background:url(a.png)`)
	if st.HasBG {
		t.Error("a later background keeps the color")
	}
}

// Where a square picture stands in a room of 200 by 100, as Chrome has it.
func TestFitObject(t *testing.T) {
	for in, want := range map[string][4]float64{
		"object-fit: fill": {0, 0, 200, 100}, "object-fit: contain": {50, 0, 100, 100}, "object-fit: cover": {0, -50, 200, 200},
		"object-fit: none": {60, 10, 80, 80}, "object-fit: scale-down": {60, 10, 80, 80},
		"object-fit: contain; object-position: left": {0, 0, 100, 100}, "object-fit: cover; object-position: top": {0, 0, 200, 200},
		"object-fit: cover; object-position: 0 100%":                           {0, -100, 200, 200},
		"object-fit: none; object-position: right 10px bottom 5px":             {110, 15, 80, 80},
		"object-fit: none; object-position: calc(100% - 10px) calc(50% + 1px)": {110, 11, 80, 80},
	} {
		x, y, w, h := styleOf(t, in).FitObject(200, 100, 80, 80)
		if got := [4]float64{x, y, w, h}; got != want {
			t.Errorf("%s: %v, want %v", in, got, want)
		}
	}
}
