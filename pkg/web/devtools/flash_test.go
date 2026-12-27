package devtools

import (
	"fmt"
	"strconv"
	"testing"
)

// Where the Rendering tool's "Paint flashing" shows a page painted again. The places are those
// that Chromium 162 flashes for the same changes, but for widths of text.
func TestPaintFlashing(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><style>
body { margin: 0; font: 16px Arial } div { margin: 4px }
#plain { width: 200px; height: 30px; background: #eee }
#border { width: 100px; height: 20px; border: 2px solid red }
#shadow { width: 80px; height: 20px; background: pink }
#fixed { position: fixed; right: 10px; top: 10px; width: 60px; height: 40px; background: #fc9 }
#turned { width: 50px; height: 20px; background: #9cf }
#own { will-change: transform; width: 50px; height: 20px; background: gold }
#box { width: 150px; height: 40px; overflow: auto; background: white }
#box div { height: 200px }
#rest { height: 900px }
</style><div id=plain></div><div id=border></div><div id=shadow></div><div id=fixed></div><div id=turned></div><div id=own></div><div id=box><div></div></div><div id=rest></div>`})+"/")
	o.do("DOM.enable", "")
	o.do("Overlay.enable", "")
	o.picture()
	flashed := func(js string) string {
		o.do("Runtime.evaluate", `{"expression":`+strconv.Quote(js)+`}`)
		o.picture()
		var l []string
		for _, f := range o.s.Overlay().Flashes() {
			l = append(l, f.Rectangle.String())
			if f.Fill.G != 195 || f.Fill.A != 60 || f.Line.A != 255 {
				t.Errorf("%s: the colors are %v and %v", js, f.Fill, f.Line)
			}
		}
		n := 1
		for ; len(o.s.Overlay().Flashes()) > 0; n++ {
		}
		if len(l) > 0 && n != FlashSteps {
			t.Errorf("%s: it takes %d frames to fade", js, n)
		}
		return fmt.Sprint(l)
	}
	if got := flashed(`plain.style.background = "#eef"`); got != "[]" {
		t.Errorf("without being asked it flashes %s", got)
	}
	o.do("Overlay.setShowPaintRects", `{"result":true}`)
	for _, c := range [][2]string{
		{`0`, `[]`},
		{`plain.style.background = "#ddd"`, `[(4,4)-(204,34)]`},
		{`plain.style.cursor = "pointer"`, `[]`},
		{`plain.style.width = "260px"`, `[(204,4)-(264,34)]`},
		{`border.style.borderColor = "blue"`, `[(4,38)-(108,62)]`},
		{`border.style.color = "blue"`, `[]`},
		{`shadow.style.boxShadow = "0 0 8px red"`, `[(0,54)-(96,98)]`},
		{`fixed.style.background = "red"`, `[(726,14)-(786,54)]`},
		{`fixed.style.right = "40px"`, `[]`},
		{`turned.style.transform = "translateX(10px)"`, `[(4,90)-(64,110)]`},
		{`own.style.transform = "translateX(30px)"`, `[]`},
		{`box.scrollTop = 20`, `[]`},
		{`scrollTo(0, 4)`, `[]`},
		{`plain.remove(); scrollTo(0, 0)`, ""},
	} {
		if got := flashed(c[0]); got != c[1] && c[1] != "" {
			t.Errorf("%s flashes %s, want %s", c[0], got, c[1])
		} else if c[1] == "" && got == "[]" {
			t.Errorf("%s flashes nothing", c[0])
		}
	}
	o.do("Overlay.setShowPaintRects", `{"result":false}`)
	if got := flashed(`border.style.borderColor = "red"`); got != "[]" {
		t.Errorf("turned off it flashes %s", got)
	}
}
