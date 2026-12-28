package content

import (
	"context"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// A bar that stays in the window gets its clicks, and has its place, wherever
// the page is scrolled to.
func TestPinnedAfterScroll(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><style>body{margin:0}button{display:block;width:50px;height:20px;padding:0;border:0}</style>
<div style="position:fixed;top:10px;left:0"><button id=fixed>a</button></div>
<div style="height:100px"></div>
<div style="height:1000px"><div style="position:sticky;top:40px;margin-left:100px"><button id=sticky>b</button><div style="position:absolute;top:30px"><button id=in>c</button></div></div></div>
<div style="height:3000px"><button id=still style="margin-top:500px">d</button></div>
<script>window.log="";for(const b of document.querySelectorAll("button"))b.onclick=()=>log+=b.id+" "</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.SetViewport(400, 300)
	for _, c := range []struct {
		id        string
		scroll, y float64 // in the window
	}{
		{"fixed", 0, 10}, {"fixed", 700, 10}, {"fixed", 1500, 10},
		{"sticky", 0, 100}, {"sticky", 50, 50}, {"sticky", 60, 40}, {"sticky", 700, 40},
		{"in", 0, 130}, {"in", 700, 70},
		{"still", 1500, 100},
	} {
		p.ScrollTo(0, c.scroll)
		n := p.Doc.ByID(c.id)
		x, y, w, h, _ := p.Rect(n)
		if y != c.y || w != 50 || h != 20 {
			t.Errorf("%s at %v: %v from the top, %v by %v, want %v", c.id, c.scroll, y, w, h, c.y)
		}
		if got := p.HitTest(x+5, c.scroll+c.y+5); got != n {
			t.Errorf("%s at %v: a click goes to %v", c.id, c.scroll, got)
		}
	}
	p.ScrollTo(0, 700)
	p.Click(5, 715, nil)
	p.Eval(`document.getElementById("still").title = log`, "")
	if v := p.Doc.ByID("still").Get("title"); v != "fixed " {
		t.Errorf("clicked %q", v)
	}
	if b := layout.FindBox(p.LayoutBox(400, nil), p.Doc.ByID("sticky")); b.HitTest(0, 0, layout.View{}) != nil {
		t.Error("a point outside a box is in it")
	}
}
