package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

func TestFlexRowWidths(t *testing.T) {
	// Every character is 6 px wide.
	for _, c := range []struct{ name, row, html, want string }{
		{"flex and width", "", `<i style="flex:1;width:40px"></i><i style="width:20px"></i>`, "380 20"},
		{"field", "", `<input style="flex:1;width:40px;border:0;padding:0"><i style="width:20px"></i>`, "380 20"},
		{"basis and width", "", `<i style="flex:0 0 100px;width:40px"></i>`, "100"},
		{"grow by factor", "", `<i style="flex:1"></i><i style="flex:3"></i>`, "100 300"},
		{"grow less than one", "", `<i style="flex:.5 1 0"></i>`, "200"},
		{"grow to a maximum", "", `<i style="flex:1;max-width:50px"></i><i style="flex:1"></i>`, "50 350"},
		{"grow from a minimum", "", `<i style="flex:1;min-width:300px"></i><i style="flex:1"></i>`, "300 100"},
		{"shrink by size", "", `<i style="width:600px"></i><i style="width:200px"></i>`, "300 100"},
		{"shrink:0", "", `<i style="width:300px;flex-shrink:0"></i><i style="width:200px"></i>`, "300 100"},
		{"longest word", "", `<i>abcdefghij kl</i><i style="width:900px;flex-shrink:9"></i><i style="flex:none;width:350px"></i>`, "60 0 350"},
		{"longest word, min-width:0", "", `<i style="min-width:0">abcdefghij kl</i><i style="flex:none;width:380px"></i>`, "20 380"},
		{"longest word, hidden", "", `<i style="overflow:hidden">abcdefghij kl</i><i style="flex:none;width:380px"></i>`, "20 380"},
		{"nowrap", "", `<i style="white-space:nowrap">abcdefghij kl</i><i style="flex:none;width:380px"></i>`, "78 380"},
		{"words of nested rows", "", `<i style="display:flex"><b>abcde</b><b>fghij</b></i><i style="flex:none;width:380px"></i>`, "60 380"},
		{"border-box", "", `<i style="box-sizing:border-box;width:100px;padding:0 10px"></i><i style="flex:1"></i>`, "100 300"},
		{"margins", "", `<i style="flex:1;margin:0 10px"></i><i style="flex:1"></i>`, "190 190"},
		{"gap", "gap:20px", `<i style="flex:1"></i><i style="flex:1"></i>`, "190 190"},
		{"percent", "", `<i style="flex:0 0 50%;max-width:50%"></i><i style="width:25%"></i>`, "200 100"},
		{"longest word, shrink:0", "", `<i style="flex:1 0 0">abcdefghij</i><i style="flex:none;width:380px"></i>`, "60 380"},
		{"wrap", "flex-wrap:wrap", `<i style="flex:1 0 300px"></i><i style="flex:1 0 300px"></i>`, "400 400"},
	} {
		doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:10px Go Mono}i,b{font-style:normal;font-weight:400}</style><div id=t style="display:flex;width:400px;`+c.row+`">`+c.html+`</div>`)
		var got []string
		for _, b := range Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("t").Children {
			got = append(got, fmt.Sprint(math.Round(b.W*10)/10)) // a letter is 6.001 wide
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s: %s, want %s", c.name, g, c.want)
		}
	}
}

// A box as high as its row places its own items by that height.
func TestStretchedFlexBox(t *testing.T) {
	for _, c := range []struct {
		style string
		y, h  float64
	}{
		{"align-items:center", 40, 20},
		{"align-items:flex-end", 80, 20},
		{"", 0, 100},
		{"flex-direction:column;justify-content:center", 40, 20},
		{"flex-direction:column;justify-content:flex-end", 80, 20},
	} {
		doc, styles := styled(t, `<!doctype html><body style="margin:0"><div style="display:flex"><div style="height:100px;width:10px"></div><div style="display:flex;`+c.style+`"><div id=t><div style="height:20px;width:20px"></div></div></div></div>`)
		if b := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("t"); b.Y != c.y || b.H != c.h {
			t.Errorf("%q: at %v, %v high, want %v, %v", c.style, b.Y, b.H, c.y, c.h)
		}
	}
}

// A reversed row or column begins at its far end. Positions as in Chromium.
func TestReversedFlex(t *testing.T) {
	const three = `<i></i><i></i><i></i>`
	for _, c := range []struct{ name, style, html, want string }{
		{"row", "flex-direction:row-reverse", three, "340,0 370,0 280,0"},
		{"row to its end", "flex-direction:row-reverse;justify-content:flex-end", three, "60,0 90,0 0,0"},
		{"row in the middle", "flex-direction:row-reverse;justify-content:center", three, "200,0 230,0 140,0"},
		{"lines", "flex-direction:row-reverse;flex-wrap:wrap;width:70px", three, "10,0 40,0 40,20"},
		{"column", "flex-direction:column-reverse;height:100px", three, "0,60 0,80 0,40"},
	} {
		if c.name != "lines" && c.name != "column" { // the first is as wide as two of the others
			c.html = `<i></i><i></i><i style="width:60px"></i>`
		}
		doc, styles := styled(t, `<!doctype html><style>body{margin:0}i{width:30px;height:20px;flex:none}</style><div id=t style="display:flex;width:400px;`+c.style+`">`+c.html+`</div>`)
		var got []string
		at := map[string]string{}
		root := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("t")
		for _, b := range root.Children {
			for i, n := range root.Node.Children {
				if n == b.Node {
					at[fmt.Sprint(i)] = fmt.Sprintf("%v,%v", b.X, b.Y)
				}
			}
		}
		for _, i := range []string{"1", "0", "2"} {
			got = append(got, at[i])
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s: %s, want %s", c.name, g, c.want)
		}
	}
}

// An item that is as high as its row is still no higher than its max-height.
func TestStretchUpToMaxHeight(t *testing.T) {
	for _, c := range []struct {
		css  string
		want float64
	}{{"max-height:60px", 64}, {"max-height:60px;box-sizing:border-box", 60}, {"max-height:50%", 79}, {"", 150}} {
		_, root := layoutDoc(t, `<!DOCTYPE html><div style="display:grid;grid-template-columns:100px 100px"><p id=a style="margin:0;border:2px solid;`+c.css+`">a</p><p style="margin:0;height:150px">b</p></div>`, 400)
		if a := findBoxByID(root, "a"); a == nil || a.H != c.want {
			t.Errorf("%q: %+v, want a height of %v", c.css, a, c.want)
		}
	}
}

// Text in a slot stands on its line as what is around the slot says.
func TestTextInSlot(t *testing.T) {
	doc, err := dom.ParseString(`<!DOCTYPE html><div style="font:16px/28px Arial"><x-b><template shadowrootmode=open><b id=in style="display:block;line-height:14px;font-size:14px;text-decoration:underline"><slot></slot></b></template>Reset <i>now</i></x-b></div>`)
	if err != nil {
		t.Fatal(err)
	}
	doc.AttachShadowRoots()
	ua, _ := css.ParseUserAgent()
	root := Layout(doc, css.Apply(doc, ua), nil, nil, 400)
	var in *Box
	var walk func(b *Box)
	walk = func(b *Box) {
		if b.Node != nil && b.Node.Get("id") == "in" {
			in = b
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	if in == nil || in.H != 14 || len(in.Lines) != 1 {
		t.Fatalf("%+v, want one line of 14", in)
	}
	for _, r := range in.Lines[0].Runs {
		if r.Text != "" && len(r.Decor()) != 1 {
			t.Errorf("%q has %d lines along it, want 1", r.Text, len(r.Decor()))
		}
	}
}

// How many lines Chrome puts a long word on, after what stands before it.
func TestLongWords(t *testing.T) {
	const word = "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz"
	for _, c := range []struct {
		css, text string
		lines     int
		narrow    bool // the box gives way in a flex container
	}{
		{"white-space:pre-wrap;overflow-wrap:break-word", "  " + word, 4, false},
		{"overflow-wrap:break-word", "a " + word, 4, false},
		{"overflow-wrap:anywhere", "a " + word, 4, true},
		{"word-break:break-word", "a " + word, 4, true},
		{"word-break:break-all", "a " + word, 3, true},
		{"", "a " + word, 2, false},
	} {
		_, root := layoutDoc(t, `<!DOCTYPE html><div id=a style="width:200px;font:16px monospace;`+c.css+`">`+c.text+`</div>
			<div style="display:flex;width:200px"><p id=b style="margin:0;font:16px monospace;`+c.css+`">`+c.text+`</p></div>`, 800)
		if a := findBoxByID(root, "a"); len(a.Lines) != c.lines {
			t.Errorf("%s: %d lines, want %d", c.css, len(a.Lines), c.lines)
		}
		if b := findBoxByID(root, "b"); (b.W <= 200) != c.narrow {
			t.Errorf("%s: %v wide", c.css, b.W)
		}
	}
}
