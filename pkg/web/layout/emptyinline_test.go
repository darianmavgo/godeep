package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// The places are those of Chromium 162, with lines 20 px high.
func TestEmptyInlines(t *testing.T) {
	const head = `<!DOCTYPE html><body style="margin:0"><section style="font:16px/20px Arial">`
	for _, c := range []struct {
		html string
		want [][4]float64 // of a, then each of its parts
	}{
		{`<span id=a><div></div></span>`, [][4]float64{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 400, 0}, {0, 0, 0, 0}}},
		{`<span id=a><div style="height:10px"></div></span>`, [][4]float64{{0, 0, 400, 10}, {0, 0, 0, 0}, {0, 0, 400, 10}, {0, 10, 0, 0}}},
		{`<a id=a></a>`, [][4]float64{{0, 0, 0, 0}, {0, 0, 0, 0}}},
		{`<a id=a><img style="display:none">  </a>`, [][4]float64{{0, 0, 0, 0}, {0, 0, 0, 0}}},
		{`<div style="height:30px"></div><a id=a></a><p style="margin:0">x</p>`, [][4]float64{{0, 30, 0, 0}, {0, 30, 0, 0}}},
		{`<div style="text-align:center"><a id=a></a></div>`, [][4]float64{{200, 0, 0, 0}, {200, 0, 0, 0}}},
		{`<div id=a style="justify-self:center;width:50px">x</div>`, [][4]float64{{175, 0, 50, 20}, {175, 0, 50, 20}}},
		{`<div id=a style="justify-self:end;width:50px">x</div>`, [][4]float64{{350, 0, 50, 20}, {350, 0, 50, 20}}},
		{`<p id=a style="height:100%;margin:10px 0"></p>`, [][4]float64{{0, 10, 400, 0}, {0, 10, 400, 0}}},
	} {
		doc, root := layoutDoc(t, head+c.html+`</section>`, 400)
		ix := NewIndex(root)
		n := doc.ByID("a")
		x, y, w, h, _ := ix.NodeRect(n)
		got := append([][4]float64{{x, y, w, h}}, ix.Pieces(n)...)
		same := len(got) == len(c.want)
		for i := range got {
			for j := range got[i] {
				same = same && math.Abs(got[i][j]-c.want[i][j]) < 0.02
			}
			if !same {
				t.Errorf("%s: %v, want %v", c.html, got, c.want)
				break
			}
		}
	}
}

func TestShrunkWord(t *testing.T) {
	for _, how := range []string{"display:inline-block", "float:left", "position:absolute", "display:inline-flex"} {
		doc, root := layoutDoc(t, `<!DOCTYPE html><body><div style="display:block;width:40px"><span id=a style="`+how+`"><i id=b>incomprehensibilities</i></span></div>`, 400)
		ix := NewIndex(root)
		of := func(n *dom.Node) float64 { _, _, w, _, _ := ix.NodeRect(n); return w }
		if a, b := of(doc.ByID("a")), of(doc.ByID("b")); b < 60 || math.Abs(a-b) > 1.5 {
			t.Errorf("%s: %v wide with a word of %v", how, a, b)
		}
	}
}

// Sizes and limits are those of a table in CSS 2, 10.4.
func TestPictureLimits(t *testing.T) {
	px := func(v float64) css.Length { return css.Length{Unit: css.UnitPx, Value: v} }
	set := func(l css.Length) bool { return l.Unit != css.UnitAuto }
	for _, c := range []struct {
		minW, maxW, minH, maxH float64 // 0: not set
		w, h, toW, toH         float64
	}{
		{0, 0, 0, 0, 100, 50, 100, 50},
		{0, 50, 0, 0, 100, 50, 50, 25},
		{200, 0, 0, 0, 100, 50, 200, 100},
		{0, 0, 0, 10, 100, 50, 20, 10},
		{0, 0, 100, 0, 100, 50, 200, 100},
		{0, 50, 0, 10, 100, 50, 20, 10},
		{0, 10, 0, 40, 100, 50, 10, 5},
		{200, 0, 200, 0, 100, 50, 400, 200},
		{200, 0, 0, 40, 100, 50, 200, 40},
		{0, 50, 60, 0, 100, 50, 50, 60},
		{400, 0, 0, 0, 0, 0, 400, 0},
	} {
		st := css.Initial()
		for l, v := range map[*css.Length]float64{&st.MinWidth: c.minW, &st.MaxWidth: c.maxW, &st.MinHeight: c.minH, &st.MaxHeight: c.maxH} {
			if v > 0 {
				*l = px(v)
			}
		}
		if w, h := pictureLimits(st, c.w, c.h, 400, -1, set); w != c.toW || h != c.toH {
			t.Errorf("%+v: %v %v", c, w, h)
		}
	}
}
