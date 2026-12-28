package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/paint"
)

// What is on top at a point, for the eye and for elementFromPoint, as in
// Chrome.
func TestStackingOrder(t *testing.T) {
	const under = `<div id=b style="margin-top:-20px;height:30px;width:40px`
	const over = `width:40px;height:30px;position:relative;z-index:5`
	for _, c := range []struct{ name, html, want string }{
		{"z-index", `<div id=a style="` + over + `"></div>` + under + `"></div>`, "a"},
		{"auto beats the flow", `<div><div id=a style="width:40px;height:30px;position:relative"></div></div>` + under + `"></div>`, "a"},
		{"nested z-index", `<div><div id=a style="` + over + `"></div></div>` + under + `;position:relative;z-index:2"></div>`, "a"},
		{"held by z-index: 0", `<div style="position:relative;z-index:0"><div id=a style="` + over + `"></div></div>` + under + `;position:relative;z-index:2"></div>`, "b"},
		{"held by opacity", `<div style="opacity:.9"><div id=a style="` + over + `"></div></div>` + under + `;position:relative"></div>`, "b"},
		{"held by isolation", `<div style="isolation:isolate"><div id=a style="` + over + `"></div></div>` + under + `;position:relative"></div>`, "b"},
		{"no z-index in the flow", `<div id=a style="width:40px;height:30px;z-index:9"></div>` + under + `"></div>`, "b"},
		{"flex item", `<div style="display:flex"><div id=a style="width:40px;height:30px;z-index:1"></div><div id=b style="margin-left:-40px;width:40px"></div></div>`, "a"},
		{"clipped by what holds it only", `<div style="overflow:hidden;height:12px"><div id=a style="position:absolute;width:40px;height:30px"></div></div>`, "a"},
		{"clipped", `<div id=b style="height:30px"><div style="overflow:hidden;height:12px;position:relative"><div id=a style="position:absolute;width:40px;height:30px"></div></div></div>`, "b"},
		{"below", `<div id=b style="width:40px;height:30px;background:green"><div id=a style="position:absolute;z-index:-1;width:40px;height:30px"></div></div>`, "b"},
		{"fixed", `<div style="position:relative"><div id=a style="position:fixed;left:0;top:0;width:40px;height:30px"></div></div><div id=b style="height:30px"></div>`, "a"},
	} {
		p := scripted(t, `<!doctype html><style>body{margin:0}#a{background:#f00}#b{background:#0f0}</style>`+c.html)
		px, col := paint.Paint(p.Layout(200), 200).NRGBAAt(5, 20), "a"
		if px.G > px.R {
			col = "b"
		}
		if col != c.want {
			t.Errorf("%s: %s is painted on top, not %s", c.name, col, c.want)
		}
		if v, _ := p.EvalConsole(`document.elementFromPoint(5,20).id`); strings.Trim(v, `"`) != c.want {
			t.Errorf("%s: elementFromPoint gives %s, not %s", c.name, v, c.want)
		}
	}
	p := scripted(t, `<!doctype html><style>body{margin:0}p{height:30px;margin:0;position:relative}p::after{content:"";position:absolute;inset:0}</style><p id=a>x</p>`)
	for _, c := range [][2]string{{`document.elementFromPoint(99,9).id`, "a"}, {`document.elementFromPoint(-1,9)`, "null"}, {`document.elementFromPoint(9,700).tagName`, "HTML"},
		{`let n=0;for(let i=0;i<999;i++)if(document.elementFromPoint(9,9))n++;n`, "999"}} {
		if v, _ := p.EvalConsole(c[0]); strings.Trim(v, `"`) != c[1] {
			t.Errorf("%s is %s, not %s", c[0], v, c[1])
		}
	}
}
