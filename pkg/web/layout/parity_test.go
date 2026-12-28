package layout

import (
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

func pageOf(t *testing.T, html string) *Box {
	t.Helper()
	doc, styles := styled(t, html)
	return Layout(doc, styles, nil, skia.NewFonts(), 600)
}

func TestColumns(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0}#c{width:220px;column-count:2;column-gap:20px}#c div{height:50px;break-inside:avoid}</style>
		<div id=c><div id=a></div><div id=b></div><div id=d></div><div id=e></div></div>`)
	for _, w := range []struct {
		id   string
		x, y float64
	}{{"a", 0, 0}, {"b", 0, 50}, {"d", 120, 0}, {"e", 120, 50}} {
		if b := root.ByID(w.id); b.X != w.x || b.Y != w.y || b.W != 100 {
			t.Errorf("#%s at %v,%v, %v wide", w.id, b.X, b.Y, b.W)
		}
	}
	if h := root.ByID("c").H; h != 100 {
		t.Errorf("the columns are %v high", h)
	}
}

func TestTabs(t *testing.T) {
	root := pageOf(t, "<pre id=p style='tab-size:4'>a\tb\nabcd\tb</pre>")
	ls := root.ByID("p").Lines
	letter := ls[0].Runs[0].W
	for i, cells := range []float64{4, 8} {
		runs := ls[i].Runs
		if at := (runs[2].X - runs[0].X) / letter; math.Abs(at-cells) > 0.01 {
			t.Errorf("line %d: b is in cell %v, want %v", i, at, cells)
		}
	}
}

func TestCountersAndQuotes(t *testing.T) {
	root := pageOf(t, `<style>ol{counter-reset:s}.i{counter-increment:s}.i::before{content:counters(s,".") " "}.r::after{content:"[" attr(data-n) "]"}</style>
		<ol><div class=i id=a>x</div><div class=i id=b>x</div><ol><div class=i id=c>x</div></ol></ol><p id=r class=r data-n=7>x</p><p id=q><q>a <q>b</q></q></p>`)
	for id, want := range map[string]string{"a": "1 x", "b": "2 x", "c": "2.1 x", "r": "x[7]", "q": "“a ‘b’”"} {
		if got := strings.Join(lineTexts(root.ByID(id)), "|"); got != want {
			t.Errorf("#%s says %q, want %q", id, got, want)
		}
	}
}

func TestZeroSizeSpacesKeepTheirSpacing(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0}b{display:inline-block;width:10px;height:10px}</style>
		<div style="font-size:0;letter-spacing:1px"><b id=a></b> <b id=b></b></div>`)
	if x := root.ByID("b").X; math.Abs(x-11) > 0.01 {
		t.Errorf("the second one is at %v", x)
	}
}

func TestSpacesOfNestedElementsAreOne(t *testing.T) {
	root := pageOf(t, `<div style="display:flex;white-space:nowrap"><div id=a>x</div><div id=b>x <i> </i> </div></div>`)
	if a, b := root.ByID("a").W, root.ByID("b").W; math.Abs(a-b) > 0.01 {
		t.Errorf("%v wide with spaces at its end, %v without", b, a)
	}
}

func TestPercentOfStretchedHeight(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0}#a,#b{height:100%}</style>
		<ul style="display:grid;grid-template-columns:1fr 1fr"><li><div id=a></div><li style="height:80px"></ul>
		<div style="display:flex;flex-direction:column;height:150px"><section style="flex:1"><div id=b></div></section><p style="height:40px;margin:0"></div>`)
	if h := root.ByID("a").H; h != 80 {
		t.Errorf("in a grid item: %v", h)
	}
	if h := root.ByID("b").H; h != 110 {
		t.Errorf("in an item that grows: %v", h)
	}
}

func TestPictureAttributesAreHints(t *testing.T) {
	root := pageOf(t, `<style>#b{width:auto;height:auto}</style><input type=text size=10 id=f><div><canvas id=a width=30 height=20></canvas></div>`)
	if b := root.ByID("a"); b.W != 30 || b.H != 20 {
		t.Errorf("a canvas is %v by %v", b.W, b.H)
	}
}

func runs(b *Box) (out []*Run) {
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			out = append(out, &b.Lines[i].Runs[j])
		}
	}
	return out
}

func TestLinesAlongText(t *testing.T) {
	root := pageOf(t, `<p id=p><u>a<b>b</b><span style="display:inline-block" id=in>c</span></u>d</p><del><div id=d>e</div></del>`)
	lined := map[string]int{}
	for _, r := range append(runs(root.ByID("p")), append(runs(root.ByID("in")), runs(root.ByID("d"))...)...) {
		if r.Text != "" {
			lined[r.Text] = len(r.Decor())
		}
	}
	for text, want := range map[string]int{"a": 1, "b": 1, "c": 0, "d": 0, "e": 1} {
		if lined[text] != want {
			t.Errorf("%s has %d lines, want %d", text, lined[text], want)
		}
	}
}

func TestFaintAndHiddenText(t *testing.T) {
	root := pageOf(t, `<p id=p>a<span style="opacity:.5">b<i style="opacity:.5">c</i></span><span style="visibility:hidden">d<i style="visibility:visible">e</i></span></p>`)
	for _, r := range runs(root.ByID("p")) {
		want, hidden := map[string]float64{"b": 0.5, "c": 0.75}[r.Text], r.Text == "d"
		if r.Text != "" && (r.Faint() != want || r.Hidden() != hidden) {
			t.Errorf("%s: %v gone, hidden %v", r.Text, r.Faint(), r.Hidden())
		}
	}
}

func TestClippedAreaIsNotHit(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0}</style><div id=a style="position:absolute;width:100px;height:100px;clip-path:inset(50px 0 0 0)"></div>`)
	if n := root.HitTest(10, 10, View{H: 500}); n != nil && n.Get("id") == "a" {
		t.Error("hit where it is clipped")
	}
	if n := root.HitTest(10, 60, View{H: 500}); n == nil || n.Get("id") != "a" {
		t.Error("not hit where it shows")
	}
}

// What is painted last is hit: text, then floats, then blocks, whatever their order.
func TestHitInOrderOfPainting(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0;font:20px/20px serif}div{height:20px}#f{float:right;width:100px}</style>
<div id=a style="width:300px"><div id=f></div><div id=b>text</div></div>
<div id=c><span id=s>some text</span></div><div id=d style="margin-top:-20px"></div>
<div id=e><i id=g style="float:left;width:50px;height:20px"></i><div id=h style="display:flex"><div id=i style="width:50px;margin-left:-50px"></div></div></div>`)
	for _, c := range []struct {
		x, y float64
		want string
	}{{250, 10, "f"}, {150, 10, "b"}, {10, 30, "s"}, {290, 30, "d"}, {10, 50, "i"}, {20, 50, "i"}, {290, 50, "h"}} {
		if n := root.HitTest(c.x, c.y, View{H: 500}); n == nil || n.Get("id") != c.want {
			got := "nothing"
			if n != nil {
				got = n.Tag + "#" + n.Get("id")
			}
			t.Errorf("at %v, %v: %s, not %s", c.x, c.y, got, c.want)
		}
	}
}

// Where two parts of a text meet, a point is in the second one.
func TestTextAtWhereRunsMeet(t *testing.T) {
	root := pageOf(t, `<style>body{margin:0;font:12px/20px serif}</style><div id=a>align <b>color</b> second</div>`)
	var ix Index
	line := func() (runs []*Run) {
		var walk func(b *Box)
		walk = func(b *Box) {
			for i := range b.Lines {
				for j := range b.Lines[i].Runs {
					if r := &b.Lines[i].Runs[j]; r.Text != "" {
						runs = append(runs, r)
					}
				}
			}
			for _, c := range b.Children {
				walk(c)
			}
		}
		walk(root)
		return runs
	}()
	if len(line) < 3 {
		t.Fatalf("%d runs", len(line))
	}
	for _, r := range line {
		s, ok := ix.TextAt(root, r.X, 10, View{H: 500}, func(*dom.Node) bool { return false })
		if !ok || !s.On || s.Node != r.Node {
			t.Errorf("at the start of %q: %v, %v", r.Text, ok, s.On)
		}
	}
}
