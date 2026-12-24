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
		`url(a.png)`:                                     {X: px(0), Y: px(0)},
		`url(a.png) no-repeat center/cover`:              {Fit: "cover", X: pc(50), Y: pc(50), OnceX: true, Once: true},
		`#fff url("a b/c.png") right 5px / 10px 20px`:    {W: px(10), H: px(20), Right: true, Y: px(5)},
		`url(a.png) right 4px bottom 6px repeat-x`:       {X: px(4), Y: px(6), Right: true, Bottom: true, Once: true},
		`url(a.png)0 -20px`:                              {X: px(0), Y: px(-20)},
		`url(a.png) top`:                                 {X: pc(50)},
		`linear-gradient(red,blue) 0 100%/50% 2px, #eee`: {W: pc(50), H: px(2), X: px(0), Y: pc(100)},
		`linear-gradient(red,blue), url(a.png) 7px 8px`:  {X: px(7), Y: px(8)},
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
