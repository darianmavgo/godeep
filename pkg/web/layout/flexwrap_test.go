package layout

import (
	"fmt"
	"strings"
	"testing"
)

// The places of the items of columns that are 300 by 100 px, as Chromium 162
// has them. Each item is 30 px high.
func TestColumnsThatWrap(t *testing.T) {
	const five = "<i style=width:6px></i><i style=width:18px></i><i style=width:12px></i><i style=width:30px></i><i style=width:6px></i>"
	for _, c := range []struct{ css, html, want string }{
		{"", five, "0,0 0,30 0,60 144,0 144,30"},
		{"align-content:flex-start", five, "0,0 0,30 0,60 18,0 18,30"},
		{"align-content:flex-start;column-gap:10px;row-gap:4px", five, "0,0 0,34 0,68 28,0 28,34"},
		{"align-content:center;justify-content:space-between", five, "126,0 126,35 126,70 144,0 144,70"},
		{"direction:rtl", five, "294,0 282,30 288,60 126,0 150,30"},
		{"flex-wrap:wrap-reverse;align-items:center", five, "225,0 219,30 222,60 63,0 75,30"},
		{"flex-direction:column-reverse", five, "0,70 0,40 0,10 144,70 144,40"},
		{"height:auto;max-height:70px;align-content:flex-start", five, "0,0 0,30 18,0 18,30 48,0"},
		{"flex-wrap:wrap-reverse", "<i></i><i style=width:20px></i>", "0,0 280,30"},
		{"flex-wrap:nowrap;direction:rtl", "<i style=width:30px></i>", "270,0"},
		{"flex-flow:column-reverse", five + "<i></i>", "0,83 0,67 0,50 0,33 0,17 0,0"}, // which has no wrap any more
	} {
		doc, styles := styled(t, `<!DOCTYPE html><style>body{margin:0}#a{display:flex;flex-flow:column wrap;width:300px;height:100px;`+c.css+`}i{height:30px}</style><div id=a>`+c.html+`</div>`)
		at := map[int]string{}
		b := findBoxByID(Layout(doc, styles, nil, nil, 400), "a")
		for _, c := range b.Children {
			for i, n := range b.Node.Children {
				if n == c.Node {
					at[i] = fmt.Sprintf("%.0f,%.0f", c.X, c.Y)
				}
			}
		}
		var got []string
		for i := range len(at) {
			got = append(got, at[i])
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %s, want %s", c.css, s, c.want)
		}
	}
}

// How far boxes of 200 by 100 px with a padding of 7 px can be scrolled, and
// which way, as in Chromium 162.
func TestScrollLimits(t *testing.T) {
	const wide = "<div style='width:900px;height:300px'></div>"
	const cards = "<i></i><i></i><i></i><i></i><i></i>"
	for _, c := range []struct{ css, html, want string }{
		{"", wide, "914x314 [0 0] [700 200]"},
		{"direction:rtl", wide, "914x314 [-700 0] [0 200]"},
		{"direction:rtl", "<div dir=ltr style='width:900px;margin:0 13px 0 11px'></div>", "938x114 [-724 0] [0 0]"},
		{"direction:rtl;position:relative", "<div style='position:absolute;left:-50px;width:20px;height:20px'></div>", "264x114 [-50 0] [0 0]"},
		{"direction:rtl;position:relative", "<div style='position:absolute;left:400px;width:20px;height:20px'></div>", "214x114 [0 0] [0 0]"},
		{"display:flex;flex-direction:row-reverse", cards, "764x114 [-550 0] [0 0]"},
		{"display:flex;flex-direction:row-reverse;direction:rtl", cards, "764x114 [0 0] [550 0]"},
		{"display:flex;flex-direction:column-reverse", cards, "214x214 [0 -100] [0 0]"},
		{"display:flex;flex-flow:column wrap-reverse", cards, "464x114 [-250 0] [0 0]"},
		{"display:flex;flex-flow:column wrap;direction:rtl", cards, "464x114 [-250 0] [0 0]"},
		{"display:flex;flex-wrap:wrap-reverse", cards, "214x214 [0 -100] [0 0]"},
		{"display:grid;grid-template:200px 300px/300px 300px", "<i></i>", "614x514 [0 0] [400 400]"},
		{"display:grid;grid-template:200px 300px/300px 300px;direction:rtl", "<i></i>", "614x514 [-400 0] [0 400]"},
		{"overflow:visible", wide, "907x307 [0 0] [693 193]"},
	} {
		doc, styles := styled(t, `<!DOCTYPE html><style>body{margin:0}#a{width:200px;height:100px;padding:7px;overflow:auto;`+c.css+`}i{display:block;flex:none;width:150px;height:40px}</style><div id=a>`+c.html+`</div>`)
		root := Layout(doc, styles, nil, nil, 400)
		b := findBoxByID(root, "a")
		say := func() string {
			w, h := b.scrollSize()
			lo, hi := b.ScrollLimits()
			return fmt.Sprintf("%gx%g %v %v", w, h, lo, hi)
		}
		if got := say(); got != c.want {
			t.Errorf("%s: %s, want %s", c.css, got, c.want)
		}
		if b.ScrollTo(-1e5, -1e5); say() != c.want {
			t.Errorf("%s: %s when scrolled to its start", c.css, say())
		}
		if b.ScrollTo(1e5, 1e5); say() != c.want {
			t.Errorf("%s: %s when scrolled to its end", c.css, say())
		}
	}
}
