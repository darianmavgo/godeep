package content

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

// What scripts are told about where elements are and how large. The numbers
// are Chrome's.
func TestElementGeometry(t *testing.T) {
	const all = `[...document.querySelectorAll('[id]')].map(e => e.id + ' ' + `
	for _, c := range []struct{ name, html, eval, want string }{
		{`offset`, `<!doctype html><style>body{margin:8px;width:900px;font:16px/20px Arial}i{display:inline-block;width:20px;height:10px}</style>
<div style="position:relative;margin-left:20px;border:3px solid;padding:4px" id=p><span id=s>x<i id=a></i></span><div id=b><b id=c>y</b></div><i id=d style="position:relative"></i><i id=e style="position:absolute;left:7px;top:9px"></i><span id=f style="position:relative"><i id=g></i></span><i id=h style="position:relative;left:5px"></i></div>
<div style="margin-left:30px"><i id=j></i><table><tr><td id=k><i id=l></i></table></div><i id=m style="position:fixed;left:3px"></i><i id=n style="display:none"></i>
<div style="transform:translate(5px,5px)"><i id=o></i></div>`, all + `[e.offsetLeft,e.offsetTop,e.offsetWidth,e.offsetHeight,e.offsetParent&&e.offsetParent.tagName+e.offsetParent.id]).join('; ')`, `p 28,8,880,74,BODY; s 4,5,28,17,DIVp; a 12,9,20,10,DIVp; b 4,24,866,20,DIVp; c 4,25,9,17,DIVp; d 4,49,20,10,DIVp; e 7,9,20,10,DIVp; f 24,45,20,17,DIVp; g 0,4,20,10,SPANf; h 49,49,20,10,DIVp; j 38,87,20,10,BODY; k 2,2,22,22,TABLE; l 1,6,20,10,TDk; m 3,128,20,10,; n 0,0,0,0,; o 0,5,20,10,DIV`},
		{`client and scroll`, `<!doctype html><style>body{margin:8px;font:16px/20px Arial;width:900px}p{margin:0}</style>
<div id=a style="height:40px;overflow:hidden"><p style="height:90px">x</p></div>
<div id=b style="height:40px;overflow:hidden;padding:5px;border:3px solid"><p style="height:90px;margin-bottom:9px"></p></div>
<div id=d style="padding:5px;border:2px solid"><p>x</p></div>
<div id=e style="height:20px"><p style="height:50px"></p></div>
<span id=g>x</span><div id=h style="height:30px;overflow:hidden"><div style="height:30px;overflow:hidden"><p style="height:90px"></p></div></div>
<div id=i style="max-height:40px;overflow:hidden">x<br>x<br>x<br>x</div><div id=j style="display:none">x</div>
<div id=k style="width:80px;overflow:hidden;padding:4px"><p style="width:200px;height:10px"></p></div>
<p style="height:2000px"></p>`, all + `[e.clientLeft,e.clientTop,e.clientWidth,e.clientHeight,e.scrollWidth,e.scrollHeight]).join('; ')`, `a 0,0,900,40,900,90; b 3,3,894,50,894,109; d 2,2,896,30,896,30; e 0,0,900,20,900,50; g 0,0,0,0,0,0; h 0,0,900,30,900,30; i 0,0,900,40,900,80; j 0,0,0,0,0,0; k 0,0,88,18,208,18`},
		{`position: relative`, `<!doctype html><style>body{margin:0;font:16px/20px Arial;width:900px}i{display:inline-block;width:20px;height:10px}u{position:relative;left:5px;top:3px}.t{position:static;transform:translate(6px,-2px)}</style>
<div><i></i><i><u></u></i><u id=a style="display:inline-block;width:9px;height:9px"></u><u class=t id=b style="display:inline-block;width:9px;height:9px"></u></div>
<div style="display:flex"><u id=c style="width:9px;height:9px"></u><u class=t id=d style="width:9px;height:9px"></u></div>
<div style="display:flex;justify-content:center;align-items:center;height:40px"><u id=e style="width:9px;height:9px"></u></div>
<div style="display:grid;grid-template-columns:50px 50px"><u id=f style="height:9px"></u><u class=t id=g style="height:9px"></u></div>
<div><u id=h style="float:left;width:9px;height:9px"></u><u id=i style="float:right;width:9px;height:9px"></u></div>
<div style="clear:both"><canvas id=j width=9 height=9 style="position:relative;left:5px;top:3px"></canvas>x<u id=k>abc</u></div>
<table><tr><td><u id=l style="display:block;height:9px;width:9px"></u></table>
<div style="display:flex;flex-direction:column;align-items:flex-end"><u id=m style="width:9px;height:9px"></u></div>`, all + `(r=>[r.x,r.y,r.width].map(v=>Math.round(v)))(e.getBoundingClientRect())).join('; ')`, `a 45,9,9; b 55,4,9; c 5,23,9; d 15,18,9; e 451,48,9; f 5,72,50; g 56,67,50; h 5,81,9; i 896,81,9; j 5,96,9; k 22,91,26; l 8,113,9; m 896,125,9`},
		{"window", `<!doctype html><body style="margin:0"><p style="height:3000px;margin:0">`, `(d => [d.clientWidth, d.clientHeight, d.scrollHeight, d.offsetParent])(document.documentElement).join()`, "1280,800,3000,"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := LoadHTMLWithOptions(context.Background(), "https://geometry.test/", c.html, Options{Fetcher: fetch.New(), ViewportWidth: 1280, ViewportHeight: 800})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.LayoutBox(1280, nil)
			got, err := p.EvalConsole(c.eval)
			if err != nil {
				t.Fatal(err)
			}
			if got = strings.Trim(got, `"`); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}
