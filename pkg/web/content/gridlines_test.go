package content

import (
	"strings"
	"testing"
)

// Where names of lines and areas put the items of a grid, and what
// grid-template makes of strings without spaces between them: x, y, width and
// height as in Chrome.
func TestGridNames(t *testing.T) {
	type grid struct{ style, items, want string }
	grids := []grid{
		{`grid-template:'a a a''b b b''c d e'10px/50px 1fr 60px`, "grid-area:a/1/b/-1|grid-area:c|grid-area:e|grid-area:d/d/d/e", "0 0 600 0 | 0 0 50 10 | 540 0 60 10 | 50 0 550 10"},
		{`grid-template-columns:[full-start] 20px [main-start] 1fr [main-end] 30px [full-end]`, "grid-column:full|grid-column:main|grid-column:main-start/full-end|grid-column:full-start/main-end|grid-column:main/span 2", "0 0 600 10 | 20 10 550 10 | 20 20 580 10 | 0 30 570 10 | 20 40 580 10"},
		{`grid-template-columns:repeat(3,[c] 40px [d] 50px)`, "grid-column:c 2|grid-column:c 2/d 3|grid-column:d -1|grid-column:c/span d 2|grid-column:c 3/-1", "90 0 40 10 | 90 10 130 10 | 220 10 50 10 | 0 20 130 10 | 180 20 90 10"},
		{`grid-template-columns:50px 60px;grid-template-rows:12px`, "grid-area:zz|grid-column:nope|grid-row:nope/span 2", "130 22 20 10 | 130 0 20 12 | 0 22 50 20"},
		{``, "grid-area:zz|grid-area:yy", "20 10 20 10 | 20 10 20 10"},
		{`grid-template-columns:[x] 30px [y x] 40px [z];grid-template-rows:[t] 11px [m] 12px [b]`, "grid-area:m/x 2/b/z|grid-area:t/x/m/y|grid-row:t/b;grid-column:z", "30 11 40 12 | 0 0 30 11 | 70 0 20 23"},
		{`grid-template-columns:[s] repeat(auto-fill,[k] 100px) [e]`, "grid-column:s/e|grid-column:k 2|grid-column:k 3/e", "0 0 600 10 | 100 10 100 10 | 200 10 400 10"},
		{`grid-template-columns:repeat(2,100px [l]);grid-template-areas:'. q'`, "grid-column:q|grid-column:q-start|grid-column:1/q-end|grid-column:span 2/q-end|grid-column:span l/3", "100 0 100 10 | 100 10 100 10 | 0 20 200 10 | 0 30 200 10 | 100 40 100 10"},
		{`grid-template-columns:30px 40px 50px;grid-auto-flow:column;grid-template-rows:[r1] 10px [r2] 20px [r3]`, "grid-row:r2|grid-row:r1/r3|grid-row:r2/r3;grid-column:2/-1", "0 10 30 20 | 120 0 20 30 | 30 10 90 20"},
	}
	var page strings.Builder
	page.WriteString(`<!doctype html><style>body{margin:0;width:600px}.g{display:grid;width:600px;grid-auto-rows:10px;grid-auto-columns:20px;position:relative}.g>*{min-height:0}</style><body>`)
	for _, g := range grids {
		page.WriteString(`<div class=g style="` + g.style + `">`)
		for _, s := range strings.Split(g.items, "|") {
			page.WriteString(`<i style="` + s + `"></i>`)
		}
		page.WriteString(`</div>`)
	}
	p := loadHTML(t, page.String())
	got, err := p.EvalV8(t.Context(), `[...document.querySelectorAll(".g")].map((d) => { const o = d.getBoundingClientRect(); return [...d.children].map((c) => { const r = c.getBoundingClientRect(); return [r.x, r.y - o.y, r.width, r.height].map((x) => Math.round(x * 10) / 10).join(" "); }).join(" | "); }).join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(got, "\n") {
		if line != grids[i].want {
			t.Errorf("%q with %s\n got %s\nwant %s", grids[i].style, grids[i].items, line, grids[i].want)
		}
	}
}
