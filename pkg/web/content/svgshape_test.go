package content

import (
	"strings"
	"testing"
)

// The size of an svg element by its attributes, its viewBox and CSS, as in
// Chrome.
func TestSVGShape(t *testing.T) {
	cases := [][3]string{
		{`width="100%" height="100%" viewBox="-10.5 -9.45 21 18.9"`, "width:112px", "112 100.8"},
		{`viewBox="0 0 70 40"`, "height:30px", "52.5 30"},
		{`width="50" viewBox="0,0,30,6"`, "", "50 10"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "width:75px", "75 20"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "width:75px;height:auto", "75 30"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "width:auto", "50 20"},
		{`width=50 height=20`, "width:75px;height:auto", "75 30"},
		{`width=50 height=20`, "height:auto", "50 20"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "", "50 20"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "max-width:25px", "25 20"},
		{`height=20 viewBox='0 0 40 10'`, "", "80 20"},
		{`height=20 viewBox='0 0 40 10'`, "width:30px", "30 20"},
		{`viewBox='0 0 40 10'`, "display:inline", "300 75"},
		{`width=50 height=20 viewBox='0 0 10 10'`, "display:inline;height:auto;width:auto", "50 20"},
		{`width=2em height=1.5em viewBox='0 0 10 10'`, "width:60px", "60 24"},
	}
	var page strings.Builder
	page.WriteString(`<!doctype html>`)
	for _, c := range cases {
		page.WriteString(`<div style="width:300px"><svg ` + c[0] + ` style="display:block;` + c[1] + `"><path d="M0 0h5v5z"/></svg></div>`)
	}
	p := loadHTML(t, page.String())
	got, err := p.EvalV8(t.Context(), `[...document.querySelectorAll("svg")].map((e) => { const r = e.getBoundingClientRect(); return [r.width, r.height].map((x) => Math.round(x * 100) / 100).join(" "); }).join("|")`)
	if err != nil {
		t.Fatal(err)
	}
	for i, g := range strings.Split(got, "|") {
		if g != cases[i][2] {
			t.Errorf("<svg %s style=%q> is %s, want %s", cases[i][0], cases[i][1], g, cases[i][2])
		}
	}
}

// Pictures that differ in nothing but their own size don't share a style.
func TestSVGSizesAreTheirOwn(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>svg{display:block}div{display:flex;width:48px;height:48px;align-items:center}</style><div><svg width="24" height="24" viewBox="0 0 24 24"></svg></div><div><svg width="20" height="20" viewBox="0 0 24 24"></svg></div><div><svg width="20" height="24" viewBox="0 0 24 24"></svg></div><div><svg width="24" height="20" viewBox="0 0 24 24"></svg></div>`)
	evals(t, p, [][2]string{{`[...document.querySelectorAll("svg")].map((s) => { const r = s.getBoundingClientRect(); return r.width + "x" + r.height; }).join(" ")`, "24x24 20x20 20x24 24x20"}})
}
