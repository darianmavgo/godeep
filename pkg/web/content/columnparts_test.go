package content

import "testing"

// Items of a flex column whose height is a part of the column's, when the
// column itself only gets its height from the grid or the row it is in: x, y,
// width and height as in Chrome.
func TestPartsOfStretchedColumn(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0;width:400px}.g{display:grid;width:400px;position:relative}.c{display:flex;flex-direction:column;min-height:0}i{display:block}</style><body>
<div class=g style="height:300px;grid-template:'a b' 1fr/100px 1fr"><div class=c style="grid-area:a"><div class=c style="height:100%"><div class=c style="flex:1"><i style="flex:1;height:20px"></i><i style="height:50px"></i></div></div></div><div class=c style="grid-area:b"><i style="height:50%"></i><i style="height:30px;margin-top:auto"></i></div></div>
<div class=g style="grid-template-columns:1fr 1fr"><i style="height:120px"></i><div class=c style="padding:5px"><i style="height:25%"></i><i style="height:100%"></i></div></div>
<div class=g style="display:flex"><i style="height:90px;width:50px"></i><div class=c style="width:80px;border:2px solid"><div style="height:100%"><i style="height:50%"></i></div></div></div>
<div class=g style="display:flex;height:140px"><div class=c style="width:80px;gap:10px"><i style="height:100%"></i><i style="height:40px;flex-shrink:0"></i></div><div class=c style="width:80px"><i style="height:30%"></i><i style="flex:1"></i></div></div>`)
	const ask = `(n) => { const d = document.querySelectorAll(".g")[n], o = d.getBoundingClientRect(); return [...d.querySelectorAll("*")].map((c) => { const r = c.getBoundingClientRect(); return [r.x, r.y - o.y, r.width, r.height].map((x) => Math.round(x * 10) / 10).join(" "); }).join(" | "); }`
	evals(t, p, [][2]string{
		{`(` + ask + `)(0)`, "0 0 100 300 | 0 0 100 300 | 0 0 100 300 | 0 0 100 250 | 0 250 100 50 | 100 0 300 300 | 100 0 300 150 | 100 270 300 30"},
		{`(` + ask + `)(1)`, "0 0 200 120 | 200 0 200 120 | 205 5 190 22 | 205 27 190 88"},
		{`(` + ask + `)(2)`, "0 0 50 90 | 50 0 84 90 | 52 2 80 86 | 52 2 80 43"},
		{`(` + ask + `)(3)`, "0 0 80 140 | 0 0 80 90 | 0 100 80 40 | 80 0 80 140 | 80 0 80 42 | 80 42 80 98"},
	})
}
