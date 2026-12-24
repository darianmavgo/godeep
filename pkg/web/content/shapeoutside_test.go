package content

import (
	"runtime"
	"strings"
	"testing"
)

// TestShapeOutside has where Chromium 149 on Windows begins each line of text
// beside floats with shapes.
func TestShapeOutside(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the lines break by the fonts of Windows")
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", `
<!doctype html><style>body{margin:10px;font:13px/16px Arial}div{width:230px;height:200px;float:left;margin:0 12px 12px 0;overflow:hidden;background:#f4f4f4}i{float:left;width:110px;height:110px;background:#9cf}.r i{float:right}</style>
<div><i style="shape-outside:circle();clip-path:circle()"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div class=r><i style="shape-outside:circle(50%);border-radius:50%;shape-margin:10px;margin:8px"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div><i style="shape-outside:polygon(0 0,100% 0,0 100%);clip-path:polygon(0 0,100% 0,0 100%);shape-margin:5px"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div><i style="shape-outside:border-box;border-radius:0 0 100px 0;margin:0 10px 10px 0"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div class=r><i style="shape-outside:ellipse(40% 50% at 60% 50%) content-box;padding:10px;width:90px;height:90px"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div><i style="shape-outside:inset(20px 30px 10px 0 round 20px);background:none;outline:1px dotted"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip.</div>
<div><i style="shape-outside:polygon(0 0,60px 0,60px 60px,0 60px)"></i><i class=x style="width:60px;height:60px;background:#fc9"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam.</div>
<div><i style="width:200px;height:150px;border-radius:50%;shape-outside:margin-box"></i>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor.</div>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "94/0 105/16 110/32 110/48 109/64 104/80 92/96 0/112 0/128|0/0 0/16 0/32 0/48 0/64 0/80 0/96 0/112 0/128 0/144 0/160|110/0 101/16 85/32 69/48 53/64 37/80 21/96 0/112|110/0 110/16 108/32 102/48 94/64 81/80 61/96 0/112 0/128|0/0 0/16 0/32 0/48 0/64 0/80 0/96 0/112|0/0 78/16 80/32 80/48 80/64 80/80 72/96 0/112 0/128|170/0 170/16 170/32 170/48 0/64 0/80 0/96 0/112|162/0 182/16 193/32 199/48 197/92 162/134 0/150"
	got, err := p.EvalV8(t.Context(), `[...document.querySelectorAll("div")].map(d => { const r = document.createRange(); r.selectNodeContents(d.lastChild); const b = d.getBoundingClientRect(); return [...r.getClientRects()].map(q => Math.round(q.left - b.left) + "/" + Math.round(q.top - b.top)).join(" ") }).join("|")`)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range strings.Split(want, "|") {
		if got := strings.Split(got, "|")[i]; got != want {
			t.Errorf("block %d:\n%s, want\n%s", i+1, got, want)
		}
	}
}
