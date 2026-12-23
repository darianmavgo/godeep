package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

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
